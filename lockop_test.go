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

package checklocks

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

var probeMethods = []string{
	"Lock", "RLock", "NestedLock", "Unlock", "RUnlock", "NestedUnlock", "DowngradeLock", "TryLock", "Close",
}

type probeRecv struct {
	typ     string
	methods []string
}

var probeRecvs = []probeRecv{
	{"*sync.Mutex", []string{"Lock", "Unlock", "TryLock"}},
	{"*sync.RWMutex", []string{"Lock", "RLock", "Unlock", "RUnlock", "TryLock"}},
	{"sync.Locker", []string{"Lock", "Unlock"}},
	{"*Guard", probeMethods},
	{"GuardIface", probeMethods},
	{"*Plain", probeMethods},
	{"*G[*sync.Mutex]", probeMethods},
	{"*G[int]", probeMethods},
}

// probeCall is one call in the probe package: its key is the callee and the call shape.
type probeCall struct {
	key    string
	common *ssa.CallCommon
}

// buildProbe returns a pass declaring Guard and GuardIface lock primitives, and one call per grid row.
func buildProbe(t *testing.T) (*analysis.Pass, []probeCall) {
	t.Helper()
	var src strings.Builder
	src.WriteString("package probe\n\nimport \"sync\"\n\n")
	src.WriteString("type Guard struct{}\ntype Plain struct{}\ntype G[L any] struct{ l L }\n")
	src.WriteString("type GuardIface interface {\n")
	for _, m := range probeMethods {
		fmt.Fprintf(&src, "\t%s()\n", m)
	}
	src.WriteString("}\n")
	for _, m := range probeMethods {
		fmt.Fprintf(&src, "func (*Guard) %s() {}\nfunc (*Plain) %s() {}\nfunc (*G[L]) %s() {}\n", m, m, m)
	}
	var keys []string
	for _, r := range probeRecvs {
		shape := "static"
		if r.typ == "sync.Locker" || r.typ == "GuardIface" {
			shape = "interface"
		}
		for _, m := range r.methods {
			fmt.Fprintf(&src, "func d%d(r %s) { r.%s() }\n", len(keys), r.typ, m)
			keys = append(keys, fmt.Sprintf("%s.%s/%s", r.typ, m, shape))
			fmt.Fprintf(&src, "func d%d(r %s) { f := r.%s; f() }\n", len(keys), r.typ, m)
			keys = append(keys, fmt.Sprintf("%s.%s/value", r.typ, m))
		}
	}

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "probe/x.go", src.String(), 0)
	if err != nil {
		t.Fatalf("parsing probe: %v", err)
	}
	pkg, _, err := ssautil.BuildPackage(&types.Config{Importer: importer.Default()}, fset,
		types.NewPackage("probe", "probe"), []*ast.File{f}, ssa.BuilderMode(0))
	if err != nil {
		t.Fatalf("building probe: %v", err)
	}

	guard := pkg.Pkg.Scope().Lookup("Guard")
	guardIface := pkg.Pkg.Scope().Lookup("GuardIface")
	pass := &analysis.Pass{ImportObjectFact: func(o types.Object, fact analysis.Fact) bool {
		_, ok := fact.(*lockPrimitiveFacts)
		return ok && (o == guard || o == guardIface)
	}}

	var calls []probeCall
	for i, key := range keys {
		fn := pkg.Func(fmt.Sprintf("d%d", i))
		for _, b := range fn.Blocks {
			for _, inst := range b.Instrs {
				if ci, ok := inst.(ssa.CallInstruction); ok {
					calls = append(calls, probeCall{key: key, common: ci.Common()})
				}
			}
		}
	}
	if len(calls) != len(keys) {
		t.Fatalf("probe has %d calls for %d drivers", len(calls), len(keys))
	}
	return pass, calls
}

