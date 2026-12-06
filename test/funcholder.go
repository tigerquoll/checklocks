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

// A holder of a +checklocksfuncs type, and the result of sync.OnceFunc, run the funcs they collect.

package test

import (
	"sync"

	"github.com/tigerquoll/checklocks/test/crosspkg"
)

type fhS struct {
	mu sync.Mutex
	rw sync.RWMutex
	ro sync.Mutex
	x  int // +checklocks:mu
}

func fhKeep(f func())                {}
func fhKeepC(c *crosspkg.FuncHolder) {}
func fhUse(c *crosspkg.FuncHolder)   {}
func fhDone() bool                   { return false }
func fhFail() bool                   { return false }
func fhUnknown() func()              { return nil }

// E1: role calls through a pointer to the holder.
func fhE1(s *fhS) {
	var cu crosspkg.FuncHolder
	p := &cu
	s.mu.Lock()
	p.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	p.Clean()
}

// E2: a method value of the run role.
func fhE2(s *fhS) {
	var cu crosspkg.FuncHolder
	run := cu.Clean
	s.mu.Lock()
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	run()
} // +checklocksfail=return with unexpected locks held

// E3: the holder is a struct field.
func fhE3(s *fhS) {
	var t struct{ c crosspkg.FuncHolder }
	s.mu.Lock()
	t.c.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	t.c.Clean()
} // +checklocksfail=return with unexpected locks held

// E4: the pointer to the holder escapes after the run.
func fhE4(s *fhS) {
	var cu crosspkg.FuncHolder
	s.mu.Lock()
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Clean()
	fhKeepC(&cu)
} // +checklocksfail=return with unexpected locks held

// E5: two variables copy one Make result.
func fhE5(s *fhS) {
	s.mu.Lock()
	x := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently
	a, b := x, x
	a.Clean()
	b.Clean()
}

// E6: a new holder pointer.
func fhE6(s *fhS) {
	cu := new(crosspkg.FuncHolder)
	s.mu.Lock()
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Clean()
}

// P1: the holder pointer is stored in a slice, the run goes through the loaded pointer.
func fhP1(s *fhS) {
	var cu crosspkg.FuncHolder
	ps := []*crosspkg.FuncHolder{&cu}
	s.mu.Lock()
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	ps[0].Clean()
} // +checklocksfail=return with unexpected locks held

