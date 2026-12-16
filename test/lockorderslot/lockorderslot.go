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

// Package lockorderslot is the corpus for the order check through function values passed as
// arguments: a helper that calls a function it is given, and a binder that holds a lock and
// passes it a function that takes a class declared before the held one.
//
// +lockorder:Low < High
// +lockorder:Low < Mid
// +lockorder:Low < DepHold
package lockorderslot

import (
	"sync"

	"github.com/tigerquoll/checklocks/test/lockorderslot/dep"
)

// +lockclass:Low
type Low struct {
	mu sync.Mutex
}

// +checklocksignore +checklocksacquire:l.mu
func (l *Low) Lock() { l.mu.Lock() }

// +checklocksignore +checklocksrelease:l.mu
func (l *Low) Unlock() { l.mu.Unlock() }

// +lockclass:Mid
type Mid struct {
	mu sync.Mutex
}

// +checklocksignore +checklocksacquire:m.mu
func (m *Mid) Lock() { m.mu.Lock() }

// +checklocksignore +checklocksrelease:m.mu
func (m *Mid) Unlock() { m.mu.Unlock() }

// +lockclass:High
type High struct {
	mu sync.Mutex
}

// +checklocksignore +checklocksacquire:h.mu
func (h *High) Lock() { h.mu.Lock() }

// +checklocksignore +checklocksrelease:h.mu
func (h *High) Unlock() { h.mu.Unlock() }

// +lockclass:Other
type Other struct {
	mu sync.Mutex
}

// +checklocksignore +checklocksacquire:o.mu
func (o *Other) Lock() { o.mu.Lock() }

// +checklocksignore +checklocksrelease:o.mu
func (o *Other) Unlock() { o.mu.Unlock() }

var (
	theLow   Low
	theMid   Mid
	theHigh  High
	theOther Other
)

func acquireLow() {
	theLow.Lock()
	theLow.Unlock()
}

func acquireOther() {
	theOther.Lock()
	theOther.Unlock()
}

func acquireHigh() {
	theHigh.Lock()
	theHigh.Unlock()
}

// +lockorderignore
func acquireLowIgnored() {
	theLow.Lock()
	theLow.Unlock()
}

func (l *Low) take() {
	l.Lock()
	l.Unlock()
}

// +checklocks:m.mu
func (m *Mid) relock() {
	m.mu.Unlock() // +lockgapfail=caller's critical section is split
	theLow.Lock()
	theLow.Unlock()
	m.mu.Lock()
}

// --- rule 1: a helper that calls its parameter ---------------------------------------------

// call holds nothing when it calls cb: a record with no class, and a direct call.
func call(cb func()) { cb() }

func (h *High) callLocked(cb func()) {
	h.Lock()
	cb()
	h.Unlock()
}

func bindsUnderHigh(h *High) {
	h.Lock()
	call(acquireLow) // +lockorderfail=passed to
	h.Unlock()
}

func bindsToHolder(h *High) {
	h.callLocked(acquireLow) // +lockorderfail=acquiring Low (via acquireLow, passed to (*High).callLocked and called at lockorderslot.go
}

// The control: no declared order between the classes.
func bindsUnrelated(h *High) {
	h.Lock()
	call(acquireOther)
	h.Unlock()
	h.callLocked(acquireOther)
}

// --- rule 2: forwarded through a static call ------------------------------------------------

func forward(cb func()) { call(cb) }

func bindsViaForward(h *High) {
	h.Lock()
	forward(acquireLow) // +lockorderfail=passed to
	h.Unlock()
}

// recur takes High around the call to itself, so the class reaches its record only there.
func (h *High) recur(cb func(), n int) {
	if n > 0 {
		h.Lock()
		h.recur(cb, n-1) // +checklocksfail=must not hold
		h.Unlock()
		return
	}
	cb()
}

func bindsViaRecursion(h *High) {
	h.recur(acquireLow, 2) // +lockorderfail=passed to
}

