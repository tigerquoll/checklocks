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

// A method that takes its lock only in goroutines it starts and never waits for has no derived exclusion.

package synthexclude

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

type spT struct {
	mu    sync.Mutex
	cfg   sync.Mutex
	wg    sync.WaitGroup
	done  chan struct{}
	flag  bool
	ready atomic.Bool
	self  *spT
	pmu   *sync.Mutex
	cond  *sync.Cond
	in    spIn
	x     int
}

type spIn struct {
	pmu  *sync.Mutex
	cond *sync.Cond
}

func (t *spT) locks() {
	t.mu.Lock()
	t.x++
	t.mu.Unlock()
}

func (t *spT) lu() {
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *spT) locksCfgMu() {
	t.cfg.Lock()
	t.mu.Lock()
	t.mu.Unlock()
	t.cfg.Unlock()
}

func (t *spT) lockit() {
	t.mu.Lock()
	t.mu.Unlock()
}

// Silent: the only acquire is in a goroutine started last.

func (t *spT) trailingGo() { go t.locks() }

func callTrailingGo(t *spT) {
	t.mu.Lock()
	t.trailingGo()
	t.mu.Unlock()
}

// Silent: a map literal and the return follow the spawn.

func (t *spT) goThenMap() map[string]int {
	go t.locks()
	return map[string]int{"a": 1}
}

func callGoThenMap(t *spT) {
	t.mu.Lock()
	t.goThenMap()
	t.mu.Unlock()
}

// Silent: the helper that spawns is the last call.

func (t *spT) start() { go t.locks() }

func (t *spT) startsLast() {
	t.x++
	t.start()
}

func callStartsLast(t *spT) {
	t.mu.Lock()
	t.startsLast()
	t.mu.Unlock()
}

// Silent: the spawning defer runs at exit, so the sleep before it is not in its tail.

func (t *spT) startSlow() {
	time.Sleep(time.Millisecond)
	go t.locks()
}

func (t *spT) defersStartSlow(d time.Duration) int {
	defer t.startSlow()
	time.Sleep(d)
	return t.x
}

func callDefersStartSlow(t *spT) {
	t.mu.Lock()
	t.defersStartSlow(0)
	t.mu.Unlock()
}

// Report: the method takes the config lock after the spawn, the goroutine takes it before the lock.

func (t *spT) cfgAfterSpawn() {
	go t.locksCfgMu()
	t.cfg.Lock()
	t.cfg.Unlock()
}

