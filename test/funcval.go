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
			w.p.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
			w.p = n
			w.p.mu.Lock()
		}() // +checklocksfail=return with unexpected locks held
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

// A call with no static callee may relock between creation and call.
func fvInterfaceBetween(w *fvW, n *fvT, r fvRelocker) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	r.relock(w, n)
	u()
} // +checklocksfail=return with unexpected locks held

func fvFuncValueBetween(w *fvW, f func()) {
	w.p.mu.Lock()
	u := w.p.mu.Unlock
	f()
	u()
} // +checklocksfail=return with unexpected locks held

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
