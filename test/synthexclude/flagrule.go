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

// A method that touches its lock under a bool parameter is judged by the argument at each call.

package synthexclude

import (
	"fmt"
	"sync"
)

type fgT struct {
	mu sync.RWMutex
	nl *fgNotLock
	hk func()
	ex fgExec
	ch chan *fgT
	n  int

	part fgPart
	pp   *fgPart
}

type fgPart struct{ back *fgT }

type fgWrap struct{ t *fgT }

type fgNotLock struct{}

func (*fgNotLock) Lock() {}

type fgExec interface{ Do(p *int) }

func fgWork() {}

func fgSink(*sync.RWMutex) {}

func fgHelper(*fgT) {}

func fgApply(f func()) { f() }

func fgUseWrap(w fgWrap) {
	w.t.mu.Lock()
	w.t.mu.Unlock()
}

func fgRun(f func() *fgT) {
	x := f()
	x.mu.Lock()
	x.mu.Unlock()
}

func fgTakeBack(p *fgPart) {
	p.back.mu.Lock()
	p.back.mu.Unlock()
}

func (p *fgPart) lockBack() {
	p.back.mu.Lock()
	p.back.mu.Unlock()
}

func (t *fgT) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ""
}

func (t *fgT) lockIt() {
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *fgT) idle() { fgWork() }

// Read-locks under the flag.
func (t *fgT) get(lock bool) {
	if lock {
		t.mu.RLock()
		defer t.mu.RUnlock()
	}
	fgWork()
}

// Write-locks under the flag.
func (t *fgT) lk(lock bool) {
	if lock {
		t.mu.Lock()
		defer t.mu.Unlock()
	}
	fgWork()
}

// Locks when the flag is false.
func (t *fgT) neg(hasLock bool) {
	if !hasLock {
		t.mu.RLock()
		defer t.mu.RUnlock()
	}
}

func (t *fgT) fwd(lock bool) { t.lk(lock) }

func (t *fgT) w(lock bool) { t.get(lock) }

func (t *fgT) wrapTake() { t.get(true) }

func (t *fgT) wrapSkip() { t.get(false) }

