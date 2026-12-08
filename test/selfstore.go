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

// A function literal that loads through a captured variable and re-points it names the variable by its new value.

package test

import "sync"

type sfR struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

type sfN struct {
	mu sync.Mutex
	// +checklocks:mu
	v    int
	next *sfN
}

var sfSeq = func(yield func() bool) { yield() }

func sfRun(f func()) { f() }

func sfCycInline(a *sfR) {
	p := a
	func() {
		t := *(*sfR)(p)
		p = &t
		p.v = 1 // +checklocksfail=invalid field access, mu (&({*ssa.Alloc:sfCycInline$1:t0}.mu)) must be locked when accessing v (locks: no locks held)
	}()
}

func sfCycHeld(a *sfR) {
	p := a
	func() {
		t := *(*sfR)(p)
		p = &t
		p.mu.Lock()
		p.v = 1
		p.mu.Unlock()
	}()
}

func sfCycTwice(a *sfR) {
	p := a
	func() {
		t := *(*sfR)(p)
		p = &t
		p.mu.Lock()
		s := *(*sfR)(p)
		p = &s
		p.v = 1 // +checklocksfail=invalid field access, mu (&({*ssa.Alloc:sfCycTwice$1:t6}.mu)) must be locked when accessing v (locks: &({*ssa.Alloc:sfCycTwice$1:t0}.mu) exclusively)
	}() // +checklocksfail=return with unexpected locks held (locks: &({*ssa.Alloc:sfCycTwice$1:t0}.mu) exclusively)
}

func sfCycFieldCopy(a *sfN) {
	p := a
	func() {
		q := p.next
		*q = *(*sfN)(p)
		p = q
		p.v = 1 // +checklocksfail=invalid field access, mu (&({*ssa.UnOp:sfCycFieldCopy$1:t2}.mu)) must be locked when accessing v (locks: no locks held)
	}()
}

func sfCycFieldCopyHeld(a *sfN) {
	p := a
	func() {
		q := p.next
		*q = *(*sfN)(p)
		p = q
		p.mu.Lock()
		p.v = 1
		p.mu.Unlock()
	}()
}

func sfCycSwap(a, b *sfR) {
	p, q := a, b
	func() {
		t := *(*sfR)(p)
		u := *(*sfR)(q)
		p = &u
		q = &t
		p.v = 1 // +checklocksfail=invalid field access, mu (&({*ssa.Alloc:sfCycSwap$1:t3}.mu)) must be locked when accessing v (locks: no locks held)
		q.v = 2 // +checklocksfail=invalid field access, mu (&({*ssa.Alloc:sfCycSwap$1:t0}.mu)) must be locked when accessing v (locks: no locks held)
	}()
}

func sfCycStand(a *sfR) {
	p := a
	sfRun(func() {
		t := *(*sfR)(p)
		p = &t
		p.v = 1 // +checklocksfail=invalid field access, mu (&({*ssa.Alloc:sfCycStand$1:t0}.mu)) must be locked when accessing v (locks: no locks held)
	})
}

func sfCycAcc(a *sfR) {
	p := a
	func() {
		t := *(*sfR)(p)
		p = &t
		for range sfSeq {
			p.v = 1 // +checklocksfail=invalid field access, mu (&(*({*ssa.Alloc:sfCycAcc$1:t0}).mu)) must be locked when accessing v (locks: no locks held)
		}
	}()
}

func sfCycLL(a *sfR) {
	p := a
	func() {
		t := *(*sfR)(p)
		p = &t
		func() {
			func() { p.v = 1 }() // +checklocksfail=invalid field access, mu (&({*ssa.Alloc:sfCycLL$1:t0}.mu)) must be locked when accessing v (locks: no locks held)
		}()
	}()
}

func sfCycRel(a *sfR) {
	a.mu.Lock()
	p := a
	func() {
		t := *(*sfR)(p)
		p = &t
		for range sfSeq {
			p.mu.Unlock() // +checklocksfail=&(*({*ssa.Alloc:sfCycRel$1:t0}).mu) already unlocked or locked differently (locks: &({param:a}.mu) exclusively)
		}
	}()
} // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)

func sfCycRelNest(a *sfR) {
	p := a
	func() {
		t := *(*sfR)(p)
		p = &t
		p.mu.Lock()
		func() { p.mu.Unlock() }()
	}()
}

func sfCycNext2Stand(a *sfN) {
	p := a
	sfRun(func() {
		p.next.mu.Lock()
		p = p.next
		p = p.next
		p.v = 1       // +checklocksfail=invalid field access, mu (&({freevar:p}.mu)) must be locked when accessing v (locks: &(*(&({freevar:p}.next)).mu) exclusively)
		p.mu.Unlock() // +checklocksfail=&({freevar:p}.mu) already unlocked or locked differently (locks: &(*(&({freevar:p}.next)).mu) exclusively)
	}) // +checklocksfail=return with unexpected locks held (locks: &(*(&({freevar:p}.next)).mu) exclusively)
}

