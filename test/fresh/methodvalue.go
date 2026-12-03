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

package fresh

import "sync"

type mvObj struct {
	mu sync.Mutex
	// +checklocks:mu
	n int
}

var mvPublished = &mvObj{}

var mvSink func(*mvObj)

type mvTaker struct{ k int }

// +checklocksfresh:p
func (t *mvTaker) take(p *mvObj) { p.n = 1 }

// +checklocksfresh:b
func (t *mvTaker) take2(a, b *mvObj) { b.n = 1; _ = a }

type mvFn func(mvFn)

// +checklocksfresh:fn
func (t *mvTaker) takeSelf(fn mvFn) { _ = fn }

type mvGen[T any] struct{ v T }

// +checklocksfresh:p
func (g *mvGen[T]) take(p *mvObj) { p.n = 1 }

func mvLocalFresh(t *mvTaker) {
	f := t.take
	f(&mvObj{})
}

func mvLocalPublished(t *mvTaker) {
	f := t.take
	f(mvPublished) // +checklocksfail=requires an unpublished object
}

func mvGoFresh(t *mvTaker) {
	f := t.take
	go f(&mvObj{})
}

func mvGoPublished(t *mvTaker) {
	f := t.take
	go f(mvPublished) // +checklocksfail=requires an unpublished object
}

func mvGoThenPublish(t *mvTaker) {
	p := &mvObj{}
	f := t.take
	go f(p) // +checklocksfail=requires an unpublished object
	mvPublished = p
}

func mvDeferFresh(t *mvTaker) {
	f := t.take
	defer f(&mvObj{})
}

func mvDeferPublishedAfter(t *mvTaker) {
	p := &mvObj{}
	f := t.take
	defer f(p) // +checklocksfail=requires an unpublished object
	mvPublished = p
}

func mvPublishedAfterCall(t *mvTaker) {
	p := &mvObj{}
	f := t.take
	f(p)
	mvPublished = p
}

func mvTwice(t *mvTaker) {
	f := t.take
	f(&mvObj{})
	f(mvPublished) // +checklocksfail=requires an unpublished object
}

func mvSwapped(t *mvTaker) {
	f := t.take2
	f(mvPublished, &mvObj{})
	f(&mvObj{}, mvPublished) // +checklocksfail=take2 requires an unpublished object for parameter 2
}

func mvGeneric(g *mvGen[int]) {
	f := g.take
	f(&mvObj{})
	f(mvPublished) // +checklocksfail=requires an unpublished object
}

func mvApply(fn func(*mvObj)) { fn(mvPublished) }

func mvPassed(t *mvTaker) {
	mvApply(t.take) // +checklocksfail=called where its arguments cannot be seen
}

func mvStored(t *mvTaker) {
	f := t.take // +checklocksfail=called where its arguments cannot be seen
	f(&mvObj{})
	mvSink = f
}

func mvSelfArg(t *mvTaker) {
	f := t.takeSelf // +checklocksfail=called where its arguments cannot be seen
	f(f)            // +checklocksfail=requires an unpublished object
}

func mvForced(t *mvTaker) {
	f := t.take
	f(mvPublished) // +checklocksforce
}

func mvStoredForced(t *mvTaker) {
	mvSink = t.take // +checklocksforce
}

// +checklocksignore
func mvIgnored(t *mvTaker) {
	mvSink = t.take
}

// +checklocksignore
func mvCallerIgnored(t *mvTaker) {
	f := t.take
	f(mvPublished)
}

// +checklocksfresh:o
func (o *mvObj) self(k int) { o.n = k }

// A bound receiver is captured, which counts as publishing it; a direct call is silent. A Limit.
func mvReceiverFresh() {
	f := (&mvObj{}).self
	f(1) // +checklocksfail=self requires an unpublished object for parameter 0
}

// +checklocksfresh:p
// +checklocksignore
func (t *mvTaker) itake(p *mvObj) { p.n = 1 }