func callCfgAfterSpawn(t *spT) {
	t.mu.Lock()
	t.cfgAfterSpawn() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: the method waits before it spawns.

func (t *spT) waitsThenSpawns() {
	t.wg.Wait()
	go t.locks()
}

func callWaitsThenSpawns(t *spT) {
	t.mu.Lock()
	t.waitsThenSpawns() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: another value of the receiver's type locks first.

func (t *spT) otherLocksFirst() {
	t.self.lockit()
	go t.locks()
}

func callOtherLocksFirst(t *spT) {
	t.mu.Lock()
	t.otherLocksFirst() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: two methods call each other after the spawn.

func (t *spT) ping() {
	go t.locks()
	t.pong()
}

func (t *spT) pong() { t.ping() }

func callPing(t *spT) {
	t.mu.Lock()
	t.ping() // +checklocksfail=must not hold
	t.mu.Unlock()
}

func callPong(t *spT) {
	t.mu.Lock()
	t.pong() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: the method spins on a flag after the spawn.

func (t *spT) spinsAfterSpawn() {
	go t.locks()
	for !t.flag {
	}
}

func callSpinsAfterSpawn(t *spT) {
	t.mu.Lock()
	t.spinsAfterSpawn() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a method value runs the locking method before the spawn.

func (t *spT) methodValue() {
	g := t.lu
	g()
	go t.locks()
}

func callMethodValue(t *spT) {
	t.mu.Lock()
	t.methodValue() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a spawn in a closure is followed by the config lock.

func (t *spT) closureThenCfg() {
	func() { go t.locksCfgMu() }()
	t.cfg.Lock()
	t.cfg.Unlock()
}

func callClosureThenCfg(t *spT) {
	t.mu.Lock()
	t.closureThenCfg() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a spawn in a helper function is followed by the config lock.

func startCfg(t *spT) { go t.locksCfgMu() }

func (t *spT) helperThenCfg() {
	startCfg(t)
	t.cfg.Lock()
	t.cfg.Unlock()
	go t.locks()
}

func callHelperThenCfg(t *spT) {
	t.mu.Lock()
	t.helperThenCfg() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: the deferred call takes the config lock the spawned goroutine holds.

func (t *spT) c8() {
	t.cfg.Lock()
	t.cfg.Unlock()
	go t.locks()
}

func (t *spT) defersCfgThenSpawns() {
	defer t.c8()
	go t.locksCfgMu()
}

func callDefersCfgThenSpawns(t *spT) {
	t.mu.Lock()
	t.defersCfgThenSpawns() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: the method takes the lock after the spawn.

func (t *spT) locksAfterSpawn() {
	go t.locks()
	t.mu.Lock()
	t.mu.Unlock()
}

func callLocksAfterSpawn(t *spT) {
	t.mu.Lock()
	t.locksAfterSpawn() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: a Gosched poll loop after the spawn.

func (t *spT) goschedPoll() {
	go t.locks()
	for !t.flag {
		runtime.Gosched()
	}
}

func callGoschedPoll(t *spT) {
	t.mu.Lock()
	t.goschedPoll() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: a sleep poll loop after the spawn.

func (t *spT) sleepPoll() {
	go t.locks()
	for !t.flag {
		time.Sleep(time.Millisecond)
	}
}

func callSleepPoll(t *spT) {
	t.mu.Lock()
	t.sleepPoll() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: a receive after the spawn.

func (t *spT) receivesAfterSpawn() {
	go t.locks()
	<-t.done
}

func callReceivesAfterSpawn(t *spT) {
	t.mu.Lock()
	t.receivesAfterSpawn() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: a receive after the helper that spawns.

func (t *spT) startThenReceive() {
	t.start()
	<-t.done
}

func callStartThenReceive(t *spT) {
	t.mu.Lock()
	t.startThenReceive() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: a callee handed the receiver receives.

func (t *spT) drain() { <-t.done }

func (t *spT) spawnsThenDrains() {
	go t.locks()
	t.drain()
}

func callSpawnsThenDrains(t *spT) {
	t.mu.Lock()
	t.spawnsThenDrains() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: the receiver joins another value of its type.

func (t *spT) joinsOther(o *spT, c bool) {
	x := t
	if c {
		x = o
	}
	x.lu()
	go t.locks()
}

func callJoinsOther(t, o *spT) {
	t.mu.Lock()
	t.joinsOther(o, true) // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: a method value is spawned and the lock released and retaken.

func (t *spT) spawnsMethodValue() {
	f := t.locks
	go f()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

func callSpawnsMethodValue(t *spT) {
	t.mu.Lock()
	t.spawnsMethodValue() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report, by more than one rule: a spawn in a closure, then a poll loop.

func (t *spT) closureThenPoll() {
	func() { go t.locks() }()
	for !t.ready.Load() {
		runtime.Gosched()
	}
}

func callClosureThenPoll(t *spT) {
	t.mu.Lock()
	t.closureThenPoll() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a recursive call before the spawn, then the outer frame takes cfg.

func (t *spT) recurses(c bool) {
	if c {
		t.recurses(false)
		t.cfg.Lock()
		t.cfg.Unlock()
	}
	go t.locksCfgMu()
}

func callRecurses(t *spT) {
	t.mu.Lock()
	t.recurses(true) // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: two methods call each other before the spawn.

func (t *spT) recA(c bool) {
	if c {
		t.recB()
		t.cfg.Lock()
		t.cfg.Unlock()
	}
	go t.locksCfgMu()
}

func (t *spT) recB() { t.recA(false) }

func callRecA(t *spT) {
	t.mu.Lock()
	t.recA(true) // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: Wait through a method value.

func (t *spT) waitsViaValue() {
	w := t.wg.Wait
	w()
	go t.locks()
}

func callWaitsViaValue(t *spT) {
	t.mu.Lock()
	t.waitsViaValue() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a pointer lock field that may be the checked lock.

func (t *spT) locksPointer() {
	t.pmu.Lock()
	t.pmu.Unlock()
	go t.locks()
}

func callLocksPointer(t *spT) {
	t.mu.Lock()
	t.locksPointer() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: the L of a Cond may be the checked lock.

func (t *spT) locksCondL() {
	t.cond.L.Lock()
	t.cond.L.Unlock()
	go t.locks()
}

func callLocksCondL(t *spT) {
	t.mu.Lock()
	t.locksCondL() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a pointer lock field in a nested struct may be the checked lock.

func (t *spT) nestedPointer() {
	t.in.pmu.Lock()
	t.in.pmu.Unlock()
	go t.locks()
}

func callNestedPointer(t *spT) {
	t.mu.Lock()
	t.nestedPointer() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: the L of a Cond in a nested struct may be the checked lock.

func (t *spT) nestedCondL() {
	t.in.cond.L.Lock()
	t.in.cond.L.Unlock()
	go t.locks()
}

func callNestedCondL(t *spT) {
	t.mu.Lock()
	t.nestedCondL() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: the checked lock is a pointer and a value lock field may be what it points at.

type spA struct {
	inner sync.Mutex
	mu    *sync.Mutex
}

func (a *spA) lockMu() {
	a.mu.Lock()
	a.mu.Unlock()
}

func (a *spA) pointerChecked() {
	a.inner.Lock()
	a.inner.Unlock()
	go a.lockMu()
}

func callPointerChecked(a *spA) {
	a.mu.Lock()
	a.pointerChecked() // +checklocksfail=must not hold
	a.mu.Unlock()
}

// Report: a pointer lock in a struct-valued field of the receiver.

type spB struct {
	mu  sync.Mutex
	sub struct{ p *sync.Mutex }
}

func (b *spB) lockMu() {
	b.mu.Lock()
	b.mu.Unlock()
}

func (b *spB) subPointer() {
	b.sub.p.Lock()
	b.sub.p.Unlock()
	go b.lockMu()
}

func callSubPointer(b *spB) {
	b.mu.Lock()
	b.subPointer() // +checklocksfail=must not hold
	b.mu.Unlock()
}

// Report: a Cond in a struct-valued field of the receiver.

type spC struct {
	mu sync.Mutex
	s  struct{ cond *sync.Cond }
}

func (c *spC) lockMu() {
	c.mu.Lock()
	c.mu.Unlock()
}

func (c *spC) subCond() {
	c.s.cond.L.Lock()
	c.s.cond.L.Unlock()
	go c.lockMu()
}

func callSubCond(c *spC) {
	c.mu.Lock()
	c.subCond() // +checklocksfail=must not hold
	c.mu.Unlock()
}

// Report: the L of a Cond through a type assertion.

func (t *spT) condLAssert() {
	m := t.cond.L.(*sync.Mutex)
	m.Lock()
	m.Unlock()
	go t.locks()
}

func callCondLAssert(t *spT) {
	t.mu.Lock()
	t.condLAssert() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a declared lock type wrapping a pointer.

// +checklockslocktype
type spShare struct{ p *sync.Mutex }

func (s *spShare) Lock()   {}
func (s *spShare) Unlock() {}

type spD struct {
	mu sync.Mutex
	sm spShare
}

func (d *spD) lockMu() {
	d.mu.Lock()
	d.mu.Unlock()
}

func (d *spD) wrapped() {
	d.sm.Lock()
	d.sm.Unlock()
	go d.lockMu()
}

func callWrapped(d *spD) {
	d.mu.Lock()
	d.wrapped() // +checklocksfail=must not hold
	d.mu.Unlock()
}

// Report: a package-level Cond.

var spGCond *sync.Cond

func (t *spT) globalCond() {
	spGCond.L.Lock()
	spGCond.L.Unlock()
	go t.locks()
}

func callGlobalCond(t *spT) {
	t.mu.Lock()
	t.globalCond() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a Locker parameter may be the checked lock.

func (t *spT) lockerParam(l sync.Locker) {
	l.Lock()
	l.Unlock()
	go t.locks()
}

func callLockerParam(t *spT) {
	t.mu.Lock()
	t.lockerParam(&t.mu) // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: Wait through a method value merged at a phi.

func (t *spT) waitsViaPhi(c bool) {
	f := func() {}
	if c {
		f = t.wg.Wait
	}
	f()
	go t.locks()
}

func callWaitsViaPhi(t *spT) {
	t.mu.Lock()
	t.waitsViaPhi(true) // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: Wait through a method value replaced at a phi.

func (t *spT) waitsViaMerge(c bool) {
	w := t.wg.Wait
	if c {
		w = func() {}
	}
	w()
	go t.locks()
}

func callWaitsViaMerge(t *spT) {
	t.mu.Lock()
	t.waitsViaMerge(false) // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: Wait through a method expression.

func (t *spT) waitsViaExpr() {
	(*sync.WaitGroup).Wait(&t.wg)
	go t.locks()
}

func callWaitsViaExpr(t *spT) {
	t.mu.Lock()
	t.waitsViaExpr() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: lock method values of a nested pointer lock are called before the spawn.

func (t *spT) lockValues() {
	l := t.in.pmu.Lock
	l()
	l2 := t.in.pmu.Unlock
	l2()
	go t.locks()
}

func callLockValues(t *spT) {
	t.mu.Lock()
	t.lockValues() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: the Lock method value of a Cond lock is called before the spawn.

func (t *spT) condLockValue() {
	l := spGCond.L.Lock
	l()
	go t.locks()
}

func callCondLockValue(t *spT) {
	t.mu.Lock()
	t.condLockValue() // +checklocksfail=must not hold
	t.mu.Unlock()
}

// Report: a lock-named call that is not a recognised sync mutex acquire is taken before the spawn.

type spLk interface {
	Lock()
	Unlock()
}

type spLkT struct {
	mu sync.Mutex
	l  spLk
	w  spWrap
}

func (u *spLkT) locks() {
	u.mu.Lock()
	u.mu.Unlock()
}

func (u *spLkT) viaField() {
	u.l.Lock()
	u.l.Unlock()
	go u.locks()
}

func callViaField(u *spLkT) {
	u.mu.Lock()
	u.viaField() // +checklocksfail=must not hold
	u.mu.Unlock()
}

func (u *spLkT) viaParam(l spLk) {
	l.Lock()
	l.Unlock()
	go u.locks()
}

func callViaParam(u *spLkT) {
	u.mu.Lock()
	u.viaParam(&u.mu) // +checklocksfail=must not hold
	u.mu.Unlock()
}

type spWrap struct{ m *sync.Mutex }

// +checklocksignore
func (w spWrap) Lock() { w.m.Lock() }

// +checklocksignore
func (w spWrap) Unlock() { w.m.Unlock() }

func (u *spLkT) viaWrapper() {
	u.w.Lock()
	u.w.Unlock()
	go u.locks()
}

func callViaWrapper(u *spLkT) {
	u.mu.Lock()
	u.viaWrapper() // +checklocksfail=must not hold
	u.mu.Unlock()
}

// Report: a lock-named NestedLock call forwarding to a sync mutex is taken before the spawn.

type spNest struct{ m *sync.Mutex }

// +checklocksignore
func (n *spNest) NestedLock() { n.m.Lock() }

// +checklocksignore
func (n *spNest) NestedUnlock() { n.m.Unlock() }

type spNestIface interface {
	NestedLock()
	NestedUnlock()
}

type spNT struct {
	mu sync.Mutex
	n  spNest
	i  spNestIface
}

func (u *spNT) locks() {
	u.mu.Lock()
	u.mu.Unlock()
}

func (u *spNT) viaNested() {
	u.n.NestedLock()
	u.n.NestedUnlock()
	go u.locks()
}

func callViaNested(u *spNT) {
	u.mu.Lock()
	u.viaNested() // +checklocksfail=must not hold
	u.mu.Unlock()
}

func (u *spNT) viaNestedIface() {
	u.i.NestedLock()
	u.i.NestedUnlock()
	go u.locks()
}

func callViaNestedIface(u *spNT) {
	u.mu.Lock()
	u.viaNestedIface() // +checklocksfail=must not hold
	u.mu.Unlock()
}