// P2: the holder pointer is stored in a struct field, Add goes through the field.
func fhP2(s *fhS) {
	var cu crosspkg.FuncHolder
	t := struct{ p *crosspkg.FuncHolder }{&cu}
	s.mu.Lock()
	t.p.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// W1: the element also escapes through a call argument.
func fhW1(s *fhS) {
	s.mu.Lock()
	f := func() { s.x++; s.mu.Unlock() } // +checklocksfail=invalid field access|already unlocked or locked differently
	var cu crosspkg.FuncHolder
	cu.Add(f)
	fhKeep(f)
	cu.Clean()
}

// W1t: plain twin of W1.
func fhW1t(s *fhS) {
	s.mu.Lock()
	f := func() { s.x++; s.mu.Unlock() }
	f()
	fhKeep(f)
}

// W2: the element is also added to a holder that escapes.
func fhW2(s *fhS, other *crosspkg.FuncHolder) {
	s.mu.Lock()
	f := func() { s.x++; s.mu.Unlock() } // +checklocksfail=invalid field access|already unlocked or locked differently
	var cu crosspkg.FuncHolder
	cu.Add(f)
	other.Add(f)
	cu.Clean()
}

// W3: one path runs a known holder under the lock; the other makes it unknown (Add in a loop).
func fhW3(s *fhS, cond bool) {
	var cu crosspkg.FuncHolder
	cu.Add(func() { s.x++; s.mu.Unlock() }) // +checklocksfail=invalid field access|already unlocked or locked differently
	if cond {
		s.mu.Lock()
	} else {
		for {
			cu.Add(func() {})
			if fhDone() {
				break
			}
		}
	}
	cu.Clean()
}

// W3t: plain twin of W3 (funcs called inline, last first).
func fhW3t(s *fhS, cond bool) {
	f := func() { s.x++; s.mu.Unlock() } // +checklocksfail=invalid field access|already unlocked or locked differently
	if cond {
		s.mu.Lock()
	} else {
		for {
			g := func() {}
			g()
			if fhDone() {
				break
			}
		}
	}
	f()
}

// W4: as W3, but the two runs are separate calls.
func fhW4(s *fhS, cond bool) {
	var cu crosspkg.FuncHolder
	cu.Add(func() { s.x++; s.mu.Unlock() }) // +checklocksfail=invalid field access|already unlocked or locked differently
	if cond {
		s.mu.Lock()
		cu.Clean()
		return
	}
	for {
		cu.Add(func() {})
		if fhDone() {
			break
		}
	}
	cu.Clean()
}

// W5: deferred run; one return reaches it with a known holder under the lock, the other unknown and unlocked.
func fhW5(s *fhS, cond bool) {
	var cu crosspkg.FuncHolder
	defer cu.Clean()
	cu.Add(func() { s.x++; s.mu.Unlock() }) // +checklocksfail=invalid field access|already unlocked or locked differently
	if cond {
		s.mu.Lock()
		return
	}
	for {
		cu.Add(func() {})
		if fhDone() {
			break
		}
	}
}

// W4t: plain twin of W4.
func fhW4t(s *fhS, cond bool) {
	f := func() { s.x++; s.mu.Unlock() } // +checklocksfail=invalid field access|already unlocked or locked differently
	if cond {
		s.mu.Lock()
		f()
		return
	}
	for {
		g := func() {}
		g()
		if fhDone() {
			break
		}
	}
	f()
}

// W6: newTask-like. The error path runs the element under the lock through the deferred Clean.
func fhW6(s *fhS) func() {
	var cu crosspkg.FuncHolder
	defer cu.Clean()
	s.mu.Lock()
	cu.Add(func() { s.x++; s.mu.Unlock() }) // +checklocksfail=invalid field access|already unlocked or locked differently
	if fhDone() {
		return nil
	}
	s.mu.Unlock()
	return cu.Release()
}

// W6t: plain twin of W6 (the deferred run calls the func inline; Release hands it out).
func fhW6t(s *fhS) func() {
	s.mu.Lock()
	f := func() { s.x++; s.mu.Unlock() } // +checklocksfail=invalid field access|already unlocked or locked differently
	if fhDone() {
		f()
		return nil
	}
	s.mu.Unlock()
	return f
}

// O1: the OnceFunc result escapes through a call argument and is called locally.
func fhEscO1(s *fhS) {
	s.mu.Lock()
	f := sync.OnceFunc(func() { s.x++; s.mu.Unlock() }) // +checklocksfail=invalid field access|already unlocked or locked differently
	fhKeep(f)
	f()
} // +checklocksfail=return with unexpected locks held

// O4: called on the error path, returned on the other (the caller runs it later).
func fhEscO4(s *fhS) func() { // +checklocksfail=incompatible return states
	s.mu.Lock()
	unlock := sync.OnceFunc(func() { s.x++; s.mu.Unlock() }) // +checklocksfail=invalid field access|already unlocked or locked differently
	if fhDone() {
		unlock()
		return nil // +checklocksfail=return with unexpected locks held
	}
	s.mu.Unlock()
	return unlock
}

// O4t: plain twin of O4.
func fhEscO4t(s *fhS) func() {
	s.mu.Lock()
	unlock := func() { s.x++; s.mu.Unlock() } // +checklocksfail=invalid field access|already unlocked or locked differently
	if fhDone() {
		unlock()
		return nil
	}
	s.mu.Unlock()
	return unlock
}

// O5: the OnceFunc result is called in a goroutine and locally.
func fhEscO5(s *fhS) {
	s.mu.Lock()
	f := sync.OnceFunc(func() { s.x++; s.mu.Unlock() }) // +checklocksfail=invalid field access|already unlocked or locked differently
	go f()
	f()
} // +checklocksfail=return with unexpected locks held

// O5t: plain twin of O5.
func fhEscO5t(s *fhS) {
	s.mu.Lock()
	f := func() { s.x++; s.mu.Unlock() } // +checklocksfail=invalid field access|already unlocked or locked differently
	go f()
	f()
}

// R1: restore shape: make literal, deferred clean, direct clean.
func fhR1(s *fhS) error {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	defer cu.Clean()
	if fhFail() {
		return nil
	}
	cu.Clean()
	if fhFail() {
		return nil
	}
	return nil
}

// R2: newTask shape: zero holder, unknown element, release, explicit unlock.
func fhR2(s *fhS, abort func()) {
	var cu crosspkg.FuncHolder
	defer cu.Clean()
	cu.Add(abort)
	s.mu.Lock()
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	if fhFail() {
		return
	}
	cu.Release()
	s.mu.Unlock()
}

// R3: Restore shape: bound maker, deferred literal cleaning on one path.
func fhR3(s *fhS) (err error) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(s.mu.Unlock)
	defer cu.Clean()
	if fhFail() {
		return nil // +checklocksfail=return with unexpected locks held
	}
	defer func() {
		if err != nil {
			cu.Clean()
		}
	}()
	if fhFail() {
		return nil // +checklocksfail=return with unexpected locks held
	}
	cu.Clean()
	if fhFail() {
		return nil // +checklocksfail=return with unexpected locks held
	}
	return nil // +checklocksfail=return with unexpected locks held
}