// --- rule 3: stored in an unexported field that is called under a lock ---------------------

type boxAbove struct {
	cb func()
}

func (b *boxAbove) set(cb func()) { b.cb = cb }

func (b *boxAbove) fire(h *High) {
	h.Lock()
	b.cb()
	h.Unlock()
}

type boxBelow struct {
	cb func()
}

func (b *boxBelow) fire(h *High) {
	h.Lock()
	b.cb()
	h.Unlock()
}

func (b *boxBelow) set(cb func()) { b.cb = cb }

func bindsSetterAbove(b *boxAbove) {
	b.set(acquireLow) // +lockorderfail=passed to
}

func bindsSetterBelow(b *boxBelow) {
	b.set(acquireLow) // +lockorderfail=passed to
}

type boxIgnored struct {
	cb func()
}

func (b *boxIgnored) set(cb func()) { b.cb = cb }

// +lockorderignore
func (b *boxIgnored) fire(h *High) {
	h.Lock()
	b.cb()
	h.Unlock()
}

func bindsIgnoredFieldCall(b *boxIgnored) {
	b.set(acquireLow)
}

// --- a named func type ---------------------------------------------------------------------

type Callback func()

func callNamed(cb Callback) { cb() }

type namedBox struct {
	cb Callback
}

func (b *namedBox) set(cb Callback) { b.cb = cb }

func (b *namedBox) fire(h *High) {
	h.Lock()
	b.cb()
	h.Unlock()
}

func bindsNamedParam(h *High) {
	h.Lock()
	callNamed(acquireLow) // +lockorderfail=passed to
	h.Unlock()
}

func bindsNamedField(b *namedBox) {
	b.set(acquireLow) // +lockorderfail=passed to
}

// --- rule 4: the forms a declared function takes as an argument -----------------------------

func callWith(l *Low, cb func(*Low)) { cb(l) }

func bindsMethodExpression(h *High) {
	h.Lock()
	callWith(&theLow, (*Low).take) // +lockorderfail=passed to
	h.Unlock()
}

func bindsBoundMethod(h *High) {
	h.Lock()
	call(theLow.take) // +lockorderfail=passed to
	h.Unlock()
}

// A variable that SSA folds into the declaration is the declaration.
func bindsFoldedVariable(h *High) {
	f := acquireLow
	h.Lock()
	call(f) // +lockorderfail=passed to
	h.Unlock()
}

// --- the stored mark does not take the binder's held set ----------------------------------

type cellOther struct {
	cb func()
}

func (c *cellOther) SetCb(cb func()) { c.cb = cb }

func (c *cellOther) fire(o *Other) {
	o.Lock()
	c.cb()
	o.Unlock()
}

type cellMid struct {
	cb func()
}

func (c *cellMid) SetCb(cb func()) { c.cb = cb }

func (c *cellMid) fire(m *Mid) {
	m.Lock()
	c.cb()
	m.Unlock()
}

func bindsStoredUnrelated(c *cellOther, l *Low, h *High) {
	h.Lock()
	c.SetCb(l.take)
	h.Unlock()
}

func bindsStoredOrdered(c *cellMid, l *Low, h *High) {
	h.Lock()
	c.SetCb(l.take) // +lockorderfail=acquiring Low (via (*Low).take, passed to (*cellMid).SetCb and called at lockorderslot.go
	h.Unlock()
}

// --- the unlock-relock gap -----------------------------------------------------------------

// +checklocks:h.mu
func (h *High) gapHelper(cb func()) {
	h.mu.Unlock() // +lockgapfail=caller's critical section is split
	cb()
	h.mu.Lock()
}

// +checklocks:h.mu
func (h *High) heldHelper(cb func()) {
	cb()
}

// +checklocks:h.mu
func (h *High) forwardsOnReceiver(cb func()) {
	h.gapHelper(cb)
}

// +checklocks:h.mu
func (o *Other) forwardsOffReceiver(h *High, cb func()) {
	h.gapHelper(cb)
}

