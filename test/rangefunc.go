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
	"slices"
	"sync"
)

func rangeSeq(yield func(int) bool) { yield(1) }

func rangeGeneric[T any](yield func(T) bool) {}

type rangeSource struct{}

func (*rangeSource) All(yield func(int) bool) { yield(1) }

// A lock held around the loop covers the body.
func testRangeFuncBodyHeld(tc *oneGuardStruct) {
	tc.mu.Lock()
	for range rangeSeq {
		tc.guardedField++
	}
	tc.mu.Unlock()
}

// Each iterator shape reaches the body with the loop's locks.
func testRangeFuncShapes(tc *oneGuardStruct, seq func(func(int) bool), src *rangeSource, xs []int) {
	tc.mu.Lock()
	for range seq {
		tc.guardedField++
	}
	for range slices.Values(xs) {
		tc.guardedField++
	}
	for range src.All {
		tc.guardedField++
	}
	for range rangeGeneric[int] {
		tc.guardedField++
	}
	for range func(yield func(int) bool) { yield(1) } {
		tc.guardedField++
	}
	tc.mu.Unlock()
}

// A lock taken and released inside the body is its own.
func testRangeFuncBodyOwnLock(tc *oneGuardStruct) {
	for range rangeSeq {
		tc.mu.Lock()
		tc.guardedField++
		tc.mu.Unlock()
	}
}

// The body releases the loop's lock and takes it back.
func testRangeFuncBodyRelock(tc *oneGuardStruct) {
	tc.mu.Lock()
	for range rangeSeq {
		tc.mu.Unlock() // +lockgapfail=released here and taken again
		tc.mu.Lock()
	}
	tc.mu.Unlock()
}

// An iteration that ends with the loop's lock released is reported; the caller keeps its lock.
func testRangeFuncReleaseOnContinue(tc *oneGuardStruct) {
	tc.mu.Lock()
	for range rangeSeq {
		tc.mu.Unlock()
	} // +checklocksfail=range loop body ends an iteration without
	tc.mu.Unlock()
}

// Every lock released is reported.
func testRangeFuncReleaseTwo(tc *twoLocksStruct) {
	tc.mu.Lock()
	tc.secondMu.Lock()
	for range rangeSeq {
		tc.mu.Unlock()
		tc.secondMu.Unlock()
	} // +checklocksfail=range loop body ends an iteration without|range loop body ends an iteration without
	tc.secondMu.Unlock()
	tc.mu.Unlock()
}

// A break that holds a lock taken in the body reports at the break, and the exit is no return state.
func testRangeFuncBreakHolding(tc *oneGuardStruct, c bool) {
	for range rangeSeq {
		if c {
			tc.mu.Lock()
			break // +checklocksfail=return with unexpected locks held
		}
	}
}

// The body may run no times, so what it takes is not held after the loop.
func testRangeFuncZeroIterations(tc *oneGuardStruct) {
	for range rangeSeq {
		tc.mu.Lock()
		break // +checklocksfail=return with unexpected locks held
	}
	tc.guardedField++ // +checklocksfail
	tc.mu.Unlock()    // +checklocksfail=already unlocked
}

// A return that releases the loop's lock is not an iteration end.
func testRangeFuncUnlockReturn(tc *oneGuardStruct, c bool) int { // +checklocksfail=incompatible return states
	tc.mu.Lock()
	for range rangeSeq {
		if c {
			tc.mu.Unlock()
			return 1 // +checklocksfail=return with unexpected locks held
		}
	}
	tc.mu.Unlock()
	return 0
}

// A lock taken and deferred in the body is not followed past the return.
func testRangeFuncDeferReturn(tc *oneGuardStruct) int {
	for range rangeSeq {
		tc.mu.Lock()
		defer tc.mu.Unlock()
		return tc.guardedField // +checklocksfail=return with unexpected locks held
	}
	return 0
}

// A loop in a loop and in a called literal reach the lock, and so does a literal in a body.
func testRangeFuncNested(tc *oneGuardStruct) {
	tc.mu.Lock()
	for range rangeSeq {
		for range rangeSeq {
			tc.guardedField++
		}
	}
	func() {
		for range rangeSeq {
			tc.guardedField++
		}
	}()
	for range rangeSeq {
		func() {
			tc.guardedField++
		}()
	}
	tc.mu.Unlock()
}

