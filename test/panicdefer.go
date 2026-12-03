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

package test

import (
	"errors"
	"os"
	"sync"
)

type pdT struct {
	mu sync.Mutex
	// +checklocks:mu
	x int
}

// +checklocks:t.mu
func pdNeeds(t *pdT) { t.x = 1 }

// +checklocksfresh:o
func pdTake(o *pdT) { o.x = 1 }

var pdPub = &pdT{}

func pdWork() {}

func pdRetDefer(t *pdT)   { defer pdNeeds(t); pdWork() }             // +checklocksfail=must hold t.mu
func pdNoRetPanic(t *pdT) { defer pdNeeds(t); pdWork(); panic("x") } // +checklocksfail=must hold t.mu
func pdRetUnlock(t *pdT)  { defer t.mu.Unlock(); pdWork() }          // +checklocksfail=already unlocked
func pdNoRetUnlock(t *pdT) {
	defer t.mu.Unlock() // +checklocksfail=already unlocked
	pdWork()
	panic("x")
}
func pdRetFresh()   { defer pdTake(pdPub) }             // +checklocksfail=unpublished
func pdNoRetFresh() { defer pdTake(pdPub); panic("x") } // +checklocksfail=unpublished
func pdRetLit(t *pdT) {
	defer func() { t.x = 2 }() // +checklocksfail=must be locked when accessing x
	pdWork()
}
func pdNoRetLit(t *pdT) {
	defer func() { t.x = 2 }() // +checklocksfail={param:t}.mu)) must be locked when accessing x
	pdWork()
	panic("x")
}
func pdNoRetOK(t *pdT) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.x = 1
	panic("x")
}

// A deferred call never runs unless a callee panics.
func pdNoRetLoop(t *pdT) {
	defer pdNeeds(t)
	for {
		pdWork()
	}
}

// A deferred call never runs unless a callee panics.
func pdNoRetLockLoop(t *pdT) {
	defer t.mu.Unlock()
	for {
		t.mu.Lock()
		t.x = 1
		t.mu.Unlock()
	}
}

// A deferred call never runs at select {}.
func pdNoRetSelect(t *pdT) { defer pdNeeds(t); select {} }

// A deferred call never runs after os.Exit.
func pdNoRetExit(t *pdT) { defer pdNeeds(t); os.Exit(1) }

// The panic and the return report the deferred call once.
func pdBothPaths(t *pdT, c bool) {
	defer pdNeeds(t) // +checklocksfail=must hold t.mu
	if c {
		panic("x")
	}
}

// The return path satisfies the deferred call, the panic path does not.
func pdMixedUnheld(t *pdT, c bool) {
	defer t.mu.Unlock() // +checklocksfail=already unlocked
	if c {
		panic("x")
	}
	t.mu.Lock()
}

func pdMixedNeeds(t *pdT, c bool) {
	defer pdNeeds(t) // +checklocksfail=must hold t.mu
	if c {
		panic("x")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
}

func pdRecoverNamed(t *pdT) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("x")
		}
	}()
	defer pdNeeds(t) // +checklocksfail=must hold t.mu
	panic("x")
}

func pdLockLitPanic(t *pdT) {
	t.mu.Lock()
	defer func() {
		t.x = 2
		t.mu.Unlock()
	}()
	panic("x")
}

func pdLockLitReturn(t *pdT) {
	t.mu.Lock()
	defer func() {
		t.x = 2
		t.mu.Unlock()
	}()
	pdWork()
}

// Limit: in a function that loops forever a deferred literal is checked with no locks held.
func pdLockLitLoop(t *pdT) {
	t.mu.Lock()
	defer func() {
		t.x = 2       // +checklocksfail=must be locked when accessing x
		t.mu.Unlock() // +checklocksfail=already unlocked
	}()
	for {
		pdWork()
	}
}

func pdLockedPanic(t *pdT) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer pdNeeds(t)
	panic("x")
}

// Limit: the literal recovers and returns with mu unlocked; the relock row is false.
func pdOuterRecovered(t *pdT) {
	t.mu.Lock()
	defer t.mu.Unlock()
	func() {
		defer func() { recover() }()
		t.mu.Unlock()
		panic("x")
	}()
	t.mu.Lock() // +checklocksfail=already locked
}

// Limit: the literal's panic is not followed to the enclosing deferred unlock; the relock row is false.
func pdOuterUnwound(t *pdT) {
	t.mu.Lock()
	defer t.mu.Unlock()
	func() {
		t.mu.Unlock()
		panic("x")
	}()
	t.mu.Lock() // +checklocksfail=already locked
}

func pdPanicNoExitState(t *pdT) {
	t.mu.Lock()
	panic("x")
}

func pdGuardSelect(t *pdT, a, b chan int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.mu.Unlock() // +lockgapfail=taken again
	select {
	case <-a:
	case <-b:
	}
	t.mu.Lock()
}

func pdGuardRangeFunc(t *pdT, seq func(func() bool)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.mu.Unlock() // +lockgapfail=taken again
	for range seq {
	}
	t.mu.Lock()
}

func pdRangeFuncBody(t *pdT, seq func(func() bool)) {
	for range seq {
		defer pdNeeds(t) // +checklocksfail=must hold t.mu
		panic("x")
	}
}

// Limit: the literal is walked on both sides of the recover branch, at the return as well as the panic, so every row here is false.
func pdRecoverBranch(t *pdT, bad bool) {
	t.mu.Lock()
	defer func() { // +checklocksfail=incompatible return states
		if r := recover(); r != nil {
			return
		}
		t.x = 2       // +checklocksfail=must be locked when accessing x
		t.mu.Unlock() // +checklocksfail=already unlocked
	}()
	if bad {
		t.mu.Unlock()
		panic("x")
	}
} // +checklocksfail=return with unexpected locks held

// Limit: the flag that guards the deferred unlock is not followed at the return or the panic, so every row here is false.
func pdFlagUnlock(t *pdT, bad bool) {
	t.mu.Lock()
	locked := true
	defer func() { // +checklocksfail=incompatible return states
		if locked {
			t.mu.Unlock() // +checklocksfail=already unlocked
		}
	}()
	if bad {
		t.mu.Unlock()
		locked = false
		panic("x")
	}
	t.x = 1
} // +checklocksfail=return with unexpected locks held

// Limit: a deferred method value is checked without its receiver; its report has no position, so -checklocks.wrappers=false hides it.
func pdMethodValue(t *pdT) {
	t.mu.Lock()
	unlock := t.mu.Unlock
	defer unlock()
	panic("x")
}