func bindsToGap(h *High) {
	h.Lock()
	h.gapHelper(acquireLow)
	h.Unlock()
}

func bindsToHeld(h *High) {
	h.Lock()
	h.heldHelper(acquireLow) // +lockorderfail=passed to
	h.Unlock()
}

func bindsToForwardOnReceiver(h *High) {
	h.Lock()
	h.forwardsOnReceiver(acquireLow)
	h.Unlock()
}

func bindsToForwardOffReceiver(h *High, o *Other) {
	h.Lock()
	o.forwardsOffReceiver(h, acquireLow) // +lockorderfail=passed to|two locks of one class must not nest
	h.Unlock()
}

// --- what the bound function released before it acquires ----------------------------------

func lockMidAndCall(m *Mid, cb func(*Mid)) {
	m.Lock()
	cb(m)
	m.Unlock()
}

// The bound function drops the lock the helper holds, as its static twin does.
func bindsReleasing(m *Mid) {
	lockMidAndCall(m, (*Mid).relock)
}

// --- ignores -------------------------------------------------------------------------------

// +lockorderignore
func callIgnored(cb func()) { cb() }

func callLineIgnored(cb func()) {
	cb() // +lockorderignore
}

func bindsToIgnoredCaller(h *High) {
	h.Lock()
	callIgnored(acquireLow)
	h.Unlock()
}

func bindsIgnoredFunction(h *High) {
	h.Lock()
	call(acquireLowIgnored)
	h.Unlock()
}

// +lockorderignore
func bindsIgnoredBinder(h *High) {
	h.Lock()
	call(acquireLow)
	h.Unlock()
}

func bindsToLineIgnoredCaller(h *High) {
	h.Lock()
	callLineIgnored(acquireLow) // +lockorderfail=passed to
	h.Unlock()
}

func bindsLineIgnored(h *High) {
	h.Lock()
	call(acquireLow) // +lockorderignore
	h.Unlock()
}

// --- deferred -------------------------------------------------------------------------------

// A binding deferred in a function with two returns reports once.
func bindsDeferred(h *High, early bool) {
	h.Lock()
	defer h.Unlock()
	defer call(acquireLow) // +lockorderfail=passed to
	if early {
		return
	}
}

// The deferred call runs after the unlock, so nothing is held when it is made.
func callDeferredBeforeLock(h *High, cb func()) {
	defer cb()
	h.Lock()
	defer h.Unlock()
}

// The deferred call runs before the unlock.
func callDeferredAfterLock(h *High, cb func()) {
	h.Lock()
	defer h.Unlock()
	defer cb()
}

func bindsToDeferredBefore(h *High) {
	callDeferredBeforeLock(h, acquireLow)
}

func bindsToDeferredAfter(h *High) {
	callDeferredAfterLock(h, acquireLow) // +lockorderfail=passed to
}

// --- another package -------------------------------------------------------------------------

func bindsToDep(h *dep.Holder, o *Other) {
	o.Lock()
	h.CallLocked(acquireLow) // +lockorderfail=acquiring Low (via acquireLow, passed to (*Holder).CallLocked and called at dep.go:35) while holding DepHold
	o.Unlock()
}

// --- limits: each of these is silent unless it says it reports -------------------------------

type runner interface {
	Run(cb func())
}

var fnVar = acquireLow // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time

func makeFn() func() { return acquireLow }

type srcBox struct {
	cb func()
}

func (s *srcBox) get() func() { return s.cb }

// The argument is a literal, a variable, a field read or a call result.
func limitArguments(h *High, c bool, s *srcBox) {
	h.Lock()
	call(func() { theLow.Lock(); theLow.Unlock() })
	f := acquireLow
	if c {
		f = acquireOther
	}
	call(f)
	call(fnVar)
	call(s.cb)
	call(makeFn())
	h.Unlock()
}

// A function value passed on to an interface method.
func limitInterface(h *High, r runner) {
	h.Lock()
	r.Run(acquireLow)
	h.Unlock()
}

