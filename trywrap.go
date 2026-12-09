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
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// An annotated acquirer that takes its lock only on success is applied at a call as taking it
// whatever it returned. Where the body returns the success value (true, or nil) on every path
// that may hold the lock, its facts say so and a caller testing the result drops it on failure.

// heldKeys is the set of locks a path may hold, by key; anyKey stands for every lock.
type heldKeys map[pathKey]lockPath

const anyKey pathKey = "*"

// mayHold reports whether a path holding h may hold the lock at p: one of h is p, or may be
// the same lock under another name.
func (h heldKeys) mayHold(p lockPath) bool {
	if _, ok := h[anyKey]; ok {
		return true
	}
	for k, q := range h {
		if k == p.Key() || mayAlias(q, p) {
			return true
		}
	}
	return false
}

// mayAlias reports whether two lock paths may name the same lock. Paths that end in
// different fields name different memory; any other pair may be one lock.
func mayAlias(a, b lockPath) bool {
	if len(a.steps) == 0 || len(b.steps) == 0 {
		return true
	}
	x, y := a.steps[len(a.steps)-1], b.steps[len(b.steps)-1]
	fieldStep := func(s lockStep) bool { return s.kind == stepFieldAddr && s.field != nil }
	return !fieldStep(x) || !fieldStep(y) || x.field.Name() == y.field.Name()
}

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