func mvIgnoredCall(t *mvTaker) {
	f := t.itake
	f(mvPublished)
}

func mvIgnoredGo(t *mvTaker) {
	f := t.itake
	go f(mvPublished)
}

func mvIgnoredEscape(t *mvTaker) {
	mvSink = t.itake
}

func mvIgnoredDirect(t *mvTaker) {
	t.itake(mvPublished)
}

func mvIgnoredGoDirect(t *mvTaker) {
	go t.itake(mvPublished)
}

// +checklocksignore
func mvCallerIgnoredGo(t *mvTaker) {
	f := t.take
	go f(mvPublished)
}

func mvForcedGo(t *mvTaker) {
	f := t.take
	go f(mvPublished) // +checklocksforce
}

// A function value is judged where it is used, as a method value is.

// +checklocksfresh:p
func fvTake(p *mvObj) { p.n = 1 }

// +checklocksfresh:p
func fvTakeRet(p *mvObj) int { p.n = 1; return 0 }

// +checklocksfresh:a
// +checklocksfresh:b
func fvTake2(a, b *mvObj) { a.n = 1; b.n = 1 }

// +checklocksfresh:p
// +checklocksignore
func fvIgnored(p *mvObj) { p.n = 1 }

// +checklocksfresh:p
func fvTakeG[T any](p *mvObj) { p.n = 1 }

func fvPlain(p *mvObj) { _ = p }

func fvApply(fn func(*mvObj)) { fn(mvPublished) }

func fvApply3(fn func(*mvTaker, *mvObj, *mvObj)) { fn(nil, mvPublished, mvPublished) }

func fvApply2(fn func(a, b *mvObj)) { fn(mvPublished, mvPublished) }

type fvHolder struct{ fn func(*mvObj) }

func fvPassed() {
	fvApply(fvTake) // +checklocksfail=fvTake requires an unpublished object for parameter 0, and this function value is called where its arguments cannot be seen
}

func fvMerged(c bool) {
	f := fvTake // +checklocksfail=this function value is called
	if c {
		f = fvPlain
	}
	fvApply(f)
}

func fvStoredField(h *fvHolder) {
	h.fn = fvTake // +checklocksfail=this function value is called
}

func fvReturned() any {
	return fvTake // +checklocksfail=this function value is called
}

var fvHook = fvTake // +checklocksfail=this function value is called

var fvLit = func() {
	fvTake(mvPublished) // +checklocksfail=not provably unpublished
}

var fvInitFresh = fvTakeRet(&mvObj{})

var fvInitPublished = fvTakeRet(mvPublished) // +checklocksfail=not provably unpublished

var fvInitTaker = &mvTaker{}

var fvHookM = fvInitTaker.take // +checklocksfail=this method value is called

var fvInitMu sync.Mutex

// +checklocks:fvInitMu
var fvInitG int

var fvLitUnlocked = func() {
	fvInitG = 2 // +checklocksfail=invalid field access
}

var fvProbeSink func()

var fvLitDeep = func() {
	fvProbeSink = func() { fvInitG = 4 } // +checklocksfail=invalid field access
}

var fvInitInvoked = func() int { return fvInitG }() // +checklocksfail=invalid field access

// +checklocksfresh:p
// +checklocksignore
func fvIgnoredRet(p *mvObj) int { p.n = 1; return 0 }

var fvInitIgnored = fvIgnoredRet(mvPublished)

var fvInitForced = fvTakeRet(mvPublished) // +checklocksforce

// Limit: a guarded global read in an initializer is not reported.
var fvInitRead = fvInitG

// Limit: a guarded global set at its declaration is not reported.
// +checklocks:fvInitMu
var fvInitSet = 1

// +checklocks:fvInitMu
func fvNeedsMu() int { return fvInitG }

// Limit: a function with a lock precondition called in an initializer is not reported.
var fvInitCall = fvNeedsMu()

var fvLitNested = func() {
	fvInitMu.Lock()
	defer fvInitMu.Unlock()
	func() { fvInitG = 3 }()
}