func rangeRun(f func()) { f() }

// A loop in a closure passed on is checked with no locks, as the closure is.
func testRangeFuncPassedClosure(tc *oneGuardStruct) {
	tc.mu.Lock()
	rangeRun(func() {
		for range rangeSeq {
			tc.guardedField++ // +checklocksfail
		}
	})
	tc.mu.Unlock()
}

// An annotated parent's lock covers the body.
// +checklocks:tc.mu
func testRangeFuncAnnotated(tc *oneGuardStruct) {
	for range rangeSeq {
		tc.guardedField++
	}
}

// An ignored parent leaves its body unchecked, releases included.
// +checklocksignore
func testRangeFuncIgnored(tc *oneGuardStruct) {
	tc.mu.Lock()
	for range rangeSeq {
		tc.guardedField++
		tc.mu.Unlock()
	}
	tc.mu.Unlock()
}

// The loop is reached with the lock held and without it; only the second state reports.
func testRangeFuncTwoStates(tc *oneGuardStruct, c bool) { // +checklocksfail=incompatible return states
	tc.mu.Lock()
	if c {
		tc.mu.Unlock()
	}
	for range rangeSeq {
		tc.guardedField++ // +checklocksfail
	}
} // +checklocksfail=return with unexpected locks held

// The loop is reached in each state of a plain loop.
func testRangeFuncInLoop(tc *oneGuardStruct, n int) {
	tc.mu.Lock()
	for i := 0; i < n; i++ {
		for range rangeSeq {
			tc.guardedField++
		}
	}
	tc.mu.Unlock()
}

// A defer pending at the loop is not the body's.
func testRangeFuncDeferPending(tc *oneGuardStruct) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	for range rangeSeq {
		tc.guardedField++
	}
}

// A loop, a called literal that captures the struct, and a loop in it.
func testRangeFuncLiteralCapture(tc *oneGuardStruct) {
	tc.mu.Lock()
	for range rangeSeq {
		func() {
			for range rangeSeq {
				tc.guardedField++
			}
		}()
	}
	tc.mu.Unlock()
}

// A loop in a loop over a local struct.
func testRangeFuncNestedLocal() {
	var tc oneGuardStruct
	tc.mu.Lock()
	for range rangeSeq {
		for range rangeSeq {
			tc.guardedField++
		}
	}
	tc.mu.Unlock()
}

// Two loops, a called literal and a loop on its parameter.
func testRangeFuncNestedLiteralParam(tc *oneGuardStruct) {
	tc.mu.Lock()
	for range rangeSeq {
		for range rangeSeq {
			func(s *oneGuardStruct) {
				for range rangeSeq {
					s.guardedField++
				}
			}(tc)
		}
	}
	tc.mu.Unlock()
}

// A continue path that releases the loop's lock is reported once, at the body's end.
func testRangeFuncContinueRelease(tc *oneGuardStruct, c bool) {
	tc.mu.Lock()
	for range rangeSeq {
		if c {
			tc.mu.Unlock()
			continue
		}
		tc.guardedField++
	} // +checklocksfail=range loop body ends an iteration without
	tc.mu.Unlock()
}

// A continue path that takes another lock is reported as a return with locks held, not as incompatible states.
func testRangeFuncContinueAcquire(tc *twoLocksStruct, c bool) {
	tc.mu.Lock()
	for range rangeSeq {
		if c {
			tc.secondMu.Lock()
			continue
		}
	} // +checklocksfail=return with unexpected locks held
	tc.mu.Unlock()
}

// Known false negative: the lock released before a break still counts as held after the loop.
func testRangeFuncReleaseBreak(tc *oneGuardStruct, c bool) {
	tc.mu.Lock()
	for v := range rangeSeq {
		if c {
			tc.mu.Unlock()
			break
		}
		tc.guardedField += v
	}
	tc.mu.Unlock()
}

type rfBox struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type rfRW struct {
	mu sync.RWMutex
	// +checklocks:mu
	v int
}

