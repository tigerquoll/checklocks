// Copyright 2026 The checklocks Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Annotated acquirers that take their lock only on success, and callers that test the result.

package test

import (
	"context"
	"errors"
	"sync"

	"github.com/tigerquoll/checklocks/test/crosspkg"
)

type trwT1E struct {
	mu sync.Mutex
	// +checklocks:mu
	v     int
	owned bool
}

func trwT1HandleConnecting(ep *trwT1E) {
	if !ep.TryLock() {
		return
	}
	ep.v++
	ep.mu.Unlock()
}

func trwT1HandleListen(ep *trwT1E) {
	if !ep.TryLock() {
		return
	}
	defer ep.mu.Unlock()
	ep.v++
}

func trwT1Positive(ep *trwT1E) {
	if ep.TryLock() {
		ep.v++
		ep.mu.Unlock()
	}
}

// +checklocksacquire:e.mu
func (e *trwT1E) LockUser() {
	for i := 0; i < 5; i++ {
		if !e.TryLock() {
			if e.owned {
				e.mu.Lock()
				return
			}
			continue
		}
		return
	}
	e.mu.Lock()
}

// +checklocksacquire:e.mu
func (e *trwT1E) TryLock() bool {
	return e.mu.TryLock() // +checklocksforce
}

type trwT2Err struct{ s string }

func (e *trwT2Err) Error() string { return e.s }

var trwT2EBUSY = &trwT2Err{"busy"} // +checklocksfail=may require checklocks annotation for mountMu, used with lock held 100% of the time

type trwT2Dentry struct {
	mu sync.Mutex
	// +checklocks:mu
	dead bool
}

type trwT2VFS struct {
	mountMu sync.Mutex
	// +checklocks:mountMu
	mountpoints map[*trwT2Dentry]int
}

// +checklocksacquire:vfs.mountMu
func (vfs *trwT2VFS) lockMounts() { vfs.mountMu.Lock() }

// +checklocksrelease:vfs.mountMu
func (vfs *trwT2VFS) unlockMounts() { vfs.mountMu.Unlock() }

func trwT2Rmdir(vfs *trwT2VFS, d *trwT2Dentry) error { // +checklocksfail=incompatible return states (first: &({param:d}.mu) exclusively, second: no locks held)
	if err := vfs.PrepareDeleteDentry(d); err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({param:d}.mu) exclusively)
	}
	vfs.CommitDeleteDentry(d)
	return nil
}

func trwT2RmdirForced(vfs *trwT2VFS, d *trwT2Dentry) error { // +checklocksfail=incompatible return states (first: &({param:d}.mu) exclusively, second: no locks held)
	if err := vfs.PrepareDeleteDentry(d); err != nil {
		return err // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({param:d}.mu) exclusively)
	}
	d.dead = true
	vfs.AbortDeleteDentry(d)
	return nil
}

func trwT2RmdirEqNil(vfs *trwT2VFS, d *trwT2Dentry) { // +checklocksfail=incompatible return states (first: &({param:d}.mu) exclusively, second: no locks held)
	if err := vfs.PrepareDeleteDentry(d); err == nil {
		vfs.CommitDeleteDentry(d)
	}
} // +checklocksfail=return with unexpected locks held (locks: &({param:d}.mu) exclusively)

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:d.mu
func (vfs *trwT2VFS) PrepareDeleteDentry(d *trwT2Dentry) error {
	vfs.lockMounts()
	defer vfs.unlockMounts()
	if vfs.mountpoints[d] != 0 {
		return trwT2EBUSY // +checklocksforce
	}
	d.mu.Lock()
	return nil
}

// +checklocksrelease:d.mu
func (vfs *trwT2VFS) AbortDeleteDentry(d *trwT2Dentry) { d.mu.Unlock() }

// +checklocksrelease:d.mu
func (vfs *trwT2VFS) CommitDeleteDentry(d *trwT2Dentry) {
	d.dead = true
	d.mu.Unlock()
}

type trwT3Err struct{ s string }

func (e *trwT3Err) Error() string { return e.s }

var trwT3EBUSY = &trwT3Err{"busy"} // +checklocksfail=may require checklocks annotation for mountMu, used with lock held 100% of the time

type trwT3Dentry struct {
	mu sync.Mutex
	// +checklocks:mu
	dead bool
}

type trwT3VFS struct {
	mountMu sync.Mutex
	// +checklocks:mountMu
	mountpoints map[*trwT3Dentry]int
}

// +checklocksacquire:vfs.mountMu
func (vfs *trwT3VFS) lockMounts() { vfs.mountMu.Lock() }

// +checklocksrelease:vfs.mountMu
func (vfs *trwT3VFS) unlockMounts() { vfs.mountMu.Unlock() }

func trwT3Rename(vfs *trwT3VFS, from, to *trwT3Dentry) error { // +checklocksfail=incompatible return states (first: &({param:from}.mu) exclusively,&({param:to}.mu) exclusively, second: no locks held)
	if err := vfs.PrepareRenameDentry(from, to); err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({param:from}.mu) exclusively,&({param:to}.mu) exclusively)
	}
	from.dead = true
	vfs.AbortRenameDentry(from, to)
	return nil
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:from.mu
// +checklocksacquire:to.mu
func (vfs *trwT3VFS) PrepareRenameDentry(from, to *trwT3Dentry) error {
	vfs.lockMounts()
	defer vfs.unlockMounts()
	if vfs.mountpoints[from] != 0 {
		return trwT3EBUSY // +checklocksforce
	}
	if to != nil {
		if vfs.mountpoints[to] != 0 {
			return trwT3EBUSY // +checklocksforce
		}
		to.mu.Lock()
	}
	from.mu.Lock()
	return nil // +checklocksforce
}

// +checklocksrelease:from.mu
// +checklocksrelease:to.mu
func (vfs *trwT3VFS) AbortRenameDentry(from, to *trwT3Dentry) { // +checklocksfail=incompatible return states (first: &({param:to}.mu) exclusively, second: no locks held)
	from.mu.Unlock()
	if to != nil {
		to.mu.Unlock()
	}
} // +checklocksfail=return with unexpected locks held (locks: &({param:to}.mu) exclusively)

type trwT4Error interface{ String() string }

type trwT4ErrT struct{}

func (*trwT4ErrT) String() string { return "x" }

type trwT4Ep struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwT4Lctx struct{ fail bool }

func trwT4NewEp() *trwT4Ep { return &trwT4Ep{} }

func trwT4Handle(c *trwT4Lctx) trwT4Error {
	n, err := c.create()
	if err != nil {
		return err
	}
	n.v++
	n.mu.Unlock()
	return nil
}

// +checklocksacquire:n.mu
func (c *trwT4Lctx) create() (n *trwT4Ep, _ trwT4Error) { // +checklocksfail=incompatible return states (first: &({*ssa.Call:(*trwT4Lctx).create:t4}.mu) exclusively, second: no locks held)
	if c.fail {
		return nil, &trwT4ErrT{} // +checklocksignore
	}
	n = trwT4NewEp()
	n.mu.Lock()
	return n, nil
}

func trwT5Rmdir(vfs *crosspkg.TrwT5VFS, d *crosspkg.TrwT5Dentry) error { // +checklocksfail=incompatible return states (first: &({param:d}.Mu) exclusively, second: no locks held)
	if err := vfs.PrepareDeleteDentry(d); err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({param:d}.Mu) exclusively)
	}
	vfs.CommitDeleteDentry(d)
	return nil
}

func trwT5Try(e *crosspkg.TrwT5E) {
	if !e.TryLock() {
		return
	}
	e.V++
	e.Mu.Unlock()
}

func trwT5LeakBoth(e *crosspkg.TrwT5E) { // +checklocksfail=incompatible return states (first: &({param:e}.Mu) exclusively, second: no locks held)
	if !e.LockBoth() {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:e}.Mu) exclusively)
	}
	e.Mu.Unlock()
}

type trwA1Err struct{ s string }

func (e *trwA1Err) Error() string { return e.s }

var trwA1EDIRTY = &trwA1Err{"dirty"} // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time

type trwA1T struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
	// +checklocks:mu
	dirty bool
}

// +checklocksacquire:t.mu
func (t *trwA1T) lockCheck() bool {
	t.mu.Lock()
	return t.dirty
}

func trwA1UnlockBoth(t *trwA1T) {
	if !t.lockCheck() {
		t.mu.Unlock()
		return
	}
	t.v++
	t.mu.Unlock()
}

func trwA1LeakOnFalse(t *trwA1T) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !t.lockCheck() {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

// +checklocksacquire:t.mu
func (t *trwA1T) lockErr() error {
	t.mu.Lock()
	if t.dirty {
		return trwA1EDIRTY
	}
	return nil
}

func trwA1LeakOnErr(t *trwA1T) error { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if err := t.lockErr(); err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.mu.Unlock()
	return nil
}

type trwA2T struct {
	mu sync.Mutex
	// +checklocks:mu
	v  int
	ok bool
}

// +checklocksacquire:t.mu
func (t *trwA2T) inverted() bool {
	if t.ok {
		return true // +checklocksforce
	}
	t.mu.Lock()
	return false
}

func trwA2UseInverted(t *trwA2T) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !t.inverted() {
		t.v++
		t.mu.Unlock()
	}
} // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)

type trwA7E struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:e.mu
func (e *trwA7E) TryLock() bool {
	return e.mu.TryLock() // +checklocksforce
}

func trwA7CallerHolds(ep *trwA7E) {
	ep.mu.Lock()
	if !ep.TryLock() { // +checklocksfail=attempt to acquire e.mu (&({param:ep}.mu)), but already held (locks: &({param:ep}.mu) exclusively)
		ep.v++
		ep.mu.Unlock()
		return
	}
	ep.mu.Unlock()
}

func trwA7InLoop(ep *trwA7E) {
	for i := 0; i < 3; i++ {
		if ep.TryLock() { // +checklocksfail=attempt to acquire e.mu (&({param:ep}.mu)), but already held (locks: &({param:ep}.mu) exclusively)
			ep.v++
		}
	}
	ep.mu.Unlock() // +checklocksfail=&({param:ep}.mu) already unlocked or locked differently (locks: no locks held)
}

type trwA8Err struct{ s string }

func (e *trwA8Err) Error() string { return e.s }

var trwA8ECLOSED = &trwA8Err{"closed"}

type trwA8T struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
	// +checklocks:mu
	closed bool
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func (t *trwA8T) lockIfOpen() bool {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return false // +checklocksforce
	}
	return true
}

