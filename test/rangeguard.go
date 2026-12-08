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

type rgR struct {
	mu sync.Mutex
	// +checklocks:mu
	v int
}

func rgMk() rgR { return rgR{} }

func rgSeq(y func(int) bool) { y(0) }

// The range body reads x as the literal does, so the lock through x covers it.
func rgOkxBA() {
	var x *rgR
	func() {
		y := rgMk()
		x = &y
		x.mu.Lock()
		for range rgSeq {
			x.v = 2
		}
		x.mu.Unlock()
	}()
}

// Limit: the range body reads x as y's value, so the lock through y is not seen (docs/limits.md, Range-over-func bodies).
func rgOkyBA() {
	var x *rgR
	func() {
		y := rgMk()
		x = &y
		y.mu.Lock()
		for range rgSeq {
			x.v = 2 // +checklocksfail=invalid field access, mu (&({*ssa.Call:rgOkyBA$1:t1}.mu)) must be locked when accessing v (locks: &({*ssa.Alloc:rgOkyBA$1:t0}.mu) exclusively)
		}
		y.mu.Unlock()
	}()
}

// Limit: the literal in place reads x as y's address, so the lock through x is not seen (docs/limits.md, Range-over-func bodies).
func rgClaimA() {
	var x *rgR
	func() {
		y := rgMk()
		x = &y
		x.mu.Lock()
		for range rgSeq {
			x.v = 2
		}
		func() { x.v = 3 }() // +checklocksfail=invalid field access, mu (&({*ssa.Alloc:rgClaimA$1:t0}.mu)) must be locked when accessing v (locks: &({*ssa.Call:rgClaimA$1:t1}.mu) exclusively)
		x.mu.Unlock()
	}()
}
