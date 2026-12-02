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

// Package positionless holds code checklocks must not report without a source position:
// a function's recover block and the bound wrapper of a lock method value a declared
// function only returns.
package positionless

import "sync"

type D struct {
	mu    sync.Mutex
	other sync.Mutex
	rw    sync.RWMutex
}

func noop() {}

// +checklocksacquire:d.mu
func recoverAcquire(d *D) {
	defer noop()
	d.mu.Lock()
}

// +checklocksacquire:d.mu
// +checklocksacquire:d.other
func recoverAcquireTwo(d *D) {
	defer noop()
	d.mu.Lock()
	d.other.Lock()
}

// +checklocksacquireread:d.rw
func recoverAcquireRead(d *D) {
	defer noop()
	d.rw.RLock()
}

// +checklocksrelease:d.mu
func recoverRelease(d *D) {
	defer noop()
	d.mu.Unlock()
}

// +checklocksacquire:d.mu
func recoverNamed() (d *D) {
	defer noop()
	d.mu.Lock()
	return d
}

func boundUnlock(mu *sync.Mutex) func() {
	mu.Lock()
	return mu.Unlock // +checklocksfail=return with unexpected locks held
}

func boundPhi(mu *sync.RWMutex, c bool) func() { // +checklocksfail=incompatible return states
	f := mu.Unlock
	if c {
		mu.Lock()
	} else {
		mu.RLock()
		f = mu.RUnlock
	}
	return f // +checklocksfail={param:mu} exclusively)|{param:mu} non-exclusively)
}

func boundAny(mu *sync.Mutex) any {
	return any(mu.Lock)
}

func boundLocker(l sync.Locker) func() {
	return l.Unlock
}

func boundNamed(mu *sync.Mutex) (unlock func()) {
	mu.Lock()
	return mu.Unlock // +checklocksfail=return with unexpected locks held
}

type F func()

func boundConv(mu *sync.Mutex) F {
	mu.Lock()
	return F(mu.Unlock) // +checklocksfail=return with unexpected locks held
}

// --- a method value of a method with a +checklocksfresh parameter ---------------------------

type freshObj struct {
	mu sync.Mutex
	// +checklocks:mu
	n int
}

var publishedObj = &freshObj{}

type taker struct{ k int }

// +checklocksfresh:p
func (t *taker) takeFresh(p *freshObj) { p.n = 1 }

// +checklocksfresh:p
func (t *taker) takePublished(p *freshObj) { p.n = 1 }

// +checklocksfresh:p
func (t *taker) takeReturned(p *freshObj) { p.n = 1 }

func mvalueFresh(t *taker) {
	f := t.takeFresh
	f(&freshObj{})
}

func mvaluePublished(t *taker) {
	f := t.takePublished
	f(publishedObj) // +checklocksfail=takePublished requires an unpublished object for parameter 1
}

func mvalueReturned(t *taker) func(*freshObj) {
	return t.takeReturned // +checklocksfail=called where its arguments cannot be seen
}