func trwA8UseOpen(t *trwA8T) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !t.lockIfOpen() {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func (t *trwA8T) lockOpenErr() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return trwA8ECLOSED // +checklocksforce
	}
	return nil
}

func trwA8UseOpenErr(t *trwA8T) error { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if err := t.lockOpenErr(); err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
	return nil
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func (t *trwA8T) spinTry() bool {
	for i := 0; i < 3; i++ {
		if t.mu.TryLock() {
			return true
		}
	}
	return false // +checklocksforce
}

func trwA8UseSpin(t *trwA8T) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if t.spinTry() {
		t.v++
		t.mu.Unlock()
	}
} // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)

// +checklocksacquire:t.mu
func (t *trwA8T) literalLock() bool {
	if t.v > 0 { // +checklocksfail=invalid field access, mu (&({param:t}.mu)) must be locked when accessing v (locks: no locks held)
		func() { t.mu.Lock() }() // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
		return false             // +checklocksforce
	}
	t.mu.Lock()
	return true
}

func trwA8UseLiteral(t *trwA8T) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !t.literalLock() {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.mu.Unlock()
}

type trwA9T struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

var trwA9ErrX = errors.New("x") // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time

// +checklocksacquire:a.mu
func trwA9Pick(a, b *trwA9T, c bool) error {
	p := b
	if c {
		p = a
	}
	p.mu.Lock()
	if c {
		return nil // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({*ssa.Phi:trwA9Pick:t0}.mu) exclusively,&({param:a}.mu) exclusively)
	}
	return trwA9ErrX // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({*ssa.Phi:trwA9Pick:t0}.mu) exclusively,&({param:a}.mu) exclusively)
}

// +checklocksacquire:a.mu
func trwA9Other(a, b *trwA9T) error { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	if a != b {
		a.mu.Lock()
		return nil
	}
	b.mu.Lock()
	return trwA9ErrX // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
}

func trwA9CallPick(a, b *trwA9T, c bool) { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: no locks held)
	if err := trwA9Pick(a, b, c); err != nil {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)
	}
	a.v++
	a.mu.Unlock()
}

func trwA9CallOther(a *trwA9T) { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: no locks held)
	if err := trwA9Other(a, a); err != nil {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)
	}
	a.v++
	a.mu.Unlock()
}

type trwKillaliasT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwKillaliasSink(**trwKillaliasT) {}

// +checklocksacquire:t.mu
func trwKillaliasTryKill(t, u *trwKillaliasT, fast bool) bool {
	if fast {
		t.mu.Lock()
		return true
	}
	x := u
	trwKillaliasSink(&x)
	x.mu.Lock()
	x = t
	x.mu.Lock()
	x = u
	x.mu.Unlock()
	return false
}

