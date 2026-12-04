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

// A method that unlocks and relocks its receiver's lock excludes only callers holding it for reading.

package synthexclude

import "sync"

type rmT struct {
	mu sync.RWMutex

	// +checklocks:mu
	n int

	i rmWiper
}

type rmWiper interface{ Wipe() }

func rmWork() {}

func rmHelper() {}

func rmSeq(yield func() bool) { yield() }

// +checklocksacquire:x.mu
func rmLockT(x *rmT) {
	x.mu.Lock()
}

// +checklocksrelease:x.mu
func rmUnlockT(x *rmT) {
	x.mu.Unlock()
}

func rmUnlockPtr(m *sync.RWMutex) {}

func (t *rmT) relocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	rmWork()
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

func (t *rmT) locker() {
	t.mu.Lock()
	t.n++
	t.mu.Unlock()
}

func (t *rmT) unlocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked
}

func (t *rmT) get() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.n
}

// +checklocks:t.mu
func rmWriteRelocks(t *rmT) {
	t.relocks()
}

// +checklocksread:t.mu
func rmReadRelocks(t *rmT) {
	t.relocks() // +checklocksfail=for reading
}

// A wrapper that only calls such a method while holding the lock is treated the same way.

func (t *rmT) wrapsRelocks() {
	t.relocks()
}

// +checklocks:t.mu
func rmWriteWrapsRelocks(t *rmT) {
	t.wrapsRelocks()
}

// +checklocksread:t.mu
func rmReadWrapsRelocks(t *rmT) {
	t.wrapsRelocks() // +checklocksfail=for reading
}

// A deferred call of a source function that cannot recover leaves the restore alone.

