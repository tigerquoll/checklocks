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

import "sync"

type ocStruct struct {
	mu sync.Mutex
	// +checklocks:mu
	f int
}

type ocRW struct {
	rw sync.RWMutex
	// +checklocks:rw
	f int
}

// +checklocksreleaseread:s.rw
func ocReleaseRead(s *ocRW) { s.rw.RUnlock() }

// ocMutex has the shape of gVisor's sync.Mutex, whose lock methods are ignored.
type ocMutex struct{ m sync.Mutex }

// +checklocksignore
func (m *ocMutex) Lock() { m.m.Lock() }

// +checklocksignore
func (m *ocMutex) Unlock() { m.m.Unlock() }

type ocIgnored struct {
	mu ocMutex
	// +checklocks:mu
	f int
}

func ocRun(f func()) { f() }

// The idiom releases the lock on the paths that call the closure and on the deferred run.
func ocP1(s *ocStruct, c bool) int {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		return 1
	}
	s.f = 1
	return 2
}

// A relock after the closure released leaves the lock held, as the deferred run has nothing to release.
func ocP2(s *ocStruct) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	unlock()
	s.mu.Lock()
	return // +checklocksfail=return with unexpected locks held
}

// A direct unlock followed by the deferred closure, whose flag is still false, unlocks twice.
func ocP3(s *ocStruct) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock() // +checklocksfail=already unlocked
			unlocked = true
		}
	}
	defer unlock()
	s.mu.Unlock()
}

// A guarded write after the closure released the lock is reported.
func ocP4(s *ocStruct) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	unlock()
	s.f = 1 // +checklocksfail
}

// A plain release closure with no flag folds as before.
func ocP5(s *ocStruct) {
	s.mu.Lock()
	unlock := func() { s.mu.Unlock() }
	defer unlock()
	s.f = 1
}

// A flagless closure both called and deferred keeps its true row.
func ocP6(s *ocStruct) {
	s.mu.Lock()
	unlock := func() { s.mu.Unlock() } // +checklocksfail=already unlocked
	unlock()
	defer unlock()
}

// A release with a captured-bool store but no flag test is not the idiom.
func ocP9(s *ocStruct) {
	released := false
	s.mu.Lock()
	release := func() {
		s.mu.Unlock()
		released = true
	}
	release()
	if !released {
		return
	}
	s.f = 1 // +checklocksfail
}

// The closure releases on one path and the relock leaves the lock held on both.
func ocP8(s *ocStruct, c bool) { // +checklocksfail=incompatible return states
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		s.mu.Lock()
	}
	return // +checklocksfail=return with unexpected locks held
}

// Relocking in a loop after the release reports on the second iteration.
func ocP10(s *ocStruct, n int) { // +checklocksfail=incompatible return states
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	for i := 0; i < n; i++ {
		unlock()
		s.mu.Lock() // +checklocksfail=already locked
	}
	return // +checklocksfail=return with unexpected locks held
}

// A read lock released through a helper inside the closure.
func ocP11(s *ocRW, c bool) int {
	s.rw.RLock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			ocReleaseRead(s)
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		return 0
	}
	return s.f
}

// Called only, with the flag joined from two paths: the second call releases or not.
func ocP12(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	if c {
		unlock()
	}
	unlock()
}

// The idiom on a mutex type whose lock methods are ignored.
func ocP13(s *ocIgnored, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		return
	}
	s.f = 1
}

// A closure built in each iteration is released in that iteration.
func ocP14(s *ocStruct, n int) {
	for i := 0; i < n; i++ {
		s.mu.Lock()
		unlocked := false
		unlock := func() {
			if !unlocked {
				s.mu.Unlock()
				unlocked = true
			}
		}
		s.f = i
		unlock()
	}
}

// A defer in a loop runs once per iteration, so the release depends on whether the loop runs.
func ocP15(s *ocStruct, n int) { // +checklocksfail=incompatible return states
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	for i := 0; i < n; i++ {
		defer unlock()
	}
	return // +checklocksfail=return with unexpected locks held
}

