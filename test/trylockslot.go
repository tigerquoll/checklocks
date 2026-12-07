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

// A tested TryLock receiver or a returned releaser is read through a stored slot.

package test

import "sync"

type tlR struct {
	mu sync.Mutex
	rw sync.RWMutex
	// +checklocks:mu
	v int
}

type tlRW struct {
	mu sync.RWMutex
	// +checklocks:mu
	v int
}

func tlSink(p **tlR) {}

func tlSinkRW(p **tlRW) {}

func tlSinkb(bool) {}

var tlSeq = func(yield func() bool) { yield() }

func (t *tlR) tlParitypanic() bool {
	return func() bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
		if t.mu.TryLock() {
			return true // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
		}
		return false
	}()
}

func (t *tlR) tlV1nolit() bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	x := t
	tlSink(&x)
	if x.mu.TryLock() {
		return true // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	return false
}

func (t *tlR) tlV4bdefer() {
	defer func() { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
		if t.mu.TryLock() {
			return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
		}
	}()
}

func (t *tlR) tlV5range() bool {
	for range tlSeq {
		if t.mu.TryLock() {
			return true // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
		}
	}
	return false
}

func (t *tlR) tlV6rlock() bool {
	return func() bool { // +checklocksfail=incompatible return states (first: &({param:t}.rw) non-exclusively, second: no locks held)
		if t.rw.TryRLock() {
			return true // +checklocksfail=return with unexpected locks held (locks: &({param:t}.rw) non-exclusively)
		}
		return false
	}()
}

func (t *tlR) tlV7bound() bool {
	return func() bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
		try := t.mu.TryLock
		if try() {
			return true // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
		}
		return false
	}()
}

func (t *tlR) tlV9nested() bool {
	return func() bool {
		return func() bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
			if t.mu.TryLock() {
				return true // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
			}
			return false
		}()
	}()
}

func (t *tlR) tlV11paramcap() bool {
	x := t
	tlSink(&x)
	return func(r *tlR) bool { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
		if r.mu.TryLock() {
			return true // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
		}
		return false
	}(x)
}

func tlQ1lit(a, b *tlR, c bool) bool {
	x := a
	if c {
		x = b
	}
	return func() bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: no locks held)|incompatible return states (first: &({param:b}.mu) exclusively, second: no locks held)
		if x.mu.TryLock() {
			return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)|return with unexpected locks held (locks: &({param:b}.mu) exclusively)
		}
		return false
	}()
}

func tlQ2nolit(a, b *tlR, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:b}.mu) exclusively)
	x := a
	if c {
		x = b
	}
	tlSink(&x)
	if x.mu.TryLock() {
		return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)|return with unexpected locks held (locks: &({param:b}.mu) exclusively)
	}
	return false
}

// +checklocks:a.mu
func tlQ3held(a, b *tlR, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	x := a
	if c {
		x = b
	}
	tlSink(&x)
	if x.mu.TryLock() {
		return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	}
	return false
}

// +checklocks:a.mu
func tlQ3bound(a, b *tlR, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	x := a
	if c {
		x = b
	}
	tlSink(&x)
	try := x.mu.TryLock
	if try() {
		return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	}
	return false
}

// +checklocks:a.mu
func tlQ3rlock(a, b *tlRW, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) non-exclusively)
	x := a
	if c {
		x = b
	}
	tlSinkRW(&x)
	if x.mu.TryRLock() {
		return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) non-exclusively)
	}
	return false
}

// +checklocks:a.mu
func tlQ4heldlit(a, b *tlR, c bool) bool {
	x := a
	if c {
		x = b
	}
	return func() bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
		if x.mu.TryLock() {
			return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
		}
		return false
	}()
}

// +checklocks:a.mu
func tlQ6dia(a, b *tlR, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	var x *tlR
	if c {
		x = a
	} else {
		x = b
	}
	tlSink(&x)
	if x.mu.TryLock() {
		return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	}
	return false
}

// +checklocks:a.mu
func tlQ7dialit(a, b *tlR, c bool) bool {
	var x *tlR
	if c {
		x = a
	} else {
		x = b
	}
	return func() bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
		if x.mu.TryLock() {
			return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
		}
		return false
	}()
}

// +checklocks:a.mu
func tlQ8diab(a, b *tlR, c bool) bool { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	var x *tlR
	if c {
		x = b
	} else {
		x = a
	}
	tlSink(&x)
	if x.mu.TryLock() {
		return true // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively,&({param:b}.mu) exclusively)
	}
	return false
}

