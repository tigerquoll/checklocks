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

// A function that locks under a bool flag is walked once per value of the flag.

package test

import "sync"

type pfT struct {
	mu  sync.Mutex
	mu2 sync.Mutex
	mu3 sync.Mutex

	// +checklocks:mu
	n int
	// +checklocks:mu2
	k int
}

func pfWork() {}

func pfCond() bool { return pfSink != nil }

var pfSink func()

var pfSinkB func(bool)

func pfCall(f func()) { f() }

func pfTake(p *bool) { *p = !*p }

// Flag pairs, one per kind of flag.

func pfParam(t *pfT, lock bool) {
	if lock {
		t.mu.Lock()
	}
	pfWork()
	if lock {
		t.mu.Unlock()
	}
}

func pfCaptured(t *pfT, lock bool) {
	f := func() {
		if lock {
			pfWork()
		}
	}
	if lock {
		t.mu.Lock()
	}
	f()
	if lock {
		t.mu.Unlock()
	}
}

func pfLitParam(t *pfT) {
	pfSinkB = func(lock bool) {
		if lock {
			t.mu.Lock()
		}
		pfWork()
		if lock {
			t.mu.Unlock()
		}
	}
}

func pfLocal(t *pfT) {
	ok := pfCond()
	if ok {
		t.mu.Lock()
	}
	pfWork()
	if ok {
		t.mu.Unlock()
	}
}

// A reassigned flag, and one whose address is taken, are not pinned.

