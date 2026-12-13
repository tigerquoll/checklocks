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

// Package dep is the other package of the lockhiercall corpus: it declares a hierarchical
// class and the functions whose parent locking the importing package calls.
//
// +lockhierarchical:DQ
package dep

import "sync"

// +lockclass:DQ
type T struct {
	mu sync.Mutex

	// +lockhierarchyedge
	Parent *T
}

// +checklocksignore +checklocksacquire:t.mu
func (t *T) Lock() { t.mu.Lock() }

// +checklocksignore +checklocksrelease:t.mu
func (t *T) Unlock() { t.mu.Unlock() }

// RemoveChild locks its receiver.
func (t *T) RemoveChild() {
	t.Lock()
	t.Unlock()
}

// LockUp locks its receiver's parent.
func (t *T) LockUp() {
	t.Parent.Lock()
	t.Parent.Unlock()
}

// LockParentOf locks the parent of its argument.
func LockParentOf(t *T) {
	t.Parent.Lock()
	t.Parent.Unlock()
}