func trwKillaliasCallKill(t, u *trwKillaliasT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwKillaliasTryKill(t, u, false) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwLoopkillT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:t.mu
func trwLoopkillTryLoop(t *trwLoopkillT, xs []*trwLoopkillT, fast bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if fast {
		t.mu.Lock()
		return true
	}
	for i := 0; ; i++ {
		x := xs[i]
		x.mu.Lock()
		if x == t {
			continue
		}
		x.mu.Unlock()
		if i == len(xs)-1 {
			return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
		}
	}
}

func trwLoopkillCallLoop(t *trwLoopkillT, xs []*trwLoopkillT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwLoopkillTryLoop(t, xs, false) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwGotoT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwGotoTryGoto(t *trwGotoT, n int) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	i := 0
top:
	if i == n {
		t.mu.Lock()
		return true
	}
	if i > 5 {
		goto fail
	}
	i++
	goto top
fail:
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

// +checklocksacquire:t.mu
func trwGotoTryIrr(t *trwGotoT, xs []*trwGotoT, odd bool) bool { // +checklocksfail=incompatible return states (first: &(*(&({param:xs}[{*ssa.Phi:trwGotoTryIrr:t2}])).mu) exclusively,&({param:t}.mu) exclusively, second: &({param:t}.mu) exclusively)
	i := 0
	if odd {
		goto b
	}
a:
	xs[i].mu.Lock()
	if xs[i] == t {
		i++
		goto b
	}
	xs[i].mu.Unlock()
	if i == len(xs)-1 {
		return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
	}
	i++
b:
	if i > 100 {
		t.mu.Lock()
		return true // +checklocksfail=return with unexpected locks held (locks: &(*(&({param:xs}[{*ssa.Phi:trwGotoTryIrr:t2}])).mu) exclusively,&({param:t}.mu) exclusively)
	}
	goto a
}

func trwGotoCallGoto(t *trwGotoT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwGotoTryGoto(t, 3) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwGotoCallIrr(t *trwGotoT, xs []*trwGotoT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwGotoTryIrr(t, xs, false) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwPhimakerT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:t.mu
func trwPhimakerTryPhi(t *trwPhimakerT, c, fast bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if fast {
		t.mu.Lock()
		return true
	}
	f := func() {}
	if c {
		f = func() { t.mu.Lock() } // +checklocksfail=return with unexpected locks held (locks: &({freevar:t}.mu) exclusively)|return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	f()
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

// +checklocksacquire:t.mu
func trwPhimakerTryBound(t *trwPhimakerT, c, fast bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if fast {
		t.mu.Lock()
		return true
	}
	f := t.mu.Unlock
	if c {
		f = t.mu.Lock
	}
	f()          // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwPhimakerCallPhi(t *trwPhimakerT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwPhimakerTryPhi(t, c, false) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwPhimakerCallBound(t *trwPhimakerT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwPhimakerTryBound(t, c, false) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwDyncallT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:t.mu
func trwDyncallTryCB(t *trwDyncallT, cb func(), fast bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if fast {
		t.mu.Lock()
		return true
	}
	cb()
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

// +checklocksignore
func trwDyncallGrab(t *trwDyncallT) { t.mu.Lock() }

// +checklocksacquire:t.mu
func trwDyncallTryHelper(t *trwDyncallT, fast bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if fast {
		t.mu.Lock()
		return true
	}
	trwDyncallGrab(t)
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwDyncallCallCB(t *trwDyncallT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwDyncallTryCB(t, func() { t.mu.Lock() }, false) { // +checklocksfail=return with unexpected locks held (locks: &({freevar:t}.mu) exclusively)
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwDyncallCallHelper(t *trwDyncallT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwDyncallTryHelper(t, false) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwFieldaliasT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwFieldaliasU struct {
	mu sync.Mutex
	v  int
}

// +checklocksacquire:t.mu
func trwFieldaliasTryConv(t *trwFieldaliasT, u *trwFieldaliasU, fast bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: &({param:u}.mu) exclusively)
	if fast {
		t.mu.Lock()
		return true
	}
	u.mu.Lock()
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: &({param:u}.mu) exclusively)
}

func trwFieldaliasCallConv(t *trwFieldaliasT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwFieldaliasTryConv(t, (*trwFieldaliasU)(t), false) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwMultilockT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:a.mu
// +checklocksacquire:b.mu
func trwMultilockTryHalf(a, b *trwMultilockT) bool {
	a.mu.Lock()
	if !b.mu.TryLock() {
		return false // +checklocksforce
	}
	return true
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:a.mu
// +checklocksacquire:b.mu
func trwMultilockTryBoth(a, b *trwMultilockT) bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively, second: no locks held)
	a.mu.Lock()
	if !b.mu.TryLock() {
		a.mu.Unlock()
		return false // +checklocksfail=lock a.mu (&({param:a}.mu)) not held exclusively (locks: no locks held)|lock b.mu (&({param:b}.mu)) not held exclusively (locks: no locks held)
	}
	return true
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:a.mu
// +checklocksacquire:b.mu
func trwMultilockTryPartial(a, b *trwMultilockT, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	if c {
		a.mu.Lock()
		return true // +checklocksfail=lock b.mu (&({param:b}.mu)) not held exclusively (locks: &({param:a}.mu) exclusively)
	}
	if !a.mu.TryLock() {
		return false // +checklocksfail=lock a.mu (&({param:a}.mu)) not held exclusively (locks: no locks held)|lock b.mu (&({param:b}.mu)) not held exclusively (locks: no locks held)
	}
	b.mu.Lock()
	return true
}

func trwMultilockCallHalf(a, b *trwMultilockT) { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively, second: no locks held)
	if !trwMultilockTryHalf(a, b) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	}
	a.v++
	b.mu.Unlock()
	a.mu.Unlock()
}

func trwMultilockCallBoth(a, b *trwMultilockT) { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively, second: no locks held)
	if !trwMultilockTryBoth(a, b) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	}
	a.v++
	b.mu.Unlock()
	a.mu.Unlock()
}

func trwMultilockCallSame(x *trwMultilockT) { // +checklocksfail=incompatible return states (first: &({param:x}.mu) exclusively, second: no locks held)
	if !trwMultilockTryBoth(x, x) { // +checklocksfail=attempt to acquire b.mu (&({param:x}.mu)), but already held (locks: &({param:x}.mu) exclusively)
		return // +checklocksfail=return with unexpected locks held (locks: &({param:x}.mu) exclusively)
	}
	x.v++
	x.mu.Unlock()
}

func trwMultilockCallPartial(a, b *trwMultilockT, c bool) { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively, second: no locks held)
	if !trwMultilockTryPartial(a, b, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	}
	b.mu.Unlock()
	a.mu.Unlock()
}

type trwNamedresT struct {
	mu sync.Mutex
	o  sync.Mutex
	// +checklocks:mu
	v int
}

var trwNamedresErrX = errors.New("x")

func trwNamedresWrapErr(p *error, c bool) {
	if c {
		*p = trwNamedresErrX
	}
}

// +checklocksacquire:t.mu
func trwNamedresTryAddr(t *trwNamedresT, c bool) (err error) {
	defer trwNamedresWrapErr(&err, c)
	t.mu.Lock()
	return nil
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwNamedresTryDeferRelease(t *trwNamedresT, c bool) (ok bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.o.Lock()
	defer t.o.Unlock()
	if c {
		return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
	}
	t.mu.Lock()
	return true
}

// +checklocksacquire:t.mu
func trwNamedresTryClosure(t *trwNamedresT, c bool) (ok bool) {
	defer func() {
		if c {
			ok = false
		}
	}()
	t.mu.Lock()
	return true
}

func trwNamedresNote() {}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwNamedresTryBare(t *trwNamedresT, c bool) (ok bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	defer trwNamedresNote()
	if c {
		t.mu.Lock()
		ok = true
		return
	}
	return // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwNamedresCallAddr(t *trwNamedresT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if err := trwNamedresTryAddr(t, c); err != nil {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwNamedresCallDeferRelease(t *trwNamedresT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwNamedresTryDeferRelease(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwNamedresCallClosure(t *trwNamedresT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwNamedresTryClosure(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwNamedresCallBare(t *trwNamedresT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwNamedresTryBare(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwRecoverT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwRecoverRec() { recover() }

func trwRecoverMayPanic() {}

// +checklocksacquire:t.mu
func trwRecoverTryRec(t *trwRecoverT, c bool) (ok bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	defer trwRecoverRec()
	if c {
		return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
	}
	t.mu.Lock()
	trwRecoverMayPanic()
	return true
}

// +checklocksacquire:t.mu
func trwRecoverTryRecLit(t *trwRecoverT, c bool) (ok bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	defer func() { recover() }()
	if c {
		return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
	}
	t.mu.Lock()
	trwRecoverMayPanic()
	return true
}

func trwRecoverCallRec(t *trwRecoverT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwRecoverTryRec(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwRecoverCallRecLit(t *trwRecoverT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwRecoverTryRecLit(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwIfshapesT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

var trwIfshapesErrX = errors.New("x")

// +checklocksacquire:t.mu
func trwIfshapesTry(t *trwIfshapesT) bool { return t.mu.TryLock() } // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwIfshapesPrep(t *trwIfshapesT, c bool) error { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if c {
		return trwIfshapesErrX // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
	}
	t.mu.Lock()
	return nil
}

// +checklocksacquire:t.mu
func trwIfshapesTry2(t *trwIfshapesT) (int, bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !t.mu.TryLock() {
		return 0, false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
	}
	return 1, true
}

func trwIfshapesUse(bool) {}

func trwIfshapesS01Not(t *trwIfshapesT) {
	if !trwIfshapesTry(t) {
		return
	}
	t.v++
	t.mu.Unlock()
}
func trwIfshapesS02Pos(t *trwIfshapesT) {
	if trwIfshapesTry(t) {
		t.v++
		t.mu.Unlock()
	}
}
func trwIfshapesS03Var(t *trwIfshapesT) {
	ok := trwIfshapesTry(t)
	if !ok {
		return
	}
	t.v++
	t.mu.Unlock()
}
func trwIfshapesS04EqF(t *trwIfshapesT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if trwIfshapesTry(t) == false {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}
func trwIfshapesS05Used(t *trwIfshapesT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	ok := trwIfshapesTry(t)
	trwIfshapesUse(ok)
	if !ok {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}
func trwIfshapesS06AndC(t *trwIfshapesT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if trwIfshapesTry(t) && c {
		t.v++
		t.mu.Unlock()
		return
	}
	return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
}
func trwIfshapesS07CAnd(t *trwIfshapesT, c bool) {
	if c && trwIfshapesTry(t) {
		t.v++
		t.mu.Unlock()
	}
}
func trwIfshapesS08Or(t *trwIfshapesT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if trwIfshapesTry(t) || c {
		t.v++ // +checklocksfail=invalid field access, mu (&({param:t}.mu)) must be locked when accessing v (locks: no locks held)
	}
} // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
func trwIfshapesS09NotOr(t *trwIfshapesT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwIfshapesTry(t) || c {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}
func trwIfshapesS10ErrNe(t *trwIfshapesT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if err := trwIfshapesPrep(t, c); err != nil {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}
func trwIfshapesS11ErrEq(t *trwIfshapesT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if err := trwIfshapesPrep(t, c); err == nil {
		t.v++
		t.mu.Unlock()
	}
} // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
func trwIfshapesS12ErrAnd(t *trwIfshapesT, c bool) {
	if err := trwIfshapesPrep(t, c); err != nil && !errors.Is(err, trwIfshapesErrX) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
} // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
func trwIfshapesS13Tuple(t *trwIfshapesT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if _, ok := trwIfshapesTry2(t); !ok {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}
func trwIfshapesS14Switch(t *trwIfshapesT) {
	switch {
	case trwIfshapesTry(t):
		t.v++
		t.mu.Unlock()
	}
}
func trwIfshapesS15Spin(t *trwIfshapesT) {
	for !trwIfshapesTry(t) {
	}
	t.v++
	t.mu.Unlock()
}
func trwIfshapesS16Two(a, b *trwIfshapesT) { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: no locks held)
	if trwIfshapesTry(a) && trwIfshapesTry(b) {
		a.v++
		b.v++
		b.mu.Unlock()
		a.mu.Unlock()
	}
} // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)
func trwIfshapesS17Again(t *trwIfshapesT) {
	ok := trwIfshapesTry(t)
	if ok {
		t.v++
	}
	if ok {
		t.mu.Unlock()
	}
}
func trwIfshapesS18Late(t *trwIfshapesT) {
	if !trwIfshapesTry(t) {
		trwIfshapesUse(false)
	}
	t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
}

type trwGenericS[E any] struct {
	mu sync.Mutex
	// +checklocks:mu
	v E
}

// +checklocksacquire:s.mu
func (s *trwGenericS[E]) TryLock() bool {
	return s.mu.TryLock() // +checklocksfail=lock s.mu (&({param:s}.mu)) not held exclusively (locks: no locks held)
}

// +checklocksacquire:s.mu
func (s *trwGenericS[E]) TryLeak(c bool) bool {
	s.mu.Lock()
	if c {
		return false // +checklocksforce
	}
	return true
}

type trwGenericT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwGenericTryG[E any](t *trwGenericT, e E, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if c {
		return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
	}
	t.mu.Lock()
	return true
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwGenericTryR[R interface{ *int | *string }](t *trwGenericT, bad R, c bool) R { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if c {
		return bad // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
	}
	t.mu.Lock()
	var zero R
	return zero
}

func trwGenericCallS(s *trwGenericS[int]) {
	if !s.TryLock() {
		return
	}
	s.v++
	s.mu.Unlock()
}

func trwGenericCallLeak(s *trwGenericS[int], c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !s.TryLeak(c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

func trwGenericCallG(t *trwGenericT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwGenericTryG(t, 1, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwGenericCallR(t *trwGenericT, bad *int, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if p := trwGenericTryR(t, bad, c); p != nil {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwXpkgCallTry(t *crosspkg.TrwXpkgT) {
	if !crosspkg.TrwXpkgTry(t) {
		return
	}
	t.V++
	t.Mu.Unlock()
}

func trwXpkgCallKill(t, u *crosspkg.TrwXpkgT) { // +checklocksfail=incompatible return states (first: &({param:t}.Mu) exclusively, second: no locks held)
	if !crosspkg.TrwXpkgTryKill(t, u, false) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.Mu) exclusively)
	}
	t.V++
	t.Mu.Unlock()
}

func trwXpkgCallG(g *crosspkg.TrwXpkgG[int]) {
	if !g.Try() {
		return
	}
	g.V++
	g.Mu.Unlock()
}

type trwA3E struct {
	mu sync.Mutex
	// +checklocks:mu
	v      int
	closed bool
}

// +checklocksacquire:e.mu
func (e *trwA3E) TryLock() bool {
	return e.mu.TryLock() // +checklocksforce
}

func (e *trwA3E) note() {}

// Limit: a result stored and tested later, or returned in a (T, bool) pair, is not followed (docs/limits.md, TryLock and error-returning acquires).
func trwA3Stored(ep *trwA3E) { // +checklocksfail=incompatible return states (first: &({param:ep}.mu) exclusively, second: no locks held)
	ok := ep.TryLock()
	ep.note()
	if !ok {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:ep}.mu) exclusively)
	}
	ep.v++
	ep.mu.Unlock()
}

// +checklocksacquire:e.mu
func (e *trwA3E) get() (int, bool) {
	if e.closed {
		return 0, false // +checklocksforce
	}
	e.mu.Lock()
	return 1, true
}

func trwA3Tuple(ep *trwA3E) { // +checklocksfail=incompatible return states (first: &({param:ep}.mu) exclusively, second: no locks held)
	v, ok := ep.get()
	if !ok {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:ep}.mu) exclusively)
	}
	ep.v += v
	ep.mu.Unlock()
}

type trwA4E struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:e.mu
func (e *trwA4E) TryLock() bool {
	return e.mu.TryLock() // +checklocksforce
}

func trwA4Report(bool) {}

// Limit: a result passed to another call, or returned by a wrapper of a wrapper, is not followed (docs/limits.md, TryLock and error-returning acquires).
func trwA4Passed(ep *trwA4E) {
	trwA4Report(ep.TryLock())
} // +checklocksfail=return with unexpected locks held (locks: &({param:ep}.mu) exclusively)

// +checklocksacquire:e.mu
func (e *trwA4E) TryLock2() bool {
	return e.TryLock()
}

func trwA4UseTry2(ep *trwA4E) { // +checklocksfail=incompatible return states (first: &({param:ep}.mu) exclusively, second: no locks held)
	if !ep.TryLock2() {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:ep}.mu) exclusively)
	}
	ep.v++
	ep.mu.Unlock()
}

type trwA5E struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:e.mu
func (e *trwA5E) tryN(n int) bool {
	if n == 0 {
		return false // +checklocksforce
	}
	if e.mu.TryLock() {
		return true
	}
	return e.tryN(n - 1)
}

// Limit: a recursive wrapper is not followed (docs/limits.md, TryLock and error-returning acquires).
func trwA5UseTryN(ep *trwA5E) { // +checklocksfail=incompatible return states (first: &({param:ep}.mu) exclusively, second: no locks held)
	if !ep.tryN(3) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:ep}.mu) exclusively)
	}
	ep.v++
	ep.mu.Unlock()
}

type trwA6E struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:e.mu
func (e *trwA6E) TryLock() bool {
	return e.mu.TryLock() // +checklocksforce
}

type trwA6TryLocker interface{ TryLock() bool }

// Limit: a call through an interface is not followed (docs/limits.md, TryLock and error-returning acquires).
func trwA6ViaIface(ep *trwA6E, l trwA6TryLocker) {
	if !l.TryLock() {
		return
	}
	ep.v++         // +checklocksfail=invalid field access, mu (&({param:ep}.mu)) must be locked when accessing v (locks: no locks held)
	ep.mu.Unlock() // +checklocksfail=&({param:ep}.mu) already unlocked or locked differently (locks: no locks held)
}

func trwA6ViaBound(ep *trwA6E) {
	var l trwA6TryLocker = ep
	if !l.TryLock() {
		return
	}
	ep.v++         // +checklocksfail=invalid field access, mu (&({param:ep}.mu)) must be locked when accessing v (locks: no locks held)
	ep.mu.Unlock() // +checklocksfail=&({param:ep}.mu) already unlocked or locked differently (locks: no locks held)
}

type trwU1Err struct{ s string }

func (e *trwU1Err) Error() string { return e.s }

var trwU1ECLOSED = &trwU1Err{"closed"}

type trwU1T struct {
	mu sync.Mutex
	// +checklocks:mu
	v    int
	open bool
}

// Limit: an unannotated wrapper is not followed (docs/limits.md, TryLock and error-returning acquires).
func (x *trwU1T) tryLockX() bool { // +checklocksfail=incompatible return states (first: &({param:x}.mu) exclusively, second: no locks held)
	if !x.open {
		return false
	}
	x.mu.Lock()
	return true // +checklocksfail=return with unexpected locks held (locks: &({param:x}.mu) exclusively)
}

func trwU1UseX(x *trwU1T) {
	if x.tryLockX() {
		x.v++         // +checklocksfail=invalid field access, mu (&({param:x}.mu)) must be locked when accessing v (locks: no locks held)
		x.mu.Unlock() // +checklocksfail=&({param:x}.mu) already unlocked or locked differently (locks: no locks held)
	}
}

func (x *trwU1T) lockErr() error { // +checklocksfail=incompatible return states (first: &({param:x}.mu) exclusively, second: no locks held)
	if !x.open {
		return trwU1ECLOSED
	}
	x.mu.Lock()
	return nil // +checklocksfail=return with unexpected locks held (locks: &({param:x}.mu) exclusively)
}

func trwU1UseErr(x *trwU1T) error {
	if err := x.lockErr(); err != nil {
		return err
	}
	x.v++         // +checklocksfail=invalid field access, mu (&({param:x}.mu)) must be locked when accessing v (locks: no locks held)
	x.mu.Unlock() // +checklocksfail=&({param:x}.mu) already unlocked or locked differently (locks: no locks held)
	return nil
}

type trwU2Node struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwU2Tab struct {
	m map[int]*trwU2Node
}

// Limit: a lock held only when the result is not nil is not followed (docs/limits.md, TryLock and error-returning acquires).
func (t *trwU2Tab) find(k int) (n *trwU2Node) { // +checklocksfail=incompatible return states (first: &(*(&({param:t}.m))[{param:k}].mu) exclusively, second: no locks held)
	n = t.m[k]
	if n == nil {
		return nil
	}
	n.mu.Lock()
	return n // +checklocksfail=return with unexpected locks held (locks: &(*(&({param:t}.m))[{param:k}].mu) exclusively)
}

func trwU2Use(t *trwU2Tab) {
	if n := t.find(1); n != nil {
		defer n.mu.Unlock() // +checklocksfail=&({*ssa.Call:trwU2Use:t0}.mu) already unlocked or locked differently (locks: no locks held)
		n.v++               // +checklocksfail=invalid field access, mu (&({*ssa.Call:trwU2Use:t0}.mu)) must be locked when accessing v (locks: no locks held)
	}
}

type trwBoolflagT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:t.mu
func trwBoolflagTry(t *trwBoolflagT) bool { return t.mu.TryLock() } // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)

// Limit: a result recorded in a flag that guards an access is not followed (docs/limits.md, Conditional locking).
func trwBoolflagFlagged(t *trwBoolflagT) {
	locked := false
	if trwBoolflagTry(t) {
		locked = true
	}
	defer func() {
		if locked {
			t.mu.Unlock()
		}
	}()
	if locked {
		t.v++ // +checklocksfail=invalid field access, mu (&({param:t}.mu)) must be locked when accessing v (locks: no locks held)
	}
}

func trwBoolflagFlaggedPrim(t *trwBoolflagT) {
	locked := false
	if t.mu.TryLock() {
		locked = true
	}
	defer func() {
		if locked {
			t.mu.Unlock()
		}
	}()
	if locked {
		t.v++ // +checklocksfail=invalid field access, mu (&({param:t}.mu)) must be locked when accessing v (locks: no locks held)
	}
}

type trwP1M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwP1Run(f func()) { f() }

// +checklocksacquire:m.mu
func (m *trwP1M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	trwP1Run(func() { m.mu.Lock() }) // +checklocksignore
	return false                     // +checklocksforce
}

func trwP1Caller(m *trwP1M, fast bool) { // +checklocksfail=incompatible return states (first: &({param:m}.mu) exclusively, second: no locks held)
	if !m.TryW(fast) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)
	}
	m.v = 1
	m.mu.Unlock()
}

func trwP1Caller2(m *trwP1M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP2M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwP2Each(yield func(int) bool) { yield(1) }

// +checklocksacquire:m.mu
func (m *trwP2M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	for range trwP2Each {
		m.mu.Lock()
		break // +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)
	}
	return false // +checklocksforce
}

func trwP2Caller(m *trwP2M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP3M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwP3Run(f func()) { f() }

// +checklocksacquire:m.mu
func (m *trwP3M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	trwP3Run(m.mu.Lock)
	return false // +checklocksforce
}

func trwP3Caller(m *trwP3M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP5M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwP5Grab(m *trwP5M) {
	m.mu.Lock()
} // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)

// +checklocksacquire:m.mu
func (m *trwP5M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	trwP5Grab(m)
	return false // +checklocksforce
}

func trwP5Caller(m *trwP5M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP6M struct {
	mu   sync.Mutex
	once sync.Once
	// +checklocks:mu
	v int
}

// +checklocksacquire:m.mu
func (m *trwP6M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	m.once.Do(func() { m.mu.Lock() }) // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({freevar:m}.mu) exclusively)
	return false                      // +checklocksforce
}

func trwP6Caller(m *trwP6M, fast bool) { // +checklocksfail=incompatible return states (first: &({param:m}.mu) exclusively, second: no locks held)
	if !m.TryW(fast) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)
	}
	m.mu.Unlock()
}

type trwP7M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:m.mu
func (m *trwP7M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	done := make(chan struct{})
	go func() {
		m.mu.Lock()
		close(done)
	}() // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({freevar:m}.mu) exclusively)
	<-done
	return false // +checklocksforce
}

func trwP7Caller(m *trwP7M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP8M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwP8Grabber interface{ Grab(m *trwP8M) }

// +checklocksacquire:m.mu
func (m *trwP8M) TryW(g trwP8Grabber, fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	g.Grab(m)
	return false // +checklocksforce
}

func trwP8Caller(m *trwP8M, g trwP8Grabber, fast bool) {
	if !m.TryW(g, fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP9M struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocks:m.other
func (m *trwP9M) leak() {
	m.mu.Lock()
} // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively,&({param:m}.other) exclusively)

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:m.mu
func (m *trwP9M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	m.other.Lock()
	m.leak()
	m.other.Unlock()
	return false // +checklocksforce
}

func trwP9Caller(m *trwP9M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP10M struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

type trwP10Grabber interface{ Grab(m *trwP10M) }

// +checklocks:m.other
func (m *trwP10M) via(g trwP10Grabber) {
	g.Grab(m)
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:m.mu
func (m *trwP10M) TryW(g trwP10Grabber, fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	m.other.Lock()
	m.via(g)
	m.other.Unlock()
	return false // +checklocksforce
}

func trwP10Caller(m *trwP10M, g trwP10Grabber, fast bool) {
	if !m.TryW(g, fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP11M struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:m.other
func (m *trwP11M) lockOther() { m.other.Lock() }

// +checklocksrelease:m.other
func (m *trwP11M) unlockOther(ctx context.Context) { m.other.Unlock() }

var trwP11ErrBusy = errors.New("busy") // +checklocksfail=may require checklocks annotation for other, used with lock held 100% of the time

func trwP11Pure(n int) int { return n + 1 }

// +checklocksacquire:m.mu
func (m *trwP11M) TryCtx(busy bool) error {
	m.lockOther()
	defer m.unlockOther(context.Background())
	if busy {
		return trwP11ErrBusy // +checklocksforce
	}
	m.mu.Lock()
	return nil
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:m.mu
func (m *trwP11M) TryPure(n int) bool {
	if trwP11Pure(n) > 3 {
		return false // +checklocksforce
	}
	m.mu.Lock()
	return true
}

func trwP11Caller(m *trwP11M, busy bool) { // +checklocksfail=incompatible return states (first: &({param:m}.mu) exclusively, second: no locks held)
	if err := m.TryCtx(busy); err != nil {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)
	}
	m.v++
	m.mu.Unlock()
}

func trwP11Caller2(m *trwP11M, n int) { // +checklocksfail=incompatible return states (first: &({param:m}.mu) exclusively, second: no locks held)
	if !m.TryPure(n) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)
	}
	m.v++
	m.mu.Unlock()
}

type trwP12M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

var trwP12Cur *trwP12M

func trwP12GrabCur() {
	trwP12Cur.mu.Lock()
} // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &(*({global:trwP12Cur}).mu) exclusively)

// +checklocksacquire:m.mu
func (m *trwP12M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	trwP12Cur = m
	trwP12GrabCur()
	return false // +checklocksforce
}

func trwP12Caller(m *trwP12M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP13M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwP13Grabber interface{ Grab() }

type trwP13Mg struct{ m *trwP13M }

// +checklocksacquire:g.m.mu
func (g trwP13Mg) Grab() { g.m.mu.Lock() } // +checklocksfail=lock g.m.mu (&(*(&({param:g}.m)).mu)) not held exclusively (locks: &(*(&({*ssa.Alloc:(trwP13Mg).Grab:t0}.m)).mu) exclusively)

var trwP13Cur trwP13Grabber

func trwP13GrabVia() { trwP13Cur.Grab() }

// +checklocksacquire:m.mu
func (m *trwP13M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	trwP13Cur = trwP13Mg{m}
	trwP13GrabVia()
	return false // +checklocksforce
}

func trwP13Caller(m *trwP13M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP14M struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocks:m.other
func (m *trwP14M) with(f func()) { f() }

func trwP14Helper(m *trwP14M) { m.with(m.mu.Lock) } // +checklocksignore

// +checklocksacquire:m.mu
func (m *trwP14M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	m.other.Lock()
	m.with(m.mu.Lock)
	m.other.Unlock()
	return false // +checklocksforce
}

// +checklocksacquire:m.mu
func (m *trwP14M) TryH(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	trwP14Helper(m)
	return false // +checklocksforce
}

func trwP14Caller(m *trwP14M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

func trwP14CallerH(m *trwP14M, fast bool) {
	if !m.TryH(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP15M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:m.mu
func (m *trwP15M) lockMu() { m.mu.Lock() }

func trwP15GrabA(m *trwP15M) {
	m.lockMu()
} // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)

// +checklocksacquire:m.mu
func (m *trwP15M) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	trwP15GrabA(m)
	return false // +checklocksforce
}

func trwP15Caller(m *trwP15M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwP16M struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

func trwP16RecA(m *trwP16M, n int) {
	if n > 0 {
		trwP16RecB(m, n-1)
	}
	m.mu.Lock()
} // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)

func trwP16RecB(m *trwP16M, n int) {
	if n > 0 {
		trwP16RecA(m, n-1)
	}
}

// +checklocksacquire:m.mu
func (m *trwP16M) TryW(fast bool) bool { // +checklocksfail=incompatible return states (first: &({param:m}.mu) exclusively, second: no locks held)
	if fast {
		trwP16RecA(m, 1)
		return true // +checklocksfail=lock m.mu (&({param:m}.mu)) not held exclusively (locks: no locks held)
	}
	trwP16RecB(m, 1)
	return false // +checklocksforce
}

func trwP16Caller(m *trwP16M, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwProbe2E struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func (e *trwProbe2E) grab() { e.mu.Lock() } // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({param:e}.mu) exclusively)

// +checklocksacquire:e.mu
func (e *trwProbe2E) ATry(c bool) bool {
	if c {
		e.mu.Lock()
		return true
	}
	e.grab()
	return false // +checklocksforce
}

func trwProbe2ACaller(e *trwProbe2E, c bool) { // +checklocksfail=incompatible return states (first: &({param:e}.mu) exclusively, second: no locks held)
	if !e.ATry(c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:e}.mu) exclusively)
	}
	e.v++
	e.mu.Unlock()
}

type trwProbe2Grabber interface{ Grab(e *trwProbe2E) }

type trwProbe2G struct{}

// +checklocksacquire:e.mu
func (trwProbe2G) Grab(e *trwProbe2E) { e.mu.Lock() }

// +checklocksacquire:e.mu
func (e *trwProbe2E) BTry(c bool, g trwProbe2Grabber) bool {
	if c {
		e.mu.Lock()
		return true
	}
	g.Grab(e)
	return false // +checklocksforce
}

func trwProbe2BCaller(e *trwProbe2E, c bool) { // +checklocksfail=incompatible return states (first: &({param:e}.mu) exclusively, second: no locks held)
	if !e.BTry(c, trwProbe2G{}) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:e}.mu) exclusively)
	}
	e.v++
	e.mu.Unlock()
}

// +checklocksacquire:e.mu
func (e *trwProbe2E) BTryUnforced(c bool, g trwProbe2Grabber) bool { // +checklocksfail=incompatible return states (first: &({param:e}.mu) exclusively, second: no locks held)
	if c {
		e.mu.Lock()
		return true
	}
	g.Grab(e)
	return false // +checklocksfail=lock e.mu (&({param:e}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe2BCaller2(e *trwProbe2E, c bool) { // +checklocksfail=incompatible return states (first: &({param:e}.mu) exclusively, second: no locks held)
	if !e.BTryUnforced(c, trwProbe2G{}) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:e}.mu) exclusively)
	}
	e.v++
	e.mu.Unlock()
}

func trwProbe2PlainInvoke(e *trwProbe2E, g trwProbe2Grabber) {
	g.Grab(e)
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:e.mu
func (e *trwProbe2E) CTry(c bool) bool {
	if c {
		e.mu.Lock()
		return true
	}
	return true // +checklocksforce
}

func trwProbe2CCaller(e *trwProbe2E, c bool) { // +checklocksfail=incompatible return states (first: &({param:e}.mu) exclusively, second: no locks held)
	if !e.CTry(c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:e}.mu) exclusively)
	}
	e.v++
	e.mu.Unlock()
}

type trwPvarM struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocks:m.other
func (m *trwPvarM) withAll(fs ...func()) {
	for _, f := range fs {
		f()
	}
}

// +checklocksacquire:m.mu
func (m *trwPvarM) TryV(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	m.other.Lock()
	m.withAll(m.mu.Lock)
	m.other.Unlock()
	return false // +checklocksforce
}

func trwPvarCallerV(m *trwPvarM, fast bool) {
	if !m.TryV(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwVfsctxW struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:w.other
func (w *trwVfsctxW) lockOther() { w.other.Lock() }

// +checklocksrelease:w.other
func (w *trwVfsctxW) unlockOther(ctx context.Context) { w.other.Unlock() }

var trwVfsctxErrBusy = errors.New("busy") // +checklocksfail=may require checklocks annotation for other, used with lock held 100% of the time

// +checklocksacquire:w.mu
func (w *trwVfsctxW) Prepare(busy bool) error {
	w.lockOther()
	defer w.unlockOther(crosspkg.TrwVfsctxBackground())
	if busy {
		return trwVfsctxErrBusy // +checklocksforce
	}
	w.mu.Lock()
	return nil
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
func trwVfsctxCaller(w *trwVfsctxW, busy bool) { // +checklocksfail=incompatible return states (first: &({param:w}.mu) exclusively, second: no locks held)
	if err := w.Prepare(busy); err != nil {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:w}.mu) exclusively)
	}
	w.v++
	w.mu.Unlock()
}

type trwP5bM struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwP5bGrab(m *trwP5bM) {
	m.mu.Lock()
	return // +checklocksforce +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)
}

// +checklocksacquire:m.mu
func (m *trwP5bM) TryW(fast bool) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	trwP5bGrab(m)
	return false // +checklocksforce
}

func trwP5bCaller(m *trwP5bM, fast bool) {
	if !m.TryW(fast) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

type trwF1T struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

var trwF1Global = &trwF1T{}

func trwF1GetT() *trwF1T { return trwF1Global }

// +checklocksrelease:o.mu
func (o *trwF1T) unlockSelf(x *trwF1T) { o.mu.Unlock() }

// +checklocksacquire:t.mu
func trwF1TryWrap(t *trwF1T, c bool) bool {
	t.mu.Lock()
	if c {
		return true
	}
	f := trwF1GetT().unlockSelf
	f(t) // +checklocksforce
	return false
}

func trwF1Caller(t *trwF1T, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwF1TryWrap(t, c) {
		t.v++
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwF1CallerRelock(t *trwF1T, c bool) {
	if !trwF1TryWrap(t, c) {
		t.mu.Lock() // +checklocksfail=&({param:t}.mu) already locked (locks: &({param:t}.mu) exclusively)
		t.v++
		t.mu.Unlock()
		return
	}
	t.v++
	t.mu.Unlock()
}

type trwF1bT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

var trwF1bGlobal = &trwF1bT{}

func trwF1bGetT() *trwF1bT { return trwF1bGlobal }

// +checklocksrelease:x.mu
func (o *trwF1bT) unlockOther(x *trwF1bT) { x.mu.Unlock() }

// +checklocksacquire:t.mu
func trwF1bTryWrap(t *trwF1bT, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.mu.Lock()
	if c {
		return true
	}
	f := trwF1bGetT().unlockOther
	f(t)
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwF1bCaller(t *trwF1bT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwF1bTryWrap(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwF1cT struct {
	m sync.Mutex
	// +checklocks:m
	v int
}

type trwF1cU struct{ n sync.Mutex }

var trwF1cGlobal = &trwF1cT{}

func trwF1cGetT() *trwF1cT { return trwF1cGlobal }

// +checklocksacquire:o.m
func (o *trwF1cT) lockSelf(x *trwF1cU) { o.m.Lock() }

// +checklocksacquire:t.m
func trwF1cTryWrapAcq(t *trwF1cT, u *trwF1cU, c bool) bool {
	t.m.Lock()
	if c {
		return true
	}
	t.m.Unlock()
	f := trwF1cGetT().lockSelf
	f(u)
	return false // +checklocksforce
}

// +checklocksacquire:t.m
func trwF1cTryWrapPrim(t *trwF1cT, c bool) bool {
	t.m.Lock()
	if c {
		return true
	}
	t.m.Unlock()
	f := trwF1cGetT().m.Lock
	f()
	return false // +checklocksforce
}

func trwF1cCAcq(t *trwF1cT, u *trwF1cU, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.m) exclusively, second: no locks held)
	if !trwF1cTryWrapAcq(t, u, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.m) exclusively)
	}
	t.v++
	t.m.Unlock()
}

func trwF1cCPrim(t *trwF1cT, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.m) exclusively, second: no locks held)
	if !trwF1cTryWrapPrim(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.m) exclusively)
	}
	t.v++
	t.m.Unlock()
}