func fvTwoParams() {
	fvApply2(fvTake2) // +checklocksfail=parameter 0, and this function value|parameter 1, and this function value
}

func fvGeneric() {
	fvApply(fvTakeG[int]) // +checklocksfail=fvTakeG requires an unpublished object for parameter 0, and this function value is called
}

func fvMethodExpr() {
	fvApply3((*mvTaker).take2) // +checklocksfail=take2 requires an unpublished object for parameter 2, and this function value
}

// Limit: a function value captured by a literal is reported where it is stored.
func fvCaptured() {
	f := fvTake // +checklocksfail=this function value is called
	func() { f(&mvObj{}) }()
}

func fvDirect() {
	fvTake(&mvObj{})
}

func fvCompared() {
	_ = (func(*mvObj))(fvTake) != nil // +checklocksfail=this function value is called
}

type fvFnT func(*mvObj)

func fvConverted() {
	fvFnT(fvTake)(&mvObj{}) // +checklocksfail=this function value is called
}

func fvLocalDirect() {
	f := fvTake
	f(&mvObj{})
}

func fvGoDirect() {
	go fvTake(&mvObj{})
}

func fvDeferDirect() {
	defer fvTake(&mvObj{})
}

func fvIgnoredValue() {
	fvApply(fvIgnored)
}

// +checklocksignore
func fvCallerIgnoredValue() {
	fvApply(fvTake)
}

func fvForcedValue() {
	fvApply(fvTake) // +checklocksforce
}

// +checklockslocktype
type fvRL struct{ m sync.Mutex }

func (l *fvRL) Lock() *fvRL { return l }
func (l *fvRL) Unlock()     {}

type fvT struct {
	mu fvRL
	// +checklocks:mu
	x int
}

var fvRLSink *fvRL

// Limit: a declared lock's result is not followed.
func fvLockStored() {
	t := &fvT{}
	p := t.mu.Lock()
	t.mu.Unlock()
	fvRLSink = p
	t.x = 1
}

func fvLockDiscarded() {
	t := &fvT{}
	t.mu.Lock()
	t.x = 1
	t.mu.Unlock()
	t.x = 2
}

type fvSyncT struct {
	mu sync.Mutex
	// +checklocks:mu
	x int
}

func fvSyncLock() {
	t := &fvSyncT{}
	t.mu.Lock()
	t.mu.Unlock()
	t.x = 1
}

// +checklockslocktype
type fvFL struct{ m sync.Mutex }

func (l *fvFL) Lock() func() { return func() {} }
func (l *fvFL) Unlock()      {}

type fvFT struct {
	mu fvFL
	// +checklocks:mu
	x     int
	other sync.Mutex
	// +checklocks:other
	y int
}

// +checklocksfresh:t
func fvTakeFT(t *fvFT) { _ = t }

// Limit: an unlock through the value a declared lock returns is not seen.
func fvLimitUnlock() {
	t := &fvFT{}
	unlock := t.mu.Lock()
	unlock()
	fvTakeFT(t)
	_ = t.y
} // +checklocksfail=return with unexpected locks held

// Limit: an unlock through the value a declared lock returns is not seen.
func fvLimitDeferResult() {
	t := &fvFT{}
	defer t.mu.Lock()()
	fvTakeFT(t)
} // +checklocksfail=return with unexpected locks held

// Limit: an unlock through the value a declared lock returns is not seen.
func fvLimitDeferMethod() {
	t := &fvT{}
	defer t.mu.Lock().Unlock() // +checklocksfail=already unlocked or locked differently
	fvTakeFTT(t)
} // +checklocksfail=return with unexpected locks held

// +checklocksfresh:t
func fvTakeFTT(t *fvT) { _ = t }

var fvProbeFn func(*mvObj)

// A function value stored by a deferred closure that calls recover is reported.
func fvRecoverStore() {
	defer func() {
		if recover() != nil {
			fvProbeFn = fvTake // +checklocksfail=this function value is called
		}
	}()
}