func rfSeq(xs []*rfBox) func(func(*rfBox) bool)       { return func(func(*rfBox) bool) {} }
func rfSeq2(xs []*rfBox) func(func(int, *rfBox) bool) { return func(func(int, *rfBox) bool) {} }
func rfSeqRW(xs []*rfRW) func(func(*rfRW) bool)       { return func(func(*rfRW) bool) {} }
func rfN(n int) func(func(int) bool)                  { return func(func(int) bool) {} }
func rfCond() bool                                    { return false }
func rfMake(i int) *rfBox                             { return nil }
func rfUse(int)                                       {}

// +checklocksrelease:b.mu
func (b *rfBox) release() { b.mu.Unlock() }

// +checklocksacquire:b.mu
// +checklocksunlockfunc:release
func rfLockUF(b *rfBox) (v int, release func()) { b.mu.Lock(); return 0, b.mu.Unlock }

// A deferred unlock of a lock on the body's own value is released at the body's return.
func testRangeFuncDeferValue(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.v = 1
	}
}

func testRangeFuncDeferValue2(xs []*rfBox) {
	for _, x := range rfSeq2(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.v = 1
	}
}

func testRangeFuncDeferCallResult(n int) {
	for i := range rfN(n) {
		x := rfMake(i)
		x.mu.Lock()
		defer x.mu.Unlock()
		x.v = 1
	}
}

func testRangeFuncDeferEarlyReturn(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		if rfCond() {
			return
		}
		x.v = 1
	}
}

func testRangeFuncDeferBreak(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		if rfCond() {
			break
		}
		x.v = 1
	}
}

func testRangeFuncDeferContinue(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		if rfCond() {
			continue
		}
		x.v = 1
	}
}

func testRangeFuncDeferReturnValue(xs []*rfBox) int {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		if rfCond() {
			return x.v
		}
	}
	return 0
}

func testRangeFuncDeferNested(xs []*rfBox) {
	for x := range rfSeq(xs) {
		for y := range rfSeq(xs) {
			y.mu.Lock()
			defer y.mu.Unlock()
			y.v = 1
		}
		x.mu.Lock()
		defer x.mu.Unlock()
		x.v = 2
	}
}

func testRangeFuncDeferRUnlock(xs []*rfRW) {
	for x := range rfSeqRW(xs) {
		x.mu.RLock()
		defer x.mu.RUnlock()
		_ = x.v
	}
}

func testRangeFuncDeferIndexed(xs []*rfBox, n int) {
	for i := range rfN(n) {
		xs[i].mu.Lock()
		defer xs[i].mu.Unlock()
		xs[i].v = 1
	}
}

func testRangeFuncDeferNoopArg(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer rfUse(x.v)
		defer x.mu.Unlock()
	}
}

func testRangeFuncDeferForced(xs []*rfBox) {
	for x := range rfSeq(xs) {
		defer x.mu.Unlock() // +checklocksforce
	}
}

// A Locker made in the body over an outer mutex counts as the body's own; the plain loop is equally silent.
func testRangeFuncDeferLockerOuter(xs []*rfBox, t *rfBox) {
	for range rfSeq(xs) {
		var l sync.Locker = &t.mu
		l.Lock()
		defer l.Unlock()
	}
}

// An unlock that would fail is reported at the defer.
func testRangeFuncDeferNotHeld(xs []*rfBox) {
	for x := range rfSeq(xs) {
		defer x.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
}

func testRangeFuncDeferMarker(xs []*rfBox, n int) {
	for range rfSeq(xs) {
		for i := 0; i < n; i++ {
			z := rfMake(i)
			z.mu.Lock()
		}
		y := rfMake(0)
		defer y.mu.Unlock() // +checklocksfail=already unlocked or locked differently
	}
}

func testRangeFuncDeferThenUnlock(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		x.v = 1
		x.mu.Unlock()
	}
}

