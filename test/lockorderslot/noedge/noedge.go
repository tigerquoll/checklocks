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

// Package noedge declares classes and no order between them: a function value passed to a
// helper that calls it reports nothing, whatever is held, and neither does a class taken
// again through one.
package noedge

import "sync"

// +lockclass:NA
type A struct {
	mu sync.Mutex
}

// +checklocksignore +checklocksacquire:a.mu
func (a *A) Lock() { a.mu.Lock() }

// +checklocksignore +checklocksrelease:a.mu
func (a *A) Unlock() { a.mu.Unlock() }

// +lockclass:NB
type B struct {
	mu sync.Mutex
}

// +checklocksignore +checklocksacquire:b.mu
func (b *B) Lock() { b.mu.Lock() }

// +checklocksignore +checklocksrelease:b.mu
func (b *B) Unlock() { b.mu.Unlock() }

var (
	theA A
	theB B
)

func takeA() {
	theA.Lock()
	theA.Unlock()
}

func takeB() {
	theB.Lock()
	theB.Unlock()
}

func call(cb func()) { cb() }

func forward(cb func()) { call(cb) }

func (b *B) callLocked(cb func()) {
	b.Lock()
	cb()
	b.Unlock()
}

type box struct {
	cb func()
}

func (x *box) set(cb func()) { x.cb = cb }

func (x *box) fire(b *B) {
	b.Lock()
	x.cb()
	b.Unlock()
}

func rule1(b *B) {
	b.Lock()
	call(takeA)
	b.Unlock()
	b.callLocked(takeA)
}

func rule2(b *B) {
	b.Lock()
	forward(takeA)
	b.Unlock()
}

func rule3(x *box) {
	x.set(takeA)
}

func sameClass(a *A) {
	a.Lock()
	call(takeA)
	a.Unlock()
}
