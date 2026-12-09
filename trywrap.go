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
	"go/constant"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// An annotated acquirer that takes its lock only on success is applied at a call as taking it
// whatever it returned. For the two closed forms below, its facts say so and a caller testing
// the result drops the lock on failure.

// deriveTryWraps marks the annotated acquirers whose acquire holds only on success. It runs
// before the scan, so callers walked first see the same facts as callers walked later.
func (pc *passContext) deriveTryWraps(fns []*ssa.Function) {
	for _, fn := range fns {
		obj, ok := fn.Object().(*types.Func)
		if !ok || fn.Blocks == nil || pc.isLockPrimitiveMethod(obj) {
			continue
		}
		var lff lockFunctionFacts
		pc.importLockFunctionFacts(obj, &lff)
		if lff.AcquireOnSuccess || !pc.acquiresOnSuccess(fn, &lff) {
			continue
		}
		lff.AcquireOnSuccess = true
		pc.pass.ExportObjectFact(obj, &lff)
	}
	pc.dumpTryWraps(fns)
}

// successResult reports whether the last result of sig is a bool (success is true) or a
// nillable interface or pointer (success is nil).
func successResult(sig *types.Signature) (isBool, ok bool) {
	n := sig.Results().Len()
	if n == 0 {
		return false, false
	}
	switch t := sig.Results().At(n - 1).Type().Underlying().(type) {
	case *types.Basic:
		return true, t.Kind() == types.Bool
	case *types.Interface, *types.Pointer:
		return false, true
	}
	return false, false
}

// isSuccessConst reports whether v is the success constant of its result kind.
func isSuccessConst(v ssa.Value, isBool bool) bool {
	c, ok := v.(*ssa.Const)
	if !ok {
		return false
	}
	if isBool {
		return c.Value != nil && c.Value.Kind() == constant.Bool && constant.BoolVal(c.Value)
	}
	return c.IsNil()
}

// acquiresOnSuccess reports whether fn, which releases no lock held on entry, is a one-block
// forwarder of a TryLock or a function whose guards are all results and whose every return
// gives the success value or nil at each guard. A defer, go or recover refuses both.
func (pc *passContext) acquiresOnSuccess(fn *ssa.Function, lff *lockFunctionFacts) bool {
	acquired := lff.acquireSet()
	if len(acquired) == 0 {
		return false
	}
	for name := range lff.HeldOnEntry {
		if _, kept := lff.HeldOnExit[name]; !kept {
			return false // a release as well: not this shape
		}
	}
	isBool, ok := successResult(fn.Signature)
	if !ok || fn.Recover != nil {
		return false
	}
	for _, b := range fn.Blocks {
		for _, inst := range b.Instrs {
			switch inst.(type) {
			case *ssa.Defer, *ssa.Go:
				return false
			}
		}
	}
	return pc.isForwarder(fn, acquired, isBool) || isNilRooted(fn, acquired, isBool)
}

// isForwarder reports whether fn is `return <guard>.TryLock()` in one block, where the guard
// is the lock the TryLock names and is not a result.
func (pc *passContext) isForwarder(fn *ssa.Function, acquired map[string]functionGuardInfo, isBool bool) bool {
	if !isBool || len(fn.Blocks) != 1 || len(acquired) != 1 {
		return false
	}
	b := fn.Blocks[0]
	ret, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return)
	if !ok || len(ret.Results) == 0 {
		return false
	}
	c, ok := ret.Results[len(ret.Results)-1].(*ssa.Call)
	if !ok {
		return false
	}
	if _, ok := tryLockRecv(pc, &c.Call); !ok || !tryLockShape(&c.Call) {
		return false
	}
	for _, inst := range b.Instrs {
		switch inst.(type) {
		case *ssa.FieldAddr, *ssa.DebugRef:
		default:
			if inst != ssa.Instruction(c) && inst != ssa.Instruction(ret) {
				return false
			}
		}
	}
	ls := newLockState()
	for _, p := range fn.Params {
		pc.applyTypeAliases(ls, p)
	}
	pathOf := func(rv resolvedValue) lockPath {
		p, _ := rv.valueAndObject(ls)
		return ls.aliasPath(p)
	}
	for _, g := range acquired {
		if _, isRet := g.Resolver.(*returnGuard); isRet {
			return false
		}
		rv := g.Resolver.resolveStatic(pc, ls, fn, ret)
		recv, _ := tryLockRecv(pc, &c.Call)
		return rv.valid() && pathOf(makeResolvedValue(recv, nil)).Key() == pathOf(rv).Key()
	}
	return false
}