func testRangeFuncDeferWrongMode(xs []*rfRW) {
	for x := range rfSeqRW(xs) {
		x.mu.RLock()
		defer x.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		_ = x.v
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferDouble(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		defer x.mu.Unlock()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferCondUnlock(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock() // +checklocksfail=already unlocked or locked differently
		x.v = 1
		if rfCond() {
			x.mu.Unlock()
		}
	}
}

// +checklocksignore
func testRangeFuncDeferIgnored(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		defer x.mu.Unlock()
		x.v = 1
	}
}

// A lock on a value outside the body is the same lock on the next pass, so it keeps its row.
func testRangeFuncDeferOutside(t *rfBox, n int) {
	for i := range rfN(n) {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.v = i
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferAssigned(xs []*rfBox) {
	var x *rfBox
	for x = range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
	_ = x
}

func testRangeFuncDeferNestedOuter(xs []*rfBox) {
	for x := range rfSeq(xs) {
		for range rfN(2) {
			x.mu.Lock()
			defer x.mu.Unlock()
			x.v = 1
		} // +checklocksfail=return with unexpected locks held
	}
}

func testRangeFuncDeferOutsideBreak(t *rfBox, n int) {
	for range rfN(n) {
		t.mu.Lock()
		defer t.mu.Unlock()
		break // +checklocksfail=return with unexpected locks held
	}
	t.mu.Lock()
	t.v = 1
	t.mu.Unlock()
}

func testRangeFuncDeferHeldNotTaken(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferReleaser(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.release()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferUnlockFunc(xs []*rfBox) {
	for x := range rfSeq(xs) {
		_, release := rfLockUF(x)
		defer release()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferLiteral(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer func() { x.mu.Unlock() }() // +checklocksfail=already unlocked or locked differently
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferInnerLoop(xs []*rfBox, n int) {
	for range rfSeq(xs) {
		for i := 0; i < n; i++ {
			y := rfMake(i)
			y.mu.Lock()
			defer y.mu.Unlock()
			y.v = 1
		}
	}
}

func testRangeFuncDeferConditional(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		if rfCond() {
			defer x.mu.Unlock()
		}
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

// A releaser beside a direct unlock, in either order, keeps the row.
func testRangeFuncDeferReleaserAfter(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		defer x.release()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferReleaserBefore(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.release()
		defer x.mu.Unlock()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

// One body-local and one outside lock: nothing is credited.
func testRangeFuncDeferMixed(xs []*rfBox, t *rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		t.mu.Lock()
		defer t.mu.Unlock()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

// A credit that succeeds leaves the other held locks reported.
func testRangeFuncDeferLeakOther(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock()
		y := rfMake(0)
		y.mu.Lock()
	} // +checklocksfail=return with unexpected locks held
}

// A lock dropped at a back edge in the body ends the credit.
func testRangeFuncDeferInnerLeak(xs []*rfBox) {
	for range rfSeq(xs) {
		for {
			y := rfMake(0)
			y.mu.Lock()
			if rfCond() {
				defer y.mu.Unlock()
				break
			}
		}
	} // +checklocksfail=return with unexpected locks held
}

// A release through another name for the held mutex keeps the return row and gets none at the defer.
func testRangeFuncDeferLockerParam(xs []*rfBox) {
	for x := range rfSeq(xs) {
		var l sync.Locker = &x.mu
		x.mu.Lock()
		defer l.Unlock()
		x.v = 1
	} // +checklocksfail=return with unexpected locks held
}

func testRangeFuncDeferAssertParam(xs []*rfBox) {
	for x := range rfSeq(xs) {
		y := any(x).(*rfBox)
		y.mu.Lock()
		defer x.mu.Unlock()
		y.v = 1
	} // +checklocksfail=return with unexpected locks held
}

// A forced or ignored failing release does not end the credit.
func testRangeFuncDeferForcedOther(xs []*rfBox) {
	for x := range rfSeq(xs) {
		y := rfMake(0)
		x.mu.Lock()
		defer x.mu.Unlock()
		defer y.mu.Unlock() // +checklocksforce
		x.v = 1
	}
}

func testRangeFuncDeferForcedDouble(xs []*rfBox) {
	for x := range rfSeq(xs) {
		x.mu.Lock()
		defer x.mu.Unlock() // +checklocksforce
		defer x.mu.Unlock()
		x.v = 1
	}
}