// An exported func field, and a field written from something other than a parameter.
type ExportedBox struct {
	Cb func()
}

func (b *ExportedBox) Set(cb func()) { b.Cb = cb }

func (b *ExportedBox) Fire(h *High) {
	h.Lock()
	b.Cb()
	h.Unlock()
}

type pickedBox struct {
	cb func()
}

func (b *pickedBox) setFrom(cbs []func()) { b.cb = cbs[0] }

func (b *pickedBox) fire(h *High) {
	h.Lock()
	b.cb()
	h.Unlock()
}

func limitFields(b *ExportedBox, p *pickedBox) {
	b.Set(acquireLow)
	p.setFrom([]func(){acquireLow})
}

// A function value returned and called later.
func pick(cb func()) func() { return cb }

func limitReturned(h *High) {
	f := pick(acquireLow)
	h.Lock()
	f()
	h.Unlock()
}

// go at the binding site, and go of a slot call.
func goCall(cb func()) { go cb() }

func limitGo(h *High) {
	h.Lock()
	go call(acquireLow)
	goCall(acquireLow)
	h.Unlock()
}

// The same class through a slot has no rule.
func limitSameClass(h *High) {
	h.Lock()
	call(acquireHigh)
	h.Unlock()
}

// A lock held by the caller of the binder is not seen.
func bindsHoldingNothing() {
	call(acquireLow)
}

func limitCallerHolds(h *High) {
	h.Lock()
	bindsHoldingNothing()
	h.Unlock()
}

// A slot called inside a literal, and through a phi.
func callInLiteral(cb func()) {
	func() { cb() }()
}

func callThroughPhi(cb, alt func(), c bool) {
	f := cb
	if c {
		f = alt
	}
	f()
}

func limitSlotShapes(h *High) {
	h.Lock()
	callInLiteral(acquireLow)
	callThroughPhi(acquireLow, acquireOther, true)
	h.Unlock()
}

// A field read and then passed on.
type passBox struct {
	cb func()
}

func (b *passBox) set(cb func()) { b.cb = cb }

func (b *passBox) run(h *High) {
	h.Lock()
	call(b.cb)
	h.Unlock()
}

func limitFieldPassedOn(b *passBox) {
	b.set(acquireLow)
}

// A literal called in place has no fact.
func limitLiteralHelper(h *High) {
	h.Lock()
	func(cb func()) { cb() }(acquireLow)
	h.Unlock()
}

// The field is called in a helper that holds nothing, whose caller holds the lock.
type bareBox struct {
	cb func()
}

func (b *bareBox) set(cb func()) { b.cb = cb }

func (b *bareBox) fireHelper() { b.cb() }

func (b *bareBox) fireOuter(h *High) {
	h.Lock()
	b.fireHelper()
	h.Unlock()
}

func limitHelperCaller(b *bareBox) {
	b.set(acquireLow)
}

// Reports: a field's record is one set for every instance.
type twinBox struct {
	cb func()
}

func (b *twinBox) set(cb func()) { b.cb = cb }

func (b *twinBox) fire(h *High) {
	h.Lock()
	b.cb()
	h.Unlock()
}

func limitTwoInstances(quiet, loud *twinBox) {
	quiet.set(acquireLow) // +lockorderfail=passed to
	loud.set(acquireOther)
}

// The class a forwarder holds is dropped by the bound function's own release.
func callWithMid(m *Mid, cb func(*Mid)) { cb(m) }

func (m *Mid) forwardsHolding(cb func(*Mid)) {
	m.Lock()
	callWithMid(m, cb)
	m.Unlock()
}

func limitForwarderRelease(m *Mid) {
	m.forwardsHolding((*Mid).relock)
}

// Reports: the binder's held set keeps what the bound function released.
func limitBinderHeldRelease(m *Mid) {
	m.Lock()
	call(m.relock) // +lockorderfail=passed to
	m.Unlock()
}