// +checklockslocktype
type trwF2FlagLock struct{ held bool }

func (l *trwF2FlagLock) Lock()   { l.held = true }
func (l *trwF2FlagLock) Unlock() { l.held = false }
func (l *trwF2FlagLock) TryLock() bool {
	if l.held {
		return false
	}
	l.held = true
	return true
}

type trwF2S struct {
	l trwF2FlagLock
	// +checklocks:l
	v int
}

func trwF2Grab(s *trwF2S) { s.l.TryLock() }

// +checklocksacquire:s.l
func trwF2TryWrap(s *trwF2S, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	s.l.Lock()
	if c {
		return true
	}
	s.l.Unlock()
	trwF2Grab(s)
	return false // +checklocksfail=lock s.l (&({param:s}.l)) not held exclusively (locks: no locks held)
}

func trwF2Caller(s *trwF2S, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	if !trwF2TryWrap(s, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.l) exclusively)
	}
	s.v++
	s.l.Unlock()
}

type trwF2U struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwF2GrabU(u *trwF2U) { u.mu.TryLock() }

// +checklocksacquire:u.mu
func trwF2TryWrapU(u *trwF2U, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:u}.mu) exclusively, second: no locks held)
	u.mu.Lock()
	if c {
		return true
	}
	u.mu.Unlock()
	trwF2GrabU(u)
	return false // +checklocksfail=lock u.mu (&({param:u}.mu)) not held exclusively (locks: no locks held)
}

