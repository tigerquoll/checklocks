// Copyright 2020 The gVisor Authors.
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

package checklocks

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

// runLockStringer is the entrypoint for the lockstringer analyzer.
func runLockStringer(pass *analysis.Pass) (any, error) {
	pass = withOwnerFacts(pass, Analyzer)
	// N.B. passContext is reused for its fact importers. The parts that
	// belong to the checklocks analysis are simply unused here.
	pc := &passContext{
		expectations: newExpectations(pass, lockStringerAnnotations, true /* reportInvalidPos */),
		pass:         pass,
	}
	pc.extractLineFailures()

	ignored := ignoredFunctions(pass)
	state := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
	for _, fn := range state.SrcFuncs {
		if !isLazyMethod(fn) {
			continue
		}
		if obj := fn.Object(); obj != nil {
			if _, ok := ignored[obj]; ok {
				continue
			}
		}
		pc.checkLazyMethod(fn)
	}

	pc.checkFailures()
	return nil, nil
}

// guardedFieldAccess returns the guarded field an instruction accesses, if the
// field belongs to structType.
//
// Only the receiver's own type is considered. A guarded field reached through
// some other object is a plain violation, which the checklocks analysis
// already reports, and the advice here would not apply to it.
func guardedFieldAccess(pc *passContext, inst ssa.Instruction, structType *types.Struct) (types.Object, token.Pos, bool) {
	var (
		x     ssa.Value
		index int
	)
	switch i := inst.(type) {
	case *ssa.Field:
		x, index = i.X, i.Field
	case *ssa.FieldAddr:
		x, index = i.X, i.Field
	default:
		return nil, token.NoPos, false
	}
	owner, ok := resolveStruct(x.Type())
	if !ok || owner != structType {
		return nil, token.NoPos, false
	}
	obj, ok := findField(x.Type(), index)
	if !ok {
		return nil, token.NoPos, false
	}
	var lgf lockGuardFacts
	pc.importLockGuardFacts(obj, &lgf)
	if len(lgf.GuardedBy) == 0 {
		return nil, token.NoPos, false
	}
	return obj, inst.(interface{ Pos() token.Pos }).Pos(), true
}
