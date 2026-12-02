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

// Package fresh is the corpus for objects under construction.
//
// The shapes here are taken from a real scheduler, because the point of the two annotations
// is that a constructor and the thing it hands its object to are usually two functions in
// two places, and neither of them can see the whole story on its own.
package fresh

import (
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/tigerquoll/checklocks/test/crosspkg"
)

// classLock is a lock that carries something of its own, so that a constructor has a reason
// to call a method ON THE LOCK. That call passes a pointer to the lock field, not to the
// object holding it, which is what keeps the object unpublished across it.
//
// +checklockslocktype
type classLock struct {
	mu    sync.Mutex
	class int
}

func (l *classLock) Lock()   { l.mu.Lock() }
func (l *classLock) Unlock() { l.mu.Unlock() }

// setClass writes the lock's own field, and does not let the lock escape.
func (l *classLock) setClass(c int) { l.class = c }

// Queue is the object under construction.
type Queue struct {
	lock classLock

	// +checklocks:lock
	name string

	// +checklocks:lock
	managed bool

	// +checklocks:lock
	children map[string]*Queue

	// +checklocks:lock
	template string
}

// registry is somewhere published objects can be reached from.
var (
	registryLock sync.Mutex
	// +checklocks:registryLock
	registry = map[string]*Queue{}
)

// --- a constructor that keeps its promise -----------------------------------------------

// newQueue is the shape every constructor in the code base has: allocate, register the lock
// class, write the fields, hand it back. None of the writes hold the lock, and none of them
// need to: nothing else can reach the queue yet.
//
// +checklocksreturnsfresh
func newQueue(name string) *Queue {
	q := &Queue{children: make(map[string]*Queue)}
	q.lock.setClass(1)
	q.name = name
	q.managed = true
	return q
}

// The result of a constructor that declares it is fresh is fresh in its caller too, which is
// what the parameter-first design could not express: the object never was an allocation
// here, it arrived from somewhere else.
func buildOne(name string) *Queue {
	q := newQueue(name)
	q.template = "from the caller"
	return q
}

// An object that was not allocated here and did not come from such a constructor is not
// fresh, and its guards apply as usual.
func writeToSomeoneElses(q *Queue) {
	q.name = "no" // +checklocksfail=invalid field access
}

// --- the constructor's promise is checked -------------------------------------------------

// A function that returns something it did not allocate does not return a fresh object,
// whatever it says.
//
// +checklocksreturnsfresh
func passThrough(q *Queue) *Queue {
	return q // +checklocksfail=returns an object that is not fresh
}

// Nor does one that publishes the object before handing it over.
//
// +checklocksreturnsfresh
func newAndRegister(name string) *Queue {
	q := newQueue(name)
	registryLock.Lock()
	registry[name] = q
	registryLock.Unlock()
	return q // +checklocksfail=returns an object that is not fresh
}

// --- freshness ends where the object is published -------------------------------------------

func publishThenWrite(name string) {
	q := newQueue(name)
	registryLock.Lock()
	registry[name] = q
	registryLock.Unlock()
	q.name = "too late" // +checklocksfail=invalid field access
}

func escapeIntoAGoroutine(name string) {
	q := newQueue(name)
	go func() {
		q.lock.Lock()
		q.name = "other goroutine"
		q.lock.Unlock()
	}()
	q.managed = false // +checklocksfail=invalid field access
}

func escapeIntoAChannel(name string, ch chan *Queue) {
	q := newQueue(name)
	ch <- q
	q.managed = false // +checklocksfail=invalid field access
}

// Taking the object's own lock does not publish it: the call is given the address of the
// lock, and there is no way from a field back to what contains it. Every constructor does
// this, so a rule that ended freshness here would leave nothing to elide.
func lockingDoesNotPublish(name string) {
	q := newQueue(name)
	q.lock.Lock()
	q.name = "still mine"
	q.lock.Unlock()
	q.managed = true
}

// --- a parameter that must arrive unpublished ------------------------------------------------

// addChild is the second half: the caller promises the child is unpublished, and this reads
// and writes it without its lock on the strength of that.
//
// The insert publishes the child into a map this function holds the lock of, so nothing can
// traverse to it for the rest of the critical section, and the reads below it are as safe as
// the ones above.
//
// +checklocksfresh:child
func (q *Queue) addChild(child *Queue) {
	q.lock.Lock()
	defer q.lock.Unlock()
	q.children[child.name] = child
	if !child.managed {
		child.template = q.template
	}
}

// A fresh object may be passed to such a parameter.
func buildAndAdd(parent *Queue, name string) {
	child := newQueue(name)
	parent.addChild(child)
}

// And a fresh parameter may be passed on to another one: the promise chains.
//
// +checklocksfresh:child
func addToBoth(a, b *Queue, child *Queue) {
	a.addChild(child)
}

// --- the call site is where a broken promise is caught -----------------------------------------

func publishThenAdd(parent *Queue, name string) {
	child := newQueue(name)
	registryLock.Lock()
	registry[name] = child
	registryLock.Unlock()
	parent.addChild(child) // +checklocksfail=requires an unpublished object
}

func addSomeoneElses(parent *Queue, child *Queue) {
	parent.addChild(child) // +checklocksfail=requires an unpublished object
}

// +checklocksignore
func addUnderIgnore(parent *Queue, child *Queue) {
	parent.addChild(child)
}

// +checklocksignore
func addDeferredUnderIgnore(parent *Queue, child *Queue) {
	defer parent.addChild(child)
}

// +checklocksignore
func addInPlaceUnderIgnore(parent *Queue, child *Queue) {
	func() {
		parent.addChild(child)
	}()
}

func addDeferredForced(parent *Queue, child *Queue) {
	defer parent.addChild(child) // +checklocksforce
}

func addForced(parent *Queue, child *Queue) {
	parent.addChild(child) // +checklocksforce
}

// +checklocksfresh:child
// +checklocksignore
func (q *Queue) addChildUnchecked(child *Queue) {}

func addToIgnoringCallee(parent *Queue, child *Queue) {
	parent.addChildUnchecked(child)
}

// --- what the callee does to it carries back to the caller ---------------------------------------

// addChild puts the child in a map and then releases the lock, so by the time it returns the
// child is reachable. What the caller does next is not construction any more, and this is the
// asymmetry the protected publication rule turns on: safe inside that critical section, not
// safe after it.
func addThenWrite(parent *Queue, name string) {
	child := newQueue(name)
	parent.addChild(child)
	child.managed = true // +checklocksfail=invalid field access
}

// A callee that does NOT publish leaves the object fresh. It locks, which is what an
// ordinary method does, and locking is not publishing.
func describe(q *Queue) int {
	q.lock.Lock()
	defer q.lock.Unlock()
	return len(q.name)
}

func buildDescribeWrite(name string) {
	q := newQueue(name)
	_ = describe(q)
	q.managed = true
}

// --- a method of a generic type is consulted on its declaration ---------------------------------

// plainHelper does not publish what it is given; a callee with no fact is assumed to.
type plainHelper struct{ n int }

func (h *plainHelper) use(q *Queue) int {
	q.lock.Lock()
	defer q.lock.Unlock()
	return len(q.name)
}

// +checklocksfresh:q
func (h *plainHelper) take(q *Queue) { q.template = "taken" }

// +checklocksreturnsfresh
func (h *plainHelper) make() *Queue { return &Queue{} }

type genHelper[T any] struct{ n T }

func (h *genHelper[T]) use(q *Queue) int {
	q.lock.Lock()
	defer q.lock.Unlock()
	return len(q.name)
}

// +checklocksfresh:q
func (h *genHelper[T]) take(q *Queue) { q.template = "taken" }

// +checklocksreturnsfresh
func (h *genHelper[T]) make() *Queue { return &Queue{} }

func plainUseThenWrite(h *plainHelper, name string) {
	q := newQueue(name)
	_ = h.use(q)
	q.managed = true
}

func genUseThenWrite(h *genHelper[int], name string) {
	q := newQueue(name)
	_ = h.use(q)
	q.managed = true
}

func plainTakePublished(h *plainHelper, name string) {
	q := newQueue(name)
	registryLock.Lock()
	registry[name] = q
	registryLock.Unlock()
	h.take(q) // +checklocksfail=requires an unpublished object
}

func genTakePublished(h *genHelper[int], name string) {
	q := newQueue(name)
	registryLock.Lock()
	registry[name] = q
	registryLock.Unlock()
	h.take(q) // +checklocksfail=requires an unpublished object
}

func plainMakeThenWrite(h *plainHelper) {
	q := h.make()
	q.managed = true
}

func genMakeThenWrite(h *genHelper[int]) {
	q := h.make()
	q.managed = true
}

// --- a lock precondition is elided only for the object's own locks ----------------------------

// shared is an object a constructor can be handed and keep.
type shared struct {
	mu sync.Mutex
}

type holder struct {
	a *shared
}

// +checklocksreturnsfresh
func newHolder(a *shared) *holder { return &holder{a: a} }

// +checklocksreturnsfresh
func newHolderOwn() *holder { return &holder{a: &shared{}} }

// +checklocks:x.a.mu
func useShared(x *holder) {}

// +checklocks:x.a.mu
func (x *holder) useShared() {}

// +checklocks:q.lock
func touchLock(q *Queue) {}

var sinkLock *classLock

func storedSharedLock(s *shared) {
	x := newHolder(s)
	useShared(x) // +checklocksfail=must hold x.a.mu
}

func storedSharedLockMethod(s *shared) {
	x := newHolder(s)
	x.useShared() // +checklocksfail=must hold x.a.mu
}

// +checklocksfresh:x
func storedSharedLockFreshParam(x *holder) {
	useShared(x) // +checklocksfail=must hold x.a.mu
}

func ownLockPublished(name string) {
	q := newQueue(name)
	sinkLock = &q.lock
	touchLock(q) // +checklocksfail=must hold q.lock
}

func ownedPointerLock() {
	x := newHolderOwn()
	useShared(x) // +checklocksfail=must hold x.a.mu
}

func ownLockElided(name string) {
	q := newQueue(name)
	touchLock(q)
}

// --- an escape and a fresh root name the same field -------------------------------------------

var (
	sinkInt  *int
	sinkMu   *sync.Mutex
	sinkC2In *c2In
)

type c1In struct{ a, x int }

type c1Out struct {
	n  int
	mu sync.Mutex
	in c1In
}