func trwF2CallerU(u *trwF2U, c bool) { // +checklocksfail=incompatible return states (first: &({param:u}.mu) exclusively, second: no locks held)
	if !trwF2TryWrapU(u, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:u}.mu) exclusively)
	}
	u.v++
	u.mu.Unlock()
}

// +checklockslocktype
type trwF2bFlagLock struct{ held bool }

func (l *trwF2bFlagLock) Lock()   { l.held = true }
func (l *trwF2bFlagLock) Unlock() { l.held = false }
func (l *trwF2bFlagLock) TryLock(spins int) bool {
	for i := 0; i < spins; i++ {
		if !l.held {
			l.held = true
			return true
		}
	}
	return false
}

type trwF2bS struct {
	l trwF2bFlagLock
	// +checklocks:l
	v int
}

// +checklocksacquire:s.l
func trwF2bTryWrap(s *trwF2bS, c bool) bool {
	s.l.Lock()
	if c {
		return true
	}
	s.l.Unlock()
	s.l.TryLock(3)
	return false // +checklocksforce
}

func trwF2bCaller(s *trwF2bS, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	if !trwF2bTryWrap(s, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.l) exclusively)
	}
	s.v++
	s.l.Unlock()
}

// +checklockslocktype
type trwF2cFlagLock struct{ held bool }

