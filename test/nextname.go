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

type nnN struct {
	mu sync.Mutex
	// +checklocks:mu
	v    int
	next *nnN
}

func nnRun(f func()) { f() }
func nnCond() bool   { return false }

// Limit: the literal names p as before it re-points p, so the access is not reported (docs/limits.md, Function literals walked in place).
func nnStand(a *nnN) {
	p := a
	nnRun(func() {
		p.mu.Lock()
		p = p.next
		p.v = 1
	}) // +checklocksfail=return with unexpected locks held (locks: &({freevar:p}.mu) exclusively)
}

// Limit: the literal names p as before it re-points p to q, so the access is not reported (docs/limits.md, Function literals walked in place).
func nnOther(a, b *nnN) {
	p, q := a, b
	nnRun(func() {
		p.mu.Lock()
		p = q
		p.v = 1
	}) // +checklocksfail=return with unexpected locks held (locks: &({freevar:p}.mu) exclusively)
}

// Limit: the goroutine names p as before it re-points p, so the access is not reported (docs/limits.md, Function literals walked in place).
func nnGo(a *nnN) {
	p := a
	go func() {
		p.mu.Lock()
		p = p.next
		p.v = 1
	}() // +checklocksfail=return with unexpected locks held (locks: &({freevar:p}.mu) exclusively)
}

// Limit: the literal names p the same after each re-point, so the access is not reported (docs/limits.md, Function literals walked in place).
func nnTwice(a *nnN) {
	p := a
	func() {
		p = p.next
		p.mu.Lock()
		p = p.next
		p.v = 1
	}() // +checklocksfail=return with unexpected locks held (locks: &({freevar:p}.mu) exclusively)
}

// Limit: the literal names p as before it re-points p in the loop, so the access is not reported and the "already locked" row is false unless the list is cyclic (docs/limits.md, Function literals walked in place).
func nnLoop(a *nnN) {
	p := a
	nnRun(func() { // +checklocksfail=incompatible return states (first: &({freevar:p}.mu) exclusively, second: no locks held)
		for nnCond() {
			p.mu.Lock() // +checklocksfail=&({freevar:p}.mu) already locked (locks: &({freevar:p}.mu) exclusively)
			p.v = 1
			p = p.next
			p.v = 2
		}
	}) // +checklocksfail=return with unexpected locks held (locks: &({freevar:p}.mu) exclusively)
}

// Limit: the literal names p as before it re-points p, so a lock through the old value covers the access (docs/limits.md, Function literals walked in place).
func nnPreload(a *nnN) {
	p := a
	nnRun(func() {
		q := p
		p = p.next
		q.mu.Lock()
		p.v = 1
		q.mu.Unlock()
	})
}

// Limit: the literal names p as before it re-points p, so a lock through the old value covers the access (docs/limits.md, Function literals walked in place).
func nnPreloadIP(a *nnN) {
	p := a
	func() {
		q := p
		p = p.next
		q.mu.Lock()
		p.v = 1
		q.mu.Unlock()
	}()
}

// Limit: a lock on p.next taken before p = p.next is not seen as held through p, so the false reports stay (docs/limits.md, Function literals walked in place).
func nnNextHeld(a *nnN) {
	p := a
	nnRun(func() {
		p.next.mu.Lock()
		p = p.next
		p.v = 1       // +checklocksfail=invalid field access, mu (&({freevar:p}.mu)) must be locked when accessing v (locks: &(*(&({freevar:p}.next)).mu) exclusively)
		p.mu.Unlock() // +checklocksfail=&({freevar:p}.mu) already unlocked or locked differently (locks: &(*(&({freevar:p}.next)).mu) exclusively)
	}) // +checklocksfail=return with unexpected locks held (locks: &(*(&({freevar:p}.next)).mu) exclusively)
}

// Limit: a lock on p.next taken before p = p.next is not seen as held through p, so the false reports stay (docs/limits.md, Function literals walked in place).
func nnNextHeldIP(a *nnN) {
	p := a
	func() {
		p.next.mu.Lock()
		p = p.next
		p.v = 1       // +checklocksfail=invalid field access, mu (&({freevar:p}.mu)) must be locked when accessing v (locks: &(*(&({param:a}.next)).mu) exclusively)
		p.mu.Unlock() // +checklocksfail=&({freevar:p}.mu) already unlocked or locked differently (locks: &(*(&({param:a}.next)).mu) exclusively)
	}() // +checklocksfail=return with unexpected locks held (locks: &(*(&({param:a}.next)).mu) exclusively)
}

// Limit: a lock on q taken before p = q is not seen as held through p, so the access is falsely reported (docs/limits.md, Function literals walked in place).
func nnOtherHeld(a, b *nnN) {
	p, q := a, b
	nnRun(func() {
		q.mu.Lock()
		p = q
		p.v = 1 // +checklocksfail=invalid field access, mu (&({freevar:p}.mu)) must be locked when accessing v (locks: &({freevar:q}.mu) exclusively)
		q.mu.Unlock()
	})
}

// Limit: a literal nested in one that re-points p reads p one step too far, so a lock through p.next covers the access (docs/limits.md, Function literals walked in place).
func nnNestRead(a *nnN) {
	p := a
	nnRun(func() {
		p = p.next
		p.next.mu.Lock()
		func() { p.v = 1 }()
		p.next.mu.Unlock()
	})
}

// Limit: a literal nested in one that re-points p reads p one step too far, so a lock through p is not seen and the access is falsely reported (docs/limits.md, Function literals walked in place).
func nnNestReadHeld(a *nnN) {
	p := a
	nnRun(func() {
		p = p.next
		p.mu.Lock()
		func() { p.v = 1 }() // +checklocksfail=invalid field access, mu (&(*(&({freevar:p}.next)).mu)) must be locked when accessing v (locks: &({freevar:p}.mu) exclusively)
		p.mu.Unlock()
	})
}