// +checklocksreturnsfresh
func newC1() *c1Out { return &c1Out{} }

// +checklocks:o.mu
func needC1(o *c1Out) {}

// The escape is of in.x, which publishes the object.
func innerEscapeOtherField() {
	o := newC1()
	sinkInt = &o.in.x
	needC1(o) // +checklocksfail=must hold
}

type c2In struct{ mu sync.Mutex }

type c2Out struct {
	n, m int
	in   c2In
}

// +checklocksreturnsfresh
func newC2() *c2Out { return &c2Out{} }

// +checklocks:o.in.mu
func needC2(o *c2Out) {}

func nestedLockPublished() {
	o := newC2()
	sinkMu = &o.in.mu
	needC2(o) // +checklocksfail=must hold o.in.mu
}

type c3Emb struct{ mu sync.Mutex }

type c3Out struct {
	n, m int
	c3Emb
}

// +checklocksreturnsfresh
func newC3() *c3Out { return &c3Out{} }

// +checklocks:e.mu
func needC3(e *c3Out) {}

func embeddedLockPublished() {
	e := newC3()
	sinkMu = &e.mu
	needC3(e) // +checklocksfail=must hold e.mu
}

type c4In struct{ p *shared }

type c4Out struct{ in c4In }

// +checklocksreturnsfresh
func newC4(p *shared) *c4Out { return &c4Out{in: c4In{p: p}} }

// +checklocks:x.in.p.mu
func needC4(x *c4Out) {}

func pointerBehindValueField(s *shared) {
	x := newC4(s)
	needC4(x) // +checklocksfail=must hold x.in.p.mu
}

func nestedValueFieldPublished() {
	o := newC2()
	sinkC2In = &o.in
	needC2(o) // +checklocksfail=must hold o.in.mu
}

func nestedValueFieldElided() {
	o := newC2()
	needC2(o)
}

type nInner struct {
	mu sync.Mutex
	a  int
	// +checklocks:mu
	g int
}

type nOuter struct {
	in     nInner
	k1, k2 int
}

// +checklocksreturnsfresh
func newN() *nOuter { return &nOuter{} }

func innerGuardedPublished() {
	x := newN()
	sinkInt = &x.in.g
	x.in.g = 1 // +checklocksfail=invalid field access
}

type tLeaf struct {
	y  int
	mu sync.Mutex
	// +checklocks:mu
	z int
}

type tMid struct {
	n int
	b tLeaf
}

type tOuter struct{ a tMid }

// +checklocksreturnsfresh
func newT() *tOuter { return &tOuter{} }

func twoLevelsPublished() {
	x := newT()
	sinkInt = &x.a.b.z
	x.a.b.z = 1 // +checklocksfail=invalid field access
}

func storeNG(p *nOuter) { sinkInt = &p.in.g } // +checklocksfail=invalid field access

func helperPublishesInnerGuarded() {
	x := newN()
	storeNG(x)
	x.in.g = 1 // +checklocksfail=invalid field access
}

func storeMu(p *nOuter) { sinkMu = &p.in.mu }

func helperPublishesInnerLock() {
	x := newN()
	storeMu(x)
	x.in.g = 1 // +checklocksfail=invalid field access
}

// --- an escape from a parameter with no fields publishes it -----------------------------------

type aIn struct{ n int }

type aElem struct{ in aIn }

var sinkAIn *aIn

type arrHolder struct {
	mu sync.Mutex
	// +checklocks:mu
	arr [2]aElem
}

// +checklocksreturnsfresh
func newArrHolder() *arrHolder { return &arrHolder{} }

func pubArr(a *[2]aElem) { sinkAIn = &a[0].in }

func arrayElementPublished() {
	x := newArrHolder()
	pubArr(&x.arr)
	x.arr[0].in.n = 1 // +checklocksfail=invalid field access
}

func pubSlice(s []aElem) { sinkAIn = &s[0].in }

// +checklocksreturnsfresh
// +checklocksfresh:s
func passOn(s []aElem) []aElem {
	pubSlice(s)
	return s // +checklocksfail=returns an object that is not fresh
}

// --- publishing one field of a nested struct counts for the whole struct field ----------------

type pOuter struct {
	k1 int
	in nInner
}

// +checklocksreturnsfresh
func newP() *pOuter { return &pOuter{} }

type pEmbOuter struct {
	k1 int
	nInner
}

// +checklocksreturnsfresh
func newPE() *pEmbOuter { return &pEmbOuter{} }

func nestedSiblingEscape() {
	x := newP()
	sinkMu = &x.in.mu
	x.in.g = 1 // +checklocksfail=invalid field access
}

func embeddedSiblingEscape() {
	x := newPE()
	sinkMu = &x.mu
	x.g = 1 // +checklocksfail=invalid field access
}

// --- a contract site sees a guarded field that has already escaped ----------------------------

var (
	sinkGIn   *gIn
	sinkGIn3  *[2]gIn
	sinkGInP  **gIn
	sinkGLk   *gLk
	globalGC  *gC
	globalGT  *gT
	sinkMuAny *sync.Mutex
)

type gT struct {
	mu sync.Mutex
	v  int // +checklocks:mu
}

type gC struct {
	mu  sync.Mutex
	one *gT // +checklocks:mu
}

// +checklocksreturnsfresh
func newGT() *gT { return &gT{} }

// +checklocksreturnsfresh
func newGC() *gC { return &gC{} }

// +checklocks:c.mu
func bump(c *gC) { c.one = nil }

// +checklocks:t.mu
func setLocked(t *gT) { t.v = 9 }

// +checklocksfresh:q
func setV(q *gT) { q.v = 1 }

type gIn struct {
	mu sync.Mutex
	g  int // +checklocks:mu
}

type gOut struct {
	k  int
	in gIn
}

// +checklocksreturnsfresh
func newGOut() *gOut { return &gOut{} }

func storeIn(p *gOut) { sinkGIn = &p.in }

func helperWholeNested() {
	x := newGOut()
	storeIn(x)
	x.in.g = 1 // +checklocksfail=invalid field access
}

