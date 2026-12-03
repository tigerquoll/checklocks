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
	"context"
	"io"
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

// A goroutine that may release the lock before it takes it keeps the exclusion; the bodies report on their own lines.

type rgT struct {
	mu  sync.RWMutex
	pmu *sync.Mutex
	p   *rgT
}

func rgWork() {}

func rgNop(t *rgT) {}

func (t *rgT) locker() {
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) relocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	rgWork()
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

func (t *rgT) unlocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked
}

func (t *rgT) wrapsRelocks() { t.relocks() }

func (t *rgT) spRelocks() { go t.relocks() }

func rgR1(t *rgT) {
	t.mu.RLock()
	t.spRelocks() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func rgR2(t *rgT) {
	t.mu.Lock()
	t.spRelocks() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) spWrapsRelocks() { go t.wrapsRelocks() }

func rgR3(t *rgT) {
	t.mu.Lock()
	t.spWrapsRelocks() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) spRelocksAndLocker() {
	go t.relocks()
	go t.locker()
}

func rgR4(t *rgT) {
	t.mu.Lock()
	t.spRelocksAndLocker() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) spUnlocksAndLocker() {
	go t.unlocks()
	go t.locker()
}

func rgR5(t *rgT) {
	t.mu.Lock()
	t.spUnlocksAndLocker() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) litReleases() {
	f := func() {
		t.mu.Unlock() // +checklocksfail=already unlocked
	}
	f()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spLitReleases() { go t.litReleases() }

func rgR6(t *rgT) {
	t.mu.Lock()
	t.spLitReleases() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) condRelease(c bool) {
	if c {
		t.mu.Unlock() // +checklocksfail=already unlocked
	}
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spCondRelease() { go t.condRelease(true) }

func rgR7(t *rgT) {
	t.mu.Lock()
	t.spCondRelease() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) ptrRelocks() {
	t.pmu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.pmu.Lock()
} // +checklocksfail=return with unexpected locks held

func (t *rgT) ptrLocker() {
	t.pmu.Lock()
	t.pmu.Unlock()
}

func (t *rgT) spPtrRelocks() {
	go t.ptrRelocks()
	go t.ptrLocker()
}

func rgR8(t *rgT) {
	t.pmu.Lock()
	t.spPtrRelocks() // +checklocksfail=must not hold t.pmu (
	t.pmu.Unlock()
}

// +checklocks:t.mu
func (t *rgT) annRelocks() {
	t.mu.Unlock() // +lockgapfail=takes it again
	rgWork()
	t.mu.Lock()
}

func (t *rgT) spAnnRelocks() { go t.annRelocks() } // +checklocksfail=goroutine started by go annRelocks

func rgR9(t *rgT) {
	t.mu.Lock()
	t.spAnnRelocks() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) spLitTwin() {
	go func() {
		t.mu.Unlock() // +checklocksfail=already unlocked
	}()
	go t.locker()
}

func rgR10(t *rgT) {
	t.mu.Lock()
	t.spLitTwin() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) viaHelper() {
	rgNop(t)
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spViaHelper() { go t.viaHelper() }

func rgR11(t *rgT) {
	t.mu.Lock()
	t.spViaHelper() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) panicsReleased(c bool) {
	if c {
		t.mu.Unlock() // +checklocksfail=already unlocked
		panic("x")
	}
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spPanicsReleased() { go t.panicsReleased(true) }

func rgR12(t *rgT) {
	t.mu.Lock()
	t.spPanicsReleased() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) defersHelper() {
	defer rgNop(t)
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spDefersHelper() { go t.defersHelper() }

func rgR13d(t *rgT) {
	t.mu.Lock()
	t.spDefersHelper() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) goesHelper() {
	go rgNop(t)
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spGoesHelper() { go t.goesHelper() }

func rgR13g(t *rgT) {
	t.mu.Lock()
	t.spGoesHelper() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func rgStartLit(t *rgT) {
	go func() {
		t.mu.Unlock() // +checklocksfail=already unlocked
	}()
}

func (t *rgT) spStartLit() {
	rgStartLit(t)
	go t.locker()
}

func rgR14(t *rgT) {
	t.mu.Lock()
	t.spStartLit() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) spNestedLit() {
	go func() {
		func() {
			t.mu.Unlock() // +checklocksfail=already unlocked
		}()
		t.mu.Lock()
		t.mu.Unlock()
	}()
	go t.locker()
}

func rgR15(t *rgT) {
	t.mu.Lock()
	t.spNestedLit() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) recoversEarly() {
	defer func() { recover() }()
	rgWork()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) callsRecovers() {
	t.recoversEarly()
	t.mu.Unlock() // +checklocksfail=already unlocked
}

func (t *rgT) spCallsRecovers() { go t.callsRecovers() }

func rgR16(t *rgT) {
	t.mu.Lock()
	t.spCallsRecovers() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgT) spMethodExpr() {
	go (*rgT).relocks(t)
	go t.locker()
}

func rgR17(t *rgT) {
	t.mu.Lock()
	t.spMethodExpr() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Silent: a goroutine that takes the lock first cannot release the caller's lock.

func (t *rgT) lockDefer() {
	t.mu.Lock()
	defer t.mu.Unlock()
	rgWork()
}

func (t *rgT) spLockDefer() { go t.lockDefer() }

func rgS1(t *rgT) {
	t.mu.Lock()
	t.spLockDefer()
	t.mu.Unlock()
}

func (t *rgT) condLock(c bool) {
	if c {
		return
	}
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spCondLock() { go t.condLock(true) }

func rgS2(t *rgT) {
	t.mu.Lock()
	t.spCondLock()
	t.mu.Unlock()
}

func (t *rgT) clear() {
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) loopsLocker(n int) {
	defer t.clear()
	for i := 0; i < n; i++ {
		t.locker()
	}
}

func (t *rgT) spLoopsLocker() { go t.loopsLocker(2) }

func rgS3(t *rgT) {
	t.mu.Lock()
	t.spLoopsLocker()
	t.mu.Unlock()
}

func (t *rgT) step() { t.locker() }

func (t *rgT) spStep() { go t.step() }

func rgS4(t *rgT) {
	t.mu.Lock()
	t.spStep()
	t.mu.Unlock()
}

func (t *rgT) litFirst() {
	f := func() {
		t.mu.Lock()
		t.mu.Unlock()
	}
	f()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spLitFirst() { go t.litFirst() }

func rgS5(t *rgT) {
	t.mu.Lock()
	t.spLitFirst()
	t.mu.Unlock()
}

func (t *rgT) ptrLocks() {
	t.pmu.Lock()
	t.pmu.Unlock()
}

func (t *rgT) spPtrLocks() { go t.ptrLocks() }

func rgS6(t *rgT) {
	t.pmu.Lock()
	t.spPtrLocks()
	t.pmu.Unlock()
}

func (t *rgT) spLitLocks() {
	go func() {
		t.mu.Lock()
		t.mu.Unlock()
	}()
	go t.locker()
}

func rgS7(t *rgT) {
	t.mu.Lock()
	t.spLitLocks()
	t.mu.Unlock()
}

func (t *rgT) workFirst() {
	rgWork()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spWorkFirst() { go t.workFirst() }

func rgS8(t *rgT) {
	t.mu.Lock()
	t.spWorkFirst()
	t.mu.Unlock()
}

func (t *rgT) spThenSelect(c chan int) {
	go t.locker()
	select {
	case <-c:
	default:
	}
}

func rgS9(t *rgT, c chan int) {
	t.mu.Lock()
	t.spThenSelect(c)
	t.mu.Unlock()
}

func (t *rgT) rlocks() {
	t.mu.RLock()
	t.mu.RUnlock()
}

func (t *rgT) spRLocks() { go t.rlocks() }

func rgS10w(t *rgT) {
	t.mu.Lock()
	t.spRLocks()
	t.mu.Unlock()
}

func rgS10r(t *rgT) {
	t.mu.RLock()
	t.spRLocks()
	t.mu.RUnlock()
}

type rgW struct {
	mu sync.Mutex
}

// +checklocksacquire:t.mu
func (t *rgW) Lock() { t.mu.Lock() }

func (t *rgW) worker() {
	t.Lock()
	t.mu.Unlock()
}

func (t *rgW) spWorker() { go t.worker() }

func rgS11(t *rgW) {
	t.mu.Lock()
	t.spWorker()
	t.mu.Unlock()
}

// +checklocks:t.mu
func (t *rgT) spHeld() { go t.locker() }

func rgS12(t *rgT) {
	t.mu.Lock()
	t.spHeld()
	t.mu.Unlock()
}

// Limit: a deferred release first keeps the report though the goroutine would block first.
func (t *rgT) deferRelease() {
	defer t.mu.Unlock()
	t.mu.Lock()
}

func (t *rgT) spDeferRelease() { go t.deferRelease() }

func rgL1(t *rgT) {
	t.mu.Lock()
	t.spDeferRelease() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Limit: a TryLock first keeps the report.
func (t *rgT) tryFirst() {
	if t.mu.TryLock() {
		// Limit: the TryLock branch is not modelled.
		t.mu.Unlock() // +checklocksfail=already unlocked
		return
	}
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spTryFirst() { go t.tryFirst() }

func rgL2(t *rgT) {
	t.mu.Lock()
	t.spTryFirst() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Limit: a go of a capture-free literal handed the receiver keeps the report.
func (t *rgT) spCaptureFree() {
	go func(u *rgT) {
		u.mu.Lock()
		u.mu.Unlock()
	}(t)
	go t.locker()
}

func rgL3(t *rgT) {
	t.mu.Lock()
	t.spCaptureFree() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Limit: a call into a cycle keeps the report.
func (t *rgT) retry(c bool) {
	if c {
		t.retry(false)
	}
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spRetry() { go t.retry(true) }

func rgL4(t *rgT) {
	t.mu.Lock()
	t.spRetry() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Limit: a lock of the same field of a value derived from the receiver first keeps the report.
func (t *rgT) parentFirst() {
	t.p.mu.Lock()
	t.p.mu.Unlock()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgT) spParentFirst() { go t.parentFirst() }

func rgL5(t *rgT) {
	t.mu.Lock()
	t.spParentFirst() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Limit: a releasing literal created before the first lock keeps the report.
func (t *rgT) litCreated() {
	f := func() {
		t.mu.Unlock() // +checklocksfail=already unlocked
	}
	t.mu.Lock()
	t.mu.Unlock()
	_ = f
}

func (t *rgT) spLitCreated() { go t.litCreated() }

func rgL6(t *rgT) {
	t.mu.Lock()
	t.spLitCreated() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Limit: a releasing method value created before the first lock keeps the report.
func (t *rgT) valueCreated() {
	f := t.unlocks
	t.mu.Lock()
	t.mu.Unlock()
	_ = f
}

func (t *rgT) spValueCreated() { go t.valueCreated() }

func rgL7(t *rgT) {
	t.mu.Lock()
	t.spValueCreated() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

type rgCache struct{ n int }

func (c *rgCache) Lock()   {}
func (c *rgCache) Unlock() {}

type rgC struct {
	mu    sync.Mutex
	pmu   *sync.Mutex
	l     sync.Locker
	cache rgCache
	wg    sync.WaitGroup
	x     int
}

func rgRel(m *sync.Mutex) {}

func rgCWork(ctx context.Context) {}

func (t *rgC) locker() {
	t.mu.Lock()
	t.mu.Unlock()
}

// Silent: a deferred call that may recover caps the summary at clean, not dead.
func (t *rgC) cancelFirst() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rgCWork(ctx)
	t.mu.Lock()
	defer t.mu.Unlock()
}

func (t *rgC) spCancelFirst() { go t.cancelFirst() }

func rgS13(t *rgC) {
	t.mu.Lock()
	t.spCancelFirst()
	t.mu.Unlock()
}

func (t *rgC) wgFirst() {
	defer t.wg.Done()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgC) spWgFirst() { go t.wgFirst() }

func rgS14m(t *rgC) {
	t.mu.Lock()
	t.spWgFirst()
	t.mu.Unlock()
}

func (t *rgC) spWgLit() {
	go func() {
		defer t.wg.Done()
		t.mu.Lock()
		t.mu.Unlock()
	}()
	go t.locker()
}

func rgS14l(t *rgC) {
	t.mu.Lock()
	t.spWgLit()
	t.mu.Unlock()
}

func (t *rgC) recoverFirst() {
	defer func() { recover() }()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgC) spRecoverFirst() { go t.recoverFirst() }

func rgS15(t *rgC) {
	t.mu.Lock()
	t.spRecoverFirst()
	t.mu.Unlock()
}

func (t *rgC) recoverRelocks() {
	defer func() { recover() }()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

func (t *rgC) spRecoverRelocks() { go t.recoverRelocks() }

func rgR22(t *rgC) {
	t.mu.Lock()
	t.spRecoverRelocks() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgC) cancelRelocks() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rgCWork(ctx)
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

func (t *rgC) spCancelRelocks() { go t.cancelRelocks() }

func rgR23(t *rgC) {
	t.mu.Lock()
	t.spCancelRelocks() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// A lock address taken before the first acquire is judged per use.
func (t *rgC) addrLocks() {
	mu := &t.mu
	mu.Lock()
	defer mu.Unlock()
}

func (t *rgC) spAddrLocks() { go t.addrLocks() }

func rgS16(t *rgC) {
	t.mu.Lock()
	t.spAddrLocks()
	t.mu.Unlock()
}

func (t *rgC) loadedLocks() {
	l := t.pmu
	l.Lock()
	defer l.Unlock()
}

func (t *rgC) spLoadedLocks() { go t.loadedLocks() }

func rgS17(t *rgC) {
	t.pmu.Lock()
	t.spLoadedLocks()
	t.pmu.Unlock()
}

func (t *rgC) addrRelocks() {
	mu := &t.mu
	mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	mu.Lock()
} // +checklocksfail=return with unexpected locks held

func (t *rgC) spAddrRelocks() { go t.addrRelocks() }

func rgR18(t *rgC) {
	t.mu.Lock()
	t.spAddrRelocks() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgC) addrHandedOff() {
	mu := &t.mu
	rgRel(mu)
	mu.Lock()
	mu.Unlock()
}

func (t *rgC) spAddrHandedOff() { go t.addrHandedOff() }

func rgR24(t *rgC) {
	t.mu.Lock()
	t.spAddrHandedOff() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgC) loadedHandedOff() {
	l := t.pmu
	rgRel(l)
	l.Lock()
	l.Unlock()
}

func (t *rgC) spLoadedHandedOff() { go t.loadedHandedOff() }

func rgR25(t *rgC) {
	t.pmu.Lock()
	t.spLoadedHandedOff() // +checklocksfail=must not hold t.pmu (
	t.pmu.Unlock()
}

func (t *rgC) addrPhi(c bool) {
	mu := &t.mu
	if c {
		mu = new(sync.Mutex)
	}
	mu.Unlock() // +checklocksfail=already unlocked
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgC) spAddrPhi() { go t.addrPhi(true) }

func rgR26(t *rgC) {
	t.mu.Lock()
	t.spAddrPhi() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// An extra hand-off of the receiver, a lock operation on it and a store through it keep the report.
func (t *rgC) pass(o *rgC) { rgUnlockIt(o) }

func rgUnlockIt(o *rgC) {}

func (t *rgC) passesSelf() {
	t.pass(t)
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgC) spPassesSelf() { go t.passesSelf() }

func rgR19(t *rgC) {
	t.mu.Lock()
	t.spPassesSelf() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgC) goesPassSelf() {
	go t.pass(t)
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgC) spGoesPassSelf() { go t.goesPassSelf() }

func rgR19g(t *rgC) {
	t.mu.Lock()
	t.spGoesPassSelf() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

type rgK struct {
	mu sync.Mutex
}

func (t *rgK) Lock() { t.mu.Lock() } // +checklocksfail=return with unexpected locks held

func (t *rgK) Unlock() { t.mu.Unlock() } // +checklocksfail=already unlocked

func (t *rgK) viaLocker() {
	sync.Locker(t).Unlock() // +checklocksfail=already unlocked
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgK) spViaLocker() { go t.viaLocker() }

func rgR20(t *rgK) {
	t.mu.Lock()
	t.spViaLocker() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

type rgZ struct {
	mu sync.Mutex
	x  int
}

func (t *rgZ) resets() {
	*t = rgZ{}
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgZ) spResets() { go t.resets() }

func rgR21(t *rgZ) {
	t.mu.Lock()
	t.spResets() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgZ) captures() {
	f := func() { _ = t.x }
	t.mu.Lock()
	f()
	t.mu.Unlock()
}

func rgReadX(t *rgZ) int { return t.x }

func (t *rgZ) spCaptures() { go t.captures() }

func rgS19(t *rgZ) {
	t.mu.Lock()
	t.spCaptures()
	t.mu.Unlock()
}

// Limit: a function named like an acquire that is not a lock operation keeps the report.
func (t *rgC) cacheFirst() {
	t.cache.Lock()
	t.cache.Unlock()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgC) spCacheFirst() { go t.cacheFirst() }

func rgL8(t *rgC) {
	t.mu.Lock()
	t.spCacheFirst() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Limit: an interface lock field keeps the report.
func (t *rgC) ifaceFirst() {
	t.l.Lock()
	t.l.Unlock()
}

func (t *rgC) spIfaceFirst() { go t.ifaceFirst() }

func rgL9(t *rgC) {
	t.l.Lock()
	t.spIfaceFirst() // +checklocksfail=must not hold t.l (
	t.l.Unlock()
}

// Limit: a use of a pointer lock field other than to lock it keeps the report.
func (t *rgC) nilChecked() {
	if t.pmu != nil {
		t.pmu.Lock()
		t.pmu.Unlock()
	}
}

func (t *rgC) spNilChecked() { go t.nilChecked() }

func rgL10(t *rgC) {
	t.pmu.Lock()
	t.spNilChecked() // +checklocksfail=must not hold t.pmu (
	t.pmu.Unlock()
}

var rgF func()

// Limit: an own method that defers a function value is never taken to lock first.
func (t *rgC) lockIt() {
	defer rgF()
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

func (t *rgC) worker() {
	t.lockIt()
	t.mu.Unlock() // +checklocksfail=already unlocked
}

func (t *rgC) spWorker() { go t.worker() }

func rgL11(t *rgC) {
	t.mu.Lock()
	t.spWorker() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// A lock operation on the receiver itself takes its own method's answer.
type rgPMutex struct{ mu, aux sync.Mutex }

func (t *rgPMutex) Lock()   { t.mu.Lock() }   // +checklocksfail=return with unexpected locks held
func (t *rgPMutex) Unlock() { t.mu.Unlock() } // +checklocksfail=already unlocked

func (t *rgPMutex) worker() {
	t.Lock()
	t.aux.Lock()
	t.aux.Unlock()
	t.Unlock()
}

func (t *rgPMutex) spWorker() { go t.worker() }

func rgS20(t *rgPMutex) {
	t.aux.Lock()
	t.spWorker()
	t.aux.Unlock()
}

func (t *rgPMutex) unlockFirst() {
	t.Unlock() // +checklocksfail=already unlocked
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgPMutex) spUnlockFirst() { go t.unlockFirst() }

func rgR31(t *rgPMutex) {
	t.mu.Lock()
	t.spUnlockFirst() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// Only a store through the receiver is a store to the receiver; a rebind of it is not.
type rgXW struct {
	mu sync.Mutex
	x  int // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
}

func (t *rgXW) locker() {
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgXW) rebinds() {
	go func() {
		t = &rgXW{}
		t.mu.Lock()
		t.mu.Unlock()
	}()
	go t.locker()
}

func rgS21(t *rgXW) {
	t.mu.Lock()
	t.rebinds()
	t.mu.Unlock()
}

func (t *rgXW) cellResets() {
	go func() {
		*t = rgXW{}
		t.mu.Lock()
		t.mu.Unlock()
	}()
	go t.locker()
}

func rgR27(t *rgXW) {
	t.mu.Lock()
	t.cellResets() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgXW) storeFirst() {
	f := func() { _ = t.x }
	*t = rgXW{}
	t.mu.Lock()
	f()
	t.mu.Unlock()
}

func (t *rgXW) spStoreFirst() { go t.storeFirst() }

func rgR28(t *rgXW) {
	t.mu.Lock()
	t.spStoreFirst() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgXW) storeInClosure() {
	f := func() { *t = rgXW{} }
	f()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgXW) spStoreInClosure() { go t.storeInClosure() }

func rgR28l(t *rgXW) {
	t.mu.Lock()
	t.spStoreInClosure() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

// A call, defer or go of a function held in a field of the receiver may release the lock unseen.
type rgCB struct {
	mu     sync.Mutex
	x      int
	onDone func()
	conn   io.Closer
}

func (t *rgCB) deferredFn() {
	defer t.onDone()
	if t.x > 0 {
		return
	}
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgCB) spDeferredFn() { go t.deferredFn() }

func rgR29(t *rgCB) {
	t.mu.Lock()
	t.spDeferredFn() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgCB) calledFn() {
	t.onDone()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgCB) spCalledFn() { go t.calledFn() }

func rgR30(t *rgCB) {
	t.mu.Lock()
	t.spCalledFn() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgCB) startedFn() {
	go t.onDone()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgCB) spStartedFn() { go t.startedFn() }

func rgR30g(t *rgCB) {
	t.mu.Lock()
	t.spStartedFn() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

func (t *rgCB) closesFirst() {
	defer t.conn.Close()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgCB) spClosesFirst() { go t.closesFirst() }

// Limit: an interface method of a field is not seen.
func rgS22(t *rgCB) {
	t.mu.Lock()
	t.spClosesFirst()
	t.mu.Unlock()
}

func (t *rgCB) cancelCaptured(c bool) {
	var cancel func()
	if c {
		cancel = func() {}
	}
	f := func() { cancel() }
	defer cancel()
	f()
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgCB) spCancelCaptured() { go t.cancelCaptured(true) }

func rgS23(t *rgCB) {
	t.mu.Lock()
	t.spCancelCaptured()
	t.mu.Unlock()
}

// Limit: a receiver handed inside a variadic argument is not seen.
func (t *rgC) passAll(os ...*rgC) {
	for _, o := range os {
		rgUnlockIt(o)
	}
}

func (t *rgC) passesVariadic() {
	t.passAll(t)
	t.mu.Lock()
	t.mu.Unlock()
}

func (t *rgC) spPassesVariadic() { go t.passesVariadic() }

func rgL12(t *rgC) {
	t.mu.Lock()
	t.spPassesVariadic()
	t.mu.Unlock()
}