func (l *trwF2cFlagLock) Lock()   { l.held = true }
func (l *trwF2cFlagLock) Unlock() { l.held = false }

func (l *trwF2cFlagLock) TryAcquire() bool {
	if l.held {
		return false
	}
	l.held = true
	return true
}

type trwF2cS struct {
	l trwF2cFlagLock
	// +checklocks:l
	v int
}

// +checklocksacquire:s.l
func trwF2cTryWrap(s *trwF2cS, c bool) bool {
	s.l.Lock()
	if c {
		return true
	}
	s.l.Unlock()
	s.l.TryAcquire()
	return false // +checklocksforce
}

func trwF2cCaller(s *trwF2cS, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	if !trwF2cTryWrap(s, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.l) exclusively)
	}
	s.v++
	s.l.Unlock()
}

type trwF3bS struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwF3bT struct{ m sync.Mutex }

var trwF3bGs = &trwF3bS{}

func trwF3bLockGS() { trwF3bGs.mu.Lock() } // +checklocksfail=return with unexpected locks held (locks: &(*({global:trwF3bGs}).mu) exclusively)

// +checklocksacquire:o.m
func trwF3bRunPtr(o *trwF3bT, fp *func()) { o.m.Lock(); (*fp)() }

// +checklocksacquire:o.m
func trwF3bRunMap(o *trwF3bT, fm map[string]func()) { o.m.Lock(); fm["k"]() }

// +checklocksacquire:o.m
func trwF3bRunGen[F ~func()](o *trwF3bT, f F) { o.m.Lock(); f() }

// +checklocksacquire:o.m
func trwF3bRunNone(o *trwF3bT) { o.m.Lock() }

// +checklocksacquire:s.mu
func trwF3bWPtrNamed(s *trwF3bS, o *trwF3bT, c bool) bool {
	s.mu.Lock()
	if c {
		return true
	}
	s.mu.Unlock()
	f := trwF3bLockGS
	trwF3bRunPtr(o, &f)
	o.m.Unlock()
	return false // +checklocksforce
}

// +checklocksacquire:s.mu
func trwF3bWMapNamed(s *trwF3bS, o *trwF3bT, c bool) bool {
	s.mu.Lock()
	if c {
		return true
	}
	s.mu.Unlock()
	trwF3bRunMap(o, map[string]func(){"k": trwF3bLockGS})
	o.m.Unlock()
	return false // +checklocksforce
}

// +checklocksacquire:s.mu
func trwF3bWGenNamed(s *trwF3bS, o *trwF3bT, c bool) bool {
	s.mu.Lock()
	if c {
		return true
	}
	s.mu.Unlock()
	trwF3bRunGen(o, trwF3bLockGS)
	o.m.Unlock()
	return false // +checklocksforce
}

// +checklocksacquire:s.mu
func trwF3bWLitOnly(s *trwF3bS, o *trwF3bT, c bool) bool {
	s.mu.Lock()
	if c {
		return true
	}
	s.mu.Unlock()
	f := func() { s.mu.Lock() } // +checklocksfail=return with unexpected locks held (locks: &({freevar:s}.mu) exclusively)
	_ = f
	trwF3bRunNone(o)
	o.m.Unlock()
	return false // +checklocksforce
}

func trwF3bCPtrNamed(s *trwF3bS, o *trwF3bT, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !trwF3bWPtrNamed(s, o, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

func trwF3bCMapNamed(s *trwF3bS, o *trwF3bT, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !trwF3bWMapNamed(s, o, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

func trwF3bCGenNamed(s *trwF3bS, o *trwF3bT, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !trwF3bWGenNamed(s, o, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

func trwF3bCWLitOnly(s *trwF3bS, o *trwF3bT, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !trwF3bWLitOnly(s, o, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

type trwF3cS struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwF3cT struct{ m sync.Mutex }

var trwF3cGs = &trwF3cS{}

func trwF3cLockGS() { trwF3cGs.mu.Lock() } // +checklocksfail=return with unexpected locks held (locks: &(*({global:trwF3cGs}).mu) exclusively)

// +checklocksacquire:o.m
func trwF3cRunChan(o *trwF3cT, fc chan func()) { o.m.Lock(); (<-fc)() }

// +checklocksacquire:o.m
func trwF3cRunGen[F ~func()](o *trwF3cT, f F) { o.m.Lock(); f() }

// +checklocksacquire:s.mu
func trwF3cWChanNamed(s *trwF3cS, o *trwF3cT, c bool, fc chan func()) bool {
	s.mu.Lock()
	if c {
		return true
	}
	s.mu.Unlock()
	fc <- trwF3cLockGS
	trwF3cRunChan(o, fc)
	o.m.Unlock()
	return false // +checklocksforce
}

// +checklocksacquire:s.mu
func trwF3cWGenFwd[F ~func()](s *trwF3cS, o *trwF3cT, c bool, f F) bool {
	s.mu.Lock()
	if c {
		return true
	}
	s.mu.Unlock()
	trwF3cRunGen(o, f)
	o.m.Unlock()
	return false // +checklocksforce
}

func trwF3cCChanNamed(s *trwF3cS, o *trwF3cT, c bool, fc chan func()) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !trwF3cWChanNamed(s, o, c, fc) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

func trwF3cCGenFwd(s *trwF3cS, o *trwF3cT, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !trwF3cWGenFwd(s, o, c, trwF3cLockGS) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

type trwF3dS struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwF3dT struct{ m sync.Mutex }

// +checklocksacquire:o.m
func trwF3dRunPtr(o *trwF3dT, fp *func()) { o.m.Lock(); (*fp)() }

// +checklocksacquire:s.mu
func trwF3dWPtrSelf(s *trwF3dS, o *trwF3dT, c bool) bool {
	s.mu.Lock()
	if c {
		return true
	}
	s.mu.Unlock()
	f := s.mu.Lock
	trwF3dRunPtr(o, &f)
	o.m.Unlock()
	return false // +checklocksforce
}

func trwF3dCPtrSelf(s *trwF3dS, o *trwF3dT, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !trwF3dWPtrSelf(s, o, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

type trwF4S struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type trwF4T struct {
	m sync.Mutex
}

var trwF4Gs = &trwF4S{}

var trwF4Hook func()

func trwF4LockGS() { trwF4Gs.mu.Lock() } // +checklocksfail=return with unexpected locks held (locks: &(*({global:trwF4Gs}).mu) exclusively)

// +checklocksacquire:o.m
func trwF4RunHook(o *trwF4T) { o.m.Lock(); trwF4Hook() }

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:s.mu
func trwF4WHook(s *trwF4S, o *trwF4T, c bool) bool {
	s.mu.Lock()
	if c {
		return true
	}
	s.mu.Unlock()
	trwF4Hook = trwF4LockGS
	trwF4RunHook(o)
	o.m.Unlock()
	return false // +checklocksforce
}

func trwF4CHook(s *trwF4S, o *trwF4T, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.mu) exclusively, second: no locks held)
	if !trwF4WHook(s, o, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.mu) exclusively)
	}
	s.v++
	s.mu.Unlock()
}

type trwTpM struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocks:m.other
func trwTpWith[F func()](m *trwTpM, f F) { f() }

// +checklocks:m.other
func trwTpWithAll[F func()](m *trwTpM, fs ...F) {
	for _, f := range fs {
		f()
	}
}

// +checklocksacquire:m.mu
func trwTpTry[F func()](m *trwTpM, fast bool, f F) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	m.other.Lock()
	trwTpWith(m, f)
	m.other.Unlock()
	return false // +checklocksforce
}

// +checklocksacquire:m.mu
func trwTpTryV[F func()](m *trwTpM, fast bool, f F) bool {
	if fast {
		m.mu.Lock()
		return true
	}
	m.other.Lock()
	trwTpWithAll(m, f)
	m.other.Unlock()
	return false // +checklocksforce
}

func trwTpCaller(m *trwTpM, fast bool) {
	if !trwTpTry(m, fast, m.mu.Lock) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

func trwTpCallerV(m *trwTpM, fast bool) {
	if !trwTpTryV(m, fast, m.mu.Lock) {
		m.mu.Lock() // +checklocksfail=&({param:m}.mu) already locked (locks: &({param:m}.mu) exclusively)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
}

// +checklockslocktype
type trwProbeFlagLock struct{ held bool }

func (l *trwProbeFlagLock) Lock()   { l.held = true }
func (l *trwProbeFlagLock) Unlock() { l.held = false }

type trwProbeS struct {
	l trwProbeFlagLock
	// +checklocks:l
	v int
}

func trwProbeGrab(l *trwProbeFlagLock) { l.held = true }

// +checklocksacquire:s.l
func trwProbeTryFree(s *trwProbeS, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	s.l.Lock()
	if c {
		return true
	}
	s.l.Unlock()
	trwProbeGrab(&s.l)
	return false // +checklocksfail=lock s.l (&({param:s}.l)) not held exclusively (locks: no locks held)
}

func trwProbeCallerFree(s *trwProbeS, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	if !trwProbeTryFree(s, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.l) exclusively)
	}
	s.v++
	s.l.Unlock()
}

// +checklocksacquire:s.l
func trwProbeTryDirect(s *trwProbeS, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	s.l.Lock()
	if c {
		return true
	}
	s.l.Unlock()
	s.l.held = true
	return false // +checklocksfail=lock s.l (&({param:s}.l)) not held exclusively (locks: no locks held)
}

func trwProbeCallerDirect(s *trwProbeS, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	if !trwProbeTryDirect(s, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.l) exclusively)
	}
	s.v++
	s.l.Unlock()
}

type trwProbe2T struct {
	m sync.Mutex
	// +checklocks:m
	v int
}

type trwProbe2Outer struct {
	pad int
	*trwProbe2T
}

// +checklocksrelease:o.m
func (o *trwProbe2T) unlockSelf() { o.m.Unlock() }

// +checklocksacquire:t.m
func trwProbe2TryThunk(t *trwProbe2T, out *trwProbe2Outer, c bool) bool {
	t.m.Lock()
	if c {
		return true
	}
	f := (*trwProbe2Outer).unlockSelf
	f(out) // +checklocksfail=attempt to release o.m (&({param:out}.pad)), but not held (locks: &({param:t}.m) exclusively)|must hold o.m exclusively (&({param:out}.pad)) to call unlockSelf, but not held (locks: &({param:t}.m) exclusively)
	return false
}

func trwProbe2CallerThunk(t *trwProbe2T, out *trwProbe2Outer, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.m) exclusively, second: no locks held)
	if !trwProbe2TryThunk(t, out, c) {
		t.v++
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.m) exclusively)
	}
	t.v++
	t.m.Unlock()
}

