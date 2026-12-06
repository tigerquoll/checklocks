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

// A function that returns holding a lock names the func result that releases it.

package test

import (
	"sync"

	"github.com/tigerquoll/checklocks/test/crosspkg"
)

type ufT struct {
	mu sync.Mutex
	// +checklocks:mu
	x int
}

type ufR struct {
	rw sync.RWMutex
	// +checklocks:rw
	z int
}

type ufS struct {
	mu sync.Mutex
	c  *ufT
	d  *ufT
	r  *ufR
	// +checklocks:mu
	y int
	f func()
}

func ufSink(func()) {}

func ufNop() {}

// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func ufGet(s *ufS, ok bool) (c *ufT, unlock func()) {
	if !ok {
		return nil, nil
	}
	c = s.c
	c.mu.Lock()
	return c, c.mu.Unlock
}

// +checklocksunlockfunc:unlock
// +checklocksacquire:c.mu
func ufGetFlipped(s *ufS, ok bool) (c *ufT, unlock func()) {
	if !ok {
		return nil, nil
	}
	c = s.c
	c.mu.Lock()
	return c, c.mu.Unlock
}

// +checklocks:s.mu
// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func (s *ufS) getHeld(ok bool) (c *ufT, unlock func()) {
	if !ok {
		return nil, nil
	}
	c = s.c
	c.mu.Lock()
	return c, c.mu.Unlock
}

// +checklocksacquire:s.mu
// +checklocksunlockfunc:unlock
func (s *ufS) slock() (v int, unlock func()) {
	s.mu.Lock()
	return 0, s.mu.Unlock
}

// +checklocksacquire:p.mu
// +checklocksunlockfunc:unlock
func ufPlock(x int, p *ufT) (v int, unlock func()) {
	p.mu.Lock()
	return x, p.mu.Unlock
}

func ufU2(s *ufS) {
	c, unlock := ufGet(s, true)
	if c == nil {
		return
	}
	c.x = 1
	unlock()
	c.x = 2 // +checklocksfail
}

func ufU2b(s *ufS) {
	c, unlock := ufGet(s, true)
	if c != nil {
		c.x = 1
		unlock()
	}
}

func ufU3(s *ufS) {
	c, unlock := ufGet(s, true)
	if c == nil {
		return
	}
	defer unlock()
	c.x = 1
}

func ufU4(s *ufS, cond bool) {
	unlock := func() {}
	if cond {
		var c *ufT
		c, unlock = ufGet(s, true)
		if c == nil {
			return
		}
		c.x = 1
	}
	unlock()
}

func ufU5(s *ufS, cond bool) {
	c, unlock := ufGet(s, true)
	if cond {
		ufNop()
	}
	if c == nil {
		return
	}
	c.x = 1
	unlock()
}

func ufU6(s *ufS) {
	s.mu.Lock()
	c, unlock := s.getHeld(true)
	if c == nil {
		s.y = 1
		s.mu.Unlock()
		return
	}
	c.x = 1
	unlock()
	s.y = 2
	c.x = 3 // +checklocksfail
	s.mu.Unlock()
}

func ufU7(s *ufS) {
	_, u := s.slock()
	u()
}

func ufU8(s, other *ufS) {
	ufSink(func() { _ = s })
	_, u := s.slock()
	s = other
	u()
} // +checklocksfail

func ufU9(ok bool) {
	c, unlock := crosspkg.GetPtrGuarded(ok)
	if c == nil {
		return
	}
	c.Value = 1
	unlock()
}

func ufU10(p, q *ufT) {
	ufSink(func() { _ = p })
	_, u := ufPlock(0, p)
	p = q
	u()
} // +checklocksfail

func ufU11(s *ufS, n int) {
	for i := 0; i < n; i++ {
		c, unlock := ufGet(s, true)
		if c == nil {
			continue
		}
		c.x = 1
		unlock()
	}
}

// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func ufN1(s *ufS) (c *ufT, unlock func()) {
	c = s.c
	c.mu.Lock()
	return c, func() {} // +checklocksfail=is not a releaser
}

// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func ufN2(s *ufS) (c *ufT, unlock func()) {
	c = s.c
	c.mu.Lock()
	cc := c
	return c, func() { cc.mu.Unlock() } // +checklocksfail=is not a releaser|already unlocked
}

// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func ufN3(s *ufS, bad bool) (c *ufT, unlock func()) {
	c = s.c
	c.mu.Lock()
	if bad {
		return nil, nil // +checklocksfail=unexpected locks held
	}
	return c, c.mu.Unlock
}

func ufN4(s *ufS) {
	c, _ := ufGet(s, true)
	c.x = 1
} // +checklocksfail

func ufN5(s *ufS) {
	c, unlock := ufGet(s, true)
	if c == nil {
		return
	}
	unlock()
	unlock() // +checklocksfail
}

func ufN6(s *ufS) {
	_, unlock := ufGet(s, true)
	ufSink(unlock)
} // +checklocksfail

func ufN7(s *ufS) {
	_, unlock := ufGet(s, true)
	func() { unlock() }()
} // +checklocksfail

func ufN8(s *ufS) { // +checklocksfail=incompatible return states
	c, unlock := ufGet(s, true)
	if unlock == nil {
		return // +checklocksfail=unexpected locks held
	}
	c.x = 1
	unlock()
}

func ufN9(s *ufS) {
	_, unlock := ufGet(s, true)
	go unlock()
} // +checklocksfail

// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func ufN10(s *ufS, o *ufT) (c *ufT, unlock func()) {
	c = s.c
	c.mu.Lock()
	return c, o.mu.Unlock // +checklocksfail=is not a releaser
}

func ufN11(s *ufS) {
	_, unlock := ufGet(s, true)
	s.f = unlock
} // +checklocksfail

// +checklocksunlockfunc:unlock
func ufE1(s *ufS) (c *ufT, unlock func()) { // +checklocksfail=unlockfunc needs a
	return s.c, ufNop
}

// +checklocksacquire:c.mu
// +checklocksacquire:d.mu
// +checklocksunlockfunc:unlock
func ufE2(s *ufS) (c, d *ufT, unlock func()) { // +checklocksfail=unlockfunc needs exactly one acquired lock
	c, d = s.c, s.d
	c.mu.Lock()
	d.mu.Lock()
	return c, d, c.mu.Unlock
}

// +checklocksacquire:c.mu
// +checklocksunlockfunc:nope
func ufE3(s *ufS) (c *ufT, unlock func()) { // +checklocksfail=unlockfunc names no result nope
	c = s.c
	c.mu.Lock()
	return c, c.mu.Unlock
}

// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func ufE4(s *ufS) (c *ufT, unlock func(int)) { // +checklocksfail=unlockfunc result unlock is not a func()
	c = s.c
	c.mu.Lock()
	return c, nil
}

// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
// +checklocksunlockfunc:unlock
func ufE5(s *ufS) (c *ufT, unlock func()) { // +checklocksfail=unlockfunc appears more than once
	c = s.c
	c.mu.Lock()
	return c, c.mu.Unlock
}

// +checklocksacquireread:c.rw
// +checklocksunlockfunc:unlock
func ufE6(s *ufS) (c *ufR, unlock func()) {
	c = s.r
	c.rw.RLock()
	return c, c.rw.RUnlock
}

// +checklocksacquireread:c.rw
// +checklocksunlockfunc:unlock
func ufE6Wrong(s *ufS) (c *ufR, unlock func()) {
	c = s.r
	c.rw.RLock()
	return c, c.rw.Unlock // +checklocksfail=is not a releaser
}

// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func ufE8(s *ufS, ok bool) (c *ufT, unlock func()) { // +checklocksfail=incompatible return states
	defer ufNop()
	if !ok {
		return nil, nil // +checklocksfail=not held exclusively
	}
	c = s.c
	c.mu.Lock()
	return c, c.mu.Unlock // +checklocksfail=not held exclusively
}
