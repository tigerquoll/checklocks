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
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// callcheck is the refuse-by-default call check shared by the rules that remove a report: an
// annotated function is taken at its word, a lock-free function of the package takes no lock,
// and any other call or function value may take any lock. A rule moves onto it when a task touches it.

// annotated reports whether the facts say which locks the function holds on entry or exit;
// only annotations set those.
func (lff *lockFunctionFacts) annotated() bool {
	return len(lff.HeldOnEntry) > 0 || len(lff.HeldOnExit) > 0
}

// lockFree reports whether fn, a function of pkg, takes no lock: each call in its body is a
// builtin, a lock release, an annotated call that acquires nothing, or a call of such a function.
func (pc *passContext) lockFree(fn *ssa.Function, pkg *ssa.Package, free map[*ssa.Function]bool) bool {
	if f, ok := free[fn]; ok {
		return f
	}
	free[fn] = false // a cycle proves nothing
	if fn.Pkg != pkg || fn.Blocks == nil {
		return false
	}
	if obj, ok := fn.Object().(*types.Func); ok && declaredLockMethod(pc.pass, obj) {
		return false // a declared lock's own method may take it without a call
	}
	for _, b := range fn.Blocks {
		for _, inst := range b.Instrs {
			if pc.writesLock(inst) {
				return false
			}
			ci, ok := inst.(ssa.CallInstruction)
			if !ok {
				continue
			}
			common := ci.Common()
			if _, ok := common.Value.(*ssa.Builtin); ok {
				continue
			}
			if _, op, _, ok := lockCallSite(pc.pass, common); ok {
				if op == opAcquire {
					return false
				}
				continue
			}
			callee := common.StaticCallee()
			if common.Method != nil || callee == nil || callee.Parent() != nil || hasFuncArg(common) {
				return false
			}
			obj, ok := callee.Object().(*types.Func)
			if !ok {
				return false
			}
			var clff lockFunctionFacts
			pc.importLockFunctionFacts(obj, &clff)
			if clff.Ignore || clff.annotated() && len(clff.acquireSet()) > 0 {
				return false
			}
			if !clff.annotated() && !pc.lockFree(callee, pkg, free) {
				return false
			}
		}
	}
	free[fn] = true
	return true
}

// hasFuncArg reports whether a call passes a function value, directly or through a pointer,
// slice, array, map or channel, or a value of a type parameter.
func hasFuncArg(common *ssa.CallCommon) bool {
	for _, v := range common.Args {
		if carriesFunc(v.Type(), map[types.Type]bool{}) {
			return true
		}
	}
	return false
}

// carriesFunc reports whether a value of type t may be, or reach through elements, a function;
// a type parameter counts whatever its constraint.
func carriesFunc(t types.Type, seen map[types.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.(type) {
	case *types.TypeParam:
		return true
	case *types.Named, *types.Alias:
		return carriesFunc(u.Underlying(), seen)
	case *types.Signature:
		return true
	case *types.Pointer:
		return carriesFunc(u.Elem(), seen)
	case *types.Slice:
		return carriesFunc(u.Elem(), seen)
	case *types.Array:
		return carriesFunc(u.Elem(), seen)
	case *types.Chan:
		return carriesFunc(u.Elem(), seen)
	case *types.Map:
		return carriesFunc(u.Key(), seen) || carriesFunc(u.Elem(), seen)
	}
	return false
}

// tryWrapEffect returns the lock keys a call in a candidate wrapper may take and release, or
// all when it may take any lock.
func (pc *passContext) tryWrapEffect(ci ssa.CallInstruction, common *ssa.CallCommon, ls *lockState, pathOf func(resolvedValue) lockPath, free map[*ssa.Function]bool) (gain, lose []lockPath, all bool) {
	if _, op, recv, ok := lockCallSite(pc.pass, common); ok {
		p := pathOf(makeResolvedValue(recv, nil))
		switch op {
		case opAcquire:
			return []lockPath{p}, nil, false
		case opRelease:
			return nil, []lockPath{p}, false
		}
		return nil, nil, false
	}
	if recv, ok := tryLockRecv(pc, common); ok && tryLockShape(common) {
		return []lockPath{pathOf(makeResolvedValue(recv, nil))}, nil, false
	}
	if _, ok := common.Value.(*ssa.Builtin); ok {
		return nil, nil, false
	}
	if _, ok := common.Value.(*ssa.MakeClosure); ok {
		return nil, nil, true // a literal, or a method value boundCall did not bind
	}
	// Only an annotated callee or a lock-free function of the package is known; any other call,
	// and any callee given a function to run, may take any lock.
	callee := common.StaticCallee()
	if common.Method != nil || callee == nil || callee.Parent() != nil {
		return nil, nil, true
	}
	obj, ok := callee.Object().(*types.Func)
	if !ok {
		return nil, nil, true
	}
	if fv := callee.Prog.FuncValue(obj); fv == nil || callee != fv && callee.Origin() != fv {
		return nil, nil, true // a thunk or wrapper: its annotation may name another receiver
	}
	var clff lockFunctionFacts
	pc.importLockFunctionFacts(obj, &clff)
	if clff.Ignore || hasFuncArg(common) {
		return nil, nil, true
	}
	if !clff.annotated() {
		return nil, nil, !pc.lockFree(callee, ci.Parent().Pkg, free)
	}
	var result ssa.Value
	if c, ok := ci.(*ssa.Call); ok {
		result = c
	}
	resolve := func(fg functionGuardInfo) resolvedValue {
		return fg.Resolver.resolveCall(pc, ls, common.Args, result)
	}
	for _, g := range resolveGuards(ls, clff.HeldOnExit, clff.HeldOnEntry, resolve) {
		if !g.rv.valid() {
			return nil, nil, true
		}
		gain = append(gain, pathOf(g.rv))
	}
	for _, g := range resolveGuards(ls, clff.HeldOnEntry, clff.HeldOnExit, resolve) {
		if g.rv.valid() {
			lose = append(lose, pathOf(g.rv))
		}
	}
	return gain, lose, false
}

// writesLock reports whether inst, other than a call, uses a lock, a pointer to one, or a
// value holding one: such code may take a lock without a call.
func (pc *passContext) writesLock(inst ssa.Instruction) bool {
	if _, ok := inst.(ssa.CallInstruction); ok {
		return false
	}
	for _, op := range inst.Operands(nil) {
		if *op != nil && pc.holdsLock((*op).Type(), true) {
			return true
		}
	}
	return false
}

// holdsLock reports whether t is a lock type, a pointer to one when top, or a struct or
// array holding one by value.
func (pc *passContext) holdsLock(t types.Type, top bool) bool {
	t = types.Unalias(t)
	if _, ptr := t.(*types.Pointer); ptr && !top {
		return false
	}
	if isLockTypeIn(pc.pass, t) {
		return true
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for i := range u.NumFields() {
			if pc.holdsLock(u.Field(i).Type(), false) {
				return true
			}
		}
	case *types.Array:
		return pc.holdsLock(u.Elem(), false)
	}
	return false
}