// isNilRooted reports whether every guard of fn is a result and every return gives the success
// constant, or nil at each guard's result, with at least one success return.
func isNilRooted(fn *ssa.Function, acquired map[string]functionGuardInfo, isBool bool) bool {
	for _, g := range acquired {
		if _, isRet := g.Resolver.(*returnGuard); !isRet {
			return false
		}
	}
	success := false
	for _, b := range fn.Blocks {
		ret, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return)
		if !ok {
			continue
		}
		if len(ret.Results) == 0 {
			return false
		}
		if isSuccessConst(ret.Results[len(ret.Results)-1], isBool) {
			success = true
			continue
		}
		for _, g := range acquired {
			rg := g.Resolver.(*returnGuard)
			if rg.Index >= len(ret.Results) || !isNilConst(ret.Results[rg.Index]) {
				return false
			}
		}
	}
	return success
}

// testedTryWrap recognises the If that ends block and decides on the result of a call to a
// function whose acquire holds only on success. It returns the call and its success edge.
func (pc *passContext) testedTryWrap(block *ssa.BasicBlock) (*ssa.Call, *ssa.BasicBlock, bool) {
	call, steps, onTrue, compared, ok := testedCall(block)
	if !ok || !onlyResultValues(block, call, steps) || call.Call.Method != nil {
		return nil, nil, false
	}
	callee := call.Call.StaticCallee()
	if callee == nil {
		return nil, nil, false
	}
	obj, ok := callee.Object().(*types.Func)
	if !ok {
		return nil, nil, false
	}
	var lff lockFunctionFacts
	pc.importLockFunctionFacts(obj, &lff)
	if !lff.AcquireOnSuccess {
		return nil, nil, false
	}
	if isBool, ok := successResult(call.Call.Signature()); !ok || isBool == compared {
		return nil, nil, false
	}
	success := block.Succs[1]
	if onTrue {
		success = block.Succs[0]
	}
	return call, success, true
}

// isTestedTryWrap reports whether call is the tested call of its block's If and calls a
// function whose acquire holds only on success.
func (pc *passContext) isTestedTryWrap(call ssa.CallInstruction) bool {
	c, ok := call.(*ssa.Call)
	if !ok || c.Block() == nil {
		return false
	}
	tc, _, ok := pc.testedTryWrap(c.Block())
	return ok && tc == c
}

// markTryCall records that call took the held lock at path, so the failure edge of the If
// testing its result can drop exactly that hold.
func (l *lockState) markTryCall(path lockPath, call *ssa.Call) {
	key := path.Key()
	info, ok := l.lockedMutexes[key]
	if !ok || info.tryCall == call {
		return
	}
	l.modify()
	info.tryCall = call
	parityCheckEntry(key, info)
	l.lockedMutexes[key] = info
}

// tryWrapEdge applies the edge from block to succ when block tests the result of a call whose
// acquire holds only on success: the failure edge drops the locks that call took, and both
// edges clear the call's marks, so no mark outlives the block.
func (pc *passContext) tryWrapEdge(block, succ *ssa.BasicBlock, ls *lockState) *lockState {
	call, success, ok := pc.testedTryWrap(block)
	if !ok {
		return ls
	}
	var marked []pathKey
	for k, info := range ls.lockedMutexes {
		if info.tryCall == call {
			marked = append(marked, k)
		}
	}
	if len(marked) == 0 {
		return ls
	}
	slices.Sort(marked)
	s := ls.fork()
	s.modify()
	for _, k := range marked {
		if succ == success {
			info := s.lockedMutexes[k]
			info.tryCall = nil
			s.lockedMutexes[k] = info
			continue
		}
		delete(s.lockedMutexes, k)
	}
	return s
}
