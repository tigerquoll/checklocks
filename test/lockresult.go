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

// A lock is held only where TryLock or an error-returning acquire succeeded.

package test

import (
	"context"
	"fmt"
	"iter"
	"sync"
)

// CtxMutex is a context-aware in-memory mutex.
type CtxMutex struct{ ch chan struct{} }

func (m *CtxMutex) Lock(ctx context.Context) error {
	select {
	case m.ch <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *CtxMutex) Unlock() { <-m.ch }

// MultiMutex is CtxMutex with an acquire of several results.
type MultiMutex struct{ ch chan struct{} }

func (m *MultiMutex) Lock(ctx context.Context) (int, error) {
	select {
	case m.ch <- struct{}{}:
		return 0, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (m *MultiMutex) Unlock() { <-m.ch }

// +checklockslocktype
type declCtx struct{}

func (m *declCtx) Lock(ctx context.Context) error { return nil }

func (m *declCtx) Unlock() {}

type lrBox struct {
	mu CtxMutex
	// +checklocks:mu
	v int
}

type lrMulti struct {
	mu MultiMutex
	// +checklocks:mu
	v int
}

type lrDecl struct {
	mu declCtx
	// +checklocks:mu
	v int
}

type lrTry struct {
	mu sync.Mutex
	rw sync.RWMutex
	// +checklocks:mu
	v int
	// +checklocks:rw
	r int
}

func lrUse(bool) {}

func lrCond() bool { return lrSink != nil }

var lrSink func()

// The error-returning acquire.

func lrFailNe(b *lrBox, ctx context.Context) error {
	if err := b.mu.Lock(ctx); err != nil {
		b.v = 1 // +checklocksfail=invalid field access
		return err
	}
	b.v = 2
	b.mu.Unlock()
	return nil
}

func lrFailEq(b *lrBox, ctx context.Context) error {
	if err := b.mu.Lock(ctx); err == nil {
		b.v = 2
		b.mu.Unlock()
		return nil
	} else {
		b.v = 1 // +checklocksfail=invalid field access
		return err
	}
}

func lrFailMulti(b *lrMulti, ctx context.Context) error {
	_, err := b.mu.Lock(ctx)
	if err != nil {
		b.v = 1 // +checklocksfail=invalid field access
		return err
	}
	b.v = 2
	b.mu.Unlock()
	return nil
}

func lrFailDecl(b *lrDecl, ctx context.Context) error {
	if err := b.mu.Lock(ctx); err != nil {
		b.v = 1 // +checklocksfail=invalid field access
		return err
	}
	b.v = 2
	b.mu.Unlock()
	return nil
}

func lrFailUnlock(b *lrBox, ctx context.Context) error {
	if err := b.mu.Lock(ctx); err != nil {
		b.mu.Unlock() // +checklocksfail=already unlocked
		return err
	}
	b.mu.Unlock()
	return nil
}

func lrSuccessLeaks(b *lrBox, ctx context.Context) error { // +checklocksfail=incompatible return states
	if err := b.mu.Lock(ctx); err != nil {
		return err
	}
	b.v = 1
	return nil // +checklocksfail=return with unexpected locks held
}

func lrFailureIdiom(b *lrBox, ctx context.Context) error {
	if err := b.mu.Lock(ctx); err != nil {
		return err
	}
	b.v = 1
	b.mu.Unlock()
	return nil
}

// A failed acquire of a lock already held drops the earlier hold.

// Limit: the earlier hold is dropped on the failure path.
func lrHeldThenLock(b *lrBox, ctx context.Context) {
	b.mu.Lock(ctx)
	if err := b.mu.Lock(ctx); err != nil { // +checklocksfail=already locked
		b.mu.Unlock() // +checklocksfail=already unlocked
		return
	}
	b.mu.Unlock()
}

// Limit: the earlier hold's leak at the failure return is not reported.
func lrHeldThenLockReturn(b *lrBox, ctx context.Context) {
	b.mu.Lock(ctx)
	if err := b.mu.Lock(ctx); err != nil { // +checklocksfail=already locked
		return
	}
	b.mu.Unlock()
}

// TryLock.

func lrTryStored(t *lrTry) {
	ok := t.mu.TryLock()
	if ok {
		t.mu.Unlock()
	}
	if ok {
		t.v = 1 // +checklocksfail=invalid field access
	}
}

func lrTryElse(t *lrTry) {
	if t.mu.TryLock() {
		t.mu.Unlock()
	} else {
		t.v = 1 // +checklocksfail=invalid field access
	}
}

func lrTryIn(t *lrTry) {
	if t.mu.TryLock() {
		t.v = 1
		t.mu.Unlock()
	}
}

func lrTryNot(t *lrTry) {
	if !t.mu.TryLock() {
		return
	}
	t.v = 1
	t.mu.Unlock()
}

func lrTryRead(t *lrTry) int {
	if t.rw.TryRLock() {
		x := t.r
		t.rw.RUnlock()
		return x
	}
	return 0
}

func lrTryHeld(t *lrTry) {
	t.mu.Lock()
	if t.mu.TryLock() {
		t.v = 1
	}
	t.v = 2
	t.mu.Unlock()
}

func lrTryLoop(t *lrTry) {
	for !t.mu.TryLock() {
	}
	t.v = 1
	t.mu.Unlock()
}

func lrTryCaptured(t *lrTry) {
	f := func() {
		if t.mu.TryLock() {
			t.v = 1
			t.mu.Unlock()
		}
	}
	f()
}

// A lease is not a lock.

type xMutex struct{}

func (x *xMutex) Lock(ctx context.Context) error   { return nil }
func (x *xMutex) Unlock(ctx context.Context) error { return nil }

type yMutex interface {
	Lock(ctx context.Context) error
	Unlock(ctx context.Context) error
}

func lrLeaseTake(x *xMutex, ctx context.Context) error {
	return x.Lock(ctx)
}

func lrLeaseTakeOnly(x *xMutex, ctx context.Context) {
	x.Lock(ctx)
}

func lrLeaseDrop(x *xMutex, ctx context.Context) {
	x.Unlock(ctx)
}

func lrLeaseIface(y yMutex, ctx context.Context) {
	y.Lock(ctx)
}

func lrLeaseIfaceDrop(y yMutex, ctx context.Context) {
	y.Unlock(ctx)
}

// A release alone returning error does not make a lease.

type CheckedMutex struct{}

func (*CheckedMutex) Lock()         {}
func (*CheckedMutex) Unlock() error { return nil }

type lrChecked struct {
	mu CheckedMutex
	// +checklocks:mu
	v int
}

func lrCheckedLeak(c *lrChecked) {
	c.mu.Lock()
	return // +checklocksfail=return with unexpected locks held
}

func lrCheckedAccess(c *lrChecked) int {
	return c.v // +checklocksfail=invalid field access
}

// A type with a lock method that returns no error is not a lease.

type dbMutex struct{}

func (*dbMutex) Lock()          {}
func (*dbMutex) Unlock()        {}
func (*dbMutex) RLock() error   { return nil }
func (*dbMutex) RUnlock() error { return nil }

func lrDbLeak(d *dbMutex) {
	d.Lock()
	return // +checklocksfail=return with unexpected locks held
}

// Any other shape keeps its answer.

func lrKeepDiscard(t *lrTry) {
	_ = t.mu.TryLock()
	t.v = 1 // +checklocksfail=invalid field access
}

func lrKeepArg(t *lrTry) {
	lrUse(t.mu.TryLock())
	t.v = 1 // +checklocksfail=invalid field access
}

func lrKeepReturn(t *lrTry) bool {
	return t.mu.TryLock()
}

func lrKeepAfterIf(t *lrTry) {
	ok := t.mu.TryLock()
	if lrCond() {
		lrSink()
	}
	if ok {
		t.v = 1       // +checklocksfail=invalid field access
		t.mu.Unlock() // +checklocksfail=already unlocked
	}
}

func lrKeepErrReturn(b *lrBox, ctx context.Context) error {
	return b.mu.Lock(ctx) // +checklocksfail=return with unexpected locks held
}

func lrKeepErrDiscard(b *lrBox, ctx context.Context) {
	_ = b.mu.Lock(ctx)
	b.v = 1
	b.mu.Unlock()
}

func lrKeepErrArg(b *lrBox, ctx context.Context) {
	lrUseErr(b.mu.Lock(ctx))
	b.v = 1
	b.mu.Unlock()
}

func lrUseErr(error) {}

func lrKeepErrAfterIf(b *lrBox, ctx context.Context) { // +checklocksfail=incompatible return states
	err := b.mu.Lock(ctx)
	if lrCond() {
		lrSink()
	}
	if err != nil {
		b.v = 1
		return // +checklocksfail=return with unexpected locks held
	}
	b.mu.Unlock()
}

func lrKeepErrCaptured(b *lrBox, ctx context.Context) { // +checklocksfail=incompatible return states
	err := b.mu.Lock(ctx)
	f := func() error { return err }
	if err != nil {
		b.v = 1
		_ = f()
		return // +checklocksfail=return with unexpected locks held
	}
	b.mu.Unlock()
}

func lrKeepErrIs(b *lrBox, ctx context.Context) { // +checklocksfail=incompatible return states
	err := b.mu.Lock(ctx)
	if err == context.Canceled {
		b.v = 1
		return // +checklocksfail=return with unexpected locks held
	}
	b.mu.Unlock()
}

func lrPinnedTry(t *pfT, lock bool) {
	if lock {
		t.mu.Lock()
	}
	if t.mu2.TryLock() {
		t.k = 1
		t.mu2.Unlock()
	}
	if lock {
		t.mu.Unlock()
	}
}

// A wrapper that tests the result and returns it.

// Limit: a wrapper that tests the result and returns it reports at its own return.
func (t *lrTry) wrapTry() bool { // +checklocksfail=incompatible return states
	if t.mu.TryLock() {
		return true // +checklocksfail=return with unexpected locks held
	}
	return false
}

// Limit: a wrapper that tests the result and returns it reports at its own return.
func (b *lrBox) wrapLock(ctx context.Context) error { // +checklocksfail=incompatible return states
	if err := b.mu.Lock(ctx); err != nil {
		return err
	}
	return nil // +checklocksfail=return with unexpected locks held
}

// A lease is not a lock, so a guard on it is not a mutex guard.

// Limit: a lease type's guard is not a mutex guard.
type leaseHolder struct {
	mu xMutex
	// +checklocks:mu
	v int // +checklocksfail=annotation mu cannot be resolved|field mu is not a Mutex or an RWMutex
}

func lrLeaseGuard(h *leaseHolder) int {
	return h.v
}

// A lease field is not exempt from a struct-level guard.

// +checklocks:mu
type lrLeaseStruct struct {
	mu    sync.Mutex
	lease xMutex
}

func lrLeaseField(s *lrLeaseStruct, ctx context.Context) error {
	return s.lease.Lock(ctx) // +checklocksfail=invalid field access
}

// The success edge of a TryLock that loops back ends with the lock dropped, as the loop's values do.

func lrNext() *lrTry { return nil }

func lrTryBack() {
	for {
		x := lrNext()
		if x.mu.TryLock() {
			continue
		}
		break
	}
}

// A lease field does not make the struct a lock holder for lockstringer.

var lrGlobalMu sync.Mutex

type lrLeaseStr struct {
	lease xMutex
	// +checklocks:lrGlobalMu
	count int
}

func (l *lrLeaseStr) String() string {
	return fmt.Sprintf("%d", l.count) // +checklocksfail=invalid field access
}

// A nil test on a pointer that a held lock was reached through walks only the non-nil arm.

type npT struct {
	mu sync.Mutex
	// +checklocks:mu
	v    int
	next *npT
}

type npU struct{ in npT }

type npW struct{ t npT }

func npCond() bool { return false }
func npWork()      {}

// +checklocksacquire:c.mu
func npLockMaybe(c *npT) { // +checklocksfail=incompatible return states
	if c != nil {
		c.mu.Lock()
	}
} // +checklocksfail=lock c.mu

// +checklocksacquire:t.mu
func npPrep(t *npT) { t.mu.Lock() }

// +checklocksrelease:t.mu
func npAbort(t *npT) { t.mu.Unlock() }

// +checklocksacquire:u.in.mu
func npLockDeep(u *npU) { // +checklocksfail=incompatible return states
	if u != nil {
		u.in.mu.Lock()
	}
} // +checklocksfail=lock u.in.mu

// N1: a direct lock under a nil guard.
func npN1(c *npT) {
	if c != nil {
		c.mu.Lock()
	}
	npWork()
	if c != nil {
		c.mu.Unlock() // +checklocksfail=already unlocked
	}
}

// N4: a bare pointer to an acquirer decides nothing.
func npN4(c, d *npT) { // +checklocksfail=incompatible return states
	npLockMaybe(c)
	if c == nil {
		d.mu.Unlock() // +checklocksfail=already unlocked
		return        // +checklocksfail=return with unexpected locks held
	}
	c.mu.Unlock()
}

// N7: the same through a Phi.
func npN7(a, d *npT) { // +checklocksfail=incompatible return states
	var c *npT
	if npCond() {
		c = a
	}
	npLockMaybe(c)
	if c == nil {
		d.mu.Unlock() // +checklocksfail=already unlocked
		return        // +checklocksfail=return with unexpected locks held
	}
	c.mu.Unlock()
}

// N6: &p.f passed to an acquirer.
func npN6(a, b *npW) {
	var c *npW
	if npCond() {
		c = a
	} else if npCond() {
		c = b
	}
	if c != nil {
		npPrep(&c.t)
	}
	if npCond() {
		if c != nil {
			npAbort(&c.t) // +checklocksfail=attempt to release|must hold
		}
		return
	}
	if c != nil {
		npAbort(&c.t) // +checklocksfail=attempt to release|must hold
	}
}

// D1: a precondition decides nothing.
// +checklocks:c.mu
func npD1(c, d *npT) {
	if c == nil {
		d.mu.Unlock() // +checklocksfail=already unlocked
		return
	}
	c.v = 1
}

// D2: a bare argument with a two-step guard decides nothing.
func npD2(u *npU, d *npT) { // +checklocksfail=incompatible return states
	npLockDeep(u)
	if u == nil {
		d.mu.Unlock() // +checklocksfail=already unlocked
		return        // +checklocksfail=return with unexpected locks held
	}
	u.in.mu.Unlock()
}

// D4: a TryLock success.
func npD4(c, d *npT) {
	if !c.mu.TryLock() {
		return
	}
	if c == nil {
		d.mu.Unlock()
		return
	}
	c.mu.Unlock()
}

// D7: &p.f passed to an acquirer.
func npD7(a *npW, d *npT) {
	var c *npW
	if npCond() {
		c = a
	}
	if c != nil {
		npPrep(&c.t)
	}
	if c == nil {
		d.mu.Unlock() // +checklocksfail=already unlocked
		return
	}
	c.t.mu.Unlock() // +checklocksfail=already unlocked
}

// D9: one key held with both bit values at the nil test.
func npD9(c, d *npT) { // +checklocksfail=incompatible return states
	if npCond() {
		c.mu.Lock()
	} else {
		npLockMaybe(c)
	}
	if c == nil {
		d.mu.Unlock() // +checklocksfail=already unlocked
		return        // +checklocksfail=return with unexpected locks held
	}
	c.mu.Unlock()
}

// A: a literal retakes the lock of a bare acquire on one arm.
func npA(c, d *npT) { // +checklocksfail=incompatible return states
	npLockMaybe(c)
	func(x *npT) {
		if npCond() {
			x.mu.Unlock() // +lockgapfail=taken again
			x.mu.Lock()
		}
	}(c)
	if c == nil {
		d.mu.Unlock() // +checklocksfail=already unlocked
		return        // +checklocksfail=return with unexpected locks held
	}
	c.mu.Unlock()
}

// A2: the literal retakes through its bound parameter on one arm.
func npA2(c, d *npT) { // +checklocksfail=incompatible return states
	c.mu.Lock()
	func(x *npT) {
		if npCond() {
			x.mu.Unlock() // +lockgapfail=taken again
			x.mu.Lock()
		}
	}(c)
	if c == nil {
		d.mu.Unlock() // +checklocksfail=already unlocked
		return        // +checklocksfail=return with unexpected locks held
	}
	c.mu.Unlock()
}

// L: a lock from iteration 0 held at a later iteration's return.
func npL(a *npT, n int, d *npT) {
	q := a
	for i := 0; i < n; i++ {
		if i == 0 {
			q.mu.Lock()
		}
		if q == nil {
			d.mu.Unlock() // +checklocksfail=already unlocked
			return
		}
		q = q.next
	}
}

// P: an inline literal's bound parameter resolves to the caller's root.
func npP(c, d *npT) {
	func(x *npT) { // +checklocksfail=incompatible return states
		x.mu.Lock()
		if x == nil {
			d.mu.Unlock() // +checklocksfail=already unlocked
			return        // +checklocksfail=return with unexpected locks held
		}
		x.mu.Unlock()
	}(c)
}

// E2: a cell named after a stale Phi decides nothing.
func npE2(a *npT, n int, d *npT) { // +checklocksfail=incompatible return states
	cell := a
	g := func() *npT { return cell }
	_ = g
	q := a
	for i := 0; i < n; i++ {
		cell.mu.Lock()
		if q == nil {
			d.mu.Unlock() // +checklocksfail=already unlocked|already unlocked
			return        // +checklocksfail=return with unexpected locks held|return with unexpected locks held
		}
		cell.mu.Unlock()
		cell = q
		q = q.next
	}
}

// G: a reused nil-test bool is decided by the flag walk.
func npG(c, d *npT) { // +checklocksfail=incompatible return states
	c.mu.Lock()
	isNil := c == nil
	if isNil {
		d.mu.Unlock() // +checklocksfail=already unlocked
	}
	if isNil {
		return // +checklocksfail=return with unexpected locks held
	}
	c.mu.Unlock()
}

// D: a range-over-func body locking through its own parameter.
func npD(s iter.Seq[*npT], d *npT) {
	for c := range s {
		c.mu.Lock()
		if c == nil {
			d.mu.Unlock()
			return
		}
		c.mu.Unlock()
	}
}

// B: a dead arm's literal is walked on its own.
func npB(c, d *npT) {
	c.mu.Lock()
	if c == nil {
		d.v = 1
		func() { d.mu.Unlock() }() // +checklocksfail=already unlocked
		defer d.mu.Unlock()
		return
	}
	c.mu.Unlock()
}

// V: a deferred call run at a pruned return.
func npVDefer(c *npT) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c == nil {
		return
	}
}