// A method value is called through a closure, which carries no callee, so those rows are false.
func TestIsLockAcquireTable(t *testing.T) {
	want := map[string]bool{
		"*sync.Mutex.Lock/static":              true,
		"*sync.Mutex.Lock/value":               false,
		"*sync.Mutex.Unlock/static":            false,
		"*sync.Mutex.Unlock/value":             false,
		"*sync.Mutex.TryLock/static":           false,
		"*sync.Mutex.TryLock/value":            false,
		"*sync.RWMutex.Lock/static":            true,
		"*sync.RWMutex.Lock/value":             false,
		"*sync.RWMutex.RLock/static":           true,
		"*sync.RWMutex.RLock/value":            false,
		"*sync.RWMutex.Unlock/static":          false,
		"*sync.RWMutex.Unlock/value":           false,
		"*sync.RWMutex.RUnlock/static":         false,
		"*sync.RWMutex.RUnlock/value":          false,
		"*sync.RWMutex.TryLock/static":         false,
		"*sync.RWMutex.TryLock/value":          false,
		"sync.Locker.Lock/interface":           true,
		"sync.Locker.Lock/value":               false,
		"sync.Locker.Unlock/interface":         false,
		"sync.Locker.Unlock/value":             false,
		"*Guard.Lock/static":                   true,
		"*Guard.Lock/value":                    false,
		"*Guard.RLock/static":                  true,
		"*Guard.RLock/value":                   false,
		"*Guard.NestedLock/static":             true,
		"*Guard.NestedLock/value":              false,
		"*Guard.Unlock/static":                 false,
		"*Guard.Unlock/value":                  false,
		"*Guard.RUnlock/static":                false,
		"*Guard.RUnlock/value":                 false,
		"*Guard.NestedUnlock/static":           false,
		"*Guard.NestedUnlock/value":            false,
		"*Guard.DowngradeLock/static":          false,
		"*Guard.DowngradeLock/value":           false,
		"*Guard.TryLock/static":                false,
		"*Guard.TryLock/value":                 false,
		"*Guard.Close/static":                  false,
		"*Guard.Close/value":                   false,
		"GuardIface.Lock/interface":            true,
		"GuardIface.Lock/value":                false,
		"GuardIface.RLock/interface":           true,
		"GuardIface.RLock/value":               false,
		"GuardIface.NestedLock/interface":      true,
		"GuardIface.NestedLock/value":          false,
		"GuardIface.Unlock/interface":          false,
		"GuardIface.Unlock/value":              false,
		"GuardIface.RUnlock/interface":         false,
		"GuardIface.RUnlock/value":             false,
		"GuardIface.NestedUnlock/interface":    false,
		"GuardIface.NestedUnlock/value":        false,
		"GuardIface.DowngradeLock/interface":   false,
		"GuardIface.DowngradeLock/value":       false,
		"GuardIface.TryLock/interface":         false,
		"GuardIface.TryLock/value":             false,
		"GuardIface.Close/interface":           false,
		"GuardIface.Close/value":               false,
		"*Plain.Lock/static":                   false,
		"*Plain.Lock/value":                    false,
		"*Plain.RLock/static":                  false,
		"*Plain.RLock/value":                   false,
		"*Plain.NestedLock/static":             false,
		"*Plain.NestedLock/value":              false,
		"*Plain.Unlock/static":                 false,
		"*Plain.Unlock/value":                  false,
		"*Plain.RUnlock/static":                false,
		"*Plain.RUnlock/value":                 false,
		"*Plain.NestedUnlock/static":           false,
		"*Plain.NestedUnlock/value":            false,
		"*Plain.DowngradeLock/static":          false,
		"*Plain.DowngradeLock/value":           false,
		"*Plain.TryLock/static":                false,
		"*Plain.TryLock/value":                 false,
		"*Plain.Close/static":                  false,
		"*Plain.Close/value":                   false,
		"*G[*sync.Mutex].Lock/static":          false,
		"*G[*sync.Mutex].Lock/value":           false,
		"*G[*sync.Mutex].RLock/static":         false,
		"*G[*sync.Mutex].RLock/value":          false,
		"*G[*sync.Mutex].NestedLock/static":    false,
		"*G[*sync.Mutex].NestedLock/value":     false,
		"*G[*sync.Mutex].Unlock/static":        false,
		"*G[*sync.Mutex].Unlock/value":         false,
		"*G[*sync.Mutex].RUnlock/static":       false,
		"*G[*sync.Mutex].RUnlock/value":        false,
		"*G[*sync.Mutex].NestedUnlock/static":  false,
		"*G[*sync.Mutex].NestedUnlock/value":   false,
		"*G[*sync.Mutex].DowngradeLock/static": false,
		"*G[*sync.Mutex].DowngradeLock/value":  false,
		"*G[*sync.Mutex].TryLock/static":       false,
		"*G[*sync.Mutex].TryLock/value":        false,
		"*G[*sync.Mutex].Close/static":         false,
		"*G[*sync.Mutex].Close/value":          false,
		"*G[int].Lock/static":                  false,
		"*G[int].Lock/value":                   false,
		"*G[int].RLock/static":                 false,
		"*G[int].RLock/value":                  false,
		"*G[int].NestedLock/static":            false,
		"*G[int].NestedLock/value":             false,
		"*G[int].Unlock/static":                false,
		"*G[int].Unlock/value":                 false,
		"*G[int].RUnlock/static":               false,
		"*G[int].RUnlock/value":                false,
		"*G[int].NestedUnlock/static":          false,
		"*G[int].NestedUnlock/value":           false,
		"*G[int].DowngradeLock/static":         false,
		"*G[int].DowngradeLock/value":          false,
		"*G[int].TryLock/static":               false,
		"*G[int].TryLock/value":                false,
		"*G[int].Close/static":                 false,
		"*G[int].Close/value":                  false,
	}
	pass, calls := buildProbe(t)
	if len(calls) != len(want) {
		t.Fatalf("probe has %d calls, table has %d rows", len(calls), len(want))
	}
	for _, c := range calls {
		w, ok := want[c.key]
		if !ok {
			t.Errorf("%s: no row in the table", c.key)
			continue
		}
		if got := isLockAcquire(pass, c.common); got != w {
			t.Errorf("%s: isLockAcquire = %v, want %v", c.key, got, w)
		}
	}
}

