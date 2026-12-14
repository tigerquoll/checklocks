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
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// accessRoot visits the base of a field access whose guards or aliases resolve through it.
func (pc *passContext) accessRoot(base ssa.Value, field int, visit func(ssa.Value)) {
	if obj, ok := findField(base.Type(), field); ok {
		var lgf lockGuardFacts
		pc.importLockGuardFacts(obj, &lgf)
		if len(lgf.GuardedBy) != 0 {
			visit(base)
		}
	}
	if pc.hasAliasFacts(base) {
		visit(base)
	}
}

// callRoots visits the operands of a call, go or defer whose checking resolves them.
func (pc *passContext) callRoots(call ssa.CallInstruction, visit, load func(ssa.Value), sub func(*ssa.Function) *slotInfo) {
	common := call.Common()
	args := common.Args
	aliasArgs := func() {
		for _, arg := range args {
			if pc.hasAliasFacts(arg) {
				visit(arg)
			}
		}
	}
	pc.holderArgRoots(call, visit, load, sub)
	for _, arg := range args {
		mc, ok := arg.(*ssa.MakeClosure)
		if !ok {
			continue
		}
		clfn := mc.Fn.(*ssa.Function)
		if !isRangeBody(clfn) {
			continue
		}
		for i, fv := range clfn.FreeVars {
			if sub(clfn).loaded[fv] || pc.hasAliasFacts(fv) {
				load(mc.Bindings[i])
				visit(mc.Bindings[i])
			}
		}
	}
	var tf *types.Func
	if common.Method != nil {
		tf = common.Method
		args = append([]ssa.Value{common.Value}, args...)
	} else {
		switch fn := common.Value.(type) {
		case *ssa.Function:
			if fn.Object() == nil {
				visitParamArgs(sub(fn), fn, args, visit)
				aliasArgs()
				if _, isGo := call.(*ssa.Go); isGo {
					if annotated, ok := pc.closureFactsFor(fn.Syntax()); ok {
						visitGuardArgs(annotated, args, visit)
					}
				}
				return
			}
			var ok bool
			if tf, ok = fn.Object().(*types.Func); !ok {
				return
			}
		case *ssa.MakeClosure:
			clfn := fn.Fn.(*ssa.Function)
			for i, fv := range clfn.FreeVars {
				if sub(clfn).loaded[fv] || pc.hasAliasFacts(fv) {
					load(fn.Bindings[i])
					visit(fn.Bindings[i])
				}
			}
			visitParamArgs(sub(clfn), clfn, args, visit)
			aliasArgs()
			if _, isGo := call.(*ssa.Go); isGo {
				if annotated, ok := pc.closureFactsFor(clfn.Syntax()); ok {
					visitGuardArgs(annotated, args, visit)
				}
			}
			return
		case *ssa.Phi:
			pc.phiRoots(call, fn, args, visit, load, sub, aliasArgs)
			return
		case *ssa.UnOp:
			pc.cellRoots(call, fn, args, visit, load, sub, aliasArgs)
			return
		default:
			return
		}
	}

	var lff lockFunctionFacts
	pc.importLockFunctionFacts(tf, &lff)
	if _, _, recv, ok := lockCallSite(pc.pass, common); ok {
		visit(recv)
	}
	visitGuardArgs(&lff, args, visit)
	aliasArgs()
}