// +checklockslocktype
type trwProbe2CL struct{ held bool }

func (l *trwProbe2CL) Lock()   { l.held = true }
func (l *trwProbe2CL) Unlock() { l.held = false }

type trwProbe2W struct {
	trwProbe2CL
	// +checklocks:trwProbe2CL
	v int
}

func (w *trwProbe2W) Grab() { w.held = true }

// +checklocksacquire:w.trwProbe2CL
func trwProbe2TryEmb(w *trwProbe2W, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:w}.trwProbe2CL) exclusively, second: no locks held)
	w.Lock()
	if c {
		return true
	}
	w.Unlock()
	w.Grab()
	return false // +checklocksfail=lock w.trwProbe2CL (&({param:w}.trwProbe2CL)) not held exclusively (locks: no locks held)
}

func trwProbe2CallerEmb(w *trwProbe2W, c bool) { // +checklocksfail=incompatible return states (first: &({param:w}.trwProbe2CL) exclusively, second: no locks held)
	if !trwProbe2TryEmb(w, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:w}.trwProbe2CL) exclusively)
	}
	w.v++
	w.Unlock()
}

type trwProbe3T struct {
	n sync.Mutex
}

type trwProbe3Outer struct {
	m sync.Mutex
	// +checklocks:m
	v           int
	*trwProbe3T // +checklocksfail=may require checklocks annotation for m, used with lock held 100% of the time
}

// +checklocksrelease:o.n
func (o *trwProbe3T) unlockSelf() { o.n.Unlock() }

// +checklocksacquire:out.m
func trwProbe3TryThunk(out *trwProbe3Outer, c bool) bool { // +checklocksfail=incompatible return states (first: &(*(&({param:out}.trwProbe3T)).n) exclusively, second: &({param:out}.m) exclusively)
	out.m.Lock()
	if c {
		return true
	}
	out.trwProbe3T.n.Lock()
	f := (*trwProbe3Outer).unlockSelf
	f(out)
	return false // +checklocksfail=lock out.m (&({param:out}.m)) not held exclusively (locks: &(*(&({param:out}.trwProbe3T)).n) exclusively)
}

func trwProbe3CallerThunk(out *trwProbe3Outer, c bool) { // +checklocksfail=incompatible return states (first: &({param:out}.m) exclusively, second: no locks held)
	if !trwProbe3TryThunk(out, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:out}.m) exclusively)
	}
	out.v++
	out.m.Unlock()
}

type trwProbe4FlagMutex struct{ held bool }

func (m *trwProbe4FlagMutex) Lock()   { m.held = true }
func (m *trwProbe4FlagMutex) Unlock() { m.held = false }
func (m *trwProbe4FlagMutex) Acquire() bool {
	if m.held {
		return false
	}
	m.held = true
	return true
}

type trwProbe4N struct {
	mu trwProbe4FlagMutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:n.mu
func trwProbe4TryName(n *trwProbe4N, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:n}.mu) exclusively, second: no locks held)
	n.mu.Lock()
	if c {
		return true
	}
	n.mu.Unlock()
	n.mu.Acquire()
	return false // +checklocksfail=lock n.mu (&({param:n}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe4CallerName(n *trwProbe4N, c bool) { // +checklocksfail=incompatible return states (first: &({param:n}.mu) exclusively, second: no locks held)
	if !trwProbe4TryName(n, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:n}.mu) exclusively)
	}
	n.v++
	n.mu.Unlock()
}

var trwProbe4Sem bool

// +checklockslocktype
type trwProbe4GL struct{}

func (*trwProbe4GL) Lock()   { trwProbe4Sem = true }
func (*trwProbe4GL) Unlock() { trwProbe4Sem = false }

type trwProbe4G struct {
	l trwProbe4GL
	// +checklocks:l
	v int
}

func trwProbe4Take() { trwProbe4Sem = true }

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:g.l
func trwProbe4TryGlobal(g *trwProbe4G, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:g}.l) exclusively, second: no locks held)
	g.l.Lock()
	if c {
		return true
	}
	g.l.Unlock()
	trwProbe4Take()
	return false // +checklocksfail=lock g.l (&({param:g}.l)) not held exclusively (locks: no locks held)
}

func trwProbe4CallerGlobal(g *trwProbe4G, c bool) { // +checklocksfail=incompatible return states (first: &({param:g}.l) exclusively, second: no locks held)
	if !trwProbe4TryGlobal(g, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:g}.l) exclusively)
	}
	g.v++
	g.l.Unlock()
}

// +checklockslocktype
type trwProbe4FL struct{ held bool }

func (l *trwProbe4FL) Lock()   { l.held = true }
func (l *trwProbe4FL) Unlock() { l.held = false }

type trwProbe4C struct {
	l trwProbe4FL
	// +checklocks:l
	v int
}

func trwProbe4Id(c *trwProbe4C) *trwProbe4C { return c }

func trwProbe4Cp(dst, src *trwProbe4C) { *dst = *trwProbe4Id(src) }

// +checklocksacquire:c.l
func trwProbe4TryCopy(c, held *trwProbe4C, b bool) bool { // +checklocksfail=incompatible return states (first: &({param:c}.l) exclusively, second: no locks held)
	c.l.Lock()
	if b {
		return true
	}
	c.l.Unlock()
	trwProbe4Cp(c, held)
	return false // +checklocksfail=lock c.l (&({param:c}.l)) not held exclusively (locks: no locks held)
}

func trwProbe4CallerCopy(c, held *trwProbe4C, b bool) { // +checklocksfail=incompatible return states (first: &({param:c}.l) exclusively, second: no locks held)
	if !trwProbe4TryCopy(c, held, b) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:c}.l) exclusively)
	}
	c.v++
	c.l.Unlock()
}

type trwProbe5S struct {
	l crosspkg.TrwProbe5FlagLock
	// +checklocks:l
	v int
}

func trwProbe5Grab(l *crosspkg.TrwProbe5FlagLock) { l.Held = true }

// +checklocksacquire:s.l
func trwProbe5TryImp(s *trwProbe5S, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	s.l.Lock()
	if c {
		return true
	}
	s.l.Unlock()
	trwProbe5Grab(&s.l)
	return false // +checklocksfail=lock s.l (&({param:s}.l)) not held exclusively (locks: no locks held)
}

func trwProbe5CallerImp(s *trwProbe5S, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	if !trwProbe5TryImp(s, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.l) exclusively)
	}
	s.v++
	s.l.Unlock()
}

type trwProbe6FlagMutex struct{ held bool }

func (m *trwProbe6FlagMutex) Lock()   { m.held = true }
func (m *trwProbe6FlagMutex) Unlock() { m.held = false }
func (m *trwProbe6FlagMutex) Acquire() bool {
	if m.held {
		return false
	}
	m.held = true
	return true
}

type trwProbe6N struct {
	mu trwProbe6FlagMutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:n.mu
func trwProbe6TryName(n *trwProbe6N, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:n}.mu) exclusively, second: no locks held)
	n.mu.Lock()
	if c {
		return true
	}
	n.mu.Unlock()
	n.mu.Acquire()
	return false // +checklocksfail=lock n.mu (&({param:n}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe6CallerName(n *trwProbe6N, c bool) { // +checklocksfail=incompatible return states (first: &({param:n}.mu) exclusively, second: no locks held)
	if !trwProbe6TryName(n, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:n}.mu) exclusively)
	}
	n.v++
	n.mu.Unlock()
}

type trwProbe6M struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func trwProbe6Id(m *trwProbe6M) *trwProbe6M { return m }

func trwProbe6Cp(dst, src *trwProbe6M) { *dst = *trwProbe6Id(src) }

// +checklocksacquire:m.mu
func trwProbe6TrySyncCopy(m, held *trwProbe6M, b bool) bool { // +checklocksfail=incompatible return states (first: &({param:m}.mu) exclusively, second: no locks held)
	m.mu.Lock()
	if b {
		return true
	}
	m.mu.Unlock()
	trwProbe6Cp(m, held)
	return false // +checklocksfail=lock m.mu (&({param:m}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe6CallerSyncCopy(m, held *trwProbe6M, b bool) { // +checklocksfail=incompatible return states (first: &({param:m}.mu) exclusively, second: no locks held)
	if !trwProbe6TrySyncCopy(m, held, b) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:m}.mu) exclusively)
	}
	m.v++
	m.mu.Unlock()
}

// +checklockslocktype
type trwProbe7FlagLock struct{ held bool }

func (l *trwProbe7FlagLock) Lock()   { l.held = true }
func (l *trwProbe7FlagLock) Unlock() { l.held = false }

type trwProbe7Raw struct{ held bool }

type trwProbe7S struct {
	l trwProbe7FlagLock
	// +checklocks:l
	v int
}

// +checklocksacquire:s.l
func trwProbe7TryConv(s *trwProbe7S, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	s.l.Lock()
	if c {
		return true
	}
	s.l.Unlock()
	(*trwProbe7Raw)(&s.l).held = true
	return false // +checklocksfail=lock s.l (&({param:s}.l)) not held exclusively (locks: no locks held)
}

func trwProbe7CallerConv(s *trwProbe7S, c bool) { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	if !trwProbe7TryConv(s, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.l) exclusively)
	}
	s.v++
	s.l.Unlock()
}