func TestLockCallSiteTable(t *testing.T) {
	const src = `package probe

import "sync"

type Guard struct{}

func (*Guard) DowngradeLock() {}

type G[L any] struct{ l L }

func (*G[L]) Lock() {}

type E struct{ sync.Mutex }

type W struct{ sync.RWMutex }

func (*W) DowngradeLock() {}

func typeParam[L sync.Locker](l L)  { l.Lock() }
func methodExpr(l sync.Locker)      { sync.Locker.Lock(l) }
func promoted(e *E)                 { e.Lock() }
func downgradeDeclared(g *Guard)    { g.DowngradeLock() }
func generic(g *G[*sync.Mutex])     { g.Lock() }
func downgradeUndeclared(w *W)      { w.DowngradeLock() }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "probe/x.go", src, 0)
	if err != nil {
		t.Fatalf("parsing probe: %v", err)
	}
	pkg, _, err := ssautil.BuildPackage(&types.Config{Importer: importer.Default()}, fset,
		types.NewPackage("probe", "probe"), []*ast.File{f}, ssa.BuilderMode(0))
	if err != nil {
		t.Fatalf("building probe: %v", err)
	}
	guard := pkg.Pkg.Scope().Lookup("Guard")
	pass := &analysis.Pass{ImportObjectFact: func(o types.Object, fact analysis.Fact) bool {
		_, ok := fact.(*lockPrimitiveFacts)
		return ok && o == guard
	}}

	want := []struct {
		driver string
		name   string
		op     lockOp
		ok     bool
	}{
		{"typeParam", "(sync.Locker).Lock", opAcquire, true},
		{"methodExpr", "(sync.Locker).Lock", opAcquire, true},
		{"promoted", "(*sync.Mutex).Lock", opAcquire, true},
		{"downgradeDeclared", "(*probe.Guard).DowngradeLock", opDowngrade, true},
		{"generic", "(*probe.G[*sync.Mutex]).Lock", opNone, false},
		{"downgradeUndeclared", "(*probe.W).DowngradeLock", opNone, false},
	}
	for _, w := range want {
		var common *ssa.CallCommon
		for _, b := range pkg.Func(w.driver).Blocks {
			for _, inst := range b.Instrs {
				if ci, ok := inst.(ssa.CallInstruction); ok {
					common = ci.Common()
				}
			}
		}
		if common == nil {
			t.Errorf("%s: no call", w.driver)
			continue
		}
		fn, op, recv, ok := lockCallSite(pass, common)
		if fn == nil {
			t.Errorf("%s: no callee", w.driver)
			continue
		}
		if fn.FullName() != w.name || op != w.op || ok != w.ok {
			t.Errorf("%s: got %s, %v, %v; want %s, %v, %v", w.driver, fn.FullName(), op, ok, w.name, w.op, w.ok)
		}
		if ok && recv == nil {
			t.Errorf("%s: ok with no receiver", w.driver)
		}
	}
}

func TestIsLockType(t *testing.T) {
	const src = `package p

import (
	"context"
	"sync"
)

type fooMutex struct{}
type gMutex[T any] struct{ v T }
type declared struct{}

type shMutex struct{}

func (*shMutex) Lock()        {}
func (*shMutex) Unlock() bool { return true }

type xMutex struct{}

func (*xMutex) Lock(context.Context) error   { return nil }
func (*xMutex) Unlock(context.Context) error { return nil }

type yMutex interface {
	Lock(context.Context) error
	Unlock(context.Context) error
}

type CtxMutex struct{}

func (*CtxMutex) Lock(context.Context) error { return nil }
func (*CtxMutex) Unlock()                    {}

type CheckedMutex struct{}

func (*CheckedMutex) Lock()         {}
func (*CheckedMutex) Unlock() error { return nil }

type zMutex interface {
	Lock()
	Unlock() error
}

type dbMutex struct{}

func (*dbMutex) Lock()           {}
func (*dbMutex) Unlock()         {}
func (*dbMutex) RLock() error    { return nil }
func (*dbMutex) RUnlock() error  { return nil }

type crossMutex struct{}

func (*crossMutex) Lock() error   { return nil }
func (*crossMutex) Unlock()       {}
func (*crossMutex) RLock()        {}
func (*crossMutex) RUnlock() error { return nil }

type mirrorMutex struct{}

func (*mirrorMutex) Lock() error   { return nil }
func (*mirrorMutex) Unlock() error { return nil }
func (*mirrorMutex) RLock()        {}
func (*mirrorMutex) RUnlock()      {}

type dbIfaceMutex interface {
	Lock()
	Unlock()
	RLock() error
	RUnlock() error
}

type nestMutex struct{}

func (*nestMutex) NestedLock() error   { return nil }
func (*nestMutex) NestedUnlock() error { return nil }

type ctxTryMutex struct{}

func (*ctxTryMutex) Lock()                          {}
func (*ctxTryMutex) TryLock(context.Context) error { return nil }
func (*ctxTryMutex) Unlock() error                  { return nil }

type tMutex interface {
	Lock()
	TryLock(context.Context) error
	Unlock() error
}

var (
	vSync    sync.Mutex
	vRW      *sync.RWMutex
	vLocker  sync.Locker
	vFoo     *fooMutex
	vG       gMutex[*sync.Mutex]
	vSh      shMutex
	vDecl    declared
	vX       *xMutex
	vY       yMutex
	vCtx     *CtxMutex
	vChecked *CheckedMutex
	vZ       zMutex
	vT       tMutex
	vDB      *dbMutex
	vCross   *crossMutex
	vMirror  *mirrorMutex
	vDBI     dbIfaceMutex
	vNest    *nestMutex
	vCtxTry  *ctxTryMutex
	vUnnamed struct{}
)
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := (&types.Config{Importer: importer.Default()}).Check("p", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"vSync": true, "vRW": true, "vLocker": true, "vFoo": true, "vG": true, "vSh": true,
		"vDecl": false, "vX": false, "vY": false, "vCtx": true, "vUnnamed": false,
		"vChecked": true, "vZ": true, "vT": true,
		"vDB": true, "vCross": true, "vMirror": true, "vDBI": true, "vNest": false, "vCtxTry": true,
	}
	for name, w := range want {
		if got := isLockType(pkg.Scope().Lookup(name).Type()); got != w {
			t.Errorf("isLockType(%s) = %v, want %v", name, got, w)
		}
	}
}