// A closure that reassigns its captured lock holder has its fold refused, so it is walked again with the defer pending; the leak is reported as on main, a known false positive.
func ocP16(s *ocStruct, t *ocStruct) {
	cur := s
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			cur.mu.Unlock()
			cur = t
			unlocked = true
		}
	}
	defer unlock()
	unlock()
} // +checklocksfail=return with unexpected locks held

var ocSink func() // +checklocksignore: assigned under a lock in the corpus, which would otherwise be inferred as its guard.

var ocPtrSink *bool // +checklocksignore: see ocSink.

// A flag whose address escapes is not recognised.
func ocN2(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	ocPtrSink = &unlocked
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	s.f = 1
} // +checklocksfail=return with unexpected locks held

// A second store of false is not recognised.
func ocN3(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		unlocked = false
		return // +checklocksfail=return with unexpected locks held
	}
	s.f = 1
} // +checklocksfail=return with unexpected locks held

// A closure also run with go is not recognised.
func ocN4(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock() // +checklocksfail=already unlocked
			unlocked = true
		}
	}
	go unlock()
	defer unlock()
	if c {
		unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	s.f = 1
} // +checklocksfail=return with unexpected locks held

// A closure that is stored is not recognised.
func ocN5(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock() // +checklocksfail=already unlocked
			unlocked = true
		}
	}
	ocSink = unlock
	defer unlock()
	if c {
		unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	s.f = 1
} // +checklocksfail=return with unexpected locks held

// A path of the false arm that does not store true is not recognised.
func ocN6(s *ocStruct, c bool, d bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock()
			if d {
				unlocked = true
			}
		}
	}
	defer unlock()
	if c {
		unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	s.f = 1
} // +checklocksfail=return with unexpected locks held

// A nested literal that captures the flag is not recognised.
func ocN7(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
			func() { _ = unlocked }()
		}
	}
	defer unlock()
	if c {
		unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	s.f = 1
} // +checklocksfail=return with unexpected locks held

// The closure is passed on, so its flag is not known after the call.
func ocN1(s *ocStruct) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	ocRun(unlock)
} // +checklocksfail=return with unexpected locks held

type ocCloser struct{}

func (*ocCloser) Close() {}

// A flag-true arm that never returns is not recognised.
func ocC1Loop(s *ocStruct) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if unlocked {
			for {
			}
		}
		s.mu.Unlock()
		unlocked = true
	}
	defer unlock()
}

// A flag-true arm that is a jump to the return is recognised.
func ocC1Jump(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		n := 0
		if unlocked {
			n = 1
		} else {
			s.mu.Unlock()
			unlocked = true
		}
		_ = n
	}
	defer unlock()
	if c {
		unlock()
		return
	}
	s.f = 1
}