func (t *rmT) relocksDefersHelper() {
	defer rmHelper()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksDefersHelper(t *rmT) {
	t.relocksDefersHelper()
}

// A method that unlocks then read-locks takes the lock for reading only.

func (t *rmT) unlocksThenRLocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	rmWork()
	t.mu.RLock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteUnlocksThenRLocks(t *rmT) {
	t.unlocksThenRLocks() // +checklocksfail=must not hold t.mu exclusively
}

// +checklocksread:t.mu
func rmReadUnlocksThenRLocks(t *rmT) {
	t.unlocksThenRLocks()
}

// A path that returns before the lock is taken back.

func (t *rmT) earlyReturn(c bool) { // +checklocksfail=incompatible return states
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	if c {
		return
	}
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteEarlyReturn(t *rmT) {
	t.earlyReturn(true) // +checklocksfail=must not hold t.mu (
}

// A method that takes the lock between the release and the retake.

func (t *rmT) unlocksThenLocker() {
	t.mu.Unlock() // +checklocksfail=already unlocked
	t.locker()
}

// +checklocks:t.mu
func rmWriteUnlocksThenLocker(t *rmT) {
	t.unlocksThenLocker() // +checklocksfail=must not hold t.mu (
}

// A method that restores the lock is not enough between the release and the retake.

func (t *rmT) unlocksThenRelocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked
	t.relocks()
}

// +checklocks:t.mu
func rmWriteUnlocksThenRelocks(t *rmT) {
	t.unlocksThenRelocks() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) unlocksTwice() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteUnlocksTwice(t *rmT) {
	t.unlocksTwice() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenClosureUnlock() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	func() { t.mu.Unlock() }()
}

// +checklocks:t.mu
func rmWriteRelocksThenClosureUnlock(t *rmT) {
	t.relocksThenClosureUnlock() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenUnlock() {
	t.relocks()
	t.mu.Unlock() // +checklocksfail=already unlocked
}

// +checklocks:t.mu
func rmWriteRelocksThenUnlock(t *rmT) {
	t.relocksThenUnlock() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) defersClosureUnlock() {
	defer func() { t.mu.Unlock() }()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
}

// +checklocks:t.mu
func rmWriteDefersClosureUnlock(t *rmT) {
	t.defersClosureUnlock() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) defersUnlocks() {
	defer t.unlocks()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteDefersUnlocks(t *rmT) {
	t.defersUnlocks() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenUnlocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	t.unlocks()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenUnlocks(t *rmT) {
	t.relocksThenUnlocks() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksViaMethodValue() {
	u := t.mu.Unlock
	u() // +checklocksfail=already unlocked
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksViaMethodValue(t *rmT) {
	t.relocksViaMethodValue() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenMethodValue() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	u := t.mu.Unlock
	u()
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenMethodValue(t *rmT) {
	t.relocksThenMethodValue() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenUnlocksMethod() {
	t.relocks()
	t.unlocks()
}

// +checklocks:t.mu
func rmWriteRelocksThenUnlocksMethod(t *rmT) {
	t.relocksThenUnlocksMethod() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksDefersIface() {
	defer t.i.Wipe()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksDefersIface(t *rmT) {
	t.relocksDefersIface() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenPanics() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	panic("done")
}

// +checklocks:t.mu
func rmWriteRelocksThenPanics(t *rmT) {
	t.relocksThenPanics() // +checklocksfail=must not hold t.mu (
}

// A hand-written exclusion of writers only widens to readers and writers.

// +checklocksexcludewrite:t.mu
func (t *rmT) excludeWriteRelocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteExcludeWriteRelocks(t *rmT) {
	t.excludeWriteRelocks() // +checklocksfail=must not hold t.mu (
}

// +checklocksread:t.mu
func rmReadExcludeWriteRelocks(t *rmT) {
	t.excludeWriteRelocks() // +checklocksfail=must not hold t.mu (
}

// +checklocksexclude:t.mu
func (t *rmT) excludeRelocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteExcludeRelocks(t *rmT) {
	t.excludeRelocks() // +checklocksfail=must not hold t.mu (
}

// +checklocksread:t.mu
func rmReadExcludeRelocks(t *rmT) {
	t.excludeRelocks() // +checklocksfail=must not hold t.mu (
}

// A spawned acquisition before or after the restore keeps the answer for every holder.

func (t *rmT) relocksThenSpawns() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	go t.locker()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenSpawns(t *rmT) {
	t.relocksThenSpawns() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) spawnsThenRelocks() {
	go t.locker()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteSpawnsThenRelocks(t *rmT) {
	t.spawnsThenRelocks() // +checklocksfail=must not hold t.mu (
}

// Two methods restoring the lock through each other, one of which also reads it.

func (t *rmT) ping(c bool) {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	if c {
		t.pong(false) // +checklocksfail=must not hold t.mu (
	}
} // +checklocksfail=return with unexpected locks held

func (t *rmT) pong(c bool) {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	if c {
		t.ping(false) // +checklocksfail=must not hold t.mu (
	}
	t.mu.RLock() // +checklocksfail=already locked
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWritePing(t *rmT) {
	t.ping(true) // +checklocksfail=must not hold t.mu (
}

// A helper annotated to take or drop the lock, handed the receiver.

func (t *rmT) relocksThenLockHelper() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	rmLockT(t) // +checklocksfail=attempt to acquire x.mu
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenLockHelper(t *rmT) {
	t.relocksThenLockHelper() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenUnlockHelper() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	rmUnlockT(t)
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenUnlockHelper(t *rmT) {
	t.relocksThenUnlockHelper() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksAroundPtr() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	rmUnlockPtr(&t.mu)
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksAroundPtr(t *rmT) {
	t.relocksAroundPtr() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksDefersUnlock() {
	defer t.mu.Unlock()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
}

// +checklocks:t.mu
func rmWriteRelocksDefersUnlock(t *rmT) {
	t.relocksDefersUnlock() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksOnOnePath(c bool) { // +checklocksfail=incompatible return states
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	if c {
		t.mu.Lock()
	}
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksOnOnePath(t *rmT) {
	t.relocksOnOnePath(true) // +checklocksfail=must not hold t.mu (
}

func (t *rmT) defersRelocks() {
	defer t.relocks()
}

// +checklocks:t.mu
func rmWriteDefersRelocks(t *rmT) {
	t.defersRelocks() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenGet() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	t.get() // +checklocksfail=must not hold t.mu (
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenGet(t *rmT) {
	t.relocksThenGet() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksOther(o *rmT) {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	o.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	o.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksOther(t, o *rmT) {
	t.relocksOther(o) // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksDefersRecover() {
	defer func() { _ = recover() }()
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksDefersRecover(t *rmT) {
	t.relocksDefersRecover() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksDefersMethodValue() {
	f := t.locker
	defer f()     // +checklocksfail=must not hold t.mu (
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksDefersMethodValue(t *rmT) {
	t.relocksDefersMethodValue() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksDefersInRangeBody() {
	for range rmSeq {
		defer t.i.Wipe()
	}
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksDefersInRangeBody(t *rmT) {
	t.relocksDefersInRangeBody() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenReadsOnPanicPath(c bool) {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	if c {
		t.mu.RLock() // +checklocksfail=already locked
		panic("done")
	}
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenReadsOnPanicPath(t *rmT) {
	t.relocksThenReadsOnPanicPath(true) // +checklocksfail=must not hold t.mu (
}

type rmG[X any] struct {
	mu sync.RWMutex
	v  X
}

func (g *rmG[X]) unlocks() {
	g.mu.Unlock() // +checklocksfail=already unlocked
}

func (g *rmG[X]) relocksThenUnlocks() {
	g.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	g.mu.Lock()
	g.unlocks()
} // +checklocksfail=return with unexpected locks held

// +checklocks:g.mu
func rmWriteRelocksThenUnlocksGeneric(g *rmG[int]) {
	g.relocksThenUnlocks() // +checklocksfail=must not hold g.mu (
}

type rmLk struct{}

func (rmLk) Lock() {}

func (rmLk) Unlock() {}

type rmN struct {
	mu sync.RWMutex
	c  rmLk // +checklocksfail=may require checklocks annotation
}

func (t *rmN) relocksThenNamedLock() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	t.c.Lock()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenNamedLock(t *rmN) {
	t.relocksThenNamedLock() // +checklocksfail=must not hold t.mu (
}

// +checklockslocktype
type rmNest struct{}

func (n *rmNest) Lock()              {}
func (n *rmNest) Unlock()            {}
func (n *rmNest) NestedLock(i int)   {}
func (n *rmNest) NestedUnlock(i int) {}

type rmNestHolder struct{ n rmNest }

func (h *rmNestHolder) relocks() {
	h.n.NestedUnlock(0) // +checklocksfail=already unlocked +lockgapfail=taken again
	h.n.NestedLock(0)
} // +checklocksfail=return with unexpected locks held

// +checklocks:h.n
func rmWriteNestedRelocks(h *rmNestHolder) {
	h.relocks()
}

func (t *rmT) relocksThenUnlockHelperOnly() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	rmUnlockT(t)
}

// +checklocks:t.mu
func rmWriteRelocksThenUnlockHelperOnly(t *rmT) {
	t.relocksThenUnlockHelperOnly() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenBoundUnlocks() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	f := t.unlocks
	f()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenBoundUnlocks(t *rmT) {
	t.relocksThenBoundUnlocks() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenBoundLocker() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	f := t.locker
	f() // +checklocksfail=must not hold t.mu (
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenBoundLocker(t *rmT) {
	t.relocksThenBoundLocker() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) locksViaValues() {
	l := t.mu.Lock
	l()
	u := t.mu.Unlock
	u()
}

func (t *rmT) relocksThenLocksViaValues() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	t.locksViaValues()
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenLocksViaValues(t *rmT) {
	t.relocksThenLocksViaValues() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenMethodExpression() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	(*rmT).locker(t) // +checklocksfail=must not hold t.mu (
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenMethodExpression(t *rmT) {
	t.relocksThenMethodExpression() // +checklocksfail=must not hold t.mu (
}

func (t *rmT) relocksThenMethodExpressionValue() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.Lock()
	g := (*rmT).locker
	g(t) // +checklocksfail=must not hold t.mu (
} // +checklocksfail=return with unexpected locks held

// +checklocks:t.mu
func rmWriteRelocksThenMethodExpressionValue(t *rmT) {
	t.relocksThenMethodExpressionValue() // +checklocksfail=must not hold t.mu (
}