func trwProbe7Helper(x *int) { *x++ }

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:s.l
func trwProbe7TryOK(s *trwProbe7S, c bool, x *int) bool { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	s.l.Lock()
	if c {
		return true
	}
	trwProbe7Helper(x)
	s.l.Unlock()
	return false // +checklocksfail=lock s.l (&({param:s}.l)) not held exclusively (locks: no locks held)
}

func trwProbe7CallerOK(s *trwProbe7S, c bool, x *int) { // +checklocksfail=incompatible return states (first: &({param:s}.l) exclusively, second: no locks held)
	if !trwProbe7TryOK(s, c, x) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:s}.l) exclusively)
	}
	s.v++
	s.l.Unlock()
}

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:m.Mu
func trwProbe8TryX(m *crosspkg.TrwProbe8M, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:m}.Mu) exclusively, second: no locks held)
	m.Mu.Lock()
	if c {
		return true
	}
	crosspkg.TrwProbe8Release(m)
	return false // +checklocksfail=lock m.Mu (&({param:m}.Mu)) not held exclusively (locks: no locks held)
}

func trwProbe8CallerX(m *crosspkg.TrwProbe8M, c bool) { // +checklocksfail=incompatible return states (first: &({param:m}.Mu) exclusively, second: no locks held)
	if !trwProbe8TryX(m, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:m}.Mu) exclusively)
	}
	m.V++
	m.Mu.Unlock()
}

type trwProbe8T struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksrelease:t.mu
func trwProbe8GRelease[X any](t *trwProbe8T, x X) { t.mu.Unlock() }

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwProbe8TryG(t *trwProbe8T, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.mu.Lock()
	if c {
		return true
	}
	trwProbe8GRelease(t, 1)
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe8CallerG(t *trwProbe8T, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwProbe8TryG(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

// +checklocksrelease:t.mu
func (t *trwProbe8T) rel() { t.mu.Unlock() }

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwProbe8TryME(t *trwProbe8T, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.mu.Lock()
	if c {
		return true
	}
	f := (*trwProbe8T).rel
	f(t)
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe8CallerME(t *trwProbe8T, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwProbe8TryME(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwProbe9T struct {
	mu sync.Mutex
	// +checklocks:mu
	v     int
	other sync.Mutex
}

func trwProbe9RelOther(t *trwProbe9T) { t.other.Unlock() } // +checklocksfail=&({param:t}.other) already unlocked or locked differently (locks: no locks held)

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwProbe9TryA(t *trwProbe9T, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.mu.Lock()
	if c {
		return true
	}
	t.mu.Unlock()
	trwProbe9RelOther(t)
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe9CallerA(t *trwProbe9T, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwProbe9TryA(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

// +checklocks:t.other
func trwProbe9NeedOther(t *trwProbe9T) {}

func trwProbe9ViaNeed(t *trwProbe9T) { trwProbe9NeedOther(t) } // +checklocksfail=must hold t.other exclusively (&({param:t}.other)) to call trwProbe9NeedOther, but not held (locks: no locks held)

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwProbe9TryB(t *trwProbe9T, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.mu.Lock()
	if c {
		return true
	}
	t.mu.Unlock()
	trwProbe9ViaNeed(t)
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe9CallerB(t *trwProbe9T, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwProbe9TryB(t, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwProbe9WrapMutex struct{ sync.Mutex }

type trwProbe9W struct {
	mu trwProbe9WrapMutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:w.mu
func trwProbe9TryC(w *trwProbe9W, c bool) bool { // +checklocksfail=incompatible return states (first: &(&({param:w}.mu).Mutex) exclusively, second: no locks held)
	w.mu.Lock()
	if c {
		return true // +checklocksfail=lock w.mu (&({param:w}.mu)) not held exclusively (locks: &(&({param:w}.mu).Mutex) exclusively)
	}
	w.mu.Unlock()
	return false // +checklocksfail=lock w.mu (&({param:w}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe9CallerC(w *trwProbe9W, c bool) {
	if !trwProbe9TryC(w, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:w}.mu) exclusively)
	}
	w.v++
	w.mu.Unlock() // +checklocksfail=&(&({param:w}.mu).Mutex) already unlocked or locked differently (locks: &({param:w}.mu) exclusively)
} // +checklocksfail=return with unexpected locks held (locks: &({param:w}.mu) exclusively)

type trwProbe9Cfg struct {
	mu sync.Mutex
	n  int
}

func trwProbe9Id(c *trwProbe9Cfg) *trwProbe9Cfg { return c }

func trwProbe9Size(c *trwProbe9Cfg) int { cc := *trwProbe9Id(c); return cc.n }

// Limit: not one of the two followed wrapper forms (docs/limits.md, TryLock and error-returning acquires).
// +checklocksacquire:t.mu
func trwProbe9TryD(t *trwProbe9T, cfg *trwProbe9Cfg, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.mu.Lock()
	if c {
		return true
	}
	t.mu.Unlock()
	_ = trwProbe9Size(cfg)
	return false // +checklocksfail=lock t.mu (&({param:t}.mu)) not held exclusively (locks: no locks held)
}

func trwProbe9CallerD(t *trwProbe9T, cfg *trwProbe9Cfg, c bool) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !trwProbe9TryD(t, cfg, c) {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

type trwNBadMutex struct{ mu sync.Mutex }

func (b *trwNBadMutex) Lock()   { b.mu.Lock() }   // +checklocksfail=return with unexpected locks held (locks: &({param:b}.mu) exclusively)
func (b *trwNBadMutex) Unlock() { b.mu.Unlock() } // +checklocksfail=&({param:b}.mu) already unlocked or locked differently (locks: no locks held)

func (b *trwNBadMutex) TryLock() bool {
	b.mu.Lock()
	return false // +checklocksfail=return with unexpected locks held (locks: &({param:b}.mu) exclusively)
}

type trwNBadE struct {
	mu trwNBadMutex
	// +checklocks:mu
	v int
}

// Signed: docs/derived-exclusions.md, Exceptions under the trust base.
// +checklocksacquire:e.mu
func (e *trwNBadE) TryLock() bool {
	return e.mu.TryLock() // +checklocksforce
}

func trwNBadViaWrapper(e *trwNBadE) {
	if !e.TryLock() {
		return
	}
	e.v++
	e.mu.Unlock()
}

func trwNBadDirect(e *trwNBadE) {
	if !e.mu.TryLock() {
		return
	}
	e.v++
	e.mu.Unlock()
}

var trwNRootErrBusy = errors.New("busy") // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time

type trwNRootT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// Signed: docs/derived-exclusions.md, Exceptions under the trust base.
// +checklocksacquire:n.mu
func trwNRootGetIgn(t *trwNRootT, c bool) (n *trwNRootT, _ error) {
	t.mu.Lock()
	if c {
		return nil, trwNRootErrBusy // +checklocksignore
	}
	return t, nil
}

func trwNRootCallerIgn(t *trwNRootT, c bool) error {
	n, err := trwNRootGetIgn(t, c)
	if err != nil {
		return err
	}
	n.v++
	n.mu.Unlock()
	return nil
}

// Signed: docs/derived-exclusions.md, Exceptions under the trust base.
// +checklocksacquire:n.mu
func trwNRootGetPlain(t *trwNRootT, c bool) (n *trwNRootT, _ error) {
	t.mu.Lock()
	if c {
		return nil, trwNRootErrBusy // +checklocksfail=lock n.mu (&({*ssa.Const:trwNRootGetPlain:k0}.mu)) not held exclusively (locks: &({param:t}.mu) exclusively)
	}
	return t, nil
}

func trwNRootCallerPlain(t *trwNRootT, c bool) error {
	n, err := trwNRootGetPlain(t, c)
	if err != nil {
		return err
	}
	n.v++
	n.mu.Unlock()
	return nil
}

var trwNNilErrBusy = errors.New("busy") // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time

type trwNNilT struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:n.mu
func trwNNilGetIgn(t *trwNNilT, c bool) (n *trwNNilT, _ error) {
	t.mu.Lock()
	if c {
		return nil, trwNNilErrBusy // +checklocksignore
	}
	return t, nil
}

func trwNNilCaller(t *trwNNilT, c bool) error { // +checklocksfail=incompatible return states (first: &({*ssa.Call:trwNNilCaller:t0}[0].mu) exclusively, second: no locks held)
	n, err := trwNNilGetIgn(t, c)
	if n == nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({*ssa.Call:trwNNilCaller:t0}[0].mu) exclusively)
	}
	n.v++
	n.mu.Unlock()
	return nil
}

type trwNMutT struct {
	mu    sync.Mutex
	other sync.Mutex
	// +checklocks:mu
	v int
}

// +checklocksacquire:n.mu
func trwNMutBadRoot(t *trwNMutT, c bool) (n *trwNMutT, _ error) {
	t.mu.Lock()
	if c {
		return t, errors.New("busy")
	}
	return t, nil
}

func trwNMutBadRootCaller(t *trwNMutT, c bool) error { // +checklocksfail=incompatible return states (first: &({*ssa.Call:trwNMutBadRootCaller:t0}[0].mu) exclusively, second: no locks held)
	n, err := trwNMutBadRoot(t, c)
	if err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({*ssa.Call:trwNMutBadRootCaller:t0}[0].mu) exclusively)
	}
	n.v++
	n.mu.Unlock()
	return nil
}

// +checklocksacquire:t.mu
func (t *trwNMutT) tryAfterLock() bool {
	t.mu.Lock()
	return t.mu.TryLock()
}

func trwNMutTryAfterLockCaller(t *trwNMutT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !t.tryAfterLock() {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}

func trwNMutNoop() {}

// +checklocksacquire:n.mu
func trwNMutGo(t *trwNMutT, c bool) (n *trwNMutT, _ error) {
	go trwNMutNoop()
	t.mu.Lock()
	if c {
		return nil, errors.New("busy") // +checklocksignore
	}
	return t, nil
}

func trwNMutGoCaller(t *trwNMutT, c bool) error { // +checklocksfail=incompatible return states (first: &({*ssa.Call:trwNMutGoCaller:t0}[0].mu) exclusively, second: no locks held)
	n, err := trwNMutGo(t, c)
	if err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({*ssa.Call:trwNMutGoCaller:t0}[0].mu) exclusively)
	}
	n.v++
	n.mu.Unlock()
	return nil
}

// +checklocksacquire:t.mu
func (t *trwNMutT) tryOther() bool {
	return t.other.TryLock() // +checklocksforce
}

func trwNMutTryOtherCaller(t *trwNMutT) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	if !t.tryOther() {
		return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.v++
	t.mu.Unlock()
}
