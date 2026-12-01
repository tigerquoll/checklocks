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

type canonStruct struct {
	mu  sync.Mutex
	mu2 sync.Mutex
}

// Three return states are one finding, and the two reported are the first two in order.
func canonThreeReturnStates(t *canonStruct, x int) { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: &({param:t}.mu2) exclusively)
	switch x {
	case 0:
		t.mu.Lock()
		return // +checklocksfail=return with unexpected locks held
	case 1:
		t.mu2.Lock()
		return // +checklocksfail=return with unexpected locks held
	}
}

// A literal is a walk of its own, so its return states are not its caller's.
func canonClosureIsItsOwnRoot(t *canonStruct, x int) {
	inner := func() { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: &({param:t}.mu2) exclusively)
		switch x {
		case 0:
			t.mu.Lock()
			return // +checklocksfail=return with unexpected locks held
		case 1:
			t.mu2.Lock()
			return // +checklocksfail=return with unexpected locks held
		}
	}
	inner()
}

// A force on the function line suppresses the finding, as it does for one pair.
func canonForcedReturnStates(t *canonStruct, x int) { // +checklocksforce
	switch x {
	case 0:
		t.mu.Lock()
		return // +checklocksfail=return with unexpected locks held
	case 1:
		t.mu2.Lock()
		return // +checklocksfail=return with unexpected locks held
	}
}

// An ignored function reports nothing, including this.
//
// +checklocksignore
func canonIgnoredReturnStates(t *canonStruct, x int) {
	switch x {
	case 0:
		t.mu.Lock()
		return
	case 1:
		t.mu2.Lock()
		return
	}
}

type canonHint struct {
	mu    sync.Mutex
	value int // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
}

// Two instances of one lock field are held, and the hint is a share of the accesses.
func canonTwoInstancesHeld(a, b *canonHint) {
	a.mu.Lock()
	b.mu.Lock()
	a.value = 1
	b.mu.Unlock()
	a.mu.Unlock()
}

type canonPubField struct {
	mu    sync.Mutex
	value int // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
}

var canonPubSink *canonPubField

func canonPubFieldLocked(p *canonPubField) {
	p.mu.Lock()
	p.value = 1
	p.mu.Unlock()
}

// A local object's unlocked write after it is published leaves the hint as it was.
func canonPubFieldLocal() {
	p := &canonPubField{}
	canonPubSink = p
	p.value = 2
}

type canonPubElem struct {
	mu    sync.Mutex
	value int // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
}

type canonPubArr struct {
	arr [2]canonPubElem
}

var canonPubArrSink *canonPubArr

func canonPubElemLocked(e *canonPubElem) {
	e.mu.Lock()
	e.value = 1
	e.mu.Unlock()
}

// The same through an element of an array held in the object.
func canonPubArrLocal() {
	a := &canonPubArr{}
	canonPubArrSink = a
	a.arr[0].value = 2
}

type canonTPElem struct {
	mu    sync.Mutex
	value int // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
}

func canonTPLocked(e *canonTPElem) {
	e.mu.Lock()
	e.value = 1
	e.mu.Unlock()
}

// The only unlocked access is an element of a local array reached through a type parameter.
func canonTPLocal[P ~*[2]canonTPElem]() {
	var a [2]canonTPElem
	p := P(&a)
	p[0].value = 2
}

func canonTPUse() { canonTPLocal[*[2]canonTPElem]() }