// returnedValue returns result i of ret, looking through the result slot a function with
// defers returns from: a load of a local whose address is not taken returns the value
// last stored to it in ret's block.
func returnedValue(ret *ssa.Return, i int) ssa.Value {
	v := ret.Results[i]
	load, ok := v.(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return v
	}
	slot, ok := load.X.(*ssa.Alloc)
	if !ok || slot.Heap {
		return v
	}
	instrs := ret.Block().Instrs
	at := slices.Index(instrs, ssa.Instruction(load))
	for j := at - 1; j >= 0; j-- {
		if st, ok := instrs[j].(*ssa.Store); ok && st.Addr == ssa.Value(slot) {
			return st.Val
		}
	}
	return v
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

// acquiresOnSuccess proves that fn, which releases no lock it holds on entry, returns the
// success value on every path that may hold an acquired lock, and takes one on some path.
// A deferred acquire or an unnamed lock gives no proof.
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
	if !ok {
		return false
	}
	// A deferred call that may recover returns through fn.Recover, which this walk does not
	// visit; without one, every return is a Return reached from the entry.
	if fn.Recover != nil && !(&relockEngine{pc: pc}).deferSafe(fn) {
		return false
	}
	ls := newLockState()
	for _, p := range fn.Params {
		pc.applyTypeAliases(ls, p)
	}
	pathOf := func(rv resolvedValue) lockPath {
		p, _ := rv.valueAndObject(ls)
		return ls.aliasPath(p)
	}
	names := slices.Sorted(maps.Keys(acquired))

	// returned is the TryLock call a block returns directly; its lock is judged at the return.
	returned := make(map[*ssa.Call]bool)
	for _, b := range fn.Blocks {
		if ret, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok && len(ret.Results) > 0 {
			if c, ok := ret.Results[len(ret.Results)-1].(*ssa.Call); ok && c.Block() == b && isBool {
				if _, ok := tryLockRecv(pc, &c.Call); ok && tryLockShape(&c.Call) {
					returned[c] = true
				}
			}
		}
	}

	cyc := cycleBlocks(fn)
	free := make(map[*ssa.Function]bool)
	failed := false
	transfer := func(b *ssa.BasicBlock, in heldKeys) heldKeys {
		out := maps.Clone(in)
		if out == nil {
			out = heldKeys{}
		}
		tested, _ := pc.testedAcquire(b)
		for _, inst := range b.Instrs {
			if pc.writesLock(inst) {
				out[anyKey] = lockPath{} // a lock's state written without a call
				continue
			}
			ci, ok := inst.(ssa.CallInstruction)
			if !ok {
				continue
			}
			if _, isGo := ci.(*ssa.Go); isGo {
				out[anyKey] = lockPath{} // the goroutine may take any lock and keep it
				continue
			}
			_, deferred := ci.(*ssa.Defer)
			common := ci.Common()
			if c := pc.boundCall(ci); c != nil {
				common = c
			}
			gain, lose, all := pc.tryWrapEffect(ci, common, ls, pathOf, free)
			if all || (deferred && len(gain) > 0) {
				if deferred {
					failed = true
				}
				out[anyKey] = lockPath{}
				continue
			}
			if deferred {
				continue // a deferred release may only make fewer locks held
			}
			if c, ok := ci.(*ssa.Call); ok && (returned[c] || tested.call == c) {
				continue // judged at the return, or taken on the success edge
			}
			for _, p := range lose {
				if mustName(p, cyc) {
					delete(out, p.Key())
				}
			}
			for _, p := range gain {
				out[p.Key()] = p
			}
		}
		return out
	}
	edge := func(b, succ *ssa.BasicBlock, out heldKeys) heldKeys {
		rt, ok := pc.testedAcquire(b)
		if !ok || succ != rt.success {
			return out
		}
		p := pathOf(makeResolvedValue(rt.recv, nil))
		e := maps.Clone(out)
		e[p.Key()] = p
		return e
	}

	// Forward may-hold flow to a fixpoint; sets only grow.
	in := map[*ssa.BasicBlock]heldKeys{fn.Blocks[0]: {}}
	work := []*ssa.BasicBlock{fn.Blocks[0]}
	outs := make(map[*ssa.BasicBlock]heldKeys)
	for len(work) > 0 && !failed {
		b := work[0]
		work = work[1:]
		out := transfer(b, in[b])
		outs[b] = out
		for _, succ := range b.Succs {
			e := edge(b, succ, out)
			cur, seen := in[succ]
			grown := !seen
			if cur == nil {
				cur = heldKeys{}
			}
			for k, p := range e {
				if _, ok := cur[k]; !ok {
					cur[k], grown = p, true
				}
			}
			in[succ] = cur
			if grown && !slices.Contains(work, succ) {
				work = append(work, succ)
			}
		}
	}
	if failed {
		return false
	}

	takes := false
	for _, b := range fn.Blocks {
		ret, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return)
		out, reached := outs[b]
		if !ok || !reached || len(ret.Results) == 0 {
			continue
		}
		v := returnedValue(ret, len(ret.Results)-1)
		success := isSuccessConst(v, isBool)
		for _, name := range names {
			g := acquired[name]
			if rg, ok := g.Resolver.(*returnGuard); ok {
				if rg.Index >= len(ret.Results) {
					return false
				}
				if isNilConst(returnedValue(ret, rg.Index)) {
					continue // a nil result holds no lock
				}
			}
			rv := g.Resolver.resolveStatic(pc, ls, fn, ret)
			if !rv.valid() {
				return false
			}
			gp := pathOf(rv)
			if c, ok := v.(*ssa.Call); ok && returned[c] {
				// A false result took nothing, so it holds what the path held before.
				if out.mayHold(gp) {
					return false
				}
				recv, _ := tryLockRecv(pc, &c.Call)
				if pathOf(makeResolvedValue(recv, nil)).Key() == gp.Key() {
					takes = true // held exactly when it returns true
				}
				continue
			}
			if !out.mayHold(gp) {
				continue
			}
			if !success {
				return false
			}
			takes = true
		}
	}
	return takes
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

// cycleBlocks returns the blocks of fn that lie on a cycle.
func cycleBlocks(fn *ssa.Function) map[*ssa.BasicBlock]bool {
	in := map[*ssa.BasicBlock]bool{}
	for _, b := range fn.Blocks {
		seen := map[*ssa.BasicBlock]bool{}
		work := slices.Clone(b.Succs)
		for len(work) > 0 {
			x := work[len(work)-1]
			work = work[:len(work)-1]
			if x == b {
				in[b] = true
				break
			}
			if !seen[x] {
				seen[x] = true
				work = append(work, x.Succs...)
			}
		}
	}
	return in
}

// mustName reports whether p names one lock wherever the function is: a root that is not
// a value defined on a cycle, reached by field addresses only.
func mustName(p lockPath, cyc map[*ssa.BasicBlock]bool) bool {
	if pathHasValue(p, func(b *ssa.BasicBlock) bool { return cyc[b] }) {
		return false
	}
	for _, s := range p.steps {
		if s.kind != stepFieldAddr {
			return false
		}
	}
	return true
}