func pfReassigned(t *pfT, lock bool) { // +checklocksfail=incompatible return states
	f := func() {
		if lock {
			pfWork()
		}
	}
	if lock {
		t.mu.Lock()
	}
	lock = false
	f()
	if lock {
		t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
} // +checklocksfail=return with unexpected locks held

func pfAddress(t *pfT, lock bool) { // +checklocksfail=incompatible return states
	f := func() {
		if lock {
			pfWork()
		}
	}
	if lock {
		t.mu.Lock()
	}
	pfTake(&lock)
	f()
	if lock {
		t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
} // +checklocksfail=return with unexpected locks held

type pfFlagged struct {
	mu     sync.Mutex
	locked bool
}

func pfField(t *pfFlagged) { // +checklocksfail=incompatible return states
	if t.locked {
		t.mu.Lock()
	}
	pfWork()
	if t.locked {
		t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
} // +checklocksfail=return with unexpected locks held

// A bug under one value of the flag reports.

func pfBugOff(t *pfT, lock bool) {
	if lock {
		t.mu.Lock()
	}
	if !lock {
		t.n = 1 // +checklocksfail=must be locked when accessing
	}
	if lock {
		t.mu.Unlock()
	}
}

func pfSetK(t *pfT) {
	t.mu2.Lock()
	t.k = 2
	t.mu2.Unlock()
}

func pfBugOn(t *pfT, lock bool) {
	if lock {
		t.mu.Lock()
	}
	if lock {
		t.k = 1 // +checklocksfail=must be locked when accessing
	}
	if lock {
		t.mu.Unlock()
	}
}

// Three flags are not pinned.

func pfThree(t *pfT, a, b, c bool) { // +checklocksfail=incompatible return states
	if a {
		t.mu.Lock()
	}
	if a {
		t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
	if b {
		t.mu2.Lock()
	}
	if b {
		t.mu2.Unlock() // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently
	}
	if c {
		t.mu3.Lock()
	}
	if c {
		t.mu3.Unlock() // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently|already unlocked or locked differently|already unlocked or locked differently
	}
} // +checklocksfail=return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held

// A literal entered in a state that depends on the flag.

func pfEntry(t *pfT, b bool) {
	if b {
		t.mu2.Lock()
	}
	// Each value's walk gives one answer.
	func() {
		if b {
			t.mu.Lock()
		}
	}() // +checklocksfail=return with unexpected locks held
	if b {
		t.mu2.Unlock()
	}
}

func pfNeutral(t *pfT, b bool) {
	if b {
		t.mu.Lock()
	}
	func() { pfWork() }()
	if b {
		t.mu.Unlock()
	}
}

// A deferred literal guarded by a captured flag runs with the lock held and after it was released.
func pfOpenAt(t *pfT) {
	mayCreate := pfCond()
	mustCreate := pfCond()
	t.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			t.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if mustCreate {
		return
	}
	if pfCond() {
		unlock()
		return
	}
	if mayCreate {
		t.mu2.Lock()
		t.mu2.Unlock()
	}
	unlock()
	if mayCreate {
		pfWork()
	}
}

func pfLockIf(t *pfT, b, c bool) {
	lockIf := func(x bool) { // +checklocksfail=incompatible return states|incompatible return states
		if x {
			t.mu3.Lock()
		}
	} // +checklocksfail=return with unexpected locks held|return with unexpected locks held
	if b {
		t.mu2.Lock()
	}
	lockIf(c)
	if b {
		t.mu2.Unlock()
	}
}

func pfNested(t *pfT) {
	pfSinkB = func(b bool) {
		lockIf := func(x bool) { // +checklocksfail=incompatible return states|incompatible return states
			if x {
				t.mu3.Lock()
			}
		} // +checklocksfail=return with unexpected locks held|return with unexpected locks held
		if b {
			t.mu2.Lock()
		}
		lockIf(pfCond())
		if b {
			t.mu2.Unlock()
		}
	}
}

// A literal is keyed by the site it is called from.

func pfTwoSites(t *pfT, b bool) {
	rel := func(m *sync.Mutex) { m.Unlock() }
	t.mu.Lock()
	t.mu2.Lock()
	if b {
		rel(&t.mu)
		t.mu2.Unlock()
	} else {
		rel(&t.mu2)
		t.mu.Unlock()
	}
	if b {
		pfWork()
	}
}

func pfRelSites(t *pfT, b bool) {
	rel := func() { t.mu.Unlock() }
	if b {
		t.mu.Lock()
		rel()
		t.mu.Lock()
		rel()
	} else {
		t.mu.Lock()
		rel()
	}
	if b {
		pfWork()
	}
}

func pfOneSite(t, u *pfT, b, c bool) {
	m := &t.mu
	if c {
		m = &u.mu
	}
	f := func() { m.Unlock() }
	m.Lock()
	f()
	if b {
		t.mu2.Lock()
	}
	if b {
		t.mu2.Unlock()
	}
}

// Limit: walks of one literal at one site with different captured bindings are united.

func pfBindings(t *pfT, b, c bool) { // +checklocksfail=incompatible return states
	m := &t.mu
	if c {
		m = &t.mu2
	}
	rel := func() { m.Unlock() } // +checklocksfail=incompatible return states
	t.mu.Lock()
	t.mu2.Lock()
	rel()
	if b {
		t.mu3.Lock()
	}
	if b {
		t.mu3.Unlock()
	}
} // +checklocksfail=return with unexpected locks held|return with unexpected locks held

// A literal called inline in one branch is walked in every assignment.

func pfInlineNot(t *pfT, b bool) {
	f := func() { t.n = 1 }
	if !b {
		t.mu.Lock()
		f()
		t.mu.Unlock()
	}
	if b {
		pfWork()
	}
}

func pfInlineOn(t *pfT, b bool) {
	f := func() { t.n = 1 }
	if b {
		t.mu.Lock()
		f()
		t.mu.Unlock()
	}
	if !b {
		pfWork()
	}
}

func pfInlineNested(t *pfT, b bool) {
	g := func(t *pfT) {
		f := func(t *pfT) { t.n = 1 }
		if !b {
			t.mu.Lock()
			f(t)
			t.mu.Unlock()
		}
	}
	g(t)
	if b {
		pfWork()
	}
}

// A literal that releases under one value leaves the caller without the lock under it.

func pfReleases(t *pfT, b bool) {
	t.mu.Lock()
	f := func() { // +checklocksfail=incompatible return states
		if b {
			t.mu.Unlock()
		}
	}
	f()
	t.n = 1 // +checklocksfail=must be locked when accessing
	if !b {
		t.mu.Unlock()
	}
}

// A value defined in a loop is not pinned.

func pfLoopValue(t *pfT) { // +checklocksfail=incompatible return states
	for i := 0; i < 2; i++ {
		ok := pfCond()
		if ok {
			t.mu.Lock() // +checklocksfail=already locked
		}
		pfWork()
		if ok {
			t.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		}
	}
} // +checklocksfail=return with unexpected locks held

// A closure passed on is walked under each value.

func pfPassedOn(t *pfT, b bool) {
	f := func() {
		if b {
			t.n = 1 // +checklocksfail=must be locked when accessing
		}
	}
	pfSink = f
	pfCall(f)
	if b {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

func pfPassedOff(t *pfT, b bool) {
	f := func() {
		if !b {
			t.n = 1 // +checklocksfail=must be locked when accessing
		}
	}
	pfSink = f
	pfCall(f)
	if b {
		t.mu.Lock()
		t.mu.Unlock()
	}
}

// A function with a literal that gives up is walked once, merged.

type pfSeven struct {
	a, b, c, d, e, f, g sync.Mutex
}

func pfFallback(t *pfT, s *pfSeven, b bool, c func() bool) { // +checklocksfail=incompatible return states
	pfSink = func() { t.n = 1 } // +checklocksfail=must be locked when accessing
	t.mu.Lock()
	rel := func() { // +checklocksfail=incompatible return states
		if b {
			t.mu.Unlock()
		}
	}
	rel()
	t.n = 1
	if !b {
		t.mu.Unlock()
	}
	lockIf := func(x bool) { // +checklocksfail=incompatible return states|incompatible return states
		if x {
			t.mu3.Lock()
		}
	} // +checklocksfail=return with unexpected locks held|return with unexpected locks held
	lockIf(c())
	if b {
		func() { // +checklocksfail=checklocks gave up on this function +lockorderfail=lockorder skipped this function +lockblockingfail=lockblocking skipped this function
			for c() {
				if c() {
					s.a.Lock()
				}
				if c() {
					s.b.Lock()
				}
				if c() {
					s.c.Lock()
				}
				if c() {
					s.d.Lock()
				}
				if c() {
					s.e.Lock()
				}
				if c() {
					s.f.Lock()
				}
				if c() {
					s.g.Lock()
				}
			}
		}()
	}
} // +checklocksfail=return with unexpected locks held

func pfLocalCell(t *pfT) { // +checklocksfail=incompatible return states
	var lock bool
	pfSinkB = func(bool) { _ = lock }
	if lock {
		t.mu.Lock()
	}
	lock = pfCond()
	if lock {
		t.mu.Unlock() // +checklocksfail=already unlocked
	}
} // +checklocksfail=return with unexpected locks held

// Limit: walks of one literal at one site are united even when a qualifying flag picks the binding.

func pfBindingsPinned(t *pfT, c bool) {
	m := &t.mu
	if c {
		m = &t.mu2
	}
	t.mu.Lock()
	t.mu2.Lock()
	func() { m.Unlock() }() // +checklocksfail=incompatible return states
	if c {
		t.mu.Unlock()
	} else {
		t.mu2.Unlock()
	}
}