func (t *fgT) either(a, b bool) {
	if a || b {
		return
	}
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *fgT) andNot(ok, p bool) {
	if !ok && p {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

func (t *fgT) two(a, b bool) {
	if a && b {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

// Report: a read holder passing the taking constant, an unknown value or a negation.

func fgReadTake(t *fgT) {
	t.mu.RLock()
	t.get(true) // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func fgReadParam(t *fgT, x bool) {
	t.mu.RLock()
	t.get(x) // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func fgReadMerged(t *fgT, x bool) {
	v := false
	if x {
		v = true
	}
	t.mu.RLock()
	t.get(v) // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func fgReadNegated(t *fgT, x bool) {
	t.mu.RLock()
	t.get(!x) // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func fgReadWrapTake(t *fgT) {
	t.mu.RLock()
	t.wrapTake() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func fgReadNegTake(t *fgT) {
	t.mu.RLock()
	t.neg(false) // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

// Report: a write holder.

func fgWriteTake(t *fgT) {
	t.mu.Lock()
	t.lk(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func fgWriteParam(t *fgT, x bool) {
	t.mu.Lock()
	t.lk(x) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func fgWriteForward(t *fgT) {
	t.mu.Lock()
	t.fwd(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func fgWriteReadsOnTake(t *fgT) {
	t.mu.Lock()
	t.get(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func fgWriteEither(t *fgT, x bool) {
	t.mu.Lock()
	t.either(false, x) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Silent: the skipping constant.

func fgDowngrade(t *fgT) {
	t.mu.RLock()
	t.get(false)
	t.mu.RUnlock()
}

func fgWriteSkip(t *fgT) {
	t.mu.Lock()
	t.lk(false)
	t.get(false)
	t.mu.Unlock()
}

func fgReadNegSkip(t *fgT) {
	t.mu.RLock()
	t.neg(true)
	t.mu.RUnlock()
}

func fgWriteNegSkip(t *fgT) {
	t.mu.Lock()
	t.neg(true)
	t.mu.Unlock()
}

func fgAndNot(t *fgT, x bool) {
	t.mu.Lock()
	t.andNot(x, false)
	t.andNot(true, x)
	t.mu.Unlock()
}

func fgSecondFlag(t *fgT, x bool) {
	t.mu.Lock()
	t.two(true, false)
	t.two(x, false)
	t.mu.Unlock()
}

func fgWrapperSkip(t *fgT) {
	t.mu.RLock()
	t.wrapSkip()
	t.mu.RUnlock()
}

func fgWriteWrapperSkip(t *fgT) {
	t.mu.Lock()
	t.wrapSkip()
	t.mu.Unlock()
}

func fgForwardSkip(t *fgT) {
	t.mu.Lock()
	t.fwd(false)
	t.mu.Unlock()
}

// Keep the exclusion: the flag is not tested by an if of the body, or the exclusion is hand-written.

func (t *fgT) inClosure(p bool) {
	g := func() {
		if p {
			t.mu.Lock()
			t.mu.Unlock()
		}
	}
	g()
}

func fgWriteInClosure(t *fgT) {
	t.mu.Lock()
	t.inClosure(false) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) stored(p bool) {
	need := !p
	if need {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

func fgWriteStored(t *fgT) {
	t.mu.Lock()
	t.stored(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// +checklocksexclude:t.mu
func (t *fgT) handWritten(p bool) {
	if p {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

func fgWriteHandWritten(t *fgT) {
	t.mu.Lock()
	t.handWritten(false) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Keep the exclusion: the method may reach the lock under the skipping value.

func (t *fgT) goUnder(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	go t.idle()
}

func fgWriteGoUnder(t *fgT) {
	t.mu.Lock()
	t.goUnder(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// +checklocksacquire:t.mu
func (t *fgT) mover() {
	t.ex.Do(nil)
} // +checklocksfail=not held exclusively

func (t *fgT) underMover(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	t.mover()
} // +checklocksfail=return with unexpected locks held

func fgWriteMover(t *fgT) {
	t.mu.Lock()
	t.underMover(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) underLockNamed(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	t.nl.Lock()
}

func fgWriteLockNamed(t *fgT) {
	t.mu.Lock()
	t.underLockNamed(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) underHanded(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	fgHelper(t)
}

func fgWriteHanded(t *fgT) {
	t.mu.Lock()
	t.underHanded(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) underOther(p bool, o *fgT) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	o.mu.Lock()
	o.mu.Unlock()
}

func fgWriteOther(t, o *fgT) {
	t.mu.Lock()
	t.underOther(true, o) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) underStray(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	fgSink(&t.mu)
}

func fgWriteStray(t *fgT) {
	t.mu.Lock()
	t.underStray(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) underTry(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	_ = t.mu.TryLock()
}

func fgWriteTry(t *fgT) {
	t.mu.Lock()
	t.underTry(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) closureUnderTake(p bool) {
	g := func() {
		t.mu.Lock()
		t.mu.Unlock()
	}
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
		g()
	}
}

func fgWriteClosureUnderTake(t *fgT) {
	t.mu.Lock()
	t.closureUnderTake(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Keep the answer of a method that does not read on every path once it takes the lock.

func (t *fgT) afterNil(lock bool) {
	if t == nil {
		return
	}
	if lock {
		t.mu.RLock()
		defer t.mu.RUnlock()
	}
}

func fgReadAfterNil(t *fgT) {
	t.mu.RLock()
	t.afterNil(true)
	t.mu.RUnlock()
}

func (t *fgT) afterCall(lock bool) {
	fgWork()
	if lock {
		t.mu.RLock()
		defer t.mu.RUnlock()
	}
}

func fgReadAfterCall(t *fgT) {
	t.mu.RLock()
	t.afterCall(true)
	t.mu.RUnlock()
}

// A call through a method value is judged by its argument, as the direct call is.

func fgReadBound(t *fgT) {
	t.mu.RLock()
	g := t.get
	g(false)
	t.mu.RUnlock()
}

// Limit: a lock taken through a function field is not seen under the skipping value.
func (t *fgT) throughHook(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	t.hk()
}

func fgWriteThroughHook(t *fgT) {
	t.mu.Lock()
	t.throughHook(true)
	t.mu.Unlock()
}

// Limit: a lock taken by an interface method handed a parameter is not seen under the skipping value.
func (t *fgT) throughIface(p bool, n *int) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	t.ex.Do(n)
}

func fgWriteThroughIface(t *fgT, n *int) {
	t.mu.Lock()
	t.throughIface(true, n)
	t.mu.Unlock()
}

// Limit: a negation of a flag passed on is judged as taking the lock.
func (t *fgT) fwdNeg(skip bool) { t.get(!skip) }

func fgWriteFwdNeg(t *fgT) {
	t.mu.Lock()
	t.fwdNeg(true) // +checklocksfail=must not hold t.mu exclusively
	t.mu.Unlock()
}

// Limit: a method calling itself has no skipping constant.
func (t *fgT) recursive(p bool, n int) {
	if p {
		t.mu.RLock()
		defer t.mu.RUnlock()
	}
	if n > 0 {
		t.recursive(p, n-1)
	}
}

func fgWriteRecursive(t *fgT) {
	t.mu.Lock()
	t.recursive(false, 1) // +checklocksfail=must not hold t.mu exclusively
	t.mu.Unlock()
}

// Limit: a flag correlated with the held lock is not followed.
func fgCorrelated(t *fgT, locked bool) {
	if locked {
		t.mu.RLock()
		t.get(!locked) // +checklocksfail=must not hold t.mu (
		t.mu.RUnlock()
	}
}

// Report: the skipping constant, but the method hands the receiver on, or calls an own method of another value.

func (t *fgT) viaPrint(locked bool) {
	if !locked {
		t.mu.Lock()
		defer t.mu.Unlock()
	}
	fmt.Println(t)
}

func fgWritePrint(t *fgT) {
	t.mu.Lock()
	t.viaPrint(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) viaWrap(locked bool) {
	if !locked {
		t.mu.Lock()
		defer t.mu.Unlock()
	}
	fgUseWrap(fgWrap{t})
}

func fgWriteWrap(t *fgT) {
	t.mu.Lock()
	t.viaWrap(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) viaOther(locked bool, o *fgT) {
	if !locked {
		t.mu.Lock()
		defer t.mu.Unlock()
	}
	o.lockIt()
}

func fgWriteViaOther(t *fgT) {
	t.mu.Lock()
	t.viaOther(true, t) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) viaChan(locked bool) {
	if !locked {
		t.mu.Lock()
		defer t.mu.Unlock()
	}
	t.ch <- t
	<-t.ch
}

func fgWriteChan(t *fgT) {
	t.mu.Lock()
	t.viaChan(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *fgT) viaReturn(locked bool) {
	if !locked {
		t.mu.Lock()
		defer t.mu.Unlock()
	}
	fgRun(func() *fgT { return t })
}

func fgWriteReturn(t *fgT) {
	t.mu.Lock()
	t.viaReturn(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Silent: the receiver is only captured, compared or has other fields used.

func (t *fgT) capturing(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	fgApply(func() { t.n++ })
}

func fgWriteCapturing(t *fgT) {
	t.mu.Lock()
	t.capturing(true)
	t.mu.Unlock()
}

func (t *fgT) nilCheck(p bool) {
	if t == nil {
		return
	}
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

func fgWriteNilCheck(t *fgT) {
	t.mu.Lock()
	t.nilCheck(true)
	t.mu.Unlock()
}

// The answer does not depend on the order the methods are declared in.

type fgFirst struct{ mu sync.Mutex }

// Limit: f leaves the lock alone under both values but is judged as taking it.
func (t *fgFirst) f(p bool) {
	if p {
		return
	}
	t.g(p)
}

func (t *fgFirst) g(q bool) {
	if q {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

func fgCallFirst(t *fgFirst) {
	t.mu.Lock()
	t.f(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

type fgSecond struct{ mu sync.Mutex }

func (t *fgSecond) g(q bool) {
	if q {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

// Limit: f leaves the lock alone under both values but is judged as taking it.
func (t *fgSecond) f(p bool) {
	if p {
		return
	}
	t.g(p)
}

func fgCallSecond(t *fgSecond) {
	t.mu.Lock()
	t.f(true) // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// A call in a range-over-func body is judged by its argument.

func fgWriteRange(t *fgT, seq func(func() bool)) {
	t.mu.Lock()
	for range seq {
		t.lk(false)
	}
	t.mu.Unlock()
}

func fgReadRange(t *fgT, seq func(func() bool)) {
	t.mu.RLock()
	for range seq {
		t.get(true) // +checklocksfail=must not hold t.mu (
	}
	t.mu.RUnlock()
}

// Limit: a flag forwarded to the method that read-locks does not prove the read.
func fgReadForward(t *fgT) {
	t.mu.RLock()
	t.w(true)
	t.mu.RUnlock()
}

// Limit: a lock taken through a back pointer by a function handed part of the receiver is not seen under the skipping value.
func (t *fgT) throughPart(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	fgTakeBack(&t.part)
}

func fgWriteThroughPart(t *fgT) {
	t.mu.Lock()
	t.throughPart(true)
	t.mu.Unlock()
}

func fgLockOther(o *fgT) {
	o.mu.Lock()
	o.mu.Unlock()
}

// Limit: a lock taken by a function handed another value of the receiver's type is not seen under the skipping value.
func (t *fgT) throughArg(p bool, o *fgT) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	fgLockOther(o)
}

func fgWriteThroughArg(t *fgT) {
	t.mu.Lock()
	t.throughArg(true, t)
	t.mu.Unlock()
}

// Limit: a lock taken by a method called on a field of the receiver is not seen under the skipping value.
func (t *fgT) viaPart(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	t.part.lockBack()
}

func fgWriteViaPart(t *fgT) {
	t.mu.Lock()
	t.viaPart(true)
	t.mu.Unlock()
}

// Limit: a lock taken by a method called on a pointer field of the receiver is not seen under the skipping value.
func (t *fgT) viaPtr(p bool) {
	if !p {
		t.mu.Lock()
		t.mu.Unlock()
	}
	t.pp.lockBack()
}

func fgWriteViaPtr(t *fgT) {
	t.mu.Lock()
	t.viaPtr(true)
	t.mu.Unlock()
}

// Limit: a lock taken by a function handed the receiver as another argument is not seen under the skipping value.
func (t *fgT) selfArgFn(lock bool, o *fgT) {
	if lock {
		t.mu.Lock()
		t.mu.Unlock()
	}
	fgLockOther(o)
}

func fgWriteSelfArgFn(t *fgT) {
	t.mu.Lock()
	t.selfArgFn(false, t)
	t.mu.Unlock()
}

func (t *fgT) takeVia(p bool) {
	if p {
		return
	}
	t.get(true)
}

func fgReadTakeVia(t *fgT) {
	t.mu.RLock()
	t.takeVia(false) // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}
