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

// A method that read-locks its receiver's lock on every path excludes a holder in any mode.

package synthexclude

import "sync"

type rrIface interface{ Wipe() }

// ReentrantRWMutex is recognised by its name only.
type ReentrantRWMutex struct{ mu sync.RWMutex }

func (m *ReentrantRWMutex) Lock()    { m.mu.Lock() }    // +checklocksfail=return with unexpected locks held
func (m *ReentrantRWMutex) Unlock()  { m.mu.Unlock() }  // +checklocksfail=already unlocked
func (m *ReentrantRWMutex) RLock()   { m.mu.RLock() }   // +checklocksfail=return with unexpected locks held
func (m *ReentrantRWMutex) RUnlock() { m.mu.RUnlock() } // +checklocksfail=already unlocked

type rrT struct {
	mu    sync.RWMutex
	g     sync.RWMutex
	other sync.Mutex
	p     *sync.RWMutex
	r     ReentrantRWMutex
	l     sync.Locker
	i     rrIface
	n     int
}

func rrWork() {}

// Read holder reports.

func (t *rrT) rlockFirst() {
	t.mu.RLock()
	defer t.mu.RUnlock()
	rrWork()
}

func rrCallRlockFirst(t *rrT) {
	t.mu.RLock()
	t.rlockFirst() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func (t *rrT) loopReturn() {
	for {
		t.mu.RLock()
		rrWork()
		t.mu.RUnlock()
		return
	}
}

func rrCallLoopReturn(t *rrT) {
	t.mu.RLock()
	t.loopReturn() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func (t *rrT) wrapsRlockFirst() { t.rlockFirst() }

func rrCallWrapsRlockFirst(t *rrT) {
	t.mu.RLock()
	t.wrapsRlockFirst() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func (t *rrT) chainsTwo() { t.wrapsRlockFirst() }

func rrCallChainsTwo(t *rrT) {
	t.mu.RLock()
	t.chainsTwo() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func (t *rrT) locksOtherFirst() {
	t.other.Lock()
	t.other.Unlock()
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallLocksOtherFirst(t *rrT) {
	t.mu.RLock()
	t.locksOtherFirst() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

// +checklocksexcludewrite:t.mu
func (t *rrT) handWritten() {
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallHandWritten(t *rrT) {
	t.mu.RLock()
	t.handWritten() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func rrCallRlockFirstWrite(t *rrT) {
	t.mu.Lock()
	t.rlockFirst() // +checklocksfail=must not hold t.mu (
	t.mu.Unlock()
}

type rrEmbedded struct {
	sync.RWMutex
}

func (t *rrEmbedded) get() {
	t.RLock()
	defer t.RUnlock()
}

func rrCallEmbedded(t *rrEmbedded) {
	t.RLock()
	defer t.RUnlock()
	t.get() // +checklocksfail=must not hold t.RWMutex (
}

type rrGeneric[X any] struct {
	mu sync.RWMutex
}

func (t *rrGeneric[X]) get() {
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallGeneric(t *rrGeneric[int]) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	t.get() // +checklocksfail=must not hold t.mu (
}

// +checklockslocktype
type rrLock struct{ n int }

func (l *rrLock) Lock()    {}
func (l *rrLock) Unlock()  {}
func (l *rrLock) RLock()   {}
func (l *rrLock) RUnlock() {}

type rrDeclared struct {
	l rrLock
}

func (t *rrDeclared) get() {
	t.l.RLock()
	defer t.l.RUnlock()
}

func rrCallDeclared(t *rrDeclared) {
	t.l.RLock()
	defer t.l.RUnlock()
	t.get() // +checklocksfail=must not hold t.l (
}

type rrDeclaredEmbedded struct {
	rrLock
}

func (t *rrDeclaredEmbedded) get() {
	t.RLock()
	defer t.RUnlock()
}

func rrCallDeclaredEmbedded(t *rrDeclaredEmbedded) {
	t.RLock()
	defer t.RUnlock()
	t.get() // +checklocksfail=must not hold t.rrLock (
}

// Read holder silent.

func (t *rrT) dropRead() {
	t.mu.RUnlock() // +checklocksfail=already unlocked
}

func (t *rrT) dropsFirst() {
	t.dropRead()
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallDropsFirst(t *rrT) {
	t.mu.RLock()
	t.dropsFirst()
	t.mu.RUnlock()
}

// +checklocksreleaseread:t.mu
func rrUnlockR(t *rrT) {
	t.mu.RUnlock()
}

func (t *rrT) helperDropsFirst() {
	rrUnlockR(t) // +checklocksfail=must hold|attempt to release
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallHelperDropsFirst(t *rrT) {
	t.mu.RLock()
	t.helperDropsFirst()
	t.mu.RUnlock()
}

func (t *rrT) closureDropsFirst() {
	func() {
		t.mu.RUnlock() // +checklocksfail=already unlocked
	}()
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallClosureDropsFirst(t *rrT) {
	t.mu.RLock()
	t.closureDropsFirst()
	t.mu.RUnlock()
}

func (t *rrT) valueDropsFirst() {
	u := t.mu.RUnlock
	u()
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallValueDropsFirst(t *rrT) {
	t.mu.RLock()
	t.valueDropsFirst()
	t.mu.RUnlock()
}

func (t *rrT) lockerDropsFirst() {
	t.mu.RLocker().Unlock() // +checklocksfail=already unlocked
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallLockerDropsFirst(t *rrT) {
	t.mu.RLock()
	t.lockerDropsFirst()
	t.mu.RUnlock()
}

func (t *rrT) ifaceFirst() {
	t.i.Wipe()
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallIfaceFirst(t *rrT) {
	t.mu.RLock()
	t.ifaceFirst()
	t.mu.RUnlock()
}

func (t *rrT) unlockFirst() {
	t.mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallUnlockFirst(t *rrT) {
	t.mu.RLock()
	t.unlockFirst()
	t.mu.RUnlock()
}

func (t *rrT) runlockFirst() {
	t.mu.RUnlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallRunlockFirst(t *rrT) {
	t.mu.RLock()
	t.runlockFirst()
	t.mu.RUnlock()
}

func (t *rrT) recovers(c bool) {
	defer func() { recover() }()
	if c {
		panic(c)
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallRecovers(t *rrT) {
	t.mu.RLock()
	t.recovers(false)
	t.mu.RUnlock()
}

func (t *rrT) triesFirst() {
	if t.mu.TryRLock() {
		t.mu.RUnlock() // +checklocksfail=already unlocked
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallTriesFirst(t *rrT) {
	t.mu.RLock()
	t.triesFirst()
	t.mu.RUnlock()
}

func (t *rrT) loopsOnly(n int) {
	for range n {
		t.mu.RLock()
		t.mu.RUnlock()
	}
}

func rrCallLoopsOnly(t *rrT) {
	t.mu.RLock()
	t.loopsOnly(1)
	t.mu.RUnlock()
}

func (t *rrT) loopsDrops(n int) {
	for range n {
		t.dropRead()
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallLoopsDrops(t *rrT) {
	t.mu.RLock()
	t.loopsDrops(1)
	t.mu.RUnlock()
}

func (t *rrT) rlockG() {
	t.g.RLock()
	defer t.g.RUnlock()
}

func (t *rrT) otherFieldFirst(c bool) {
	t.rlockG()
	if c {
		return
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallOtherFieldFirst(t *rrT) {
	t.mu.RLock()
	t.otherFieldFirst(false)
	t.mu.RUnlock()
}

func (t *rrT) pointerDropsFirst() {
	t.p.RUnlock() // +checklocksfail=already unlocked
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallPointerDropsFirst(t *rrT) {
	t.mu.RLock()
	t.pointerDropsFirst()
	t.mu.RUnlock()
}

// +checklockslocktype
type rrOpaque struct{ n int }

func (l *rrOpaque) RLock()   {}
func (l *rrOpaque) RUnlock() {}

type rrV struct{ l rrOpaque }

func (v rrV) get() {
	v.l.RLock()
	defer v.l.RUnlock()
}

func (v *rrV) wrapV() { v.get() }

func rrCallWrapV(v *rrV) {
	v.l.RLock()
	v.wrapV()
	v.l.RUnlock()
}

type rrInner struct{ mu sync.RWMutex }

func (i *rrInner) get() {
	i.mu.RLock()
	defer i.mu.RUnlock()
}

type rrOuter struct{ rrInner }

func (o *rrOuter) wrap() { o.get() }

func rrCallOuter(o *rrOuter) {
	o.mu.RLock()
	o.wrap()
	o.mu.RUnlock()
}

func (t *rrT) resetsFirst() {
	t.mu = sync.RWMutex{}
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallResetsFirst(t *rrT) {
	t.mu.RLock()
	t.resetsFirst()
	t.mu.RUnlock()
}

func (t *rrT) oneBranch(c bool) {
	if c {
		t.mu.RLock()
		defer t.mu.RUnlock()
	}
}

func rrCallOneBranch(t *rrT) {
	t.mu.RLock()
	t.oneBranch(true) // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func (t *rrT) flagged(lock bool) {
	if lock {
		t.mu.RLock()
		defer t.mu.RUnlock()
	}
	rrWork()
}

func (t *rrT) wrapsFlagged() { t.flagged(false) }

func rrCallWrapsFlagged(t *rrT) {
	t.mu.RLock()
	t.wrapsFlagged()
	t.mu.RUnlock()
}

func (t *rrT) pointerField() {
	t.p.RLock()
	defer t.p.RUnlock()
}

func rrCallPointerField(t *rrT) {
	t.p.RLock()
	t.pointerField()
	t.p.RUnlock()
}

func (t *rrT) reentrantField() {
	t.r.RLock()
	defer t.r.RUnlock()
}

func rrCallReentrantField(t *rrT) {
	t.r.RLock()
	t.reentrantField()
	t.r.RUnlock()
}

func (t *rrT) lockerFirst() {
	t.l.Lock()
	t.l.Unlock()
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallLockerFirst(t *rrT) {
	t.mu.RLock()
	t.lockerFirst()
	t.mu.RUnlock()
}

func (t *rrT) defersRLock() {
	defer t.mu.RLock()
} // +checklocksfail=return with unexpected locks held

func rrCallDefersRLock(t *rrT) {
	t.mu.RLock()
	t.defersRLock()
	t.mu.RUnlock()
}

// A blocking channel operation before the read lock is unseen.

type rrChan struct {
	mu   sync.RWMutex
	ch   chan *rrChan
	done chan struct{}
	a    chan int
	b    chan int
}

func (t *rrChan) handoff() {
	t.ch <- t
	<-t.done
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallHandoff(t *rrChan) {
	t.mu.RLock()
	t.handoff()
	t.mu.RUnlock()
}

func (t *rrChan) selects() {
	select {
	case <-t.a:
	case <-t.b:
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallSelects(t *rrChan) {
	t.mu.RLock()
	t.selects()
	t.mu.RUnlock()
}

// A send or a receive alone is unseen; close and a select with default cannot wait.

func (t *rrChan) sendOnly() {
	t.ch <- t
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallSendOnly(t *rrChan) {
	t.mu.RLock()
	t.sendOnly()
	t.mu.RUnlock()
}

func (t *rrChan) recvOnly() {
	<-t.done
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallRecvOnly(t *rrChan) {
	t.mu.RLock()
	t.recvOnly()
	t.mu.RUnlock()
}

func (t *rrChan) closes() {
	close(t.done)
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallCloses(t *rrChan) {
	t.mu.RLock()
	t.closes() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

func (t *rrChan) polls() {
	select {
	case t.ch <- t:
	default:
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallPolls(t *rrChan) {
	t.mu.RLock()
	t.polls() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

// The caller's lock state is merged at the join, so the report is a known limit.

func rrCondRead(t *rrT, c bool) { // +checklocksfail=incompatible return states
	if c {
		t.mu.RLock()
	}
	rrWork()
	if c {
		t.mu.RUnlock() // +checklocksfail=already unlocked or locked differently
	}
	t.rlockFirst() // +checklocksfail=must not hold t.mu (
} // +checklocksfail=return with unexpected locks held

type rrS struct {
	mu sync.RWMutex
	s  []int
}

func (t *rrS) spawnsFirst() {
	go rrWork()
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallSpawnsFirst(t *rrS) {
	t.mu.RLock()
	t.spawnsFirst()
	t.mu.RUnlock()
}

func (t *rrS) resetsAll() {
	*t = rrS{}
	t.mu.RLock()
	defer t.mu.RUnlock()
}

func rrCallResetsAll(t *rrS) {
	t.mu.RLock()
	t.resetsAll()
	t.mu.RUnlock()
}

func (t *rrS) lensFirst() int {
	n := len(t.s)
	t.mu.RLock()
	defer t.mu.RUnlock()
	return n
}

func rrCallLensFirst(t *rrS) {
	t.mu.RLock()
	t.lensFirst() // +checklocksfail=must not hold t.mu (
	t.mu.RUnlock()
}

type rrVP struct{ p *sync.RWMutex }

func (v rrVP) get() {
	v.p.RLock()
	defer v.p.RUnlock()
}

func rrCallVP(v *rrVP) {
	v.p.RLock()
	v.get()
	v.p.RUnlock()
}
