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

// FuncHolder runs the funcs added to it, last first.
//
// +checklocksfuncs:make=MakeFuncHolder,add=Add,run=Clean,drop=Release
type FuncHolder struct {
	funcs []func()
}

func MakeFuncHolder(f func()) FuncHolder { return FuncHolder{funcs: []func(){f}} }

func (c *FuncHolder) Add(f func()) { c.funcs = append(c.funcs, f) }

func (c *FuncHolder) Clean() {
	for i := len(c.funcs) - 1; i >= 0; i-- {
		c.funcs[i]()
	}
	c.funcs = nil
}

func (c *FuncHolder) Release() func() {
	old := c.funcs
	c.funcs = nil
	return func() {
		for i := len(old) - 1; i >= 0; i-- {
			old[i]()
		}
	}
}

// HolderMu is the lock the run methods of FuncHolderNeeds and FuncHolderRel name.
var HolderMu sync.Mutex

// FuncHolderNeeds has a run method that needs HolderMu.
//
// +checklocksfuncs:add=Add,run=Clean
type FuncHolderNeeds struct {
	funcs []func()
}

func (c *FuncHolderNeeds) Add(f func()) { c.funcs = append(c.funcs, f) }

// +checklocks:HolderMu
func (c *FuncHolderNeeds) Clean() {
	for i := len(c.funcs) - 1; i >= 0; i-- {
		c.funcs[i]()
	}
	c.funcs = nil
}

// FuncHolderRel has a run method that releases HolderMu.
//
// +checklocksfuncs:add=Add,run=Clean
type FuncHolderRel struct {
	funcs []func()
}

func (c *FuncHolderRel) Add(f func()) { c.funcs = append(c.funcs, f) }

// +checklocksrelease:HolderMu
func (c *FuncHolderRel) Clean() {
	for i := len(c.funcs) - 1; i >= 0; i-- {
		c.funcs[i]()
	}
	HolderMu.Unlock()
}

// BadFuncHolder has a marker that is voided by its value receivers.
//
// +checklocksfuncs:add=Add,run=Clean
type BadFuncHolder struct{ funcs *[]func() } // +checklocksfail=value receiver

func (c BadFuncHolder) Add(f func()) {}
func (c BadFuncHolder) Clean()       {}

// +checklocksfuncs:add=Add,run=Clean,foo=Clean
type fhUnknownKey struct{} // +checklocksfail=unknown key

func (c *fhUnknownKey) Add(f func()) {}
func (c *fhUnknownKey) Clean()       {}

// +checklocksfuncs:add=Add,run=Cleen
type fhNoFunc struct{} // +checklocksfail=no function

func (c *fhNoFunc) Add(f func()) {}
func (c *fhNoFunc) Clean()       {}

// +checklocksfuncs:add=Add,run=Clean
type fhWrongSig struct{} // +checklocksfail=wrong signature

func (c *fhWrongSig) Add(n int) {}
func (c *fhWrongSig) Clean()    {}

// +checklocksfuncs:add,run=Clean
type fhNoEquals struct{} // +checklocksfail=has no function name

func (c *fhNoEquals) Add(f func()) {}
func (c *fhNoEquals) Clean()       {}

// +checklocksfuncs:add=,run=Clean
type fhEmptyName struct{} // +checklocksfail=has no function name

func (c *fhEmptyName) Add(f func()) {}
func (c *fhEmptyName) Clean()       {}

// +checklocksfuncs:add=Add,run=Clean,run=Add
type fhRepeatedKey struct{} // +checklocksfail="run" is used twice

func (c *fhRepeatedKey) Add(f func()) {}
func (c *fhRepeatedKey) Clean()       {}

// +checklocksfuncs:add=Add,run=Clean,drop=Clean
type fhRepeatedFunc struct{} // +checklocksfail=function "Clean" is used twice

func (c *fhRepeatedFunc) Add(f func()) {}
func (c *fhRepeatedFunc) Clean()       {}

// +checklocksfuncs:make=newFhMakePtr,add=Add,run=Clean
type fhMakePtr struct{} // +checklocksfail=wrong signature

func newFhMakePtr(f func()) *fhMakePtr { return nil }
func (c *fhMakePtr) Add(f func())      {}
func (c *fhMakePtr) Clean()            {}

// +checklocksfuncs:add=Add
type fhNoRun struct{} // +checklocksfail=required key

func (c *fhNoRun) Add(f func()) {}

// GetPtrGuarded returns the guarded object with its lock held, and the release of it.
//
// +checklocksacquire:c.Mu
// +checklocksunlockfunc:unlock
func GetPtrGuarded(ok bool) (c *PtrGuarded, unlock func()) {
	if !ok {
		return nil, nil
	}
	c = PtrGuard
	c.Mu.Lock()
	return c, c.Mu.Unlock
}
