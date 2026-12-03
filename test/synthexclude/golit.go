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

// A lock taken in a function literal started with go counts when the method then waits for it.

package synthexclude

import (
	"sync"
	"time"
)

type glWaiter interface{ Wait() }

type glO struct{ ch chan int }

func (o *glO) take(t *glT) { <-o.ch }

type glT struct {
	mu   sync.Mutex
	rw   sync.RWMutex
	wg   sync.WaitGroup
	done chan struct{}
	ch   chan int
	w    glWaiter
	n    int
}

// Wait is a plain function named like the method it stands for.
func Wait(c chan struct{}) { <-c }

func glWaitAll(wg *sync.WaitGroup) { wg.Wait() }

func (t *glT) glLocks() { t.mu.Lock(); t.mu.Unlock() }

// Report: the method waits after starting the literal.

func (t *glT) viaWG() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); t.mu.Lock(); t.mu.Unlock() }()
	wg.Wait()
}

func (t *glT) viaRecv() {
	done := make(chan struct{})
	go func() { t.mu.Lock(); t.mu.Unlock(); close(done) }()
	<-done
}

func (t *glT) viaSend() {
	c := make(chan int)
	go func() { t.mu.Lock(); t.mu.Unlock(); <-c }()
	c <- 1
}

func (t *glT) viaSelectOnly(a, b chan int) {
	go func() { t.mu.Lock(); t.mu.Unlock(); a <- 1 }()
	select {
	case <-a:
	case <-b:
	}
}

func (t *glT) viaInvoke() {
	go func() { t.mu.Lock(); t.mu.Unlock() }()
	t.w.Wait()
}

func (t *glT) viaFunc() {
	done := make(chan struct{})
	go func() { t.mu.Lock(); t.mu.Unlock(); close(done) }()
	Wait(done)
}

func (t *glT) deferBefore() {
	var wg sync.WaitGroup
	wg.Add(1)
	defer wg.Wait()
	go func() { defer wg.Done(); t.mu.Lock(); t.mu.Unlock() }()
}

func (t *glT) deferAfter() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); t.mu.Lock(); t.mu.Unlock() }()
	defer wg.Wait()
}

func (t *glT) deferClosure() {
	var wg sync.WaitGroup
	wg.Add(1)
	defer func() { wg.Wait() }()
	go func() { defer wg.Done(); t.mu.Lock(); t.mu.Unlock() }()
}

func (t *glT) fanOut(n int) {
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); t.mu.Lock(); t.mu.Unlock() }()
	}
	wg.Wait()
}

func (t *glT) inPlace() {
	done := make(chan struct{})
	func() {
		go func() { t.mu.Lock(); t.mu.Unlock(); close(done) }()
	}()
	<-done
}

func (t *glT) twoDeep() {
	done := make(chan struct{})
	func() {
		func() {
			go func() { t.mu.Lock(); t.mu.Unlock(); close(done) }()
		}()
	}()
	<-done
}

func (t *glT) twoSites(c bool) {
	done := make(chan struct{})
	f := func() { t.mu.Lock(); t.mu.Unlock(); close(done) }
	if c {
		go f()
		return
	}
	go f()
	<-done
}

func (t *glT) waitIt() { <-t.done }

func (t *glT) handedWait() {
	go func() { t.mu.Lock(); t.mu.Unlock(); close(t.done) }()
	t.waitIt()
}

func (t *glT) recA(n int) {
	if n > 0 {
		t.recB(n - 1)
	}
}

func (t *glT) recB(n int) {
	t.recA(n)
	<-t.done
}

func (t *glT) handedRecursive() {
	go func() { t.mu.Lock(); t.mu.Unlock(); close(t.done) }()
	t.recA(1)
}

func (t *glT) captureFreeWait(d chan struct{}) {
	go func() { t.mu.Lock(); t.mu.Unlock(); close(d) }()
	func(c chan struct{}) { <-c }(d)
}

func (t *glT) deferredSpawner() {
	defer func() {
		done := make(chan struct{})
		go func() { t.mu.Lock(); t.mu.Unlock(); close(done) }()
		<-done
	}()
}

func (t *glT) nestedWaited() {
	done := make(chan struct{})
	go func() {
		go func() { t.mu.Lock(); t.mu.Unlock(); close(done) }()
	}()
	<-done
}

func zpH(a, b *glT) { b.waitIt() }

// The wait is in a function handed the receiver in its second position.
func (t *glT) handedTwice() {
	go func() { t.mu.Lock(); t.mu.Unlock(); close(t.done) }()
	zpH(t, t)
}

// Same shape as a call of the literal in place, so it is reported alike.
func (t *glT) unlockFirst() {
	t.rw.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	d := make(chan struct{})
	go func() { t.rw.Lock(); t.rw.Unlock(); close(d) }()
	<-d
	t.rw.Lock()
} // +checklocksfail=return with unexpected locks held

