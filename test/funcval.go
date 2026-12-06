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

// A bound method value called directly has its method's lock effect when its receiver is stable.

package test

import (
	"context"
	"slices"
	"sync"
	"unsafe"
)

type fvT struct {
	mu sync.Mutex
	rw sync.RWMutex
	// +checklocks:mu
	x int
	// +checklocks:rw
	y int
}

func fvSink(func()) {}

// T1: an unlock through a method value releases the lock.
func fvUnlockValue(t *fvT) {
	t.mu.Lock()
	u := t.mu.Unlock
	t.x = 1
	u()
}

func fvUnlockDefer(t *fvT) {
	t.mu.Lock()
	u := t.mu.Unlock
	defer u()
	t.x = 1
}

func fvUnlockDirect(t *fvT) {
	t.mu.Lock()
	t.x = 1
	t.mu.Unlock()
}

type fvC struct {
	mu CtxMutex
	// +checklocks:mu
	x int
}

// T2: the failure edge of an error-returning acquire through a method value drops the lock.
func fvCtxValue(c *fvC, ctx context.Context) {
	l := c.mu.Lock
	if err := l(ctx); err != nil {
		c.x = 1 // +checklocksfail
		return
	}
	c.x = 2
	c.mu.Unlock()
}

func fvCtxDirect(c *fvC, ctx context.Context) {
	if err := c.mu.Lock(ctx); err != nil {
		c.x = 1 // +checklocksfail
		return
	}
	c.x = 2
	c.mu.Unlock()
}

// T3: a read unlock and a sync.Locker method value act as the direct calls.
func fvRUnlockValue(t *fvT) {
	t.rw.RLock()
	r := t.rw.RUnlock
	_ = t.y
	r()
}

func fvRUnlockDirect(t *fvT) {
	t.rw.RLock()
	_ = t.y
	t.rw.RUnlock()
}

type fvL struct {
	L sync.Locker
	// +checklocks:L
	x int
}

func fvLockerValue(t *fvL) {
	l := t.L.Lock
	l()
	t.x = 1
	t.L.Unlock()
}

func fvLockerDirect(t *fvL) {
	t.L.Lock()
	t.x = 1
	t.L.Unlock()
}

// T3b: a TryLock through a method value holds the lock on the success edge only.
func fvTryValue(t *fvT) {
	tl := t.mu.TryLock
	if !tl() {
		t.x = 2 // +checklocksfail
		return
	}
	t.x = 1
	t.mu.Unlock()
}

func fvTryDirect(t *fvT) {
	if !t.mu.TryLock() {
		t.x = 2 // +checklocksfail
		return
	}
	t.x = 1
	t.mu.Unlock()
}

type fvF struct {
	mu sync.Mutex
	n  int
}

// get2 locks only when lock is true.
func (f *fvF) get2(lock bool, other bool) {
	if lock {
		f.mu.Lock()
		defer f.mu.Unlock()
	}
	if other {
		f.n++
	}
}

// T3c: the flag arguments of a method value's call line up with the method's parameters.
func fvFlagValue(f *fvF) {
	f.mu.Lock()
	g := f.get2
	g(true, false) // +checklocksfail=must not hold f.mu (
	f.mu.Unlock()
}

func fvFlagDirect(f *fvF) {
	f.mu.Lock()
	f.get2(true, false) // +checklocksfail=must not hold f.mu (
	f.mu.Unlock()
}

func fvFlagSkip(f *fvF) {
	f.mu.Lock()
	g := f.get2
	g(false, true)
	f.mu.Unlock()
}

type fvS struct {
	mu sync.Mutex
	// +checklocks:mu
	x int
}

// +checklocks:s.mu
func (s *fvS) Seq(yield func(int) bool) { yield(s.x) }

// T3d: a range-over-func through a method value is walked once.
func fvRangeValue(s *fvS) {
	s.mu.Lock()
	for v := range s.Seq {
		_ = v
	}
	s.mu.Unlock()
}

type fvW struct{ p *fvT }

// T4: the receiver is read through a cell stored before the call.
func fvCellStored(a, b *fvT) {
	t := a
	fvSink(func() { _ = t })
	a.mu.Lock()
	u := t.mu.Unlock
	t = b
	b.mu.Lock()
	u()
	a.mu.Unlock()
} // +checklocksfail=return with unexpected locks held

var fvG *fvT

// T5: the receiver is a load that a store in the function can change.
func fvGlobalStored(a, b *fvT) {
	fvG = a
	a.mu.Lock()
	u := fvG.mu.Unlock
	fvG = b
	b.mu.Lock()
	u()
	a.mu.Unlock()
} // +checklocksfail=return with unexpected locks held

func fvFieldStoredViaAddr(w *fvW, a, b *fvT) {
	w.p = a
	a.mu.Lock()
	q := &w.p
	u := (*q).mu.Unlock
	*q = b
	b.mu.Lock()
	u()
	a.mu.Unlock()
} // +checklocksfail=return with unexpected locks held

