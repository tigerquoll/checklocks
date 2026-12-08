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

// A function literal's assignment to a captured variable is not seen by the function around it.

package test

import "sync"

type ssR struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

var ssSeq = func(yield func() bool) { yield() }

// Limit: the outer function reads x's value from before the literal assigned it (docs/limits.md, Function literals walked in place).
func ssS3(a, b *ssR) {
	x := a
	func() { x = b }()
	x.mu.Lock()
	a.v = 1
	x.mu.Unlock()
}

// Inline twin of ssS3: the lock is b's, so a.v is reported.
func ssW2(a, b *ssR) {
	x := a
	x = b
	x.mu.Lock()
	a.v = 1 // +checklocksfail=invalid field access, mu (&({param:a}.mu)) must be locked when accessing v (locks: &({param:b}.mu) exclusively)
	x.mu.Unlock()
}

// Limit: the outer function reads x's value from before the loop body assigned it (docs/limits.md, Function literals walked in place).
func ssS10(a, b *ssR) {
	x := a
	for range ssSeq {
		x = b
	}
	if x.mu.TryLock() {
		a.v = 1
		x.mu.Unlock()
	}
}

// Limit: the outer function reads x's value from before the literal assigned it (docs/limits.md, Function literals walked in place).
// The row is false today: x is b, so b.v is under b.mu.
func ssS13(a, b *ssR) {
	x := a
	func() { x = b }()
	x.mu.Lock()
	b.v = 1 // +checklocksfail=invalid field access, mu (&({param:b}.mu)) must be locked when accessing v (locks: &({param:a}.mu) exclusively)
	x.mu.Unlock()
}

// Limit: the outer function reads x's value from before the literal assigned it (docs/limits.md, Function literals walked in place).
// The double lock of b.mu is not reported.
func ssU6(a, b *ssR) {
	x := a
	func() { x = b }()
	x.mu.Lock()
	b.mu.Lock()
	b.mu.Unlock()
	x.mu.Unlock()
}

// Inline twin of ssU6.
func ssU6i(a, b *ssR) {
	x := a
	x = b
	x.mu.Lock()
	b.mu.Lock() // +checklocksfail=&({param:b}.mu) already locked (locks: &({param:b}.mu) exclusively)
	b.mu.Unlock()
	x.mu.Unlock() // +checklocksfail=&({param:b}.mu) already unlocked or locked differently (locks: no locks held)
}

// Limit: the outer function reads x's value from before the literal assigned it (docs/limits.md, Function literals walked in place).
// The release is of b's lock, and a.mu stays held.
func ssU12(a, b *ssR) {
	x := a
	x.mu.Lock()
	func() { x = b }()
	x.mu.Unlock()
}

// Inline twin of ssU12.
func ssU12i(a, b *ssR) {
	x := a
	x.mu.Lock()
	x = b
	x.mu.Unlock() // +checklocksfail=&({param:b}.mu) already unlocked or locked differently (locks: &({param:a}.mu) exclusively)
} // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)