func sfQLoopCut(p, r *sfN, k int) {
	func() {
		for i := 0; i < k; i++ {
			n := p.next
			*n = *(*sfN)(p)
			if i == 0 {
				r = n
			} else {
				p = n
			}
		}
		r.mu.Lock()
		p.v = 1 // +checklocksfail=invalid field access, mu (&({*ssa.UnOp:sfQLoopCut$1:t5}.mu)) must be locked when accessing v (locks: &(*({*ssa.UnOp:sfQLoopCut$1:t5}).mu) exclusively)|invalid field access, mu (&({*ssa.UnOp:sfQLoopCut$1:t5}.mu)) must be locked when accessing v (locks: &({param:r}.mu) exclusively)|invalid field access, mu (&({param:p}.mu)) must be locked when accessing v (locks: &(*({param:p}).mu) exclusively)|invalid field access, mu (&({param:p}.mu)) must be locked when accessing v (locks: &({param:r}.mu) exclusively)
		r.mu.Unlock()
		p.mu.Lock()
		r.v = 1 // +checklocksfail=invalid field access, mu (&(*({*ssa.UnOp:sfQLoopCut$1:t5}).mu)) must be locked when accessing v (locks: &({*ssa.UnOp:sfQLoopCut$1:t5}.mu) exclusively)|invalid field access, mu (&(*({param:p}).mu)) must be locked when accessing v (locks: &({param:p}.mu) exclusively)|invalid field access, mu (&({param:r}.mu)) must be locked when accessing v (locks: &({*ssa.UnOp:sfQLoopCut$1:t5}.mu) exclusively)|invalid field access, mu (&({param:r}.mu)) must be locked when accessing v (locks: &({param:p}.mu) exclusively)
		p.mu.Unlock()
	}()
}

func sfTwoCuts(p, r *sfN) {
	func() {
		n := p.next
		*n = *(*sfN)(p)
		p = n
		m := r.next
		*m = *(*sfN)(r)
		r = m
		p.mu.Lock()
		r.v = 1 // +checklocksfail=invalid field access, mu (&({*ssa.UnOp:sfTwoCuts$1:t7}.mu)) must be locked when accessing v (locks: &({*ssa.UnOp:sfTwoCuts$1:t2}.mu) exclusively)
		p.mu.Unlock()
	}()
}

// Limit: p holds a copy of what q locks, so the missing lock on p.v goes unreported (docs/limits.md, Function literals walked in place).
func sfCycQ(a *sfR) {
	p := a
	func() {
		q := p
		t := *(*sfR)(q)
		p = &t
		q.mu.Lock()
		p.v = 1
		q.mu.Unlock()
	}()
}

// Limit: in the range body p.v is named by what p points to, so it is reported while p.mu is held (docs/limits.md, Function literals walked in place).
func sfAccHeld(a *sfR) {
	p := a
	func() {
		t := *(*sfR)(p)
		p = &t
		p.mu.Lock()
		for range sfSeq {
			p.v = 1 // +checklocksfail=invalid field access, mu (&(*({*ssa.Alloc:sfAccHeld$1:t0}).mu)) must be locked when accessing v (locks: &({*ssa.Alloc:sfAccHeld$1:t0}.mu) exclusively)
		}
		p.mu.Unlock()
	}()
}

// Limit: p and r hold the same copy but get two names, so r.v is reported while the lock is held (docs/limits.md, Function literals walked in place).
func sfSameCut(p, r *sfN) {
	func() {
		n := p.next
		*n = *(*sfN)(p)
		p = n
		r = n
		p.mu.Lock()
		r.v = 1 // +checklocksfail=invalid field access, mu (&(*({*ssa.UnOp:sfSameCut$1:t2}).mu)) must be locked when accessing v (locks: &({*ssa.UnOp:sfSameCut$1:t2}.mu) exclusively)
		p.mu.Unlock()
	}()
}

// Limit: n and p hold the same copy but get two names, so p.v is reported while the lock is held (docs/limits.md, Function literals walked in place).
func sfRegHeld(p *sfN) {
	func() {
		n := p.next
		*n = *(*sfN)(p)
		p = n
		n.mu.Lock()
		p.v = 1 // +checklocksfail=invalid field access, mu (&({*ssa.UnOp:sfRegHeld$1:t2}.mu)) must be locked when accessing v (locks: &(*(&({*ssa.UnOp:sfRegHeld$1:t2}.next)).mu) exclusively)
		n.mu.Unlock()
	}()
}
