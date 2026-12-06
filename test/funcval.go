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