func inlineWholeNested() {
	x := newGOut()
	sinkGIn = &x.in
	x.in.g = 1 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newOutLeakIn() *gOut { x := &gOut{}; storeIn(x); return x } // +checklocksfail=returns an object that is not fresh

// +checklocksreturnsfresh
func newOutLeakInInline() *gOut { x := &gOut{}; sinkGIn = &x.in; return x } // +checklocksfail=returns an object that is not fresh

type gOut3 struct{ in [2]gIn }

// +checklocksreturnsfresh
func newGOut3() *gOut3 { return &gOut3{} }

func storeIn3(p *gOut3) { sinkGIn3 = &p.in }

// +checklocksfresh:p
func takeGOut3(p *gOut3) {}

func helperNestedArray() {
	x := newGOut3()
	storeIn3(x)
	takeGOut3(x)  // +checklocksfail=requires an unpublished object
	x.in[0].g = 1 // +checklocksfail=invalid field access
}

type gOut4 struct {
	mu sync.Mutex
	k  int // +checklocks:mu
	in *gIn
}

// +checklocksreturnsfresh
func newGOut4() *gOut4 { return &gOut4{} }

func storeIn4(p *gOut4) { sinkGInP = &p.in }

func helperPointerField() {
	x := newGOut4()
	storeIn4(x)
	x.k = 1 // +checklocksfail=invalid field access
}

func g5() {
	t := newGT()
	p := &t.v
	go func() { *p = 2 }()
	setV(t) // +checklocksfail=requires an unpublished object
}

func g5L() {
	t := newGT()
	p := &t.v
	go func() { *p = 2 }()
	setLocked(t) // +checklocksfail=must hold t.mu
}

// +checklocksreturnsfresh
func newLeaky() *gT {
	t := &gT{}
	p := &t.v
	go func() { *p = 2 }()
	return t // +checklocksfail=returns an object that is not fresh
}

func g3() { c := newGC(); defer bump(c) }

func g3b() { t := newGT(); defer setV(t) }

func g3c() { c := newGC(); defer bump(c); globalGC = c } // +checklocksfail=must hold c.mu

func g3d() { t := newGT(); defer setV(t); globalGT = t } // +checklocksfail=requires an unpublished object

func g3e() { t := newGT(); defer setLocked(t); sinkMuAny = &t.mu } // +checklocksfail=must hold t.mu

func g3loop(n int) {
	for i := 0; i < n; i++ {
		c := newGC()
		defer bump(c)
	}
}

type gOut2 struct {
	mu sync.Mutex
	v  int // +checklocks:mu
	in gIn
}

// +checklocksreturnsfresh
func newGOut2() *gOut2 { return &gOut2{} }

// +checklocks:p.mu
func needInMu(p *gIn) {}

func interiorArgument() {
	x := newGOut2()
	p := &x.v
	go func() { *p = 2 }()
	needInMu(&x.in) // +checklocksfail=must hold
}

// +checklockslocktype
type gLk struct {
	mu sync.Mutex
	n  int // +checklocks:mu
}

type gQ struct {
	lock gLk
	name string // +checklocks:lock
}

// +checklocksreturnsfresh
func newGQ() *gQ { return &gQ{} }

func storeLock(q *gQ) { sinkGLk = &q.lock }

func lockTypeNotDescended() {
	q := newGQ()
	storeLock(q)
	q.name = "y" // +checklocksfail=invalid field access
}

// +checklocksfresh:q
func takeGQ(q *gQ) {}

func lockTakenThenTake() {
	q := &gQ{}
	_ = fmt.Sprintf("%p", &q.lock)
	takeGQ(q) // +checklocksfail=requires an unpublished object
}

// --- a fresh object handed to a parent, a returned parameter or a goroutine is published -----

type gMC struct {
	mu   sync.Mutex
	kids map[int]*gT // +checklocks:mu
}

func pub() {
	c := newGC()
	t := newGT()
	c.mu.Lock()
	c.one = t
	c.mu.Unlock()
	globalGC = c
	t.v = 1 // +checklocksfail=invalid field access
}

// +checklocksfresh:c
func fillFresh(c *gC) {
	t := newGT()
	c.mu.Lock()
	c.one = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newRegChild(c *gC) *gT {
	t := &gT{}
	c.mu.Lock()
	c.one = t
	c.mu.Unlock()
	return t // +checklocksfail=returns an object that is not fresh
}

// +checklocksreturnsfresh
func newRegChildMap(c *gMC) *gT {
	t := &gT{}
	c.mu.Lock()
	c.kids[1] = t
	c.mu.Unlock()
	return t // +checklocksfail=returns an object that is not fresh
}

func addUnderLock(c *gC) {
	t := newGT()
	c.mu.Lock()
	c.one = t
	t.v = 1
	c.mu.Unlock()
}

func id(t *gT) *gT { return t }

func idPub() {
	t := newGT()
	globalGT = id(t)
	t.v = 1 // +checklocksfail=invalid field access
}

func goAfterPub() {
	t := newGT()
	globalGT = t
	go setV(t) // +checklocksfail=requires an unpublished object
}

func goThenPub() {
	t := newGT()
	go setV(t) // +checklocksfail=requires an unpublished object
	globalGT = t
}

func goThenReturn() *gT {
	t := newGT()
	go setV(t) // +checklocksfail=requires an unpublished object
	return t
}

func goLoop(n int) {
	for i := 0; i < n; i++ {
		t := newGT()
		go setV(t)
	}
}

func goFresh() {
	t := newGT()
	go setV(t)
}

func goBranch(b bool) {
	t := newGT()
	if b {
		globalGT = t
		return
	}
	go setV(t)
}

func goForced() {
	t := newGT()
	globalGT = t
	go setV(t) // +checklocksforce
}

// +checklocksignore
func goIgnored() {
	t := newGT()
	globalGT = t
	go setV(t)
}

// +checklocksreturnsfresh
// +checklocksfresh:t
func (t *gT) with() *gT { return t }

func withLoop(n int) {
	for i := 0; i < n; i++ {
		t := newGT()
		t = t.with()
		t.v = 3
	}
}

func pubLoop(n int) {
	for i := 0; i < n; i++ {
		t := newGT()
		t.v = 1
		globalGT = t
	}
}

func innerGo(n int) {
	for i := 0; i < n; i++ {
		t := newGT()
		for j := 0; j < n; j++ {
			go setV(t) // +checklocksfail=requires an unpublished object
		}
	}
}

func outerRoot(n int) {
	t := newGT()
	for i := 0; i < n; i++ {
		t.v = 1 // +checklocksfail=invalid field access
		globalGT = t
	}
}

func innerDefer(n int) {
	c := newGC()
	for i := 0; i < n; i++ {
		defer bump(c) // +checklocksfail=must hold c.mu
	}
}

func samePassPub(n int) {
	for i := 0; i < n; i++ {
		t := newGT()
		globalGT = t
		t.v = 1 // +checklocksfail=invalid field access
	}
}

func samePassGo(n int) {
	for i := 0; i < n; i++ {
		t := newGT()
		go setV(t) // +checklocksfail=requires an unpublished object
		globalGT = t
	}
}

func prevPassOther(n int, p *gT) {
	for i := 0; i < n; i++ {
		globalGT = p
		t := newGT()
		t.v = 1
		p = t
	}
}

func breakBeforePub(n int, c bool) {
	for i := 0; i < n; i++ {
		t := newGT()
		if c {
			break
		}
		t.v = 1
		globalGT = t
	}
}

// --- a constructor's comparisons, nil results and error results do not count against it ---

var (
	globalErr error
	globalGOI *gOI
)

func cmpNil() {
	t := newGT()
	if t == nil {
		return
	}
	t.v = 1
}

func cmpOther() {
	t := newGT()
	if t != globalGT {
		t.v = 1
	}
}

func cmpThenPub() {
	t := newGT()
	if t != nil {
		globalGT = t
	}
	t.v = 1 // +checklocksfail=invalid field access
}

func cmpParam(t *gT) bool { return t == globalGT }

func cmpParamCaller() {
	t := newGT()
	cmpParam(t)
	t.v = 1
}

// +checklocksreturnsfresh
func newNilRes(b bool) *gT {
	if b {
		return nil
	}
	return &gT{}
}

// +checklocksreturnsfresh
func newE() (*gT, error) { return &gT{}, nil }

func mayFail() error { return nil }

// +checklocksreturnsfresh
func newEN() (*gT, error) {
	if err := mayFail(); err != nil {
		return nil, err
	}
	return &gT{}, nil
}

// +checklocksreturnsfresh
func newNamed() (t *gT, err error) {
	t = &gT{}
	return
}

func useE() {
	t, err := newE()
	if err != nil {
		return
	}
	t.v = 1
}

// +checklocksreturnsfresh
func newOK() (*gT, bool) { return &gT{}, true }

func useOK() {
	t, ok := newOK()
	if ok {
		t.v = 1
	}
}

func prevPassOther2() {
	var p *gT
	for {
		globalGT = p
		t := newGT()
		t.v = 1
		p = t
	}
}

// +checklocksreturnsfresh
func newBad() (*gT, error) {
	t := &gT{}
	return t, fmt.Errorf("%p", t) // +checklocksfail=returns an object that is not fresh
}

type eT struct {
	mu sync.Mutex
	v  int // +checklocks:mu
}

func (*eT) Error() string { return "e" }

// +checklocksreturnsfresh
func newSelfErr() (*eT, error) {
	e := &eT{}
	return e, e // +checklocksfail=returns an object that is not fresh
}

func useEPub() {
	t, _ := newE()
	globalGT = t
	t.v = 1 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newErr1() error {
	return globalErr // +checklocksfail=returns an object that is not fresh
}

// +checklocksfresh:e
func takesFreshErr(e error) {}

func errNotFresh() {
	_, err := newE()
	takesFreshErr(err) // +checklocksfail=requires an unpublished object
}

// +checklocksreturnsfresh
func newPair() (*gT, *gT) {
	t := &gT{}
	return t, t
}

func pairPub() {
	a, b := newPair()
	globalGT = a
	b.v = 1 // +checklocksfail=invalid field access
}

type gOI struct {
	k  int
	in gIn
}

// +checklocksreturnsfresh
func newOutIn() (*gOI, *gIn) {
	o := &gOI{}
	return o, &o.in
}

func outInPub() {
	o, in := newOutIn()
	globalGOI = o
	in.g = 1 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newPhi(b bool) *gT {
	var t *gT
	if b {
		t = &gT{}
	}
	return t // +checklocksfail=returns an object that is not fresh
}

// +checklocksreturnsfresh
func newGCE() (*gC, error) { return &gC{}, nil }

func regE() {
	c, _ := newGCE()
	t := newGT()
	c.mu.Lock()
	c.one = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// --- a constructor's results stay one object at every field ---

var (
	globalUPtr unsafe.Pointer
	globalUInt uintptr
)

type gOM struct {
	in gIn
	k  int
}

// +checklocksreturnsfresh
func newOM() (*gOM, *gIn) {
	o := &gOM{}
	return o, &o.in
}

func omPub() {
	o, in := newOM()
	sinkGIn = &o.in
	in.g = 1 // +checklocksfail=invalid field access
}

func omPubRev() {
	o, in := newOM()
	sinkInt = &in.g
	o.in.g = 1 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newMO() (*gIn, *gOM) {
	o := &gOM{}
	return &o.in, o
}

func omSwap() {
	in, o := newMO()
	sinkGIn = &o.in
	in.g = 1 // +checklocksfail=invalid field access
}

// +checklocksfresh:p
func takesFreshIn(p *gIn) {}

func inContract() {
	o, in := newOM()
	sinkInt = &in.g
	takesFreshIn(&o.in) // +checklocksfail=requires an unpublished object
}

// +checklocksreturnsfresh
func newTwoOM() (*gT, *gOM) { return &gT{}, &gOM{} }

func twoOM() {
	t, o := newTwoOM()
	sinkGIn = &o.in
	t.v = 1 // +checklocksfail=invalid field access
}

func eMuOK() {
	t, _ := newE()
	sinkMuAny = &t.mu
	t.v = 1 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newTU() (*gT, unsafe.Pointer) {
	t := &gT{}
	return t, unsafe.Pointer(t) // +checklocksfail=returns its fresh object through a result that is not checked
}

// +checklocksreturnsfresh
func newTUint() (*gT, uintptr) {
	t := &gT{}
	return t, uintptr(unsafe.Pointer(t)) // +checklocksfail=returns its fresh object through a result that is not checked
}

// +checklocksreturnsfresh
func newTU64() (*gT, uint64) {
	t := &gT{}
	return t, uint64(uintptr(unsafe.Pointer(t))) // +checklocksfail=returns its fresh object through a result that is not checked
}

func tuPub() {
	t, u := newTU()
	globalUPtr = u
	t.v = 1
}

func tuUint() {
	t, u := newTUint()
	globalUInt = u
	t.v = 1
}

func tuQuiet() {
	t, _ := newTU()
	t.v = 1
}

// +checklocksreturnsfresh
// +checklocksfresh:p
func passThru2(p *gT) (*gT, error) {
	return p, nil // +checklocksfail=returns an object that is not fresh
}

// +checklocksreturnsfresh
// +checklocksfresh:p
func newP3(p *gT) (*gT, *gT) {
	return &gT{}, p // +checklocksfail=returns an object that is not fresh
}

// +checklocksreturnsfresh
// +checklocksfresh:p
func keepP(p *gT) (*gT, error) {
	p.v = 1
	return &gT{}, nil
}

// +checklocksreturnsfresh
// +checklocksfresh:p
func inField(p *gOM) (*gIn, error) {
	return &p.in, nil // +checklocksfail=returns an object that is not fresh
}

type gA struct {
	mu  sync.Mutex
	arr [2]int // +checklocks:mu
}

// +checklocksreturnsfresh
func newIA() (*gA, uintptr) {
	a := &gA{}
	return a, uintptr(unsafe.Pointer(&a.arr[0])) // +checklocksfail=returns its fresh object through a result that is not checked
}

// +checklocksreturnsfresh
func newIAP() (*gA, unsafe.Pointer) {
	a := &gA{}
	return a, unsafe.Pointer(&a.arr[0]) // +checklocksfail=returns its fresh object through a result that is not checked
}

// --- a local object is checked once it is published -------------------------------------------

type t4E struct {
	mu sync.Mutex
	x  int // +checklocks:mu
}

type t4AE struct {
	arr [2]t4E
}

type t4In struct {
	in t4E
}

type t4Slot struct {
	mu sync.Mutex
	p  *gT // +checklocks:mu
}

type t4AC struct {
	arr [2]t4Slot
}

var (
	globalT4AC *t4AC
	sinkT4E    *t4E
)

func useGT(t *gT) { _ = t }

func sinkAny(v any) { _ = v }

func quietGT(t *gT) { _ = t }

// +checklocksreturnsfresh
func newT4AE() *t4AE { return &t4AE{} }

func pubThen() {
	t := &gT{}
	globalGT = t
	t.v = 1 // +checklocksfail=invalid field access
}

func goThen() {
	t := &gT{}
	go useGT(t)
	t.v = 1 // +checklocksfail=invalid field access
}

func anyThen() {
	t := &gT{}
	sinkAny(t)
	t.v = 1 // +checklocksfail=invalid field access
}

func arrPub() {
	a := &t4AE{}
	sinkAny(a)
	a.arr[1].x = 1 // +checklocksfail=invalid field access
}

func arrPubIdx(i int) {
	a := &t4AE{}
	sinkAny(a)
	a.arr[i].x = 1 // +checklocksfail=invalid field access
}

func elemAddrPub() {
	a := &t4AE{}
	sinkT4E = &a.arr[0]
	a.arr[0].x = 1 // +checklocksfail=invalid field access
}

func arrElemStore() {
	t := newGT()
	c := &t4AC{}
	sl := &c.arr[0]
	sl.mu.Lock()
	sl.p = t
	sl.mu.Unlock()
	globalT4AC = c
	t.v = 1 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
// +checklocksfresh:s
func leakS(s []t4E) (*t4AE, unsafe.Pointer) {
	return &t4AE{}, unsafe.Pointer(&s[1]) // +checklocksfail=returns its fresh object through a result that is not checked
}

func accessBeforePub() {
	t := &gT{}
	t.v = 1
	globalGT = t
}

func calleeNoPub() {
	t := &gT{}
	quietGT(t)
	t.v = 1
}

func arrLocal() {
	a := &t4AE{}
	a.arr[1].x = 1
}

func arrVar() {
	var arr [2]t4E
	arr[0].x = 1
}

func ctorArrElem() {
	a := newT4AE()
	a.arr[0].x = 1
}

func loopPub(n int) {
	for i := 0; i < n; i++ {
		t := &gT{}
		t.v = 1
		globalGT = t
	}
}

func lockedAfterPub() {
	t := &gT{}
	globalGT = t
	t.mu.Lock()
	t.v = 1
	t.mu.Unlock()
}

func arrLockedAfterPub() {
	a := &t4AE{}
	sinkAny(a)
	e := &a.arr[1]
	e.mu.Lock()
	e.x = 1
	e.mu.Unlock()
}

// +checklocksreturnsfresh
func retElem() *t4E {
	a := &t4AE{}
	return &a.arr[0]
}

// +checklocksreturnsfresh
func retIn() *t4E {
	a := &t4In{}
	return &a.in
}

// +checklocksfresh:e
func takeEFn(e *t4E) { e.x = 1 }

func takeE() {
	a := &t4AE{}
	takeEFn(&a.arr[0])
}

func takeIn() {
	a := &t4In{}
	takeEFn(&a.in)
}

// +checklocks:e.mu
func lockedEFn(e *t4E) { e.x = 1 }

func lockedE() {
	a := &t4AE{}
	lockedEFn(&a.arr[0])
}

func lockedIn() {
	a := &t4In{}
	lockedEFn(&a.in)
}

func tpLocal[P ~*[2]t4E]() {
	var a [2]t4E
	p := P(&a)
	p[0].x = 1
}

func tpPub[P ~*[2]t4E]() {
	var a [2]t4E
	p := P(&a)
	sinkAny(p)
	p[0].x = 1 // +checklocksfail=invalid field access
}

func tpUse() {
	tpLocal[*[2]t4E]()
	tpPub[*[2]t4E]()
}

type sC struct{ slots []t4Slot }

type pC struct{ s *t4Slot }

type t4Link struct {
	mu   sync.Mutex
	next *t4Link
	p    *gT // +checklocks:mu
}

type srv struct {
	mu sync.Mutex
	p  *gT // +checklocks:mu
}

func (s *srv) run() {}

var (
	globalSC    *sC
	globalSlots []t4Slot
	globalPC    *pC
	globalSlot  *t4Slot
	globalSlot2 *t4Slot
	globalLink  *t4Link
)

func sliceSlot() {
	t := &gT{}
	c := &sC{slots: make([]t4Slot, 1)}
	sl := &c.slots[0]
	sl.mu.Lock()
	sl.p = t
	sl.mu.Unlock()
	globalSC = c
	t.v = 1 // +checklocksfail=invalid field access
}

func localMake() {
	t := &gT{}
	s := make([]t4Slot, 1)
	sl := &s[0]
	sl.mu.Lock()
	sl.p = t
	sl.mu.Unlock()
	globalSlots = s
	t.v = 1 // +checklocksfail=invalid field access
}

func loadSlot() {
	t := &gT{}
	c := &pC{s: &t4Slot{}}
	c.s.mu.Lock()
	c.s.p = t
	c.s.mu.Unlock()
	globalPC = c
	t.v = 1 // +checklocksfail=invalid field access
}

func phiCont(b bool) {
	t := &gT{}
	var c *t4Slot
	if b {
		c = &t4Slot{}
	} else {
		c = &t4Slot{}
	}
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	globalSlot = c
	t.v = 1 // +checklocksfail=invalid field access
}

func capFresh() {
	t := &gT{}
	c := &t4Slot{}
	f := func() { _ = c }
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	globalSlot = c
	f()
	t.v = 1 // +checklocksfail=invalid field access
}

func selfPhiFresh() {
	t := &gT{}
	c := &t4Link{}
	for c.next != nil {
		c = c.next
	}
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	globalLink = c
	t.v = 1 // +checklocksfail=invalid field access
}

// Vet cannot resolve the unexported guard of P, so the store is never checked and protects nothing.
func unavailGuard(h *crosspkg.BarSlot) {
	t := &crosspkg.PtrGuarded{}
	h.P = t
	t.Value = 1 // +checklocksfail=invalid field access
}

func pubContGlobal() {
	t := &gT{}
	globalSlot.mu.Lock()
	globalSlot.p = t
	globalSlot.mu.Unlock()
	t.v = 1
}

func pubContParam(c *t4Slot) {
	t := &gT{}
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	t.v = 1
}

// Reported: the container comes from a merge of values, which this rule does not trust.
func phiPub(b bool) {
	t := &gT{}
	var c *t4Slot
	if b {
		c = globalSlot
	} else {
		c = globalSlot2
	}
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a parameter captured by a closure, which this rule does not trust.
func capCont(c *t4Slot) {
	t := &gT{}
	f := func() { _ = c }
	c.mu.Lock()
	c.p = t
	t.v = 1 // +checklocksfail=invalid field access
	c.mu.Unlock()
	f()
}

// Reported: the container comes from a parameter captured by a closure, which this rule does not trust.
// +checklocksfresh:t
func (s *srv) add(t *gT) {
	go func() { s.run() }()
	s.mu.Lock()
	s.p = t
	s.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a merge of values, which this rule does not trust.
func selfPhi(c *t4Link) {
	t := &gT{}
	for c.next != nil {
		c = c.next
	}
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

type slotHolder struct{ c *t4Slot }

type worker struct{ srv *srv }

type slotReg struct {
	mu sync.Mutex
	m  map[int]*t4Slot // +checklocks:mu
}

var globalSlotMap map[int]*t4Slot

func (r *slotReg) get(id int) *t4Slot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.m[id]
}

func nonConstMake(n int) {
	t := &gT{}
	s := make([]t4Slot, n)
	sl := &s[0]
	sl.mu.Lock()
	sl.p = t
	sl.mu.Unlock()
	globalSlots = s
	t.v = 1 // +checklocksfail=invalid field access
}

func ptrSlice(n int) {
	t := &gT{}
	s := make([]*t4Slot, n)
	s[0] = &t4Slot{}
	sl := s[0]
	sl.mu.Lock()
	sl.p = t
	sl.mu.Unlock()
	globalSlot = s[0]
	t.v = 1 // +checklocksfail=invalid field access
}

func localMap() {
	t := &gT{}
	m := map[int]*t4Slot{0: {}}
	c := m[0]
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	globalSlotMap = m
	t.v = 1 // +checklocksfail=invalid field access
}

func closureCell() {
	t := &gT{}
	var c *t4Slot
	func() { c = &t4Slot{} }()
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	globalSlot = c
	t.v = 1 // +checklocksfail=invalid field access
}

type valueRecv struct{ s *t4Slot }

// Reported: the container comes from a loaded pointer field, which this rule does not trust.
func (v valueRecv) fill() {
	t := &gT{}
	v.s.mu.Lock()
	v.s.p = t
	v.s.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a loaded pointer field, which this rule does not trust.
func structParam(h slotHolder) {
	t := &gT{}
	hp := &h
	hp.c.mu.Lock()
	hp.c.p = t
	hp.c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a loaded pointer field, which this rule does not trust.
func backPtr(p *srv) {
	t := &gT{}
	w := &worker{srv: p}
	w.srv.mu.Lock()
	w.srv.p = t
	w.srv.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a loaded pointer field, which this rule does not trust.
func localHolder(p *t4Slot) {
	t := &gT{}
	h := slotHolder{c: p}
	h.c.mu.Lock()
	h.c.p = t
	h.c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a local variable, which this rule does not trust.
func localArrParam(p *t4Slot) {
	t := &gT{}
	var arr [2]*t4Slot
	arr[0] = p
	a := arr[0]
	a.mu.Lock()
	a.p = t
	a.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a range value, which this rule does not trust.
func rangeParamMap(m map[int]*t4Slot) {
	t := &gT{}
	for _, c := range m {
		c.mu.Lock()
		c.p = t
		t.v = 1 // +checklocksfail=invalid field access
		c.mu.Unlock()
	}
}

// Reported: the container comes from a call result, which this rule does not trust.
func getter(r *slotReg) {
	t := &gT{}
	c := r.get(0)
	c.mu.Lock()
	c.p = t
	t.v = 1 // +checklocksfail=invalid field access
	c.mu.Unlock()
}

func (s *srv) goStore() {
	go func() {
		t := &gT{}
		s.mu.Lock()
		s.p = t
		s.mu.Unlock()
		t.v = 1
	}()
}

type slotHolder2 struct{ c, d *t4Slot }

var globalPtrSlots []*t4Slot

func fillSlot(pp **t4Slot) bool { *pp = globalSlot; return true }

// Reported: the container comes from a merge of values, which this rule does not trust.
func nilFind(cs []*t4Slot) {
	t := &gT{}
	var c *t4Slot
	for _, x := range cs {
		if x != nil {
			c = x
			break
		}
	}
	if c == nil {
		return
	}
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a channel receive, which this rule does not trust.
func chanRecv(ch chan *t4Slot) {
	t := &gT{}
	c := <-ch
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a channel receive, which this rule does not trust.
func chanRange(ch chan *t4Slot) {
	for c := range ch {
		t := &gT{}
		c.mu.Lock()
		c.p = t
		c.mu.Unlock()
		t.v = 1 // +checklocksfail=invalid field access
	}
}

// Reported: the container comes from a select value, which this rule does not trust.
func selectRecv(ch, ch2 chan *t4Slot) {
	select {
	case c := <-ch:
		t := &gT{}
		c.mu.Lock()
		c.p = t
		c.mu.Unlock()
		t.v = 1 // +checklocksfail=invalid field access
	case c := <-ch2:
		t := &gT{}
		c.mu.Lock()
		c.p = t
		c.mu.Unlock()
		t.v = 1 // +checklocksfail=invalid field access
	}
}

// Reported: the container comes from a local variable, which this rule does not trust.
func outParam() {
	t := &gT{}
	var c *t4Slot
	if !fillSlot(&c) {
		return
	}
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a slice element, which this rule does not trust.
func sliceLit(a, b *t4Slot) {
	t := &gT{}
	for _, c := range []*t4Slot{a, b} {
		c.mu.Lock()
		c.p = t
		c.mu.Unlock()
	}
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a map lookup, which this rule does not trust.
func mapLit(a *t4Slot) {
	t := &gT{}
	m := map[string]*t4Slot{"a": a}
	c := m["a"]
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a range value, which this rule does not trust.
func rangeMapLit(a *t4Slot) {
	t := &gT{}
	for _, c := range map[string]*t4Slot{"a": a} {
		c.mu.Lock()
		c.p = t
		c.mu.Unlock()
	}
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a slice element, which this rule does not trust.
func slicedArr(a, b *t4Slot) {
	t := &gT{}
	arr := [2]*t4Slot{a, b}
	for _, c := range arr[:] {
		c.mu.Lock()
		c.p = t
		c.mu.Unlock()
	}
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a type assertion, which this rule does not trust.
func boxed(p *t4Slot) {
	t := &gT{}
	var x any = p
	c := x.(*t4Slot)
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a loaded pointer field, which this rule does not trust.
func holderLit(p *t4Slot) {
	t := &gT{}
	h := slotHolder2{c: p, d: &t4Slot{}}
	h.c.mu.Lock()
	h.c.p = t
	h.c.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a loaded pointer field, which this rule does not trust.
func partialLit(p, q *t4Slot) {
	t := &gT{}
	h := slotHolder2{c: p}
	h.d = q
	h.d.mu.Lock()
	h.d.p = t
	h.d.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// Reported: the container comes from a loaded pointer field, which this rule does not trust.
func fieldSlotShared(p *t4Slot) {
	t := &gT{}
	var h slotHolder2
	h.c = &t4Slot{}
	h.d = p
	h.d.mu.Lock()
	h.d.p = t
	h.d.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

func mixedPhi(b bool, p *t4Slot) {
	t := &gT{}
	var c *t4Slot
	if b {
		c = p
	} else {
		c = &t4Slot{}
	}
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	globalSlot = c
	t.v = 1 // +checklocksfail=invalid field access
}

func fieldSlot(p *t4Slot) {
	t := &gT{}
	var h slotHolder2
	h.c = &t4Slot{}
	h.d = p
	h.c.mu.Lock()
	h.c.p = t
	h.c.mu.Unlock()
	globalSlot = h.c
	t.v = 1 // +checklocksfail=invalid field access
}

func sliceElemFresh(p *t4Slot) {
	t := &gT{}
	s := []*t4Slot{p}
	s[0] = &t4Slot{}
	c := s[0]
	c.mu.Lock()
	c.p = t
	c.mu.Unlock()
	globalPtrSlots = s
	t.v = 1 // +checklocksfail=invalid field access
}

func nestedArrParam(h *t4AC) {
	t := &gT{}
	sl := &h.arr[0]
	sl.mu.Lock()
	sl.p = t
	sl.mu.Unlock()
	t.v = 1
}

// Reported: the container comes from a loaded pointer field, which this rule does not trust.
func loadedFieldParam(h *t4Link) {
	t := &gT{}
	h.next.mu.Lock()
	h.next.p = t
	h.next.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

var globalSlotVal t4Slot

func globalStructVar() {
	t := &gT{}
	globalSlotVal.mu.Lock()
	globalSlotVal.p = t
	globalSlotVal.mu.Unlock()
	t.v = 1
}

func capturedStructVar() {
	var c t4Slot
	func() {
		t := &gT{}
		c.mu.Lock()
		c.p = t
		c.mu.Unlock()
		t.v = 1
	}()
}

// Reported: the container comes from a slice element, which this rule does not trust.
func sliceElemParam(s []t4Slot) {
	t := &gT{}
	sl := &s[0]
	sl.mu.Lock()
	sl.p = t
	sl.mu.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

// --- a function that returns an object it built returns a fresh object -------------------------

type gT2 struct {
	mu sync.Mutex
	v  int // +checklocks:mu
}

type gBox[X any] struct {
	mu sync.Mutex
	v  X // +checklocks:mu
}

type drvMaker interface{ build() *gT }

type drvImpl struct{}

func (drvImpl) build() *gT { return &gT{} }

func newDrvT() *gT { return &gT{} }

func drvDirect() {
	t := newDrvT()
	t.v = 2
}

func newDrvChainAfter() *gT { return newDrvLater() }

func newDrvLater() *gT { return &gT{} }

func drvChainAfter() {
	t := newDrvChainAfter()
	t.v = 2
}

func newDrvChainBefore() *gT { return newDrvT() }

func drvChainBefore() {
	t := newDrvChainBefore()
	t.v = 2
}

func drvCross() {
	b := crosspkg.NewCrossBox()
	b.V = 2
}

func (t *gT) newSibling() *gT { return &gT{} }

func drvMethod() {
	a := &gT{}
	b := a.newSibling()
	b.v = 2
}

// The receiver stays unpublished across the call.
func drvRecvKept() {
	a := &gT{}
	_ = a.newSibling()
	a.v = 1
}

func newGBox[X any]() *gBox[X] { return &gBox[X]{} }

func drvGeneric() {
	b := newGBox[int]()
	b.v = 2
}

func newDrvPub() *gT {
	t := &gT{}
	globalGT = t
	return t
}

func notDrvPub() {
	t := newDrvPub()
	t.v = 2 // +checklocksfail=invalid field access
}

func newDrvGo() *gT {
	t := &gT{}
	p := &t.v
	go func() { *p = 2 }()
	return t
}

func notDrvGo() {
	t := newDrvGo()
	t.v = 2 // +checklocksfail=invalid field access
}

func pubGT(t *gT) { globalGT = t }

func newDrvDefer() *gT {
	t := &gT{}
	defer pubGT(t)
	return t
}

func notDrvDefer() {
	t := newDrvDefer()
	t.v = 2 // +checklocksfail=invalid field access
}

func newDrvGlobal() *gT { return globalGT }

func notDrvGlobal() {
	t := newDrvGlobal()
	t.v = 2 // +checklocksfail=invalid field access
}

func getGT() *gT { return globalGT }

func newDrvGetter() *gT { return getGT() }

func notDrvGetter() {
	t := newDrvGetter()
	t.v = 2 // +checklocksfail=invalid field access
}

func newDrvNil() *gT { return nil }

func notDrvNil() {
	t := newDrvNil()
	t.v = 2 // +checklocksfail=invalid field access
}

func newDrvRec(n int) *gT {
	if n == 0 {
		return &gT{}
	}
	return newDrvRec(n - 1)
}

func notDrvRec() {
	t := newDrvRec(1)
	t.v = 2 // +checklocksfail=invalid field access
}

func newDrvErr() (*gT, error) { return &gT{}, nil }

func notDrvErr() {
	t, _ := newDrvErr()
	t.v = 2 // +checklocksfail=invalid field access
}

func notDrvIface() {
	var m drvMaker = drvImpl{}
	t := m.build()
	t.v = 2 // +checklocksfail=invalid field access
}

func notDrvClosure() {
	f := func() *gT { return &gT{} }
	t := f()
	t.v = 2 // +checklocksfail=invalid field access
}

// +checklocksfresh:p
func keep(p *gT) *gT { return p }

func notDrvKeep() {
	y := &gT{}
	x := keep(y)
	globalGT = y
	x.v = 2 // +checklocksfail=invalid field access
}

// +checklocksfresh:p
func wrapWith(p *gT) *gT { return p.with() }

func notDrvWrapWith() {
	y := &gT{}
	x := wrapWith(y)
	globalGT = y
	x.v = 2 // +checklocksfail=invalid field access
}

func wrapWithBare(p *gT) *gT { return p.with() } // +checklocksfail=with requires an unpublished object for parameter 0

func notDrvWrapWithBare() {
	y := &gT{}
	x := wrapWithBare(y)
	globalGT = y
	x.v = 2 // +checklocksfail=invalid field access
}

// +checklocksfresh:p
func adopt(p *gT) *gT2 { return &gT2{} }

func drvAdopt() {
	a := adopt(globalGT) // +checklocksfail=requires an unpublished object
	a.v = 2
}

// +checklocksreturnsfresh
func newWrap() *gT { return newDrvT() }

func annotatedWrap() {
	t := newWrap()
	t.v = 2
}

// --- an object handed out as a key, a handle or a field address is published -------------------

var keyGlobal = map[*gT]bool{}

func newKeyDirect() *gT {
	t := &gT{}
	keyGlobal[t] = true
	return t
}

func keyDirect() {
	t := newKeyDirect()
	t.v = 2 // +checklocksfail=invalid field access
}

func addKey(t *gT) { keyGlobal[t] = true }

func newKeyHelper() *gT {
	t := &gT{}
	addKey(t)
	return t
}

func keyHelper() {
	t := newKeyHelper()
	t.v = 2 // +checklocksfail=invalid field access
}

func (t *gT) register() { keyGlobal[t] = true }

func newKeyRecv() *gT {
	t := &gT{}
	t.register()
	return t
}

func keyRecv() {
	t := newKeyRecv()
	t.v = 2 // +checklocksfail=invalid field access
}

type keyReg struct {
	mu sync.Mutex
	m  map[*gT]bool // +checklocks:mu
}

func newKeyGuarded(r *keyReg) *gT {
	r.mu.Lock()
	t := &gT{}
	r.m[t] = true
	r.mu.Unlock()
	return t
}

func keyGuarded(r *keyReg) {
	t := newKeyGuarded(r)
	t.v = 2 // +checklocksfail=invalid field access
}

func keyLocal() {
	m := map[*gT]bool{}
	t := &gT{}
	m[t] = true
	t.v = 2 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newKeyAnnotated() *gT {
	t := &gT{}
	keyGlobal[t] = true
	return t // +checklocksfail=returns an object that is not fresh
}

func stashPtr(p unsafe.Pointer) { globalGT = (*gT)(p) }

func newHdlPtr() *gT {
	t := &gT{}
	stashPtr(unsafe.Pointer(t))
	return t
}

func hdlPtr() {
	t := newHdlPtr()
	t.v = 2 // +checklocksfail=invalid field access
}

var hdlSinkUintptr uintptr

func stashUintptr(h uintptr) { hdlSinkUintptr = h }

func newHdlUintptr() *gT {
	t := &gT{}
	stashUintptr(uintptr(unsafe.Pointer(t)))
	return t
}

func hdlUintptr() {
	t := newHdlUintptr()
	t.v = 2 // +checklocksfail=invalid field access
}

var hdlSinkUint64 uint64

func stashUint64(h uint64) { hdlSinkUint64 = h }

func newHdlUint64() *gT {
	t := &gT{}
	stashUint64(uint64(uintptr(unsafe.Pointer(t))))
	return t
}

func hdlUint64() {
	t := newHdlUint64()
	t.v = 2 // +checklocksfail=invalid field access
}

type hdlName uintptr

var hdlSinkNamed hdlName

func stashNamed(h hdlName) { hdlSinkNamed = h }

func newHdlNamed() *gT {
	t := &gT{}
	stashNamed(hdlName(unsafe.Pointer(t)))
	return t
}

func hdlNamed() {
	t := newHdlNamed()
	t.v = 2 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newHdlAnnotated() *gT {
	t := &gT{}
	stashPtr(unsafe.Pointer(t))
	return t // +checklocksfail=returns an object that is not fresh
}

type keyInner struct {
	mu sync.Mutex
	v  int // +checklocks:mu
}

type keyOuter struct{ in keyInner }

var keyInnerSink *keyInner

func stashInner(p unsafe.Pointer) { keyInnerSink = (*keyInner)(p) }

func newKeyOuter() *keyOuter {
	o := &keyOuter{}
	stashInner(unsafe.Pointer(&o.in))
	return o
}

func keyOuterCaller() {
	o := newKeyOuter()
	o.in.v = 2 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func newKeyOuterAnnotated() *keyOuter {
	o := &keyOuter{}
	stashInner(unsafe.Pointer(&o.in))
	return o // +checklocksfail=returns an object that is not fresh
}

type keyFirst struct {
	head int
	mu   sync.Mutex
	v    int // +checklocks:mu
}

var keyFirstSink *keyFirst

func stashHead(p unsafe.Pointer) { keyFirstSink = (*keyFirst)(p) }

func newKeyFirst() *keyFirst {
	t := &keyFirst{}
	stashHead(unsafe.Pointer(&t.head))
	return t
}

func keyFirstCaller() {
	t := newKeyFirst()
	t.v = 2 // +checklocksfail=invalid field access
}

// --- a function derives a fresh result only when it fills in a new object ----------------------

var drfHeadUnsafe unsafe.Pointer

func drfPubHeadUnsafe(p *keyFirst) { drfHeadUnsafe = unsafe.Pointer(&p.head) }

func newDrfHeadUnsafe() *keyFirst {
	t := &keyFirst{}
	drfPubHeadUnsafe(t)
	return t
}

func drfHeadUnsafeCaller() {
	t := newDrfHeadUnsafe()
	t.v = 2 // +checklocksfail=invalid field access
}

var drfHeadInt *int

func drfPubHeadInt(p *keyFirst) { drfHeadInt = &p.head }

func newDrfHeadInt() *keyFirst {
	t := &keyFirst{}
	drfPubHeadInt(t)
	return t
}

func drfHeadIntCaller() {
	t := newDrfHeadInt()
	t.v = 2 // +checklocksfail=invalid field access
}

func drfPubHeadVia(p *keyFirst) { drfPubHeadInt(p) }

func newDrfHeadChain() *keyFirst {
	t := &keyFirst{}
	drfPubHeadVia(t)
	return t
}

func drfHeadChainCaller() {
	t := newDrfHeadChain()
	t.v = 2 // +checklocksfail=invalid field access
}

var drfMuSink *sync.Mutex

func (o *keyFirst) drfRegMu() { drfMuSink = &o.mu }

func newDrfRegMu() *keyFirst {
	t := &keyFirst{}
	t.drfRegMu()
	return t
}

func drfRegMuCaller() {
	t := newDrfRegMu()
	t.v = 2 // +checklocksfail=invalid field access
}

var drfFloatSink float64

func drfStashFloat(f float64) { drfFloatSink = f }

func newDrfFloat() *gT {
	t := &gT{}
	drfStashFloat(float64(uintptr(unsafe.Pointer(t))))
	return t
}

func drfFloatCaller() {
	t := newDrfFloat()
	t.v = 2 // +checklocksfail=invalid field access
}

type drfPun struct {
	a  int
	b  [8]byte
	f0 int
}

var drfPunSink *int

func drfPunHelper(p *keyFirst) { q := (*drfPun)(unsafe.Pointer(p)); drfPunSink = &q.f0 }

func newDrfPun() *keyFirst {
	t := &keyFirst{}
	drfPunHelper(t)
	return t
}

func drfPunCaller() {
	t := newDrfPun()
	t.v = 2 // +checklocksfail=invalid field access
}

var drfRegGlobal = &drfKeeper{}

type drfKeeper struct{}

func (*drfKeeper) keep(t *gT) { globalGT = t }

func newDrfBound() *gT {
	t := &gT{}
	f := drfRegGlobal.keep
	f(t)
	return t
}

func drfBoundCaller() {
	t := newDrfBound()
	t.v = 2 // +checklocksfail=invalid field access
}

func drfRead(t *gT) bool { return t != nil }

// Limit: a call on the object, even a read-only one, stops derivation.
func newDrfReadOnly() *gT {
	t := &gT{}
	_ = drfRead(t)
	return t
}

func drfReadOnlyCaller() {
	t := newDrfReadOnly()
	t.v = 2 // +checklocksfail=invalid field access
}

type drfSelf struct {
	mu   sync.Mutex
	v    int // +checklocks:mu
	self *drfSelf
}

// Limit: an object stored into itself is not filled in from outside.
func newDrfSelf() *drfSelf {
	t := &drfSelf{}
	t.self = t
	return t
}

func drfSelfCaller() {
	t := newDrfSelf()
	t.v = 2 // +checklocksfail=invalid field access
}

var fhdlSink float64

func fhdlStashFloat(f float64) { fhdlSink = f }

// +checklocksreturnsfresh
func newFhdlAnnotated() *gT {
	t := &gT{}
	fhdlStashFloat(float64(uintptr(unsafe.Pointer(t))))
	return t // +checklocksfail=returns an object that is not fresh
}

func newFhdl64() *gT {
	t := &gT{}
	fhdlStashFloat(float64(uintptr(unsafe.Pointer(t))))
	t.v = 2 // +checklocksfail=invalid field access
	return t
}

var fhdlSink32 float32

func fhdlStash32(f float32) { fhdlSink32 = f }

func newFhdl32() *gT {
	t := &gT{}
	fhdlStash32(float32(uintptr(unsafe.Pointer(t))))
	t.v = 2 // +checklocksfail=invalid field access
	return t
}

type fhdlF float64

var fhdlSinkNamed fhdlF

func fhdlStashNamed(f fhdlF) { fhdlSinkNamed = f }

func newFhdlNamed() *gT {
	t := &gT{}
	fhdlStashNamed(fhdlF(uintptr(unsafe.Pointer(t))))
	t.v = 2 // +checklocksfail=invalid field access
	return t
}

func fhdlRelay(f float64) { fhdlStashFloat(f) }

func newFhdlRelay() *gT {
	t := &gT{}
	fhdlRelay(float64(uintptr(unsafe.Pointer(t))))
	t.v = 2 // +checklocksfail=invalid field access
	return t
}

var silSink *gT

type silH struct{}

func (silH) keep(t *gT) { silSink = t }

func silMethodValue() {
	t := &gT{}
	k := silH{}.keep
	k(t)
	t.v = 2 // +checklocksfail=invalid field access
}

var silFloatSink float64

type silFH struct{}

func (silFH) keep(f float64) { silFloatSink = f }

func silMethodValueFloat() {
	t := &gT{}
	k := silFH{}.keep
	k(float64(uintptr(unsafe.Pointer(t))))
	t.v = 2 // +checklocksfail=invalid field access
}

type silE struct{ silH }

func silPromoted() {
	t := &gT{}
	k := silE{}.keep
	k(t)
	t.v = 2 // +checklocksfail=invalid field access
}

func silDirect() {
	t := &gT{}
	silH{}.keep(t)
	t.v = 2 // +checklocksfail=invalid field access
}

func silMethodExpr() {
	t := &gT{}
	f := silH.keep
	f(silH{}, t)
	t.v = 2 // +checklocksfail=invalid field access
}

type silP struct{}

var silPSink *silP

func (h *silP) reg(t *gT) { silPSink = h }

func silReceiverOnly() {
	h := &silP{}
	t := &gT{}
	k := h.reg
	k(t)
	t.v = 2
}

func silFieldHandleFloat() {
	t := &gT{}
	fhdlStashFloat(float64(uintptr(unsafe.Pointer(&t.mu))))
	t.v = 2 // +checklocksfail=invalid field access
}

var silIntSink uintptr

func silStashInt(n uintptr) { silIntSink = n }

func silFieldHandleInt() {
	t := &gT{}
	silStashInt(uintptr(unsafe.Pointer(&t.mu)))
	t.v = 2 // +checklocksfail=invalid field access
}

func silOwnLock() *gT {
	t := &gT{}
	t.mu.Lock()
	t.v = 1
	t.mu.Unlock()
	return t
}

type silN struct {
	mu sync.Mutex
	n  int64
	v  int // +checklocks:mu
}

func silNoStore(p *int64) { _ = *p }

func silFieldPointerStays() {
	s := &silN{}
	silNoStore((*int64)(unsafe.Pointer(&s.n)))
	s.v = 2
}

var silChainSink *gT

func silChainCaller() {
	t := &gT{}
	silCh0(t)
	t.v = 2 // +checklocksfail=invalid field access
}

func silCh0(t *gT)   { silCh1(t) }
func silCh1(t *gT)   { silCh2(t) }
func silCh2(t *gT)   { silCh3(t) }
func silCh3(t *gT)   { silCh4(t) }
func silCh4(t *gT)   { silCh5(t) }
func silCh5(t *gT)   { silCh6(t) }
func silCh6(t *gT)   { silCh7(t) }
func silCh7(t *gT)   { silCh8(t) }
func silCh8(t *gT)   { silCh9(t) }
func silCh9(t *gT)   { silCh10(t) }
func silCh10(t *gT)  { silCh11(t) }
func silCh11(t *gT)  { silCh12(t) }
func silCh12(t *gT)  { silCh13(t) }
func silCh13(t *gT)  { silCh14(t) }
func silCh14(t *gT)  { silCh15(t) }
func silCh15(t *gT)  { silCh16(t) }
func silCh16(t *gT)  { silCh17(t) }
func silCh17(t *gT)  { silCh18(t) }
func silCh18(t *gT)  { silCh19(t) }
func silCh19(t *gT)  { silCh20(t) }
func silCh20(t *gT)  { silCh21(t) }
func silCh21(t *gT)  { silCh22(t) }
func silCh22(t *gT)  { silCh23(t) }
func silCh23(t *gT)  { silCh24(t) }
func silCh24(t *gT)  { silCh25(t) }
func silCh25(t *gT)  { silCh26(t) }
func silCh26(t *gT)  { silCh27(t) }
func silCh27(t *gT)  { silCh28(t) }
func silCh28(t *gT)  { silCh29(t) }
func silCh29(t *gT)  { silCh30(t) }
func silCh30(t *gT)  { silCh31(t) }
func silCh31(t *gT)  { silCh32(t) }
func silCh32(t *gT)  { silCh33(t) }
func silCh33(t *gT)  { silCh34(t) }
func silCh34(t *gT)  { silCh35(t) }
func silCh35(t *gT)  { silCh36(t) }
func silCh36(t *gT)  { silCh37(t) }
func silCh37(t *gT)  { silCh38(t) }
func silCh38(t *gT)  { silCh39(t) }
func silCh39(t *gT)  { silCh40(t) }
func silCh40(t *gT)  { silCh41(t) }
func silCh41(t *gT)  { silCh42(t) }
func silCh42(t *gT)  { silCh43(t) }
func silCh43(t *gT)  { silCh44(t) }
func silCh44(t *gT)  { silCh45(t) }
func silCh45(t *gT)  { silCh46(t) }
func silCh46(t *gT)  { silCh47(t) }
func silCh47(t *gT)  { silCh48(t) }
func silCh48(t *gT)  { silCh49(t) }
func silCh49(t *gT)  { silCh50(t) }
func silCh50(t *gT)  { silCh51(t) }
func silCh51(t *gT)  { silCh52(t) }
func silCh52(t *gT)  { silCh53(t) }
func silCh53(t *gT)  { silCh54(t) }
func silCh54(t *gT)  { silCh55(t) }
func silCh55(t *gT)  { silCh56(t) }
func silCh56(t *gT)  { silCh57(t) }
func silCh57(t *gT)  { silCh58(t) }
func silCh58(t *gT)  { silCh59(t) }
func silCh59(t *gT)  { silCh60(t) }
func silCh60(t *gT)  { silCh61(t) }
func silCh61(t *gT)  { silCh62(t) }
func silCh62(t *gT)  { silCh63(t) }
func silCh63(t *gT)  { silCh64(t) }
func silCh64(t *gT)  { silCh65(t) }
func silCh65(t *gT)  { silCh66(t) }
func silCh66(t *gT)  { silCh67(t) }
func silCh67(t *gT)  { silCh68(t) }
func silCh68(t *gT)  { silCh69(t) }
func silCh69(t *gT)  { silCh70(t) }
func silCh70(t *gT)  { silCh71(t) }
func silCh71(t *gT)  { silCh72(t) }
func silCh72(t *gT)  { silCh73(t) }
func silCh73(t *gT)  { silCh74(t) }
func silCh74(t *gT)  { silCh75(t) }
func silCh75(t *gT)  { silCh76(t) }
func silCh76(t *gT)  { silCh77(t) }
func silCh77(t *gT)  { silCh78(t) }
func silCh78(t *gT)  { silCh79(t) }
func silCh79(t *gT)  { silCh80(t) }
func silCh80(t *gT)  { silCh81(t) }
func silCh81(t *gT)  { silCh82(t) }
func silCh82(t *gT)  { silCh83(t) }
func silCh83(t *gT)  { silCh84(t) }
func silCh84(t *gT)  { silCh85(t) }
func silCh85(t *gT)  { silCh86(t) }
func silCh86(t *gT)  { silCh87(t) }
func silCh87(t *gT)  { silCh88(t) }
func silCh88(t *gT)  { silCh89(t) }
func silCh89(t *gT)  { silCh90(t) }
func silCh90(t *gT)  { silCh91(t) }
func silCh91(t *gT)  { silCh92(t) }
func silCh92(t *gT)  { silCh93(t) }
func silCh93(t *gT)  { silCh94(t) }
func silCh94(t *gT)  { silCh95(t) }
func silCh95(t *gT)  { silCh96(t) }
func silCh96(t *gT)  { silCh97(t) }
func silCh97(t *gT)  { silCh98(t) }
func silCh98(t *gT)  { silCh99(t) }
func silCh99(t *gT)  { silCh100(t) }
func silCh100(t *gT) { silCh101(t) }
func silCh101(t *gT) { silCh102(t) }
func silCh102(t *gT) { silCh103(t) }
func silCh103(t *gT) { silCh104(t) }
func silCh104(t *gT) { silChainSink = t }

var (
	ufldSinkT   *gT
	ufldSinkU   unsafe.Pointer
	ufldSinkMu  *sync.Mutex
	ufldSink    uintptr
	ufldSinkI64 *int64
	ufldSinkArr *[2]int64
)

func ufldKeep(p *gT)             { ufldSinkT = p }
func ufldKeepU(p unsafe.Pointer) { ufldSinkU = p }
func ufldStashI64(p *int64)      { ufldSinkI64 = p }

func ufldCast() {
	t := &gT{}
	p := (*gT)(unsafe.Pointer(&t.mu))
	ufldKeep(p)
	t.v = 2 // +checklocksfail=invalid field access
}

func ufldAdd() {
	t := &gT{}
	ufldKeepU(unsafe.Add(unsafe.Pointer(&t.mu), 0))
	t.v = 2 // +checklocksfail=invalid field access
}

func ufldPass() {
	t := &gT{}
	ufldKeepU(unsafe.Pointer(&t.mu))
	t.v = 2 // +checklocksfail=invalid field access
}

func ufldBits() {
	t := &gT{}
	p := unsafe.Pointer(&t.mu)
	ufldSink = *(*uintptr)(unsafe.Pointer(&p))
	t.v = 2 // +checklocksfail=invalid field access
}

func ufldMixed() {
	t := &gT{}
	p := unsafe.Pointer(&t.mu)
	ufldSinkMu = (*sync.Mutex)(p)
	ufldKeepU(p)
	t.v = 2 // +checklocksfail=invalid field access
}

func ufldRound() {
	s := &silN{}
	ufldSinkArr = (*[2]int64)(unsafe.Pointer((*int64)(unsafe.Pointer(&s.n))))
	s.v = 2 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func ufldCtor() *gT {
	t := &gT{}
	ufldKeepU(unsafe.Pointer(&t.mu))
	return t // +checklocksfail=returns an object that is not fresh
}

func ufldStayI64() {
	s := &silN{}
	ufldStashI64((*int64)(unsafe.Pointer(&s.n)))
	s.v = 2 // +checklocksfail=invalid field access
}

func ufldCmp() {
	t := &gT{}
	u := &gT{}
	p := unsafe.Pointer(&t.mu)
	if p != unsafe.Pointer(&u.mu) {
		ufldSinkMu = (*sync.Mutex)(p)
	}
	t.v = 2 // +checklocksfail=invalid field access
}

type fslT struct {
	mu sync.Mutex
	n  int64
	b  [8]byte
	v  int // +checklocks:mu
}

type fslIn struct {
	mu  sync.Mutex
	pad int
	x   int // +checklocks:mu
}

type fslOut struct {
	in fslIn
}

type fslHolder struct {
	mu sync.Mutex
	in fslIn
}

type fslArg struct {
	mu sync.Mutex
	n  int64
	v  int // +checklocks:mu
}

var (
	fslSliceSink []int64
	fslStrSink   string
	fslPtrSink   *int
	fslMuSink    *sync.Mutex
	fslInSink    *fslIn
)

func fslSlice() {
	t := &fslT{}
	fslSliceSink = unsafe.Slice(&t.n, 4)
	t.v = 2 // +checklocksfail=invalid field access
}

func fslStr() {
	t := &fslT{}
	fslStrSink = unsafe.String(&t.b[0], 8)
	t.v = 2 // +checklocksfail=invalid field access
}

func fslBack() {
	t := &fslT{}
	fslPtrSink = &t.v
	q := (*fslT)(unsafe.Pointer(&t.mu))
	q.v = 2 // +checklocksfail=invalid field access
}

func fslUintptr() {
	t := &fslT{}
	fslPtrSink = &t.v
	q := (*fslT)(unsafe.Pointer(uintptr(unsafe.Pointer(&t.mu))))
	q.v = 2 // +checklocksfail=invalid field access
}

func fslProbeAbove() {
	h := &fslHolder{}
	fslInSink = &h.in
	q := (*fslHolder)(unsafe.Pointer(&h.mu))
	p := &q.in
	p.x = 2 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func fslProbeRetV() *fslT {
	t := &fslT{}
	fslPtrSink = &t.v
	return (*fslT)(unsafe.Pointer(&t.mu)) // +checklocksfail=returns an object that is not fresh
}

func fslArgSlice(p *fslArg) { fslSliceSink = unsafe.Slice(&p.n, 2) }

func fslArgCaller() {
	a := &fslArg{}
	fslArgSlice(a)
	a.v = 2 // +checklocksfail=invalid field access
}

func fslProbeInner() {
	o := &fslOut{}
	fslInSink = &o.in
	q := (*fslIn)(unsafe.Pointer(&o.in.mu))
	q.x = 2 // +checklocksfail=invalid field access
}

func fslProbeAboveMu() {
	h := &fslHolder{}
	fslMuSink = &h.mu
	q := (*fslHolder)(unsafe.Pointer(&h.mu))
	p := &q.in
	p.x = 2 // +checklocksfail=invalid field access
}

func fslProbeMu() {
	t := &fslT{}
	fslMuSink = &t.mu
	q := (*fslT)(unsafe.Pointer(&t.mu))
	q.v = 2 // +checklocksfail=invalid field access
}

// +checklocksreturnsfresh
func fslProbeRetMu() *fslT {
	t := &fslT{}
	fslMuSink = &t.mu
	return (*fslT)(unsafe.Pointer(&t.mu)) // +checklocksfail=returns an object that is not fresh
}

func fslBackQuiet() {
	t := &fslT{}
	q := (*fslT)(unsafe.Pointer(&t.mu))
	q.v = 2
}

func fslIdentQuiet() {
	h := &fslHolder{}
	fslMuSink = &h.mu
	q := (*fslIn)(unsafe.Pointer(&h.in))
	q.x = 2 // +checklocksfail=invalid field access
}

func fslPrintln() {
	t := &fslT{}
	println(&t.n)
	t.v = 2 // +checklocksfail=invalid field access
}

type hkLoop *hkLoop

type hkPing *hkPong
type hkPong *hkPing

type hkGl[T any] *hkGl[T]

var hkGlInst hkGl[int]

// +checklocksreturnsfresh
func newHkLoop() hkLoop {
	return new(hkLoop)
}

func hkSelfLoop() hkLoop {
	l := newHkLoop()
	*l = l
	return l
}

func hkPlainLoop() hkLoop {
	l := newHkLoop()
	return l
}

// +checklocksfresh:l
func hkTakeLoop(l hkLoop) {}

func useHkSelfLoop() {
	hkTakeLoop(hkSelfLoop()) // +checklocksfail=requires an unpublished object
	hkTakeLoop(hkPlainLoop())
}

// fcol: a field address handed on publishes the whole object.

type fcolS struct {
	mu sync.Mutex
	n  int32
	m  int32
	v  int // +checklocks:mu
}

var (
	fcolSliceSink []int32
	fcolGMu       *sync.Mutex
	fcolGT        *gT
	fcolGF        func()
	fcolGLocker   sync.Locker
	fcolGCond     *sync.Cond
)

func fcolStoreSlice(p *int32) { fcolSliceSink = unsafe.Slice(p, 2) }

func fcolCalleeSlice() {
	t := &fcolS{}
	fcolStoreSlice(&t.n)
	t.v = 2 // +checklocksfail=invalid field access
}

func fcolPhiSlice(c bool) {
	t := &fcolS{}
	p := &t.n
	if c {
		p = &t.m
	}
	fcolSliceSink = unsafe.Slice(p, 1)
	t.v = 2 // +checklocksfail=invalid field access
}

func fcolCastBack(m *sync.Mutex) { fcolGT = (*gT)(unsafe.Pointer(m)) }

func fcolCalleeCast() {
	t := &gT{}
	fcolCastBack(&t.mu)
	t.v = 2 // +checklocksfail=invalid field access
}

func fcolKeepMu(m *sync.Mutex) { fcolGMu = m }

func fcolDeferKeep() {
	t := &gT{}
	defer fcolKeepMu(&t.mu)
	t.v = 2 // +checklocksfail=invalid field access
}

func fcolDeferOwn() *gT {
	t := &gT{}
	defer t.mu.Unlock()
	t.v = 1
	t.mu.Lock()
	return t
}

type fcolEmb struct {
	sync.Mutex
	v int // +checklocks:Mutex
}

func fcolEmbedded() {
	e := &fcolEmb{}
	e.Lock()
	e.Unlock()
	e.v = 1
}

func fcolTryLock() {
	t := &gT{}
	if t.mu.TryLock() {
		t.mu.Unlock() // +checklocksfail=already unlocked
	}
	t.v = 1
}

// +checklockslocktype
type fcolPubLkT struct {
	m  sync.Mutex
	st int32
}

func (l *fcolPubLkT) Lock() {
	atomic.AddInt32(&l.st, 1)
	l.m.Lock()
}

func (l *fcolPubLkT) Unlock() {
	l.m.Unlock()
	atomic.AddInt32(&l.st, -1)
}

type fcolQ struct {
	lock fcolPubLkT
	name string // +checklocks:lock
}

func fcolPubLk() {
	q := &fcolQ{}
	q.lock.Lock()
	q.lock.Unlock()
	q.name = "y"
}

type fcolT struct {
	mu   sync.Mutex
	wg   sync.WaitGroup
	once sync.Once
	n    atomic.Int64
	p    atomic.Pointer[int]
	ap   atomic.Pointer[fcolT]
	m    sync.Map
	rw   sync.RWMutex
	pool sync.Pool
	raw  int64
	arr  [2]int64
	s    fcolI32
	rm   fcolRMutex
	dp   fcolDPLk
	g    int64 // +checklocks:mu
	v    int   // +checklocks:mu
}

type fcolI32 int32

func fcolWG() {
	t := &fcolT{}
	t.wg.Add(1)
	t.wg.Done()
	t.wg.Wait()
	t.v = 1
}

func fcolOnce() {
	t := &fcolT{}
	t.once.Do(func() {})
	t.v = 1
}

func fcolAtomic() {
	t := &fcolT{}
	t.n.Store(0)
	t.v = 1
}

func fcolAtomicPtr() {
	t := &fcolT{}
	t.p.Store(nil)
	t.v = 1
}

func fcolMap() {
	t := &fcolT{}
	t.m.Store(1, 2)
	t.v = 1
}

func fcolAtomicFn() {
	t := &fcolT{}
	atomic.StoreInt64(&t.raw, 0)
	t.v = 1
}

func fcolNewCond() {
	t := &fcolT{}
	fcolGCond = sync.NewCond(&t.mu)
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolLockMV() {
	t := &fcolT{}
	fcolGF = t.mu.Unlock
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolGoLock() {
	t := &fcolT{}
	go t.mu.Lock()
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolWGGo() {
	t := &fcolT{}
	t.wg.Go(func() {})
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolRLocker() {
	t := &fcolT{}
	fcolGLocker = t.rw.RLocker()
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolPool() {
	t := &fcolT{}
	t.pool.Put(1)
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolRWLock(rw *sync.RWMutex) {
	rw.Lock()
	rw.Unlock()
}

func fcolRWHelper() {
	t := &fcolT{}
	fcolRWLock(&t.rw)
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolStoreSelf() {
	t := &fcolT{}
	t.ap.Store(t)
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolAtomicElem() {
	t := &fcolT{}
	atomic.AddInt64(&t.arr[0], 1)
	t.v = 1 // +checklocksfail=invalid field access
}

func fcolAtomicConv() {
	t := &fcolT{}
	atomic.AddInt32((*int32)(&t.s), 1)
	t.v = 1 // +checklocksfail=invalid field access
}

func Lock(m *sync.Mutex) { fcolGMu = m }

func fcolFuncLock() {
	t := &fcolT{}
	Lock(&t.mu)
	t.v = 1 // +checklocksfail=invalid field access
}

type fcolNIn struct {
	wg sync.WaitGroup
	mu sync.Mutex
	v  int // +checklocks:mu
}

type fcolN struct{ in fcolNIn }

func fcolNestedWG() {
	t := &fcolN{}
	t.in.wg.Add(1)
	t.in.v = 1
}

func fcolNestedDefer() {
	t := &fcolN{}
	defer t.in.mu.Unlock() // +checklocksfail=already unlocked
	t.in.v = 1
}

type fcolH struct {
	mu sync.Mutex
	g  int64 // +checklocks:mu
	v  int   // +checklocks:mu
}

// +checklocksignore
func fcolHelperStore(h *fcolH) { atomic.StoreInt64(&h.g, 0) }

func fcolHelperAtomic() {
	h := &fcolH{}
	fcolHelperStore(h)
	h.v = 1
}

// +checklocks:t.mu
func fcolNeedMu(t *gT) {}

func fcolDeferNeed() {
	t := &gT{}
	defer t.mu.Unlock() // +checklocksfail=already unlocked
	fcolNeedMu(t)
}

type fcolGLT struct {
	outer sync.Mutex
	mu    sync.Mutex // +checklocks:outer
}

func fcolDeferGuardedLock() {
	g := &fcolGLT{}
	defer g.mu.Unlock()
	g.mu.Lock()
}

func fcolAtomicGuarded() {
	t := &fcolT{}
	atomic.StoreInt64(&t.g, 0)
	t.g = 1
}

var fcolRMs []*fcolRMutex

type fcolRMutex struct{ m sync.Mutex }

// +checklocksignore
func (r *fcolRMutex) Lock() {
	fcolRMs = append(fcolRMs, r)
	r.m.Lock()
}

// +checklocksignore
func (r *fcolRMutex) Unlock() { r.m.Unlock() }

func fcolRegMutex() {
	t := &fcolT{}
	t.rm.Lock()
	t.rm.Unlock()
	t.v = 1 // +checklocksfail=invalid field access
}

var fcolDPs []*fcolDPLk

// +checklockslocktype
type fcolDPLk struct{ m sync.Mutex }

func (r *fcolDPLk) Lock() {
	fcolDPs = append(fcolDPs, r)
	r.m.Lock()
}

func (r *fcolDPLk) Unlock() { r.m.Unlock() }

func fcolDeclPub() {
	t := &fcolT{}
	t.dp.Lock()
	t.dp.Unlock()
	t.v = 1
}

type fcolInner struct{ mu sync.Mutex }

type fcolOuter struct{ in *fcolInner }

var fcolSharedInner = &fcolInner{}

// +checklocks:p.in.mu
func fcolNeedInner(p *fcolOuter) {}

func fcolInnerLock() {
	p := &fcolOuter{}
	p.in = fcolSharedInner
	fcolNeedInner(p) // +checklocksfail=must hold
}