func tlC1loop(a, b *tlR, c bool) {
	x := a
	if c {
		x = b
	}
	func() {
		for !x.mu.TryLock() {
		}
	}() // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)|return with unexpected locks held (locks: &({param:b}.mu) exclusively)
	a.v = 1 // +checklocksfail=invalid field access, mu (&({param:a}.mu)) must be locked when accessing v (locks: no locks held)
}

func tlC7release(a, b, o *tlR) { // +checklocksfail=incompatible return states (first: &({param:a}.mu) exclusively, second: no locks held)
	o.mu.Lock()
	x := a
	func() {
		x = b
		o.mu.Unlock()
	}()
	if x.mu.TryLock() {
		o.v = 1 // +checklocksfail=invalid field access, mu (&({param:o}.mu)) must be locked when accessing v (locks: &({param:a}.mu) exclusively)
	}
} // +checklocksfail=return with unexpected locks held (locks: &({param:a}.mu) exclusively)

// +checklocksacquire:r.mu
// +checklocksunlockfunc:unlock
func tlR1ufbound(r *tlR) (unlock func()) {
	r.mu.Lock()
	x := r
	tlSink(&x)
	return x.mu.Unlock
}

// +checklocksacquire:a.mu
// +checklocksunlockfunc:unlock
func tlR1ufdia(a, b *tlR, c bool) (unlock func()) {
	a.mu.Lock()
	var x *tlR
	if c {
		x = b
	} else {
		x = a
	}
	tlSink(&x)
	return x.mu.Unlock // +checklocksfail=return value unlock is not a releaser of a.mu (locks: &({param:a}.mu) exclusively)
}

// +checklocksacquire:a.mu
// +checklocksunlockfunc:unlock
func tlR1ufdiab(a, b *tlR, c bool) (unlock func()) {
	a.mu.Lock()
	var x *tlR
	if c {
		x = a
	} else {
		x = b
	}
	tlSink(&x)
	return x.mu.Unlock // +checklocksfail=return value unlock is not a releaser of a.mu (locks: &({param:a}.mu) exclusively)
}

func tlA2common(a *tlR) {
	x := a
	tlSink(&x)
	if x.mu.TryLock() {
		x.v = 1
		x.mu.Unlock()
	}
}

func tlSbuntested(a, b *tlR, c1, c2, c3, c4, c5, c6, c7 bool, n int) {
	x1 := a
	if c1 {
		x1 = b
	}
	tlSink(&x1)
	x2 := a
	if c2 {
		x2 = b
	}
	tlSink(&x2)
	x3 := a
	if c3 {
		x3 = b
	}
	tlSink(&x3)
	x4 := a
	if c4 {
		x4 = b
	}
	tlSink(&x4)
	x5 := a
	if c5 {
		x5 = b
	}
	tlSink(&x5)
	x6 := a
	if c6 {
		x6 = b
	}
	tlSink(&x6)
	x7 := a
	if c7 {
		x7 = b
	}
	tlSink(&x7)
	for i := 0; i < n; i++ {
		tlSinkb(x1.mu.TryLock())
		tlSinkb(x2.mu.TryLock())
		tlSinkb(x3.mu.TryLock())
		tlSinkb(x4.mu.TryLock())
		tlSinkb(x5.mu.TryLock())
		tlSinkb(x6.mu.TryLock())
		tlSinkb(x7.mu.TryLock())
	}
}

// Limit: a tested TryLock over many joined slots gives up where Lock does.
func tlSbtry(a, b *tlR, c1, c2, c3, c4, c5, c6, c7 bool, n int) { // +checklocksfail=checklocks gave up on this function +lockorderfail=lockorder skipped this function +lockblockingfail=lockblocking skipped this function
	x1 := a
	if c1 {
		x1 = b
	}
	tlSink(&x1)
	x2 := a
	if c2 {
		x2 = b
	}
	tlSink(&x2)
	x3 := a
	if c3 {
		x3 = b
	}
	tlSink(&x3)
	x4 := a
	if c4 {
		x4 = b
	}
	tlSink(&x4)
	x5 := a
	if c5 {
		x5 = b
	}
	tlSink(&x5)
	x6 := a
	if c6 {
		x6 = b
	}
	tlSink(&x6)
	x7 := a
	if c7 {
		x7 = b
	}
	tlSink(&x7)
	for i := 0; i < n; i++ {
		if x1.mu.TryLock() {
			return
		}
		if x2.mu.TryLock() {
			return
		}
		if x3.mu.TryLock() {
			return
		}
		if x4.mu.TryLock() {
			return
		}
		if x5.mu.TryLock() {
			return
		}
		if x6.mu.TryLock() {
			return
		}
		if x7.mu.TryLock() {
			return
		}
	}
}
