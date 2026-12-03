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
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// Every instruction the derivation counts for a field is a touch of that field in the flag table.
func TestFlagTouchesCoverDerivation(t *testing.T) {
	files, err := filepath.Glob("test/synthexclude/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no corpus files: %v", err)
	}
	fset := token.NewFileSet()
	var parsed []*ast.File
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		parsed = append(parsed, f)
	}
	pkg, _, err := ssautil.BuildPackage(&types.Config{Importer: importer.Default()}, fset,
		types.NewPackage("synthexclude", parsed[0].Name.Name), parsed, ssa.BuilderMode(0))
	if err != nil {
		t.Fatalf("building the corpus: %v", err)
	}
	pass := &analysis.Pass{
		Fset:             fset,
		Pkg:              pkg.Pkg,
		ImportObjectFact: func(types.Object, analysis.Fact) bool { return false },
	}
	pc := &passContext{pass: pass}

	var fns []*ssa.Function
	for fn := range ssautil.AllFunctions(pkg.Prog) {
		if fn.Pkg == pkg && fn.Parent() == nil && fn.Synthetic == "" && receiverStruct(fn) != nil {
			fns = append(fns, fn)
		}
	}
	rs := newResolver()
	found := pc.selfLockFixpoint(rs, fns, false, nil)
	ft := newFlagTable(pc, fns)

	checked := 0
	var walk func(fn, body *ssa.Function, recv *ssa.Parameter, st *types.Struct, captured map[*ssa.FreeVar]ssa.Value)
	walk = func(fn, body *ssa.Function, recv *ssa.Parameter, st *types.Struct, captured map[*ssa.FreeVar]ssa.Value) {
		for _, block := range body.Blocks {
			for _, inst := range block.Instrs {
				call, ok := inst.(ssa.CallInstruction)
				if !ok {
					continue
				}
				field, touched, edge := ft.scanInst(inst, recv)
				common := call.Common()
				if isLockAcquire(pc.pass, common) {
					counted := make(map[int]selfLock)
					pc.noteDirectSelfLock(rs, call, recv, st, captured, counted)
					for f := range counted {
						checked++
						if !touched || (field != f && field != flagAny) {
							t.Errorf("%s: %s counts field %d but the table records %d (%v)", fn, inst, f, field, touched)
						}
					}
					continue
				}
				callee := common.StaticCallee()
				if callee == nil || callee == fn || !callsOwnMethod(rs, call, recv, captured) {
					continue
				}
				for f := range found[callee] {
					checked++
					if !touched || field != flagAny {
						if edge == nil || edge.callee != originOf(callee) || !ft.touches(edge.callee, f) {
							t.Errorf("%s: %s counts field %d of %s but the table records no touch", fn, inst, f, callee)
						}
					}
				}
			}
		}
		for _, anon := range body.AnonFuncs {
			if captures, _, _ := closureCaptures(body, anon, captured); captures != nil {
				walk(fn, anon, recv, st, captures)
			}
		}
	}
	for _, fn := range fns {
		recv := receiverStruct(fn)
		st, ok := resolveStruct(recv.Type())
		if !ok || len(fn.Blocks) == 0 {
			continue
		}
		walk(fn, fn, recv, st, nil)
	}
	if checked < 20 {
		t.Errorf("only %d counted instructions checked", checked)
	}
}