func fvFieldStored(w *fvW, b *fvT) {
	u := w.p.mu.Unlock
	w.p = b
	w.p.mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvSliceStored(xs []*fvT, b *fvT) {
	u := xs[0].mu.Unlock
	xs[0] = b
	xs[0].mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvMapStored(m map[int]*fvT, b *fvT) {
	u := m[0].mu.Unlock
	m[0] = b
	m[0].mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

type fvObj struct {
	mu sync.Mutex
	// +checklocks:mu
	n int
}

var fvPublished = &fvObj{}

type fvTaker struct{ k int }

// +checklocksfresh:p
func (t *fvTaker) take(p *fvObj) { p.n = 1 }

// T6: a method value of a fresh-checked method is judged as the direct call is.
func fvFreshValue(t *fvTaker) {
	f := t.take
	f(&fvObj{})
	f(fvPublished) // +checklocksfail=requires an unpublished object
}

func fvFreshDirect(t *fvTaker) {
	t.take(&fvObj{})
	t.take(fvPublished) // +checklocksfail=requires an unpublished object
}

func (w *fvW) reset(b *fvT) { w.p = b }

// +checklocksrelease:w.p.mu
func (w *fvW) unlockP() { w.p.mu.Unlock() }

// +checklocksacquire:w.p.mu
func (w *fvW) lockP() { w.p.mu.Lock() }

var fvGP *fvT

func fvSetGP(b *fvT) { fvGP = b }

type fvPT *fvT

type fvE struct{ sync.Mutex }
type fvO struct{ *fvE }

// A release value made before the lock is not paired: the receiver may change before the call.
func fvCreatedFirstWhole(w, o *fvW) {
	u := w.p.mu.Unlock
	*w = *o
	w.p.mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvCreatedFirstCallee(w *fvW, b *fvT) {
	u := w.p.mu.Unlock
	w.reset(b)
	w.p.mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvCreatedFirstConverted(w *fvW, b *fvT) {
	u := w.p.mu.Unlock
	*(*fvPT)(&w.p) = fvPT(b)
	w.p.mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvCreatedFirstUnsafe(w *fvW, b *fvT) {
	u := w.p.mu.Unlock
	*(**fvT)(unsafe.Pointer(&w.p)) = b
	w.p.mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvCreatedFirstSibling(a, b *fvT) {
	t := a
	set := func() { t = b }
	run := func() {
		u := t.mu.Unlock
		set()
		t.mu.Lock()
		u()
	} // +checklocksfail=return with unexpected locks held
	run()
}

func fvCreatedFirstEmbedded(o, n *fvO) {
	u := o.Unlock
	*o = *n
	o.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvCreatedFirstGlobal(b *fvT) {
	u := fvGP.mu.Unlock
	fvSetGP(b)
	fvGP.mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvCreatedFirstCopy(xs []*fvT, b *fvT) {
	u := xs[0].mu.Unlock
	copy(xs, []*fvT{b})
	xs[0].mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvCreatedFirstParam(pp **fvT, a, b *fvT) {
	*pp = a
	(*pp).mu.Lock()
	u := (*pp).mu.Unlock
	*pp = b
	b.mu.Lock()
	u()
	a.mu.Unlock()
} // +checklocksfail=return with unexpected locks held

// A load made before an unrelated call is not the acquire's receiver.
func fvLoadBeforeCall(w *fvW, b *fvT) {
	x := w.p
	w.reset(b)
	w.p.mu.Lock()
	u := x.mu.Unlock
	u()
} // +checklocksfail=return with unexpected locks held

// A lock operation on the receiver between creation and call is not paired.
func fvRelockBetween(w *fvW, b *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	w.p.mu.Unlock() // +lockgapfail=taken again
	w.reset(b)
	w.p.mu.Lock()
	u()
} // +checklocksfail=return with unexpected locks held

func fvRelockByCallee(w *fvW, b *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	w.unlockP()
	w.reset(b)
	w.lockP()
	u()
} // +checklocksfail=return with unexpected locks held

func fvAcquireValueStored(w *fvW, b *fvT) {
	l := w.p.mu.Lock
	w.p = b
	l()
	w.p.mu.Unlock() // +checklocksfail=already unlocked
}

func fvReleaseAfterCall(w *fvW) {
	w.p.mu.Lock()
	fvSink(nil)
	u := w.p.mu.Unlock
	u()
} // +checklocksfail=return with unexpected locks held

// A release value made next to its acquire is balanced however the field changes after.
func fvPairedCallee(w *fvW, b *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	w.reset(b)
	u()
}

func fvPairedStore(w *fvW, b *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	w.p = b
	u()
}

func fvPairedDefer(w *fvW, b *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	defer u()
	w.reset(b)
}

func fvPairedTry(w *fvW) {
	if w.p.mu.TryLock() {
		u := w.p.mu.Unlock
		w.p.x = 1
		u()
	}
}

func fvPairedLoop(w *fvW, n int) {
	for i := 0; i < n; i++ {
		w.p.mu.Lock()
		u := w.p.mu.Unlock
		w.p.x = i
		u()
	}
}

func fvPairedSibling(a, b *fvT) {
	t := a
	set := func() { t = b }
	run := func() {
		t.mu.Lock()
		u := t.mu.Unlock
		set()
		u()
	} // +checklocksfail=return with unexpected locks held
	run()
}

// A store in the enclosing function counts only when it can run after the literal is made.
func fvPairedCaptured(w *fvW) {
	func() {
		w.p.mu.Lock()
		u := w.p.mu.Unlock
		w.p.x = 1
		u()
	}()
}

func fvPairedCapturedLater(a, b *fvT) {
	t := a
	run := func() {
		t.mu.Lock()
		u := t.mu.Unlock
		u()
	} // +checklocksfail=return with unexpected locks held
	t = b
	run()
}

// A literal that relocks between creation and call keeps the wrapper's report.
func fvLiteralRelock(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	func() {
		w.p.mu.Unlock() // +lockgapfail=taken again
		w.p = n
		w.p.mu.Lock()
	}()
	u()
} // +checklocksfail=return with unexpected locks held

func fvLiteralDeferred(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	defer u()
	defer func() {
		w.p.mu.Unlock() // +lockgapfail=taken again
		w.p = n
		w.p.mu.Lock()
	}()
} // +checklocksfail=return with unexpected locks held

func fvSeq(yield func(int) bool) { yield(0) }

func fvLiteralRange(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	for range fvSeq {
		w.p.mu.Unlock() // +lockgapfail=taken again
		w.p = n
		w.p.mu.Lock()
	}
	u()
} // +checklocksfail=return with unexpected locks held

func fvLiteralNested(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	func() {
		func() {
			w.p.mu.Unlock() // +lockgapfail=taken again
			w.p = n
			w.p.mu.Lock()
		}()
	}()
	u()
} // +checklocksfail=return with unexpected locks held

// +checklocks:w.p.mu
func (w *fvW) relockHeld(n *fvT) {
	w.p.mu.Unlock() // +lockgapfail=takes it again
	w.p = n
	w.p.mu.Lock()
}

// +checklocksignore
func (w *fvW) relockIgnored(n *fvT) {
	w.p.mu.Unlock() // +lockgapfail=taken again
	w.p = n
	w.p.mu.Lock()
}

// A callee with a lock fact or an ignore mark may relock between creation and call.
func fvCalleeHeld(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	w.relockHeld(n)
	u()
} // +checklocksfail=return with unexpected locks held

func fvCalleeIgnored(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	w.relockIgnored(n)
	u()
} // +checklocksfail=return with unexpected locks held

func fvCalleeValue(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	r := w.relockHeld
	r(n)
	u()
} // +checklocksfail=return with unexpected locks held

func fvCalleeHeldDeferred(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	defer u()
	w.relockHeld(n)
} // +checklocksfail=return with unexpected locks held

type fvCfg struct{ fn func() }

func fvRun(c fvCfg) { c.fn() }

// A literal that only makes another literal counts as touching the lock if the made one does.
func fvLiteralMakesLiteral(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	func() {
		fvRun(fvCfg{fn: func() {
			w.p.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
			w.p = n
			w.p.mu.Lock()
		}}) // +checklocksfail=return with unexpected locks held
	}()
	u()
} // +checklocksfail=return with unexpected locks held

func fvLiteralCallsHelper(w *fvW, n *fvT) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	func() { w.relockHeld(n) }()
	u()
} // +checklocksfail=return with unexpected locks held

type fvRelocker interface{ relock(w *fvW, n *fvT) }

// The callee assumption: a dynamic call is taken not to touch the lock.
func fvInterfaceBetween(w *fvW, n *fvT, r fvRelocker) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	r.relock(w, n)
	u()
}

func fvFuncValueBetween(w *fvW, f func()) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	f()
	u()
}

type fvCW struct{ p *fvC }

// A release made between an error-returning acquire and the test of its result keeps the wrapper's report.
func fvReleaseBeforeTest(w *fvCW, ctx context.Context) error {
	err := w.p.mu.Lock(ctx)
	u := w.p.mu.Unlock
	if err != nil {
		u()
		return err // +checklocksfail=return with unexpected locks held
	}
	w.p.x = 1
	u()
	return nil // +checklocksfail=return with unexpected locks held
}

func fvReleaseBeforeTestNoLoad(m *CtxMutex, ctx context.Context) error {
	err := m.Lock(ctx)
	u := m.Unlock
	if err != nil {
		u()
		return err // +checklocksfail=return with unexpected locks held
	}
	u()
	return nil // +checklocksfail=return with unexpected locks held
}

func fvReleaseBeforeTestValue(w *fvCW, ctx context.Context) error {
	l := w.p.mu.Lock
	err := l(ctx)
	u := w.p.mu.Unlock
	if err != nil {
		u()
		return err // +checklocksfail=return with unexpected locks held
	}
	u()
	return nil // +checklocksfail=return with unexpected locks held
}

// The rule looks at one block: a release made in a successor of the test is paired.
func fvReleaseAfterTest(w *fvCW, ctx context.Context) error {
	if err := w.p.mu.Lock(ctx); err != nil {
		u := w.p.mu.Unlock
		u() // +checklocksfail=already unlocked
		return err
	}
	w.p.mu.Unlock()
	return nil
}

func fvReleaseAfterEqTest(w *fvCW, ctx context.Context) {
	if w.p.mu.Lock(ctx) == nil {
		u := w.p.mu.Unlock
		w.p.x = 1
		u()
	}
}

// An acquire's receiver read before an unrelated call, with the binding read after it, is not paired.
func fvAcquireChainWindow(w *fvW, b *fvT) {
	p := w.p
	w.reset(b)
	p.mu.Lock()
	u := w.p.mu.Unlock
	u()
} // +checklocksfail=return with unexpected locks held

func fvDeferInLoop(w *fvW, n int) { // +checklocksfail=incompatible return states
	for i := 0; i < n; i++ {
		w.p.mu.Lock() // +checklocksfail=already locked
		u := w.p.mu.Unlock
		defer u()
	}
} // +checklocksfail=return with unexpected locks held

// A func variable assigned a maker on every path acts as that maker when called or deferred.
type fvInode struct {
	mu sync.RWMutex
	// +checklocks:mu
	size int
}

type fvRd struct {
	in  *fvInode
	off int
}

func fvStep(i int) (int, error) { return i, nil }

func (r *fvRd) phiDefer(fill bool, end int) (int, error) {
	var unlock func()
	if fill {
		r.in.mu.Lock()
		unlock = r.in.mu.Unlock
	} else {
		r.in.mu.RLock()
		unlock = r.in.mu.RUnlock
	}
	defer unlock()
	if r.off >= end {
		return 0, nil
	}
	done := 0
	for r.off < end {
		n, err := fvStep(r.off)
		if err != nil {
			return done, err
		}
		done += n
		r.off += n
	}
	return done, nil
}

func (r *fvRd) phiDeferDirect(fill bool, end int) (int, error) {
	if fill {
		r.in.mu.Lock()
		defer r.in.mu.Unlock()
	} else {
		r.in.mu.RLock()
		defer r.in.mu.RUnlock()
	}
	if r.off >= end {
		return 0, nil
	}
	done := 0
	for r.off < end {
		n, err := fvStep(r.off)
		if err != nil {
			return done, err
		}
		done += n
		r.off += n
	}
	return done, nil
}

type fvObjsMutex struct{ mu sync.Mutex }

// +checklocksignore
func (m *fvObjsMutex) Lock() { m.mu.Lock() }

// +checklocksignore
func (m *fvObjsMutex) Unlock() { m.mu.Unlock() }

type fvLogger interface {
	Warningf(format string, args ...any)
}

type fvClient struct {
	objs     fvObjsMutex
	released bool
	handle   int
}

type fvNV struct{ clients map[int]*fvClient }

func (n *fvNV) phiCalled(ctx fvLogger, h1, h2 int) (*fvClient, *fvClient, func()) { // +checklocksfail=incompatible return states
	client1 := n.clients[h1]
	client2 := n.clients[h2]
	if client1 == nil || client2 == nil {
		return nil, nil, nil
	}
	var unlock func()
	if client1 == client2 {
		client1.objs.Lock()
		unlock = client1.objs.Unlock
	} else if client1.handle < client2.handle {
		client1.objs.Lock()
		client2.objs.Lock()
		unlock = func() {
			client2.objs.Unlock()
			client1.objs.Unlock()
		}
	} else {
		client2.objs.Lock()
		client1.objs.Lock()
		unlock = func() {
			client1.objs.Unlock()
			client2.objs.Unlock()
		}
	}
	if client1.released || client2.released {
		ctx.Warningf("released")
		unlock()
		return nil, nil, nil
	}
	return client1, client2, unlock // +checklocksfail=return with unexpected locks held|return with unexpected locks held
}

func (n *fvNV) phiCalledDirect(ctx fvLogger, h1 int) *fvClient {
	client1 := n.clients[h1]
	if client1 == nil {
		return nil
	}
	keep := func() bool { return client1.released }
	client1.objs.Lock()
	unlock := client1.objs.Unlock
	if keep() || client1.released {
		ctx.Warningf("released %v", client1.handle)
		unlock()
		return nil
	}
	unlock()
	return client1
}

// A literal operand that releases the lock acts as the literal called directly.
func fvPhiLiteral(c *fvClient, b bool) {
	c.objs.Lock()
	var f func()
	if b {
		f = func() { c.objs.Unlock() }
	} else {
		f = func() { c.objs.Unlock(); c.released = true }
	}
	f()
}

func fvPhiLiteralDirect(c *fvClient, b bool) {
	c.objs.Lock()
	if b {
		func() { c.objs.Unlock() }()
	} else {
		func() { c.objs.Unlock(); c.released = true }()
	}
}

// An operand that is not a maker leaves the Phi unresolved on its path.
func fvPhiUnknownOperand(t *fvT, g func(), c bool) { // +checklocksfail=incompatible return states
	t.mu.Lock()
	f := g
	if c {
		t.mu.Unlock() // +lockgapfail=taken again
		t.mu.Lock()
		f = t.mu.Unlock
	}
	f()
} // +checklocksfail=return with unexpected locks held

func fvPhiDeferLoop(a, b *fvT, n int) { // +checklocksfail=incompatible return states
	for i := 0; i < n; i++ {
		var f func()
		if i%2 == 0 {
			a.mu.Lock() // +checklocksfail=already locked|already locked
			f = a.mu.Unlock
		} else {
			b.mu.Lock() // +checklocksfail=already locked|already locked
			f = b.mu.Unlock
		}
		defer f()
	}
} // +checklocksfail=return with unexpected locks held|return with unexpected locks held|return with unexpected locks held

// +checklocksrelease:t.mu
func fvRelease(t *fvT) { t.mu.Unlock() }

func fvNoop() {}

// A literal that does not touch the lock leaves the other path's state apart.
func fvPhiLiteralNoop(t *fvT, c bool) { // +checklocksfail=incompatible return states
	t.mu.Lock()
	var f func()
	if c {
		f = func() { fvRelease(t) } // +checklocksfail=attempt to release t.mu|must hold t.mu exclusively
	} else {
		f = func() {}
	}
	f()
} // +checklocksfail=return with unexpected locks held

// The Phi at a loop head holds the previous iteration's release, so no iteration resolves it.
func fvPhiLoopHead(xs []*fvT) {
	f := fvNoop
	for _, x := range xs {
		f()
		x.mu.Lock()
		f = x.mu.Unlock
	}
	f()
}

// One Phi called at two sites: a window that touches the lock keeps the report there only.
func fvPhiTwoSites(w *fvW, b *fvT, c, d bool) { // +checklocksfail=incompatible return states
	var f func()
	if c {
		w.p.mu.Lock()
		f = w.p.mu.Unlock
	} else {
		w.p.mu.Lock()
		f = w.p.mu.Unlock
	}
	if d {
		w.p.mu.Unlock() // +lockgapfail=taken again
		w.reset(b)
		w.p.mu.Lock()
		f()
		return // +checklocksfail=return with unexpected locks held
	}
	f()
}

func fvPhiIfPred(a, b *fvT, c bool) {
	a.mu.Lock()
	u := a.mu.Unlock
	if c {
		u()
		b.mu.Lock()
		u = b.mu.Unlock
	}
	u()
}

// A deferred Phi whose block is on a cycle that does not hold the defer.
func fvPhiDeferAfterLoop(a, b *fvT, n int) {
	var f func()
	for i := 0; ; i++ {
		if i%2 == 0 {
			a.mu.Lock()
			f = a.mu.Unlock
		} else {
			b.mu.Lock()
			f = b.mu.Unlock
		}
		if i >= n {
			break
		}
		f()
	}
	defer f()
}

// Seven func variables passed on, then a loop: the loop keeps its report and the function is not given up.
func fvManyPassed(t *fvT, c []bool, n int) {
	var f1, f2, f3, f4, f5, f6, f7 func()
	if c[0] {
		f1 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	fvSink(f1)
	if c[1] {
		f2 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	fvSink(f2)
	if c[2] {
		f3 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	fvSink(f3)
	if c[3] {
		f4 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	fvSink(f4)
	if c[4] {
		f5 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	fvSink(f5)
	if c[5] {
		f6 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	fvSink(f6)
	if c[6] {
		f7 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	fvSink(f7)
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail
	}
}

// Seven func variables called before a loop.
func fvManyCalledBefore(t *fvT, c []bool, n int) {
	var f1, f2, f3, f4, f5, f6, f7 func()
	if c[0] {
		f1 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f1()
	if c[1] {
		f2 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f2()
	if c[2] {
		f3 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f3()
	if c[3] {
		f4 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f4()
	if c[4] {
		f5 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f5()
	if c[5] {
		f6 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f6()
	if c[6] {
		f7 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f7()
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail
	}
}

// Seven func variables called after a loop.
func fvManyCalledAfter(t *fvT, c []bool, n int) {
	var f1, f2, f3, f4, f5, f6, f7 func()
	if c[0] {
		f1 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[1] {
		f2 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[2] {
		f3 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[3] {
		f4 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[4] {
		f5 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[5] {
		f6 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[6] {
		f7 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail
	}
	f1()
	f2()
	f3()
	f4()
	f5()
	f6()
	f7()
}

// Called func variables before a loop leave a deferred Phi resolved.
func fvManyCalledBeforeDeferred(t *fvT, c []bool, n int) {
	var f1, f2, f3, f4, f5, f6, f7, g func()
	if c[0] {
		f1 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f1()
	if c[1] {
		f2 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f2()
	if c[2] {
		f3 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f3()
	if c[3] {
		f4 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f4()
	if c[4] {
		f5 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f5()
	if c[5] {
		f6 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f6()
	if c[6] {
		f7 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	f7()
	if c[7] {
		t.rw.Lock()
		g = t.rw.Unlock
	} else {
		t.rw.RLock()
		g = t.rw.RUnlock
	}
	defer g()
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail=invalid field access|invalid field access
	}
}

// Seven relevant deferred func variables, then a loop.
func fvManyDeferred(t *fvT, a [7]*fvT, c []bool, n int) {
	var f1, f2, f3, f4, f5, f6, f7 func()
	a[0].mu.Lock()
	if c[0] {
		f1 = a[0].mu.Unlock
	} else {
		f1 = a[0].mu.Unlock
	}
	defer f1()
	a[1].mu.Lock()
	if c[1] {
		f2 = a[1].mu.Unlock
	} else {
		f2 = a[1].mu.Unlock
	}
	defer f2()
	a[2].mu.Lock()
	if c[2] {
		f3 = a[2].mu.Unlock
	} else {
		f3 = a[2].mu.Unlock
	}
	defer f3()
	a[3].mu.Lock()
	if c[3] {
		f4 = a[3].mu.Unlock
	} else {
		f4 = a[3].mu.Unlock
	}
	defer f4()
	a[4].mu.Lock()
	if c[4] {
		f5 = a[4].mu.Unlock
	} else {
		f5 = a[4].mu.Unlock
	}
	defer f5()
	a[5].mu.Lock()
	if c[5] {
		f6 = a[5].mu.Unlock
	} else {
		f6 = a[5].mu.Unlock
	}
	defer f6()
	a[6].mu.Lock()
	if c[6] {
		f7 = a[6].mu.Unlock
	} else {
		f7 = a[6].mu.Unlock
	}
	defer f7()
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail
	}
} // +checklocksfail=return with unexpected locks held

// Seven deferred func variables made from literals, then a loop.
func fvManyDeferredLiterals(t *fvT, c []bool, n int) {
	var f1, f2, f3, f4, f5, f6, f7 func()
	if c[0] {
		f1 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[1] {
		f2 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[2] {
		f3 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[3] {
		f4 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[4] {
		f5 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[5] {
		f6 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[6] {
		f7 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	defer f1()
	defer f2()
	defer f3()
	defer f4()
	defer f5()
	defer f6()
	defer f7()
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail
	}
}

// A loop-invariant receiver: the Phi at the loop head stays unresolved.
func fvPhiLoopInvariant(t *fvT, n int) { // +checklocksfail=incompatible return states
	f := fvNoop
	for i := 0; i < n; i++ {
		f()
		t.mu.Lock() // +checklocksfail=already locked
		f = t.mu.Unlock
	}
	f()
} // +checklocksfail=return with unexpected locks held

// The release is called at the head of each iteration, so it is not a call before the branch.
func fvPhiReleaseInLoop(t *fvT, c bool, n int, d []bool) {
	var f func()
	if c {
		t.mu.Lock()
		f = t.mu.Unlock
	} else {
		t.mu.Lock()
		f = t.mu.Unlock
	}
	for i := 0; i < n; i++ {
		f()
		if d[i] {
			t.x = 2 // +checklocksfail
		}
		t.mu.Lock()
	}
	t.mu.Unlock()
}

func fvRunFunc(f func()) { f() }

// The callee assumption: a call of a func parameter in a literal is taken not to touch the lock.
func fvLiteralCallsParam(w *fvW, cb func()) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	fvRunFunc(func() { cb() })
	u()
}

type fvLK struct {
	a1, a2, a3, a4, a5, a6 sync.Mutex
	m, mu                  sync.Mutex
	// +checklocks:mu
	x int
}

// A literal with func variables, walked in two lock states, where the second walk gives up.
func fvLiteralTwice(t *fvLK, c []bool, n int) {
	lit := func() { // +checklocksfail=incompatible return states
		var f1, f2, f3, f4, f5, f6 func()
		if c[0] {
			f1 = func() { t.mu.Lock(); t.mu.Unlock() }
		}
		if c[1] {
			f2 = func() { t.mu.Lock(); t.mu.Unlock() }
		}
		if c[2] {
			f3 = func() { t.mu.Lock(); t.mu.Unlock() }
		}
		if c[3] {
			f4 = func() { t.mu.Lock(); t.mu.Unlock() }
		}
		if c[4] {
			f5 = func() { t.mu.Lock(); t.mu.Unlock() }
		}
		if c[5] {
			f6 = func() { t.mu.Lock(); t.mu.Unlock() }
		}
		if c[9] {
			t.m.Unlock() // +checklocksfail=already unlocked
		}
		for i := 0; i < n; i++ {
			t.x++ // +checklocksfail=invalid field access|invalid field access
		}
		f1()
		f2()
		f3()
		f4()
		f5()
		f6()
	}
	lit()
	t.m.Lock()
	lit()
} // +checklocksfail=return with unexpected locks held

// A literal reached only through a func variable reads the captured receiver.
func fvLiteralPhiCaptured(a1, a2 *fvT, c, d bool) { // +checklocksfail=incompatible return states
	x := a1
	if c {
		x = a2
	}
	var f func()
	if d {
		f = func() { x.mu.Unlock() } // +checklocksfail=already unlocked
	} else {
		f = func() { x.mu.Unlock() } // +checklocksfail=already unlocked
	}
	a1.mu.Lock()
	a2.mu.Lock()
	f()
} // +checklocksfail=return with unexpected locks held|return with unexpected locks held

func fvLiteralCapturedDirect(a1, a2 *fvT, c bool) { // +checklocksfail=incompatible return states
	x := a1
	if c {
		x = a2
	}
	a1.mu.Lock()
	a2.mu.Lock()
	func() { x.mu.Unlock() }()
} // +checklocksfail=return with unexpected locks held|return with unexpected locks held

// A literal func variable called under another lock, which a lock-order check reads.
func fvLiteralPhiOrder(a, b *fvT, c bool) {
	var f func()
	if c {
		f = func() { a.mu.Lock(); a.mu.Unlock() }
	} else {
		f = func() {}
	}
	b.mu.Lock()
	f()
	b.mu.Unlock()
}

// 64 lock sets reach the loop, and the literal operand reads the captured x.
func fvRetryCaptured(l *fvLK, a1, a2 *fvT, c []bool, n int) {
	x := a1
	if c[7] {
		x = a2
	}
	var f func()
	if c[8] {
		f = func() { x.mu.Lock(); x.mu.Unlock() }
	} else {
		f = func() {}
	}
	if c[0] {
		l.a1.Lock()
	}
	if c[1] {
		l.a2.Lock()
	}
	if c[2] {
		l.a3.Lock()
	}
	if c[3] {
		l.a4.Lock()
	}
	if c[4] {
		l.a5.Lock()
	}
	if c[5] {
		l.a6.Lock()
	}
	for n > 0 {
		n--
	}
	f()
	panic("done")
}

// The literal has no func variable; the one outside it releases m, so the literal is walked with m free too.
func fvRetryEnclosing(t *fvLK, c []bool, n int) {
	t.m.Lock()
	var f func()
	if c[8] {
		f = func() { t.m.Unlock() } // +checklocksfail=already unlocked
	} else {
		f = func() {}
	}
	f()
	lit := func() {
		if c[9] {
			t.m.Lock() // +checklocksfail=already locked
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for n > 0 {
			n--
		}
		panic("done")
	}
	lit()
	t.m.Unlock()
}

// Seven func variables live across nine calls of a literal with many blocks spend the walk budget.
func fvRetryBudget(t *fvT, c []bool) {
	var f1, f2, f3, f4, f5, f6, f7 func()
	if c[0] {
		f1 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[1] {
		f2 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[2] {
		f3 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[3] {
		f4 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[4] {
		f5 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[5] {
		f6 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	if c[6] {
		f7 = func() { t.mu.Lock(); t.mu.Unlock() }
	}
	lit := func() {
		_ = c[10] && c[11] && c[12] && c[13] && c[14] && c[15] && c[16] && c[17] && c[18] && c[19] && c[20] && c[21] && c[22] && c[23] && c[24] && c[25] && c[26] && c[27] && c[28] && c[29] && c[30] && c[31] && c[32] && c[33] && c[34] && c[35] && c[36] && c[37] && c[38] && c[39] && c[40] && c[41] && c[42] && c[43] && c[44] && c[45] && c[46] && c[47] && c[48] && c[49]
		t.x++ // +checklocksfail
	}
	lit()
	lit()
	lit()
	lit()
	lit()
	lit()
	lit()
	lit()
	lit()
	f1()
	f2()
	f3()
	f4()
	f5()
	f6()
	f7()
}

var fvGM, fvGM2 sync.Mutex

// A give-up in a child literal's func variable solves the family without them.
func fvFamilyChild(t *fvLK, c []bool, n int) {
	t.mu.Lock()
	func() {
		if c[9] {
			func() {
				var f func()
				if c[8] {
					f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked
				} else {
					f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked
				}
				f()
			}()
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for i := 0; i < n; i++ {
			t.x++
		}
		panic("done")
	}()
} // +checklocksfail=return with unexpected locks held

// The func variable sits in the literal that gives up.
func fvFamilySame(t *fvLK, c []bool, n int) {
	t.mu.Lock()
	func() {
		if c[9] {
			var f func()
			if c[8] {
				f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked
			} else {
				f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked
			}
			f()
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for i := 0; i < n; i++ {
			t.x++
		}
		panic("done")
	}()
} // +checklocksfail=return with unexpected locks held

// A sibling literal with a func variable releases gm, and the next sibling gives up with gm free.
func fvFamilySibling(t *fvLK, c []bool, n int) {
	fvGM.Lock()
	a := func() {
		var f func()
		if c[8] {
			f = func() { _ = t; fvGM.Unlock() } // +checklocksfail=already unlocked
		} else {
			f = func() { _ = t; fvGM.Unlock() } // +checklocksfail=already unlocked
		}
		f()
	}
	b := func() {
		if c[9] {
			fvGM.Lock() // +checklocksfail=already locked
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for n > 0 {
			n--
		}
		panic("done")
	}
	a()
	b()
} // +checklocksfail=return with unexpected locks held

var (
	fvFamG, fvFamGx, fvFamGy *fvLK
	fvFamL, fvFamInitT       fvLK
	fvFamC, fvFamInitD       []bool
	fvFamN                   int
	fvFamHook                func()
)

// A load the captured-variable hook adds does not reach the family's global seed once the family is off.
func fvFamilySeed(t *fvLK, d []bool) {
	p := fvFamG
	var f func()
	if d[0] {
		f = func() { p.mu.Lock(); p.mu.Unlock() }
	} else {
		f = func() { t.m.Lock(); t.m.Unlock() }
	}
	f()
	fvFamHook = func() {
		if fvFamC[1] {
			fvFamG = fvFamGx
		} else {
			fvFamG = fvFamGy
		}
		if fvFamC[2] {
			fvFamL.a1.Lock()
		}
		if fvFamC[3] {
			fvFamL.a2.Lock()
		}
		if fvFamC[4] {
			fvFamL.a3.Lock()
		}
		if fvFamC[5] {
			fvFamL.a4.Lock()
		}
		if fvFamC[6] {
			fvFamL.a5.Lock()
		}
		if fvFamC[7] {
			fvFamL.a6.Lock()
		}
		for i := 0; i < fvFamN; i++ {
		}
		panic("done")
	}
}

// The same with both literals in package initialisers, which share the synthetic init as root.
var fvFamInitA = func() {
	p := fvFamG
	var f func()
	if fvFamInitD[0] {
		f = func() { p.mu.Lock(); p.mu.Unlock() }
	} else {
		f = func() { fvFamInitT.m.Lock(); fvFamInitT.m.Unlock() }
	}
	f()
}

var fvFamInitB = func() {
	if fvFamC[1] {
		fvFamG = fvFamGx
	} else {
		fvFamG = fvFamGy
	}
	if fvFamC[2] {
		fvFamL.a1.Lock()
	}
	if fvFamC[3] {
		fvFamL.a2.Lock()
	}
	if fvFamC[4] {
		fvFamL.a3.Lock()
	}
	if fvFamC[5] {
		fvFamL.a4.Lock()
	}
	if fvFamC[6] {
		fvFamL.a5.Lock()
	}
	if fvFamC[7] {
		fvFamL.a6.Lock()
	}
	for i := 0; i < fvFamN; i++ {
	}
	panic("done")
}

func fvFamUse(func()) {}

// Limit: the first literal gives up, so the second is solved without func variables.
func fvFamilyLater(t *fvLK, c []bool, n int) {
	fvGM2.Lock()
	var g func()
	if c[7] {
		g = fvGM2.Unlock
	} else {
		g = fvGM2.Unlock
	}
	g()
	fvFamUse(func() {
		var f func()
		if c[8] {
			f = func() { _ = t; fvGM.Lock(); fvGM.Unlock() }
		} else {
			f = func() {}
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for n > 0 {
			n--
		}
		f()
		panic("done")
	})
	fvFamUse(func() {
		fvGM2.Lock()
		var h func()
		if c[6] {
			h = fvGM2.Unlock
		} else {
			h = fvGM2.Unlock
		}
		h()
	}) // +checklocksfail=return with unexpected locks held
}

func fvFamilyLaterAlone(c []bool) {
	fvFamUse(func() {
		fvGM2.Lock()
		var h func()
		if c[6] {
			h = fvGM2.Unlock
		} else {
			h = fvGM2.Unlock
		}
		h()
	})
}

// A literal two levels down releases through a func variable the enclosing literal binds.
func fvNestedBound(t *fvLK, c []bool) {
	t.m.Lock()
	func() { // +checklocksfail=incompatible return states
		if c[9] {
			var f func()
			if c[8] {
				f = func() { t.m.Unlock() } // +checklocksfail=already unlocked
			} else {
				f = func() { t.m.Unlock() } // +checklocksfail=already unlocked
			}
			f()
		}
	}()
} // +checklocksfail=return with unexpected locks held

func fvNestedBoundTwin(t *fvLK, c []bool) {
	t.m.Lock()
	func() { // +checklocksfail=incompatible return states
		if c[9] {
			if c[8] {
				func() { t.m.Unlock() }()
			} else {
				func() { t.m.Unlock() }()
			}
		}
	}()
} // +checklocksfail=return with unexpected locks held

type fvSA struct {
	mu sync.Mutex
	// +checklocks:mu
	f int
}

type fvSM struct{ mu sync.Mutex }

// The inner literal reads a variable the outer literal stores through.
func fvStoreThroughTwo(a *fvSA) {
	a.mu.Lock()
	p := a
	func() {
		t := *(*fvSA)(a)
		p = &t
		func() { p.f++ }() // +checklocksfail=*ssa.Alloc:fvStoreThroughTwo$1
	}()
	a.mu.Unlock()
}

func fvStoreThroughOne(a *fvSA) {
	a.mu.Lock()
	p := a
	func() {
		t := *(*fvSA)(a)
		p = &t
		p.f++ // +checklocksfail=invalid field access
	}()
	a.mu.Unlock()
}

func fvStoreThroughPlain(a *fvSA) {
	a.mu.Lock()
	t := *(*fvSA)(a)
	p := &t
	p.f++
	a.mu.Unlock()
}

// Limit: a false report that plain code gets on the base, kept as the base has it.
func fvStoreThroughRelease(a0 *fvSM) {
	p := a0
	func() {
		t := *(*fvSM)(a0)
		p = &t
		p.mu.Lock()
		func() { p.mu.Unlock() }() // +checklocksfail=already unlocked or locked differently
	}() // +checklocksfail=return with unexpected locks held
}

// The contents of the stored-through variable differ per path.
func fvStoreThroughSplit(a0, a1, a2 *fvSM, n, c int) {
	p := a0
	func() {
		t := *(*fvSM)(a0)
		p = &t
		for i := 0; i < n; i++ {
			switch c {
			case 1:
				t = *(*fvSM)(a1)
			case 2:
				t = *(*fvSM)(a2)
			}
			func() { p.mu.Lock() }() // +checklocksfail=return with unexpected locks held
		}
	}()
}

// A func Phi of two method values inside a literal marks its receiver.
func fvPhiParamUnlock(x, y *fvSA, c, d bool) { // +checklocksfail=incompatible return states
	x.mu.Lock()
	y.mu.Lock()
	cell := new(*sync.Mutex)
	if c {
		*cell = &x.mu
	} else {
		*cell = &y.mu
	}
	func(p *sync.Mutex) {
		var f func()
		if d {
			f = p.Unlock
		} else {
			f = p.Unlock
		}
		f()
	}(*cell)
	x.f++ // +checklocksfail=invalid field access
	y.f++ // +checklocksfail=invalid field access
} // +checklocksfail=return with unexpected locks held|return with unexpected locks held

type fvcL1S struct {
	mu    sync.Mutex
	clMu  sync.Mutex // +checklocksfail=may require checklocks annotation for mu
	clseq uint64
	seq   uint64 // +checklocksfail=may require checklocks annotation for clMu|may require checklocks annotation for mu
}

func fvcL1Respond() error { return nil }

// Limit: the walk of the literal where it is made reports its unlock.
func (s *fvcL1S) L1(c bool, n int) (err error) {
	s.mu.Lock()
	s.clMu.Lock()
	old := s.clseq
	rollback := func() {
		if c {
			s.clseq = old
		}
		s.clMu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
	onErr := func() error {
		rollback()
		s.mu.Unlock()
		return fvcL1Respond()
	}
	for i := 0; i < n; i++ {
		if s.seq == 1 {
			rollback()
			s.mu.Unlock()
			return fvcL1Respond()
		}
		if s.seq == 2 {
			return onErr()
		}
	}
	s.clMu.Unlock()
	s.mu.Unlock()
	return nil
}

func (s *fvcL1S) L1twin(c bool, n int) (err error) {
	s.mu.Lock()
	s.clMu.Lock()
	old := s.clseq
	rollback := func() {
		if c {
			s.clseq = old
		}
		s.clMu.Unlock()
	}
	for i := 0; i < n; i++ {
		if s.seq == 1 {
			rollback()
			s.mu.Unlock()
			return fvcL1Respond()
		}
		if s.seq == 2 {
			rollback()
			s.mu.Unlock()
			return fvcL1Respond()
		}
	}
	s.clMu.Unlock()
	s.mu.Unlock()
	return nil
}

func (s *fvcL1S) L1twin2(c bool, n int) (err error) {
	s.mu.Lock()
	s.clMu.Lock()
	old := s.clseq
	onErr := func() error {
		if c {
			s.clseq = old
		}
		s.clMu.Unlock()
		s.mu.Unlock()
		return fvcL1Respond()
	}
	for i := 0; i < n; i++ {
		if s.seq == 1 {
			if c {
				s.clseq = old
			}
			s.clMu.Unlock()
			s.mu.Unlock()
			return fvcL1Respond()
		}
		if s.seq == 2 {
			return onErr()
		}
	}
	s.clMu.Unlock()
	s.mu.Unlock()
	return nil
}

type fvcNegT struct {
	mu sync.Mutex
	x  int
}

func fvcNegSink(func())         {}
func fvcNegClobber(p *func())   { *p = func() {} }
func fvcNegClobber2(p **func()) {}

func fvcNegN1(t *fvcNegT) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	fvcNegSink(func() { f() })
	fvcNegClobber(&f)
	f()
} // +checklocksfail=return with unexpected locks held

func fvcNegN2(t *fvcNegT) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	g := func() { fvcNegClobber(&f) }
	g()
	f()
} // +checklocksfail=return with unexpected locks held

func fvcNegN3(t *fvcNegT) {
	t.mu.Lock()
	f := func() {}
	fvcNegSink(func() { f() })
	g := f
	f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	g()
} // +checklocksfail=return with unexpected locks held

func fvcNegN3b(t *fvcNegT) {
	t.mu.Lock()
	var f func()
	fvcNegSink(func() { f() })
	g := f
	f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	g()
} // +checklocksfail=return with unexpected locks held

func fvcNegN3c(t *fvcNegT, c bool) {
	t.mu.Lock()
	var f func()
	h := func() { // +checklocksfail=incompatible return states
		if f != nil {
			f()
		}
	}
	h()
	if c {
		f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	h()
} // +checklocksfail=return with unexpected locks held

func fvcNegN4(t *fvcNegT, c bool) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	fvcNegSink(func() { f() })
	if c {
		f = func() {}
	}
	f()
} // +checklocksfail=return with unexpected locks held

func fvcNegN5(t *fvcNegT) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	fvcNegSink(func() { f() })
	defer f()
} // +checklocksfail=return with unexpected locks held

func fvcNegN5twin(t *fvcNegT) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() }
	defer f()
}

func fvcNegN6(t *fvcNegT) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	fvcNegSink(func() { f() })
	defer f()
	f = func() {}
} // +checklocksfail=return with unexpected locks held

func fvcNegN7(t *fvcNegT, n int) {
	t.mu.Lock()
	var walk func(int)
	walk = func(k int) {
		if k > 0 {
			walk(k - 1)
			return
		}
		t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
	walk(n)
} // +checklocksfail=return with unexpected locks held

func fvcNegN8(t *fvcNegT, n int) {
	t.mu.Lock()
	var a, b func(int)
	a = func(k int) {
		if k > 0 {
			b(k - 1)
			return
		}
		t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
	b = func(k int) { a(k) }
	a(n)
} // +checklocksfail=return with unexpected locks held

func fvcNegN9(t *fvcNegT) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	g := func() { f = func() {} }
	g()
	f()
} // +checklocksfail=return with unexpected locks held

func fvcNegN10(t *fvcNegT, n int) { // +checklocksfail=incompatible return states
	for i := 0; i < n; i++ {
		t.mu.Lock() // +checklocksfail=already locked
		var f func()
		if i > 2 {
			f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
		}
		fvcNegSink(func() { f() })
		if f != nil {
			f()
		}
	}
} // +checklocksfail=return with unexpected locks held

func fvcNegN11(t *fvcNegT, n int) {
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	fvcNegSink(func() { f() })
	for i := 0; i < n; i++ {
		t.mu.Lock()
		f()
	}
}

func fvcNegN11dbl(t *fvcNegT) {
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently
	g := func() { f() }
	t.mu.Lock()
	g()
	f()
}

func fvcNegN11dbltwin(t *fvcNegT) {
	t.mu.Lock()
	func() { t.mu.Unlock() }()
	t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
}

func fvcNegN12(t *fvcNegT) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	fvcNegSink(func() { f() })
	go f()
	t.mu.Unlock()
}

type fvcNegS struct {
	mu   sync.Mutex
	clMu sync.Mutex
}

func fvcNegN13(s *fvcNegS, c bool) {
	m := &s.clMu
	if c {
		m = &s.mu
	}
	fvcNegSink(func() { _ = m })
	m.Lock()
	rollback := func() { m.Unlock() } // +checklocksfail=already unlocked or locked differently
	onErr := func() { rollback() }
	onErr()
}

func fvcNegN14(t *fvcNegT) {
	t.mu.Lock()
	f := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	fvcNegSink(func() { f() })
	f()
}

func fvcNegN15(t *fvcNegT, c bool) { // +checklocksfail=incompatible return states
	var f func()
	if c {
		t.mu.Lock()
		f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	fvcNegSink(func() { f() })
	if f != nil {
		f()
	}
} // +checklocksfail=return with unexpected locks held

func fvcNegN13b(s *fvcNegS, c bool) {
	s.clMu.Lock()
	s.mu.Lock()
	var m *sync.Mutex
	if c {
		m = &s.clMu
	} else {
		m = &s.mu
	}
	rollback := func() { m.Unlock() } // +checklocksfail=incompatible return states|already unlocked or locked differently
	onErr := func() { rollback() }    // +checklocksfail=incompatible return states
	onErr()
	if c {
		s.mu.Unlock()
	} else {
		s.clMu.Unlock()
	}
}

type fvcTwinT struct {
	mu sync.Mutex
	x  int
}

func fvcTwinSink(func()) {}

func fvcTwinN3c(t *fvcTwinT, c bool) {
	t.mu.Lock()
	var f func()
	h := func() { // +checklocksfail=incompatible return states
		if f != nil {
			t.mu.Unlock()
		}
	}
	h()
	if c {
		f = func() {}
	}
	h()
} // +checklocksfail=return with unexpected locks held

func fvcTwinN11(t *fvcTwinT, n int) {
	for i := 0; i < n; i++ {
		t.mu.Lock()
		func() { t.mu.Unlock() }()
	}
}

type fvcTwinS struct {
	mu   sync.Mutex
	clMu sync.Mutex
}

func fvcTwinN13(s *fvcTwinS, c bool) {
	m := &s.clMu
	if c {
		m = &s.mu
	}
	fvcTwinSink(func() { _ = m })
	m.Lock()
	onErr := func() { m.Unlock() }
	onErr()
}

func fvcTwinN14(t *fvcTwinT) {
	t.mu.Lock()
	func() { t.mu.Unlock() }()
}

func fvcTwinN13b(s *fvcTwinS, c bool) {
	s.clMu.Lock()
	s.mu.Lock()
	var m *sync.Mutex
	if c {
		m = &s.clMu
	} else {
		m = &s.mu
	}
	onErr := func() { m.Unlock() } // +checklocksfail=incompatible return states
	onErr()
	if c {
		s.mu.Unlock()
	} else {
		s.clMu.Unlock()
	}
}

func fvcTwinN13c(s *fvcTwinS, c bool) {
	s.clMu.Lock()
	s.mu.Lock()
	var m *sync.Mutex
	if c {
		m = &s.clMu
	} else {
		m = &s.mu
	}
	rollback := func() { m.Unlock() } // +checklocksfail=incompatible return states
	rollback()
	if c {
		s.mu.Unlock()
	} else {
		s.clMu.Unlock()
	}
}

type fvcRetryT struct {
	a1, a2, a3, a4, a5, a6 sync.Mutex
}

var fvcRetryGm sync.Mutex

func fvcRetryR1(t *fvcRetryT, c []bool, n int) {
	fvcRetryGm.Lock()
	rel := func() { _ = t; fvcRetryGm.Unlock() } // +checklocksfail=already unlocked or locked differently
	a := func() { rel() }
	b := func() {
		if c[9] {
			fvcRetryGm.Lock() // +checklocksfail=already locked
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for n > 0 {
			n--
		}
		panic("done")
	}
	a()
	b()
} // +checklocksfail=return with unexpected locks held

func fvcRetryR2(t *fvcRetryT) {
	fvcRetryGm.Lock()
	rel := func() { _ = t; fvcRetryGm.Unlock() } // +checklocksfail=already unlocked or locked differently
	a := func() { rel() }
	b := func() { fvcRetryGm.Unlock() } // +checklocksfail=already unlocked or locked differently
	a()
	b()
}

type fvcSibT struct{ mu sync.Mutex }

func fvcSibS1(a, b *fvcSibT) {
	p := a
	a.mu.Lock()
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	set := func() { p = b }
	call := func() { rel() }
	set()
	b.mu.Lock()
	call()
	a.mu.Unlock()
} // +checklocksfail=return with unexpected locks held

func fvcSibS1twin(a, b *fvcSibT) {
	p := a
	a.mu.Lock()
	set := func() { p = b }
	call := func() { p.mu.Unlock() }
	set()
	b.mu.Lock()
	call()
	a.mu.Unlock() // +checklocksfail=already unlocked or locked differently
} // +checklocksfail=return with unexpected locks held

func fvcSibS2(ts []*fvcSibT) {
	var p *fvcSibT
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h := func() { rel() }
	for _, t := range ts {
		p = t
		t.mu.Lock()
		h()
	}
}

func fvcSibS2twin(ts []*fvcSibT) {
	var p *fvcSibT
	h := func() { p.mu.Unlock() }
	for _, t := range ts {
		p = t
		t.mu.Lock()
		h()
	}
}

type fvcGwC struct{ mu sync.Mutex }

func (c *fvcGwC) enqueue() {}
func fvcGwStart(f func())  { go f() }

func (c *fvcGwC) G1() {
	sendCmd := func(cmd byte, useLock bool) {
		if useLock {
			c.mu.Lock()
		}
		c.enqueue()
		if useLock {
			c.mu.Unlock()
		}
	}
	sendCmd(1, false)
	fvcGwStart(func() {
		sendCmd(2, true)
	})
}

func (c *fvcGwC) G1twin() {
	sendCmd := func(cmd byte, useLock bool) { // +checklocksfail=incompatible return states
		if useLock {
			c.mu.Lock()
		}
		c.enqueue()
		if useLock {
			c.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		}
	} // +checklocksfail=return with unexpected locks held
	sendCmd(1, false)
}

type fvcPpT struct {
	mu sync.Mutex
	f  int
}

func fvcPpPP1(a *fvcPpT) {
	a.mu.Lock()
	p := a
	func() {
		rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
		h := func() { rel() }
		for i := 0; i < 2; i++ {
			t := *(*fvcPpT)(p)
			p = &t
			h()
		}
	}()
} // +checklocksfail=return with unexpected locks held

func fvcPpPP1twin(a *fvcPpT) {
	a.mu.Lock()
	p := a
	func() {
		h := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
		for i := 0; i < 2; i++ {
			t := *(*fvcPpT)(p)
			p = &t
			h()
		}
	}()
} // +checklocksfail=return with unexpected locks held

type fvcDlT struct{ mu sync.Mutex }

// Limit: a literal that calls a cell stored on only some paths reports incompatible return states.
func fvcDlD1(t *fvcDlT) {
	var f func()
	defer func() { // +checklocksfail=incompatible return states
		if f != nil {
			f()
		}
	}()
	t.mu.Lock()
	f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
} // +checklocksfail=return with unexpected locks held

func fvcDlD1twin(t *fvcDlT) {
	var set bool
	defer func() { // +checklocksfail=incompatible return states
		if set {
			t.mu.Unlock()
		}
	}()
	t.mu.Lock()
	set = true
} // +checklocksfail=return with unexpected locks held

func fvcDlD2(t *fvcDlT) {
	t.mu.Lock()
	rel := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	defer func() { rel() }()
}

func fvcDlD2twin(t *fvcDlT) {
	t.mu.Lock()
	defer func() { func() { t.mu.Unlock() }() }()
}

func fvcDlD3(t *fvcDlT) {
	t.mu.Lock()
	rel := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently
	defer func() { rel() }()
	rel()
}

func fvcDlD3twin(t *fvcDlT) {
	t.mu.Lock()
	defer func() { t.mu.Unlock() }() // +checklocksfail=already unlocked or locked differently
	t.mu.Unlock()
}

type fvcRkT struct{ mu sync.Mutex }

func fvcRkX1(t *fvcRkT) {
	for i := 0; i < 2; i++ {
		func() {
			var rel func()
			call := func() { // +checklocksfail=incompatible return states
				if rel != nil {
					rel()
				}
			}
			call()
			t.mu.Lock()
			rel = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
			call()
		}() // +checklocksfail=return with unexpected locks held
	}
}

func fvcRkX1b(t *fvcRkT) {
	var rel func()
	call := func() { // +checklocksfail=incompatible return states
		if rel != nil {
			rel()
		}
	}
	call()
	t.mu.Lock()
	rel = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	call()
} // +checklocksfail=return with unexpected locks held

func fvcRkX2(t *fvcRkT) {
	t.mu.Lock()
	rel := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	func() { func() { rel() }() }()
}

func fvcRkX2twin(t *fvcRkT) {
	t.mu.Lock()
	func() { func() { func() { t.mu.Unlock() }() }() }()
}

func fvcRkX3(t *fvcRkT, xs []int) { // +checklocksfail=incompatible return states
	t.mu.Lock()
	rel := func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	for range slices.Values(xs) {
		rel()
		return // +checklocksfail=return with unexpected locks held
	}
	rel()
}

func fvcRkX3twin(t *fvcRkT, xs []int) { // +checklocksfail=incompatible return states
	t.mu.Lock()
	for range slices.Values(xs) {
		t.mu.Unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	t.mu.Unlock()
}

type fvcRk2T struct{ mu sync.Mutex }

func fvcRk2X4(t *fvcRk2T) {
	for i := 0; i < 2; i++ {
		func() {
			var rel func()
			call := func() {
				if rel != nil {
					rel()
				}
			}
			call()
			t.mu.Lock()
			rel = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
			rel()
		}()
	}
}

func fvcRk2X5(t *fvcRk2T) {
	g := func() {
		var rel func()
		call := func() {
			if rel != nil {
				rel()
			}
		}
		call()
		t.mu.Lock()
		rel = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
		rel()
	}
	g()
	g()
}

type fvcStT struct{ mu sync.Mutex }

func fvcStS5(a, b *fvcStT) {
	p := a
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h := func() {
		p = b
		rel()
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcStS5twin(a, b *fvcStT) {
	p := a
	h := func() {
		p = b
		func() { p.mu.Unlock() }() // +checklocksfail=already unlocked or locked differently
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcStS6(a, b *fvcStT) {
	p := a
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h := func() {
		p = b
		rel()
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
	a.mu.Unlock()
} // +checklocksfail=return with unexpected locks held

func fvcStS6twin(a, b *fvcStT) {
	p := a
	h := func() {
		p = b
		func() { p.mu.Unlock() }()
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
	a.mu.Unlock()
} // +checklocksfail=return with unexpected locks held

func fvcStS7(a, b *fvcStT) {
	p := a
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently
	h := func() { rel() }
	p = b
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcStS7twin(a, b *fvcStT) {
	p := a
	h := func() { func() { p.mu.Unlock() }() } // +checklocksfail=already unlocked or locked differently
	p = b
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcStS8(a, b *fvcStT) {
	p := a
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h := func() {
		_ = p
		rel()
	}
	a.mu.Lock()
	h()
}

func fvcStS9(a, b *fvcStT) {
	p := a
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h := func() {
		rel()
		p = b
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcStS10(a, b *fvcStT) {
	p := a
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h := func() {
		p = b
		rel()
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcStS10twin(a, b *fvcStT) {
	p := a
	h := func() {
		p = b
		func() { p.mu.Unlock() }()
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcStS10plain(a, b *fvcStT) {
	p := a
	h := func() {
		p = b
		p.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		a.mu.Lock()   // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

type fvcExT struct{ mu sync.Mutex }

func fvcExSink(any) {}

func fvcExA1(t *fvcExT) {
	var f func()
	pf := &f
	h := func() { f() }
	t.mu.Lock()
	*pf = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h()
}

func fvcExA2(t *fvcExT) {
	var f func()
	pf := &f
	set := func() { *pf = func() { t.mu.Unlock() } } // +checklocksfail=already unlocked or locked differently
	h := func() { f() }
	t.mu.Lock()
	set()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcExO1(t *fvcExT) func() {
	var f func()
	h := func() { f() }
	t.mu.Lock()
	f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h()
	return h
}

func fvcExO2(t *fvcExT) {
	var f func()
	h := func() { f() }
	go h()
	t.mu.Lock()
	f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h()
}

func fvcExU1(t *fvcExT) {
	done := false
	rel := func() {
		if !done {
			done = true
			t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		}
	}
	h := func() { rel() }
	t.mu.Lock()
	h()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcExU1twin(t *fvcExT) {
	done := false
	h := func() {
		func() { // +checklocksfail=incompatible return states
			if !done {
				done = true
				t.mu.Unlock()
			}
		}()
	}
	t.mu.Lock()
	h()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcExU1plain(t *fvcExT) {
	done := false
	rel := func() {
		if !done {
			done = true
			t.mu.Unlock()
		}
	}
	t.mu.Lock()
	rel()
	rel()
}

type fvcMgT struct{ mu sync.Mutex }

func fvcMgM1(t *fvcMgT, c bool) {
	var f func()
	h := func() { // +checklocksfail=incompatible return states
		if f != nil {
			f()
		}
	}
	t.mu.Lock()
	if c {
		f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	h()
} // +checklocksfail=return with unexpected locks held

func fvcMgM2(t *fvcMgT, c bool) {
	var f func()
	h := func() { // +checklocksfail=incompatible return states
		if f != nil {
			f()
		}
	}
	t.mu.Lock()
	if c {
		_ = 0
	} else {
		f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	h()
} // +checklocksfail=return with unexpected locks held

func fvcMgM3(t *fvcMgT, c bool) { // +checklocksfail=incompatible return states
	var f func()
	h := func() { f() }
	t.mu.Lock()
	if c {
		f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	h()
} // +checklocksfail=return with unexpected locks held

func fvcMgM4(t *fvcMgT, c bool) { // +checklocksfail=incompatible return states
	var f func()
	h := func() { f() }
	t.mu.Lock()
	if !c {
		_ = 0
	} else {
		f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	h()
} // +checklocksfail=return with unexpected locks held

type fvcReT struct{ mu sync.Mutex }

func fvcReX6(t *fvcReT) {
	g := func(second bool) {
		var f func()
		h := func() { f() }
		t.mu.Lock()
		if second {
			h()
			t.mu.Unlock() // +lockgapfail=released here and taken again
			t.mu.Lock()
		}
		f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
		h()
	}
	g(false)
	g(true)
}

func fvcReX7(t *fvcReT) {
	g := func(second bool) {
		var f func()
		h := func() { f() }
		t.mu.Lock()
		if second {
			h()
			t.mu.Unlock() // +lockgapfail=released here and taken again
			t.mu.Lock()
		}
		f = func() { t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
		h()
	}
	defer g(true)
	defer g(false)
}

type fvcFamT struct {
	x                      sync.Mutex
	a1, a2, a3, a4, a5, a6 sync.Mutex
}

var fvcFamGm sync.Mutex

func fvcFamF1(t *fvcFamT, c []bool, n int) {
	f := func() { t.x.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[8] {
		f = func() { _ = c; t.x.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	t.x.Lock()
	f()

	fvcFamGm.Lock()
	rel := func() { _ = t; fvcFamGm.Unlock() } // +checklocksfail=already unlocked or locked differently
	a := func() { rel() }
	b := func() {
		if c[9] {
			fvcFamGm.Lock() // +checklocksfail=already locked
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for n > 0 {
			n--
		}
		panic("done")
	}
	a()
	b()
} // +checklocksfail=return with unexpected locks held

func fvcFamF1phi(t *fvcFamT, c []bool) {
	f := func() { t.x.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[8] {
		f = func() { _ = c; t.x.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	t.x.Lock()
	f()
}

type fvcFstT struct{ mu sync.Mutex }

type fvcFstBox struct{ t *fvcFstT }

func fvcFstS11(a, b *fvcFstT) {
	var s fvcFstBox
	s.t = a
	rel := func() { s.t.mu.Unlock() } // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently
	h := func() {
		s.t = b
		rel()
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS11twin(a, b *fvcFstT) {
	var s fvcFstBox
	s.t = a
	h := func() {
		s.t = b
		func() { s.t.mu.Unlock() }() // +checklocksfail=already unlocked or locked differently
		a.mu.Lock()                  // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS11plain(a, b *fvcFstT) {
	var s fvcFstBox
	s.t = a
	h := func() {
		s.t = b
		s.t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		a.mu.Lock()     // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS12(a, b *fvcFstT) {
	var s [1]*fvcFstT
	s[0] = a
	rel := func() { s[0].mu.Unlock() } // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently
	h := func() {
		s[0] = b
		rel()
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS12twin(a, b *fvcFstT) {
	var s [1]*fvcFstT
	s[0] = a
	h := func() {
		s[0] = b
		func() { s[0].mu.Unlock() }() // +checklocksfail=already unlocked or locked differently
		a.mu.Lock()                   // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS12plain(a, b *fvcFstT) {
	var s [1]*fvcFstT
	s[0] = a
	h := func() {
		s[0] = b
		s[0].mu.Unlock() // +checklocksfail=already unlocked or locked differently
		a.mu.Lock()      // +checklocksfail=already locked
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS13(a *fvcFstT) {
	done := false
	rel := func() {
		if done {
			return
		}
		done = true
		a.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
	h := func() {
		done = true
		rel()
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS13twin(a *fvcFstT) {
	done := false
	h := func() {
		done = true
		func() { // +checklocksfail=incompatible return states
			if done {
				return
			}
			done = true
			a.mu.Unlock()
		}()
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS13plain(a *fvcFstT) {
	done := false
	h := func() {
		done = true
		if !done {
			done = true
			a.mu.Unlock()
		}
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS13b(a *fvcFstT) {
	skip := false
	rel := func() {
		if !skip {
			a.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		}
	}
	h := func() {
		skip = true
		rel()
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS13btwin(a *fvcFstT) {
	skip := false
	h := func() {
		skip = true
		func() { // +checklocksfail=incompatible return states
			if !skip {
				a.mu.Unlock()
			}
		}()
		a.mu.Lock() // +checklocksfail=already locked
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS14(a, b *fvcFstT) {
	p := a
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	k := func() {
		p = b
		g := func() {
			rel()
			a.mu.Lock() // +checklocksfail=already locked
		}
		g()
	}
	a.mu.Lock()
	b.mu.Lock()
	k()
} // +checklocksfail=return with unexpected locks held

func fvcFstS14twin(a, b *fvcFstT) {
	p := a
	k := func() {
		p = b
		g := func() {
			func() { p.mu.Unlock() }() // +checklocksfail=already unlocked or locked differently
			a.mu.Lock()                // +checklocksfail=already locked
		}
		g()
	}
	a.mu.Lock()
	b.mu.Lock()
	k()
} // +checklocksfail=return with unexpected locks held

func fvcFstS15(a, b *fvcFstT) {
	p := a
	a.mu.Lock()
	b.mu.Lock()
	func() {
		rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
		h := func() {
			p = b
			rel()
			a.mu.Lock() // +checklocksfail=already locked
		}
		h()
	}()
} // +checklocksfail=return with unexpected locks held

func fvcFstS15twin(a, b *fvcFstT) {
	p := a
	a.mu.Lock()
	b.mu.Lock()
	func() {
		h := func() {
			p = b
			func() { p.mu.Unlock() }()
			a.mu.Lock() // +checklocksfail=already locked
		}
		h()
	}()
} // +checklocksfail=return with unexpected locks held

// Limit: a write through a pointer to a captured variable is not seen, so the true row is lost.
func fvcFstS16(a, b *fvcFstT) {
	p := a
	q := &p
	rel := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h := func() {
		*q = b
		rel()
		a.mu.Lock()
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS16twin(a, b *fvcFstT) {
	p := a
	q := &p
	h := func() {
		*q = b
		func() { p.mu.Unlock() }()
		a.mu.Lock()
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstS16plain(a, b *fvcFstT) {
	p := a
	q := &p
	h := func() {
		*q = b
		p.mu.Unlock()
		a.mu.Lock()
	}
	a.mu.Lock()
	b.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstK1(a *fvcFstT) {
	n := 0
	rel := func() { _ = n; a.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	h := func() {
		n++
		rel()
	}
	a.mu.Lock()
	h()
} // +checklocksfail=return with unexpected locks held

func fvcFstK1twin(a *fvcFstT) {
	n := 0
	h := func() {
		n++
		func() { _ = n; a.mu.Unlock() }()
	}
	a.mu.Lock()
	h()
}

type fvcFam2T struct {
	x                          sync.Mutex
	a1, a2, a3, a4, a5, a6     sync.Mutex // +checklocksfail=may require checklocks annotation for x|may require checklocks annotation for x|may require checklocks annotation for x|may require checklocks annotation for x|may require checklocks annotation for x|may require checklocks annotation for x
	p1, p2, p3, p4, p5, p6, p7 sync.Mutex
}

var fvcFam2Gm sync.Mutex

func fvcFam2F2(t *fvcFam2T, c []bool, n int) {
	f1 := func() { t.p1.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[11] {
		f1 = func() { _ = c; t.p1.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[21] {
		t.p1.Lock()
		f1()
	}
	f2 := func() { t.p2.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[12] {
		f2 = func() { _ = c; t.p2.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[22] {
		t.p2.Lock()
		f2()
	}
	f3 := func() { t.p3.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[13] {
		f3 = func() { _ = c; t.p3.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[23] {
		t.p3.Lock()
		f3()
	}
	f4 := func() { t.p4.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[14] {
		f4 = func() { _ = c; t.p4.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[24] {
		t.p4.Lock()
		f4()
	}
	f5 := func() { t.p5.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[15] {
		f5 = func() { _ = c; t.p5.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[25] {
		t.p5.Lock()
		f5()
	}
	f6 := func() { t.p6.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[16] {
		f6 = func() { _ = c; t.p6.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[26] {
		t.p6.Lock()
		f6()
	}
	f7 := func() { t.p7.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[17] {
		f7 = func() { _ = c; t.p7.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[27] {
		t.p7.Lock()
		f7()
	}
	for m := n; m > 0; m-- {
	}
	t.x.Lock()
	t.x.Lock() // +checklocksfail=already locked

	fvcFam2Gm.Lock()
	rel := func() { _ = t; fvcFam2Gm.Unlock() } // +checklocksfail=already unlocked or locked differently
	a := func() { rel() }
	b := func() {
		if c[9] {
			fvcFam2Gm.Lock() // +checklocksfail=already locked
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for n > 0 {
			n--
		}
		panic("done")
	}
	a()
	b()
} // +checklocksfail=return with unexpected locks held

func fvcFam2F2phi(t *fvcFam2T, c []bool, n int) {
	f1 := func() { t.p1.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[11] {
		f1 = func() { _ = c; t.p1.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[21] {
		t.p1.Lock()
		f1()
	}
	f2 := func() { t.p2.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[12] {
		f2 = func() { _ = c; t.p2.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[22] {
		t.p2.Lock()
		f2()
	}
	f3 := func() { t.p3.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[13] {
		f3 = func() { _ = c; t.p3.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[23] {
		t.p3.Lock()
		f3()
	}
	f4 := func() { t.p4.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[14] {
		f4 = func() { _ = c; t.p4.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[24] {
		t.p4.Lock()
		f4()
	}
	f5 := func() { t.p5.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[15] {
		f5 = func() { _ = c; t.p5.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[25] {
		t.p5.Lock()
		f5()
	}
	f6 := func() { t.p6.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[16] {
		f6 = func() { _ = c; t.p6.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[26] {
		t.p6.Lock()
		f6()
	}
	f7 := func() { t.p7.Unlock() } // +checklocksfail=already unlocked or locked differently
	if c[17] {
		f7 = func() { _ = c; t.p7.Unlock() } // +checklocksfail=already unlocked or locked differently
	}
	if c[27] {
		t.p7.Lock()
		f7()
	}
	for m := n; m > 0; m-- {
	}
	t.x.Lock()
	t.x.Lock() // +checklocksfail=already locked
} // +checklocksfail=return with unexpected locks held

func fvcFam2F2cell(t *fvcFam2T, c []bool, n int) {
	t.x.Lock()
	t.x.Lock() // +checklocksfail=already locked

	fvcFam2Gm.Lock()
	rel := func() { _ = t; fvcFam2Gm.Unlock() } // +checklocksfail=already unlocked or locked differently
	a := func() { rel() }
	b := func() {
		if c[9] {
			fvcFam2Gm.Lock() // +checklocksfail=already locked
		}
		if c[0] {
			t.a1.Lock()
		}
		if c[1] {
			t.a2.Lock()
		}
		if c[2] {
			t.a3.Lock()
		}
		if c[3] {
			t.a4.Lock()
		}
		if c[4] {
			t.a5.Lock()
		}
		if c[5] {
			t.a6.Lock()
		}
		for n > 0 {
			n--
		}
		panic("done")
	}
	a()
	b()
} // +checklocksfail=return with unexpected locks held