func (t *glT) callsWaited() { t.viaRecv() }

func (t *glT) waitedThenGo() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { t.mu.Lock(); t.mu.Unlock(); wg.Done() }()
	func() { wg.Wait() }()
	go t.glLocks()
}

func (t *glT) goesWaiter() {
	go t.viaRecv()
	<-t.done
}

func (t *glT) calledAndSpawned() {
	f := func() { t.mu.Lock(); t.n++; t.mu.Unlock() }
	f()
	go f()
}

func (t *glT) readsThenWrites() {
	t.rw.RLock()
	t.n++
	t.rw.RUnlock()
	done := make(chan struct{})
	go func() { t.rw.Lock(); t.rw.Unlock(); close(done) }()
	<-done
}

func glHoldWG(t *glT) {
	t.mu.Lock()
	t.viaWG() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldRecv(t *glT) {
	t.mu.Lock()
	t.viaRecv() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldSend(t *glT) {
	t.mu.Lock()
	t.viaSend() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldSelectOnly(t *glT, a, b chan int) {
	t.mu.Lock()
	t.viaSelectOnly(a, b) // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldInvoke(t *glT) {
	t.mu.Lock()
	t.viaInvoke() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldFunc(t *glT) {
	t.mu.Lock()
	t.viaFunc() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldDeferBefore(t *glT) {
	t.mu.Lock()
	t.deferBefore() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldDeferAfter(t *glT) {
	t.mu.Lock()
	t.deferAfter() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldDeferClosure(t *glT) {
	t.mu.Lock()
	t.deferClosure() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldFanOut(t *glT) {
	t.mu.Lock()
	t.fanOut(2) // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldInPlace(t *glT) {
	t.mu.Lock()
	t.inPlace() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldTwoDeep(t *glT) {
	t.mu.Lock()
	t.twoDeep() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldTwoSites(t *glT) {
	t.mu.Lock()
	t.twoSites(true) // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldHandedWait(t *glT) {
	t.mu.Lock()
	t.handedWait() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldHandedRecursive(t *glT) {
	t.mu.Lock()
	t.handedRecursive() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldCaptureFreeWait(t *glT) {
	t.mu.Lock()
	t.captureFreeWait(make(chan struct{})) // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldDeferredSpawner(t *glT) {
	t.mu.Lock()
	t.deferredSpawner() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldNestedWaited(t *glT) {
	t.mu.Lock()
	t.nestedWaited() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldCallsWaited(t *glT) {
	t.mu.Lock()
	t.callsWaited() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldWaitedThenGo(t *glT) {
	t.mu.Lock()
	t.waitedThenGo() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldGoesWaiter(t *glT) {
	t.mu.Lock()
	t.goesWaiter() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldCalledAndSpawned(t *glT) {
	t.mu.Lock()
	t.calledAndSpawned() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldHandedTwice(t *glT) {
	t.mu.Lock()
	t.handedTwice() // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

func glHoldReadsThenWritesR(t *glT) {
	t.rw.RLock()
	t.readsThenWrites() // +checklocksfail=must not hold t.rw (
	t.rw.RUnlock()
}

func glHoldReadsThenWritesW(t *glT) {
	t.rw.Lock()
	t.readsThenWrites() // +checklocksfail=must not hold t.rw (
	t.rw.Unlock()
}

func glHoldUnlockFirstR(t *glT) {
	t.rw.RLock()
	t.unlockFirst() // +checklocksfail=must not hold t.rw (
	t.rw.RUnlock()
}

func glHoldUnlockFirstW(t *glT) {
	t.rw.Lock()
	t.unlockFirst() // +checklocksfail=must not hold t.rw (
	t.rw.Unlock()
}

// Silent: no wait follows the start.

// The receive that guards the loop strictly dominates the start.
func (t *glT) dispatch(ch chan int) {
	for x := range ch {
		go func() { t.mu.Lock(); t.n += x; t.mu.Unlock() }()
	}
}

// The receive and the start share a block that dominates itself.
func (t *glT) dispatchOneBlock() {
	for {
		x := <-t.ch
		go func() { t.mu.Lock(); t.n += x; t.mu.Unlock() }()
	}
}

func glHoldDispatchOneBlock(t *glT) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dispatchOneBlock()
}

// The defer is on a branch that never starts the goroutine.
func (t *glT) deferElsewhere(c bool) {
	var wg sync.WaitGroup
	if c {
		defer wg.Wait()
		return
	}
	go func() { t.mu.Lock(); t.mu.Unlock() }()
}

// The wait is pushed before the deferred closure that starts the goroutine.
func (t *glT) deferredSpawnerLate() {
	var wg sync.WaitGroup
	wg.Add(1)
	defer wg.Wait()
	defer func() {
		go func() { t.mu.Lock(); t.mu.Unlock(); wg.Done() }()
	}()
}

func (t *glT) spawnLit(d chan struct{}) {
	go func() { t.mu.Lock(); t.mu.Unlock(); close(d) }()
}

// The wait is in the caller of the method that starts the goroutine.
func (t *glT) callerWaits() {
	d := make(chan struct{})
	t.spawnLit(d)
	<-d
}

// The wait is in a function the receiver is not handed to.
func (t *glT) waitNotHanded() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { t.mu.Lock(); t.mu.Unlock(); wg.Done() }()
	glWaitAll(&wg)
}

// A literal handed the receiver as an argument does not capture it.
func (t *glT) literalArg() {
	done := make(chan struct{})
	go func(x *glT, c chan struct{}) { x.mu.Lock(); x.mu.Unlock(); close(c) }(t, done)
	<-done
}

func (t *glT) waitBefore() {
	done := make(chan struct{})
	close(done)
	<-done
	go func() { t.mu.Lock(); t.mu.Unlock() }()
}

// The wait is the caller's.
func (t *glT) returnsDone() <-chan struct{} {
	d := make(chan struct{})
	go func() { t.mu.Lock(); t.mu.Unlock(); close(d) }()
	return d
}

func glHoldSilent(t *glT, ch chan int) {
	t.mu.Lock()
	t.dispatch(ch)
	t.deferElsewhere(true)
	t.deferredSpawnerLate()
	t.callerWaits()
	t.waitNotHanded()
	t.literalArg()
	t.waitBefore()
	<-t.returnsDone()
	t.mu.Unlock()
}

// Limit: kept on a wait for something else.
func (t *glT) loopUnrelatedWait(n int) {
	for i := 0; i < n; i++ {
		go func() { t.mu.Lock(); t.mu.Unlock() }()
	}
	<-t.ch
}

// Limit: any listed wait after the start keeps the report, whatever it waits for.
func (t *glT) unrelatedWait() {
	go func() { t.mu.Lock(); t.mu.Unlock() }()
	<-t.ch
}

// Limit: the handed callee waits on another object.
func (t *glT) handedOtherObject(o *glO) {
	go func() { t.mu.Lock(); t.mu.Unlock() }()
	o.take(t)
}

// Limit: a timer is a receive.
func (t *glT) afterTimer(d time.Duration) {
	go func() { t.mu.Lock(); t.mu.Unlock() }()
	<-time.After(d)
}

// Limit: a goroutine the literal starts counts as its own.
func (t *glT) nestedUnwaited() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		go func() { t.mu.Lock(); t.mu.Unlock() }()
		wg.Done()
	}()
	wg.Wait()
}

// Limit: a method the literal starts with go counts as its own.
func (t *glT) nestedGoMethod() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		go t.glLocks()
		wg.Done()
	}()
	wg.Wait()
}

func (t *glT) spawner() { go t.glLocks() }

// Limit: a helper that only spawns counts as the literal's own.
func (t *glT) callsSpawner() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		t.spawner()
		wg.Done()
	}()
	wg.Wait()
}

func glHoldLimits(t *glT, n int, o *glO) {
	t.mu.Lock()
	t.unrelatedWait()      // +checklocksfail=must not hold t.mu
	t.handedOtherObject(o) // +checklocksfail=must not hold t.mu
	t.afterTimer(0)        // +checklocksfail=must not hold t.mu
	t.loopUnrelatedWait(n) // +checklocksfail=must not hold t.mu
	t.nestedUnwaited()     // +checklocksfail=must not hold t.mu
	t.nestedGoMethod()     // +checklocksfail=must not hold t.mu
	t.callsSpawner()       // +checklocksfail=must not hold t.mu
	t.mu.Unlock()
}

// Controls: a method that read-locks on every path is excluded in any mode.

func (t *glT) mustRead() { t.rw.RLock(); defer t.rw.RUnlock(); t.n++ }

func (t *glT) mustReadSpawns() { t.rw.RLock(); defer t.rw.RUnlock(); go t.glLocks() }

func (t *glT) unwaitedWrite() { go func() { t.rw.Lock(); t.rw.Unlock() }() }

func (t *glT) mustReadCallsUnwaited() { t.rw.RLock(); defer t.rw.RUnlock(); t.n++; t.unwaitedWrite() }

func glHoldMustRead(t *glT) {
	t.rw.RLock()
	t.mustRead()              // +checklocksfail=must not hold t.rw
	t.mustReadSpawns()        // +checklocksfail=must not hold t.rw
	t.mustReadCallsUnwaited() // +checklocksfail=must not hold t.rw
	t.rw.RUnlock()
}
