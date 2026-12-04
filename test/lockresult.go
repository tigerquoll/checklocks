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
