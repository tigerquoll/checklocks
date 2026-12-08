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

type tnR struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func tnPick() *tnR           { return &tnR{} }
func tnRun(f func())         { f() }
func tnSeq(y func(int) bool) { y(0) }

// a struct var with no stored value, read by an in-place literal under the caller's lock.
func tnT1() {
	var x tnR
	x.mu.Lock()
	func() { x.v = 1 }()
	x.mu.Unlock()
}

// a pointer var stored only in an in-place literal, then locked and read.
func tnT3() {
	var x *tnR
	func() { x = tnPick() }()
	x.mu.Lock()
	func() { x.v = 1 }()
	x.mu.Unlock()
}

// a pointer var stored only in a literal passed to a call, then locked and read.
func tnT4() {
	var x *tnR
	tnRun(func() { x = tnPick() })
	x.mu.Lock()
	func() { x.v = 1 }()
	x.mu.Unlock()
}

// nested in-place literals read a pointer var with no value, locked by the caller.
func tnT6() {
	var x *tnR
	x.mu.Lock()
	func() {
		func() { x.v = 1 }()
	}()
	x.mu.Unlock()
}

// the outer in-place literal locks a struct var and the inner one reads it.
func tnT7() {
	var x tnR
	func() {
		x.mu.Lock()
		func() { x.v = 1 }()
		x.mu.Unlock()
	}()
}

// a range-over-func body reads a struct var locked by the caller.
func tnT9() {
	var x tnR
	x.mu.Lock()
	for range tnSeq {
		x.v = 1
	}
	x.mu.Unlock()
}

// a deferred literal releases a struct var locked by the caller.
func tnT11() {
	var x tnR
	x.mu.Lock()
	defer func() { x.mu.Unlock() }()
	x.v = 1
}

// a literal bound to a variable and called later reads a struct var locked by the caller.
func tnT17() {
	var x tnR
	f := func() { x.v = 1 }
	x.mu.Lock()
	f()
	x.mu.Unlock()
}

// a deferred literal releases a bare local mutex.
func tnM1(r *tnR) int {
	var mu sync.Mutex
	mu.Lock()
	defer func() { mu.Unlock() }()
	return 0
}

// three levels of in-place literals read a pointer var locked by the caller.
func tnA11() {
	var x *tnR
	x.mu.Lock()
	func() {
		func() {
			func() { x.v = 1 }()
		}()
	}()
	x.mu.Unlock()
}

// the literal locks, re-points x, then unlocks through the new x.
func tnT19() {
	var x *tnR
	func() {
		x.mu.Lock()
		x = tnPick()
		x.mu.Unlock() // +checklocksfail=&({freevar:x}.mu) already unlocked or locked differently (locks: &(*({*ssa.Alloc:tnT19:t0}).mu) exclusively)
	}() // +checklocksfail=return with unexpected locks held (locks: &(*({*ssa.Alloc:tnT19:t0}).mu) exclusively)
}

// a literal locks a struct var the caller already holds.
func tnT25() {
	var x tnR
	x.mu.Lock()
	func() { x.mu.Lock() }() // +checklocksfail=&({*ssa.Alloc:tnT25:t0}.mu) already locked (locks: &({*ssa.Alloc:tnT25:t0}.mu) exclusively)
	x.mu.Unlock()
}

// the literal locks, re-points x to a fresh composite, then unlocks through the new x.
func tnR1() {
	var x *tnR
	func() {
		x.mu.Lock()
		x = &tnR{}
		x.mu.Unlock() // +checklocksfail=&({freevar:x}.mu) already unlocked or locked differently (locks: &(*({*ssa.Alloc:tnR1:t0}).mu) exclusively)
	}() // +checklocksfail=return with unexpected locks held (locks: &(*({*ssa.Alloc:tnR1:t0}).mu) exclusively)
}

// the literal points x at a captured struct var, then locks through x and reads that var.
func tnR3() {
	var y tnR
	var x *tnR
	func() {
		x = &y
		x.mu.Lock()
		y.v = 1
		x.mu.Unlock()
	}()
}

// Limit: a literal re-points x between the lock and a later literal's access, and the access is judged by the old x (docs/limits.md, Function literals walked in place).
func tnT29() {
	var x *tnR
	x.mu.Lock()
	func() { x = tnPick() }()
	func() { x.v = 1 }()
	x.mu.Unlock()
}

// Limit: a literal re-points x and a later literal locks the new x, reported as already locked with the leak unreported (docs/limits.md, Function literals walked in place).
func tnB3() {
	var x *tnR
	x.mu.Lock()
	func() { x = tnPick() }()
	func() {
		x.mu.Lock() // +checklocksfail=&(*({*ssa.Alloc:tnB3:t0}).mu) already locked (locks: &(*({*ssa.Alloc:tnB3:t0}).mu) exclusively)
		x.v = 1
		x.mu.Unlock()
	}()
}