// A false arm with forty sequential branches is recognised without walking each path.
func ocC2Forty(s *ocStruct, xs []*ocCloser, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			if xs[0] != nil {
				xs[0].Close()
			}
			if xs[1] != nil {
				xs[1].Close()
			}
			if xs[2] != nil {
				xs[2].Close()
			}
			if xs[3] != nil {
				xs[3].Close()
			}
			if xs[4] != nil {
				xs[4].Close()
			}
			if xs[5] != nil {
				xs[5].Close()
			}
			if xs[6] != nil {
				xs[6].Close()
			}
			if xs[7] != nil {
				xs[7].Close()
			}
			if xs[8] != nil {
				xs[8].Close()
			}
			if xs[9] != nil {
				xs[9].Close()
			}
			if xs[10] != nil {
				xs[10].Close()
			}
			if xs[11] != nil {
				xs[11].Close()
			}
			if xs[12] != nil {
				xs[12].Close()
			}
			if xs[13] != nil {
				xs[13].Close()
			}
			if xs[14] != nil {
				xs[14].Close()
			}
			if xs[15] != nil {
				xs[15].Close()
			}
			if xs[16] != nil {
				xs[16].Close()
			}
			if xs[17] != nil {
				xs[17].Close()
			}
			if xs[18] != nil {
				xs[18].Close()
			}
			if xs[19] != nil {
				xs[19].Close()
			}
			if xs[20] != nil {
				xs[20].Close()
			}
			if xs[21] != nil {
				xs[21].Close()
			}
			if xs[22] != nil {
				xs[22].Close()
			}
			if xs[23] != nil {
				xs[23].Close()
			}
			if xs[24] != nil {
				xs[24].Close()
			}
			if xs[25] != nil {
				xs[25].Close()
			}
			if xs[26] != nil {
				xs[26].Close()
			}
			if xs[27] != nil {
				xs[27].Close()
			}
			if xs[28] != nil {
				xs[28].Close()
			}
			if xs[29] != nil {
				xs[29].Close()
			}
			if xs[30] != nil {
				xs[30].Close()
			}
			if xs[31] != nil {
				xs[31].Close()
			}
			if xs[32] != nil {
				xs[32].Close()
			}
			if xs[33] != nil {
				xs[33].Close()
			}
			if xs[34] != nil {
				xs[34].Close()
			}
			if xs[35] != nil {
				xs[35].Close()
			}
			if xs[36] != nil {
				xs[36].Close()
			}
			if xs[37] != nil {
				xs[37].Close()
			}
			if xs[38] != nil {
				xs[38].Close()
			}
			if xs[39] != nil {
				xs[39].Close()
			}
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		return
	}
	s.f = 1
}

// A loop in the false arm before the store is recognised.
func ocC2Loop(s *ocStruct, xs []*ocCloser, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			for _, x := range xs {
				x.Close()
			}
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		return
	}
	s.f = 1
}

// A flag first stored after the closure is made is not recognised.
func ocC3(s *ocStruct) {
	s.mu.Lock()
	var unlocked bool
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	unlock()
	unlocked = false
	unlock()
} // +checklocksfail=return with unexpected locks held

// A flag stored in a branch after the closure is made is not recognised.
func ocC3Branch(s *ocStruct, c bool) {
	s.mu.Lock()
	var unlocked bool
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	if c {
		unlocked = false
	}
	unlock()
} // +checklocksfail=return with unexpected locks held

// A flag stored in a block that dominates the closure is recognised.
func ocC3Dom(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	if c {
		s.f = 1
	}
	unlock := func() {
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	unlock()
}

// A closure with a recover block is not recognised, even when its only defer is dead code;
// its rows are false positives kept from main.
func ocC7(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		if unlocked {
			return
		}
		s.mu.Unlock()
		unlocked = true
		return
	dead:
		defer func() { recover() }()
		goto dead
	}
	defer unlock()
	if c {
		unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	s.f = 1
} // +checklocksfail=return with unexpected locks held

// A closure with a live defer and recover has a defer run before each return, so it is not recognised.
func ocC7Live(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		defer func() { recover() }()
		if !unlocked {
			s.mu.Unlock() // +checklocksfail=already unlocked
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	s.f = 1
} // +checklocksfail=return with unexpected locks held

// A flag the parent also stores true is not recognised.
func ocC6(s *ocStruct, c bool) {
	s.mu.Lock()
	unlocked := false
	unlock := func() { // +checklocksfail=incompatible return states
		if !unlocked {
			s.mu.Unlock()
			unlocked = true
		}
	}
	defer unlock()
	if c {
		unlock()
		return // +checklocksfail=return with unexpected locks held
	}
	unlocked = true
} // +checklocksfail=return with unexpected locks held

// P16 with a relock between the call and the deferred run keeps main's leak and its already locked row, a false positive.
func ocX(s *ocStruct, t *ocStruct) {
	cur := s
	s.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			cur.mu.Unlock()
			cur = t
			unlocked = true
		}
	}
	defer unlock()
	unlock()
	s.mu.Lock() // +checklocksfail=already locked
} // +checklocksfail=return with unexpected locks held
