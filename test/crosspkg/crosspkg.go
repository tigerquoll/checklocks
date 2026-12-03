// Copyright 2022 The gVisor Authors.
// Modifications copyright 2026 The checklocks Authors.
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

// Package crosspkg is a second package for testing.
package crosspkg

import (
	"sync"
)

var (
	// +checklocks:FooMu
	Foo   int
	FooMu sync.Mutex
)

// CallFoo requires that FooMu is not held.
//
// +checklocksexclude:FooMu
func CallFoo() {}

var (
	// barMu is deliberately not exported. Export data does not include
	// unexported package-level variables, so other packages import the
	// facts below but cannot resolve barMu itself. The guard is enforced
	// within this package only.
	barMu sync.Mutex

	// +checklocks:barMu
	Bar int
)

// BarSlot keeps a pointer in a field whose guard other packages cannot resolve.
type BarSlot struct {
	// +checklocks:barMu
	P *PtrGuarded
}

// CallBar requires that barMu is not held.
//
// +checklocksexclude:barMu
func CallBar() {}

func testUnexportedGlobalInvalid() {
	Bar = 1 // +checklocksfail
}

func testUnexportedGlobalExcludeInvalid() {
	barMu.Lock()
	CallBar() // +checklocksfail
	barMu.Unlock()
}

// PtrGuarded is used via a pointer-typed global below. This verifies that the
// dereference required for such a variable travels with the exported facts.
type PtrGuarded struct {
	Mu sync.Mutex
	// +checklocks:Mu
	Value int
}

var PtrGuard = &PtrGuarded{}

// CallPtrGuard requires that PtrGuard.Mu is not held.
//
// +checklocksexclude:PtrGuard.Mu
func CallPtrGuard() {}

// AccessorGuarded is reached through the accessor below, to verify that the
// accessor fact travels across packages.
type AccessorGuarded struct {
	Mu sync.Mutex
	// +checklocks:Mu
	Value int
}

var AccessorGlobal = &AccessorGuarded{}

// GetAccessorGlobal does nothing but return the package-level variable.
func GetAccessorGlobal() *AccessorGuarded { return AccessorGlobal }

// CallAccessorExcluded requires that AccessorGlobal.Mu is not held.
//
// +checklocksexclude:AccessorGlobal.Mu
func CallAccessorExcluded() {}

// GenericGuard is a generic type with a guarded field. This is used to verify
// that facts exported by this package are correctly imported when another
// package instantiates GenericGuard[T].
type GenericGuard[T any] struct {
	Mu sync.Mutex
	// +checklocks:Mu
	Value T
}

type AliasInner struct {
	Mu *sync.Mutex
}

// +checklocksalias:In.Mu=Mu
type AliasPair struct {
	Mu sync.Mutex
	In AliasInner

	// +checklocks:Mu
	V int
}

// +checklocks:o.Mu
// +checklocks:o.In.Mu
func AliasedReq(o *AliasPair) { // +checklocksfail=annotation o.In.Mu specified more than once, already required
	o.V = 1
}

// CrossBox has a guarded field and an unannotated constructor.
type CrossBox struct {
	Mu sync.Mutex
	// +checklocks:Mu
	V int
}

func NewCrossBox() *CrossBox { return &CrossBox{} }

// RelockGuarded has a method that unlocks and relocks its own lock.
type RelockGuarded struct {
	Mu sync.RWMutex
}

func (r *RelockGuarded) Relock() {
	r.Mu.Unlock() // +checklocksfail=already unlocked +lockgapfail=taken again
	r.Mu.Lock()
} // +checklocksfail=return with unexpected locks held
