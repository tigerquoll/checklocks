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

package lockorder

import "sync"

// A tested TryLock through a slot holds each lock the slot may name, whichever the walk meets first.

func tlSink(p **sync.Mutex) {}

// +checklocksignore
func tlSlotF(l, l2 *Context, h *Partition, c bool) {
	m := &l.mu
	if c {
		m = &h.mu
	}
	tlSink(&m)
	if m.TryLock() {
		l2.mu.Lock() // +lockorderfail=acquiring Context (via (*Mutex).Lock) while holding Partition|two locks of one class must not nest
		l2.mu.Unlock()
	}
}

// +checklocksignore
func tlSlotG(l, l2 *Context, h *Partition, c bool) {
	m := &h.mu
	if c {
		m = &l.mu
	}
	tlSink(&m)
	if m.TryLock() {
		l2.mu.Lock() // +lockorderfail=acquiring Context (via (*Mutex).Lock) while holding Partition|two locks of one class must not nest
		l2.mu.Unlock()
	}
}
