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

// Package dep is the other package of the lockorderslot corpus: its helper holds a class of
// its own while it calls the function it is given.
package dep

import "sync"

// +lockclass:DepHold
type Holder struct {
	mu sync.Mutex
}

// +checklocksignore +checklocksacquire:h.mu
func (h *Holder) Lock() { h.mu.Lock() }

// +checklocksignore +checklocksrelease:h.mu
func (h *Holder) Unlock() { h.mu.Unlock() }

// CallLocked calls cb with the holder's lock held.
func (h *Holder) CallLocked(cb func()) {
	h.Lock()
	cb()
	h.Unlock()
}