func fhQ1(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	fhUse(&cu)
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// Q2 copy: holder copied.
func fhQ2(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu2 := cu
	cu2.Clean()
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// Q3: Add in a loop.
func fhQ3(s *fhS, n int) { // +checklocksfail=incompatible return states
	var cu crosspkg.FuncHolder
	for i := 0; i < n; i++ {
		s.mu.Lock()                      // +checklocksfail=already locked
		cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	}
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// Q4: Release then Run: run is a no-op, lock stays held.
func fhQ4(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Release()
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// Q5: double run: second is a no-op.
func fhQ5(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Clean()
	cu.Clean()
}

// Q6: unknown element first added, known last; run order last-first.
func fhQ6(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(fhUnknown())
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Clean()
}

// Q7: a deferred run is the only run.
func fhQ7(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	defer cu.Clean()
	s.x = 1
}

// Q8: holder captured by an escaping literal (go statement).
func fhQ8(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	go func() { cu.Clean() }()
} // +checklocksfail=return with unexpected locks held

// Q9: the receiver changes between the bound maker and the run.
func fhQ9(s, t *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(s.mu.Unlock)
	s = t
	cu.Clean()
}

// O1: OnceFunc deferred and direct.
func fhO1(s *fhS) {
	s.mu.Lock()
	unlock := sync.OnceFunc(s.mu.Unlock)
	defer unlock()
	s.x = 1
	unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
}

// O2: OnceFunc of a literal, called twice.
func fhO2(s *fhS) {
	s.mu.Lock()
	unlock := sync.OnceFunc(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	unlock()
	unlock()
}

// O3: OnceFunc captured by a literal: unknown.
func fhO3(s *fhS) {
	s.mu.Lock()
	unlock := sync.OnceFunc(s.mu.Unlock)
	f := func() { unlock() }
	f()
} // +checklocksfail=return with unexpected locks held

// O4: OnceFunc in a loop.
func fhO4(s *fhS, n int) {
	for i := 0; i < n; i++ {
		s.mu.Lock()
		unlock := sync.OnceFunc(s.mu.Unlock)
		unlock()
	}
}

// Q10: Add after Clean is run by the deferred clean.
func fhQ10(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	defer cu.Clean()
	cu.Clean()
	s.mu.Lock()
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
}

// Q11: two literal elements with different effects at one run.
func fhQ11(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Add(func() { s.rw.Lock() })                          // +checklocksfail=return with unexpected locks held|return with unexpected locks held
	cu.Clean()
	s.rw.Unlock() // +checklocksfail=already unlocked or locked differently
}

// Q11T: plain twin of Q11.
func fhQ11T(s *fhS) {
	s.mu.Lock()
	func() { s.rw.Lock() }() // +checklocksfail=return with unexpected locks held
	func() { s.mu.Unlock() }()
	s.rw.Unlock() // +checklocksfail=already unlocked or locked differently
}

// The funcs run last first, and each literal folds under its own key.
func fhOrder(s *fhS, p *sync.Mutex) {
	s.mu.Lock()
	p.Lock()
	s.ro.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Add(p.Unlock)
	cu.Add(func() { s.ro.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Clean()
}

// The last func added runs first, so the access is still guarded.
func fhRunOrder(s *fhS) {
	s.mu.Lock()
	s.ro.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Add(func() { s.x++; s.ro.Unlock() })                 // +checklocksfail=invalid field access|already unlocked or locked differently
	s.rw.Lock()
	cu.Add(s.rw.Unlock)
	cu.Clean()
}

// A run in a loop after an Add in the loop is unknown.
func fhRunInLoop(s *fhS, n int) { // +checklocksfail=incompatible return states
	var cu crosspkg.FuncHolder
	for i := 0; i < n; i++ {
		s.mu.Lock()                      // +checklocksfail=already locked
		cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
		cu.Clean()
	}
} // +checklocksfail=return with unexpected locks held

// A holder made before a loop and run after it, with no Add in the loop, is tracked.
func fhMadeBeforeLoop(s *fhS, n int) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	for i := 0; i < n; i++ {
		s.x++
	}
	cu.Clean()
}

// A deferred Add is not a run: the holder is untracked.
func fhDeferAdd(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	defer cu.Add(func() {})
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// A deferred Release is not a run: the holder is untracked.
func fhDeferRelease(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	defer cu.Release()
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// A OnceFunc result that is only deferred runs at the return.
func fhOnceDeferOnly(s *fhS) {
	s.mu.Lock()
	f := sync.OnceFunc(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	defer f()
}

// A holder with a voided marker is not tracked.
func fhBadMarkerUse(s *fhS) {
	s.mu.Lock()
	var cu crosspkg.BadFuncHolder
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// The func Release returns is unknown.
func fhDropResult(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	f := cu.Release()
	f()
} // +checklocksfail=return with unexpected locks held

// A holder captured by a literal that is called is untracked.
func fhCapture(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	func() { cu.Clean() }()
} // +checklocksfail=return with unexpected locks held

// A holder run by go is untracked.
func fhGo(s *fhS) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	go cu.Clean()
} // +checklocksfail=return with unexpected locks held

// Plain twins of the cells above whose rows drop: the same effect written inline.
func fhTwinLiteral(s *fhS) {
	s.mu.Lock()
	func() { s.mu.Unlock() }()
}

func fhTwinDeferred(s *fhS) {
	s.mu.Lock()
	defer func() { s.mu.Unlock() }()
}

func fhTwinBound(s *fhS) {
	s.mu.Lock()
	u := s.mu.Unlock
	u()
}

func fhTwinLoop(s *fhS, n int) {
	for i := 0; i < n; i++ {
		s.mu.Lock()
		u := s.mu.Unlock
		u()
	}
}

func fhTwinOrder(s *fhS) {
	s.mu.Lock()
	s.ro.Lock()
	s.rw.Lock()
	s.rw.Unlock()
	func() { s.x++; s.ro.Unlock() }()
	func() { s.mu.Unlock() }()
}

func fhTwinBeforeLoop(s *fhS, n int) {
	s.mu.Lock()
	f := func() { s.mu.Unlock() }
	for i := 0; i < n; i++ {
		s.x++
	}
	f()
}

// Promoted methods are not declared on the type.
//
// +checklocksfuncs:add=Add,run=Clean
type fhPromoted struct{ crosspkg.FuncHolder } // +checklocksfail=no function

type fhT struct {
	mu                     sync.Mutex
	a, b                   sync.Mutex
	m1, m2, m3, m4, m5, m6 sync.Mutex
	x                      int // +checklocks:mu
}

func fhNoop() {}

// fhD has a valid marker; the marker on its alias fhE is reported.
//
// +checklocksfuncs:add=Add,run=Clean,drop=Wipe
type fhD struct{ fs []func() }

func (d *fhD) Add(f func()) { d.fs = append(d.fs, f) }
func (d *fhD) Clean() {
	for i := len(d.fs) - 1; i >= 0; i-- {
		d.fs[i]()
	}
	d.fs = nil
}
func (d *fhD) Wipe() { d.fs = nil }

// +checklocksfuncs:add=Add,run=Wipe,drop=Clean
type fhE = fhD // +checklocksfail=only valid on named types

// +checklocksfuncs:add=Add,run=Clean
type fhAlias = crosspkg.FuncHolder // +checklocksfail=only valid on named types

// A1: run per the named type.
func fhA1(s *fhS) {
	var d fhD
	s.mu.Lock()
	d.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	d.Clean()
}

// A2: drop per the named type; the lock stays held.
func fhA2(s *fhS) {
	var d fhD
	s.mu.Lock()
	d.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	d.Wipe()
} // +checklocksfail=return with unexpected locks held

// A2t: plain twin of A2.
func fhA2t(s *fhS) {
	s.mu.Lock()
	_ = func() { s.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
} // +checklocksfail=return with unexpected locks held

// A1t: plain twin of A1.
func fhA1t(s *fhS) {
	s.mu.Lock()
	func() { s.mu.Unlock() }()
}

// F2: seven conditional Adds of a func with no lock effect, then a loop.
func fhF2(s *fhT, n int) {
	var cu crosspkg.FuncHolder
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	cu.Clean()
}

// F2t: plain twin of F2.
func fhF2t(s *fhT, n int) {
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	fhNoop()
}

// F2M: one Add of a lock literal, then seven conditional Adds of a func with no lock effect.
func fhF2M(s *fhT, n int) {
	var cu crosspkg.FuncHolder
	cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	cu.Clean()
}

// F2L: seven conditional Adds of a literal that touches a lock.
func fhF2L(s *fhT, n int) {
	var cu crosspkg.FuncHolder
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	cu.Clean()
}

// F2MR: F2M whose lock literal releases a lock held since entry.
func fhF2MR(s *fhT, n int) {
	s.b.Lock()
	var cu crosspkg.FuncHolder
	cu.Add(func() { s.b.Unlock() }) // +checklocksfail=already unlocked or locked differently
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	if fhDone() {
		cu.Add(fhNoop)
	}
	for i := 0; i < n; i++ {
	}
	cu.Clean()
}

// F2MRt: plain twin of F2MR.
func fhF2MRt(s *fhT, n int) {
	s.b.Lock()
	for i := 0; i < n; i++ {
	}
	func() { s.b.Unlock() }()
}

// DRL: a conditional deferred run doubles the states while it is relevant.
func fhDRL(t *fhT, n int) { // +checklocksfail=incompatible return states
	var cu crosspkg.FuncHolder
	cu.Add(func() { t.a.Lock(); t.a.Unlock() })
	if fhDone() {
		defer cu.Clean()
	}
	if fhDone() {
		t.m1.Lock()
	}
	if fhDone() {
		t.m2.Lock()
	}
	if fhDone() {
		t.m3.Lock()
	}
	if fhDone() {
		t.m4.Lock()
	}
	if fhDone() {
		t.m5.Lock()
	}
	if fhDone() {
		t.m6.Lock()
	}
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail=invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access
	}
	cu.Clean()
} // +checklocksfail=return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held|return with unexpected locks held

// DRA: seven by-reference captures of one element, each reassigned on one path, then a loop.
func fhDRA(t, u *fhT, n int) {
	p1, p2, p3, p4, p5, p6, p7 := t, t, t, t, t, t, t
	cu := crosspkg.MakeFuncHolder(func() {
		p1.a.Lock()
		p1.a.Unlock()
		p2.a.Lock()
		p2.a.Unlock()
		p3.a.Lock()
		p3.a.Unlock()
		p4.a.Lock()
		p4.a.Unlock()
		p5.a.Lock()
		p5.a.Unlock()
		p6.a.Lock()
		p6.a.Unlock()
		p7.a.Lock()
		p7.a.Unlock()
	})
	if fhDone() {
		p1 = u
	}
	if fhDone() {
		p2 = u
	}
	if fhDone() {
		p3 = u
	}
	if fhDone() {
		p4 = u
	}
	if fhDone() {
		p5 = u
	}
	if fhDone() {
		p6 = u
	}
	if fhDone() {
		p7 = u
	}
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail=invalid field access
	}
	cu.Clean()
}

// DRAU: DRA with the holder escaping, so it is not followed.
func fhDRAU(t, u *fhT, n int) {
	p1, p2, p3, p4, p5, p6, p7 := t, t, t, t, t, t, t
	cu := crosspkg.MakeFuncHolder(func() {
		p1.a.Lock()
		p1.a.Unlock()
		p2.a.Lock()
		p2.a.Unlock()
		p3.a.Lock()
		p3.a.Unlock()
		p4.a.Lock()
		p4.a.Unlock()
		p5.a.Lock()
		p5.a.Unlock()
		p6.a.Lock()
		p6.a.Unlock()
		p7.a.Lock()
		p7.a.Unlock()
	})
	fhKeepC(&cu)
	if fhDone() {
		p1 = u
	}
	if fhDone() {
		p2 = u
	}
	if fhDone() {
		p3 = u
	}
	if fhDone() {
		p4 = u
	}
	if fhDone() {
		p5 = u
	}
	if fhDone() {
		p6 = u
	}
	if fhDone() {
		p7 = u
	}
	for i := 0; i < n; i++ {
		t.x++ // +checklocksfail=invalid field access
	}
	cu.Clean()
}

// BRJ2: two paths reach the run with equal locks and different values of a by-reference capture.
func fhBRJ2(t, u *fhT) { // +checklocksfail=incompatible return states
	p := t
	t.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { p.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently|already unlocked or locked differently
	if fhDone() {
		p = u
	}
	cu.Clean()
} // +checklocksfail=return with unexpected locks held

// BRJ2t: plain twin of BRJ2.
func fhBRJ2t(t, u *fhT) { // +checklocksfail=incompatible return states
	p := t
	t.mu.Lock()
	f := func() { p.mu.Unlock() } // +checklocksfail=already unlocked or locked differently
	if fhDone() {
		p = u
	}
	f()
} // +checklocksfail=return with unexpected locks held

// F5: the run method needs a lock the element releases.
func fhF5() {
	var cu crosspkg.FuncHolderNeeds
	crosspkg.HolderMu.Lock()
	cu.Add(func() { crosspkg.HolderMu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	cu.Clean()
}

// F5t: plain twin of F5.
func fhF5t() {
	var cu crosspkg.FuncHolderNeeds
	crosspkg.HolderMu.Lock()
	cu.Clean()
	func() { crosspkg.HolderMu.Unlock() }()
}

// Rel1: the run method releases a lock the element releases too.
func fhRel1() {
	crosspkg.HolderMu.Lock()
	var c crosspkg.FuncHolderRel
	c.Add(func() { crosspkg.HolderMu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	c.Clean()
}

// Rel2: the run method releases a lock the element takes and drops.
func fhRel2() {
	crosspkg.HolderMu.Lock()
	var c crosspkg.FuncHolderRel
	c.Add(func() { crosspkg.HolderMu.Lock(); crosspkg.HolderMu.Unlock() })
	c.Clean()
}

// Rel1t: plain twin of Rel1.
func fhRel1t(o *crosspkg.FuncHolderRel) {
	crosspkg.HolderMu.Lock()
	o.Clean()
	func() { crosspkg.HolderMu.Unlock() }() // +checklocksfail=already unlocked or locked differently
}

// Rel2t: plain twin of Rel2.
func fhRel2t(o *crosspkg.FuncHolderRel) {
	crosspkg.HolderMu.Lock()
	o.Clean()
	func() { crosspkg.HolderMu.Lock(); crosspkg.HolderMu.Unlock() }()
}

// F3b: the element has a defer of its own and exits that disagree.
func fhF3b(s *fhT, b bool) {
	s.mu.Lock()
	cu := crosspkg.MakeFuncHolder(func() { // +checklocksfail=incompatible return states
		defer fhNoop()
		s.a.Lock()
		if b {
			s.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		}
	}) // +checklocksfail=return with unexpected locks held|return with unexpected locks held|return with unexpected locks held
	defer cu.Clean()
	cu.Clean()
	s.a.Unlock() // +checklocksfail=already unlocked or locked differently
} // +checklocksfail=return with unexpected locks held

// F3bo: the same with a sync.OnceFunc result.
func fhF3bo(s *fhT, b bool) {
	s.mu.Lock()
	f := sync.OnceFunc(func() { // +checklocksfail=incompatible return states
		defer fhNoop()
		s.a.Lock()
		if b {
			s.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		}
	}) // +checklocksfail=return with unexpected locks held|return with unexpected locks held|return with unexpected locks held
	defer f()
	f()
	s.a.Unlock() // +checklocksfail=already unlocked or locked differently
} // +checklocksfail=return with unexpected locks held

// F3bt: plain twin of F3b.
func fhF3bt(s *fhT, b bool) {
	s.mu.Lock()
	f := func() { // +checklocksfail=incompatible return states
		defer fhNoop()
		s.a.Lock()
		if b {
			s.mu.Unlock()
		}
	} // +checklocksfail=return with unexpected locks held|return with unexpected locks held
	f()
	s.a.Unlock() // +checklocksfail=already unlocked or locked differently
} // +checklocksfail=return with unexpected locks held

type fhU struct {
	mu   sync.Mutex
	a, b sync.Mutex
	x    int // +checklocks:mu
	y    int // +checklocks:b
}

// R2A: seven conditional Adds of a literal that touches a lock, then a captured cell releasing b.
func fhR2A(s *fhU, n int) {
	var cu crosspkg.FuncHolder
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	f := func() { s.b.Unlock() } // +checklocksfail=already unlocked or locked differently
	g := func() { f() }
	s.b.Lock()
	g()
	s.b.Unlock() // +checklocksfail=already unlocked or locked differently
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	cu.Clean()
}

// R2At: plain twin of R2A.
func fhR2At(s *fhU, n int) {
	s.b.Lock()
	s.b.Unlock()
	s.b.Unlock() // +checklocksfail=already unlocked or locked differently
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	s.a.Lock()
	s.a.Unlock()
}

// R2B: seven conditional Adds of a literal that touches a lock, a cell releasing b, then an access b guards.
func fhR2B(s *fhU, n int) {
	var cu crosspkg.FuncHolder
	f := func() { s.b.Unlock() } // +checklocksfail=already unlocked or locked differently
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	s.b.Lock()
	func() { f() }()
	s.y++ // +checklocksfail=invalid field access
	cu.Clean()
}

// R2Bt: plain twin of R2B.
func fhR2Bt(s *fhU, n int) {
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	s.b.Lock()
	s.b.Unlock()
	s.y++ // +checklocksfail=invalid field access
	s.a.Lock()
	s.a.Unlock()
}

// R2C: seven conditional Adds of a literal that touches a lock, a cell acquiring b; the return holds b.
func fhR2C(s *fhU, n int) {
	var cu crosspkg.FuncHolder
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	if fhDone() {
		cu.Add(func() { s.a.Lock(); s.a.Unlock() })
	}
	f := func() { s.b.Lock() } // +checklocksfail=return with unexpected locks held|return with unexpected locks held
	g := func() { f() }
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	g()
	cu.Clean()
}

// R2Ct: plain twin of R2C.
func fhR2Ct(s *fhU, n int) {
	for i := 0; i < n; i++ {
		s.x++ // +checklocksfail=invalid field access
	}
	s.b.Lock()
	s.a.Lock()
	s.a.Unlock()
} // +checklocksfail=return with unexpected locks held

// R2D: a released lock, and a func with no lock effect capturing seven variables, then a loop.
func fhR2D(s *fhU, t []*fhU, n int) {
	var cu crosspkg.FuncHolder
	s.mu.Lock()
	cu.Add(func() { s.mu.Unlock() }) // +checklocksfail=already unlocked or locked differently
	p1, p2, p3, p4, p5, p6, p7 := t[0], t[0], t[0], t[0], t[0], t[0], t[0]
	if fhDone() {
		p1 = t[1]
	}
	if fhDone() {
		p2 = t[2]
	}
	if fhDone() {
		p3 = t[3]
	}
	if fhDone() {
		p4 = t[4]
	}
	if fhDone() {
		p5 = t[5]
	}
	if fhDone() {
		p6 = t[6]
	}
	if fhDone() {
		p7 = t[7]
	}
	cu.Add(func() { _, _, _, _, _, _, _ = p1.x, p2.x, p3.x, p4.x, p5.x, p6.x, p7.x }) // +checklocksfail=invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access|invalid field access
	for i := 0; i < n; i++ {
		s.x++
	}
	cu.Clean()
}

// R2Dt: plain twin of R2D.
func fhR2Dt(s *fhU, t []*fhU, n int) {
	s.mu.Lock()
	for i := 0; i < n; i++ {
		s.x++
	}
	_ = t[0].x // +checklocksfail=invalid field access
	s.mu.Unlock()
}
