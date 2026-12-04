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
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// A method that unlocks its receiver's lock and locks it again on every path
// is meant to be called with the lock held for writing. Only a caller holding
// it for reading breaks it, so only such a caller is excluded.

// readersOnly reports whether an exclusion applies to callers holding the lock for reading.
func readersOnly(fg functionGuardInfo) bool {
	return fg.ReadersOnly && !fg.Exclusive
}

const (
	breachReaders   = "must not hold %s for reading (%s) to call %s, but held (locks: %s)"
	breachExclusive = "must not hold %s exclusively (%s) to call %s, but held (locks: %s)"
	breachAny       = "must not hold %s (%s) to call %s, but held (locks: %s)"
)

// exclusionBreach says whether the lock state breaks an exclusion, and which message describes it.
func exclusionBreach(ls *lockState, rv resolvedValue, fg functionGuardInfo) (path lockPath, format string, breached bool) {
	switch {
	case readersOnly(fg):
		path, shared := ls.isHeld(rv, false)
		_, exclusive := ls.isHeld(rv, true)
		return path, breachReaders, shared && !exclusive
	case fg.Exclusive:
		path, held := ls.isHeld(rv, true)
		return path, breachExclusive, held
	}
	path, held := ls.isHeld(rv, false)
	return path, breachAny, held
}

// checkExcludedOnEntry reports each lock a callee excludes that the caller holds.
func (pc *passContext) checkExcludedOnEntry(at decisionAt, common *ssa.CallCommon, ls *lockState, lff *lockFunctionFacts, fn *types.Func, forced bool, resolve func(functionGuardInfo) resolvedValue) {
	for _, g := range resolveGuards(ls, lff.ExcludedOnEntry, nil, resolve) {
		if g.rv.unavailable {
			continue
		}
		fg, skipped := judgeFlagCall(common, g.fg)
		var path lockPath
		var format string
		breached := false
		if !skipped {
			path, format, breached = exclusionBreach(ls, g.rv, fg)
		}
		pc.decide(at, callExcluded, !breached, g.fieldName, fn.Name())
		switch {
		case !breached:
		case forced || lff.Ignore:
			pc.suppressed()
		default:
			pc.maybeFailLocks(ls, at.pos, format, g.fieldName, path.String(), fn.Name(), ls.String())
		}
	}
}

// relockKey names one receiver lock of one method.
type relockKey struct {
	fn    *ssa.Function
	field int
}

// relockState is where a path stands on the lock: held for writing, or released.
type relockState int8

const (
	relockUnseen relockState = iota
	relockHeld
	relockReleased
)

// relockEngine decides which methods restore their receiver's lock.
type relockEngine struct {
	pc *passContext
	rs *resolver

	// touches holds, per method, the receiver locks any lock operation reaches through
	// its body, its closures and the methods of the same receiver it calls.
	touches map[*ssa.Function]map[int]bool

	// accepted is the set of methods assumed to restore the lock, shrinking to a fixpoint.
	accepted map[relockKey]bool

	// moves memoizes whether a function is annotated to acquire or release a lock.
	moves map[*types.Func]bool
}

// relockReaders returns, per method, the receiver locks whose exclusion covers
// only callers holding them for reading.
func (pc *passContext) relockReaders(fns []*ssa.Function, found, kept map[*ssa.Function]map[int]selfLock, ft *flagTable) map[*ssa.Function]map[int]bool {
	e := &relockEngine{pc: pc, rs: newResolver(), accepted: make(map[relockKey]bool), moves: make(map[*types.Func]bool)}
	candidates := e.candidates(fns, kept)
	if len(candidates) == 0 {
		return nil
	}
	e.computeTouches(fns)
	var keys []relockKey
	for _, fn := range fns {
		if !candidates[fn] {
			continue
		}
		_, _, created, _ := pc.planSynthesizedExcludes(fn, kept[fn], nil, ft)
		for f := range created {
			if found[fn][f].exclusive {
				keys = append(keys, relockKey{fn, f})
			}
		}
	}
	for _, k := range keys {
		e.accepted[k] = true
	}
	for round := 0; ; round++ {
		if round >= maxFixpointRounds {
			return nil
		}
		changed := false
		for _, k := range keys {
			if e.accepted[k] && !e.accepts(k.fn, k.field) {
				delete(e.accepted, k)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	out := make(map[*ssa.Function]map[int]bool)
	for k := range e.accepted {
		if out[k.fn] == nil {
			out[k.fn] = make(map[int]bool)
		}
		out[k.fn][k.field] = true
	}
	return out
}

// candidates returns the self-locking methods that release a receiver lock in
// their own body, and the ones that call such a method on the same receiver.
func (e *relockEngine) candidates(fns []*ssa.Function, kept map[*ssa.Function]map[int]selfLock) map[*ssa.Function]bool {
	out := make(map[*ssa.Function]bool)
	callees := make(map[*ssa.Function][]*ssa.Function)
	for _, fn := range fns {
		if _, ok := kept[fn]; !ok {
			continue
		}
		recv := receiverStruct(fn)
		for _, block := range fn.Blocks {
			for _, inst := range block.Instrs {
				call, ok := inst.(ssa.CallInstruction)
				if !ok {
					continue
				}
				common := call.Common()
				if _, isCall := inst.(*ssa.Call); isCall {
					if lfn, op, rv, ok := lockCallSite(e.pc.pass, common); ok && op == opRelease && (lfn.Name() == "Unlock" || lfn.Name() == "NestedUnlock") {
						if fa, ok := underlyingFieldAddr(rv); ok && e.rs.isReceiver(fa.X, recv) {
							out[fn] = true
						}
					}
				}
				if callee := e.ownCallee(common, recv); callee != nil && callee != fn {
					callees[fn] = append(callees[fn], callee)
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for fn, cs := range callees {
			if out[fn] {
				continue
			}
			for _, c := range cs {
				if out[c] {
					out[fn] = true
					changed = true
					break
				}
			}
		}
	}
	return out
}

// originOf returns the generic method an instantiation was made from.
func originOf(fn *ssa.Function) *ssa.Function {
	if o := fn.Origin(); o != nil {
		return o
	}
	return fn
}

// forwardedTo returns the method a thunk or bound-method wrapper calls.
func forwardedTo(wrapper *ssa.Function) *ssa.Function {
	for _, block := range wrapper.Blocks {
		for _, inst := range block.Instrs {
			if call, ok := inst.(*ssa.Call); ok {
				if target := call.Common().StaticCallee(); target != nil {
					return originOf(target)
				}
			}
		}
	}
	return nil
}

// boundOwnMethod returns the method of the receiver a method value binds.
func (e *relockEngine) boundOwnMethod(x *ssa.MakeClosure, recv *ssa.Parameter) *ssa.Function {
	anon, ok := x.Fn.(*ssa.Function)
	if !ok || !strings.HasSuffix(anon.Name(), "$bound") || len(x.Bindings) == 0 || !e.rs.isReceiver(x.Bindings[0], recv) {
		return nil
	}
	if target := forwardedTo(anon); target != nil && receiverStruct(target) != nil {
		return target
	}
	return nil
}

// ownCallee returns the method a call invokes on the receiver, including a method
// expression applied to it.
func (e *relockEngine) ownCallee(common *ssa.CallCommon, recv *ssa.Parameter) *ssa.Function {
	if common.Method != nil || len(common.Args) == 0 {
		return nil
	}
	callee := common.StaticCallee()
	if callee == nil {
		return nil
	}
	if strings.HasSuffix(callee.Name(), "$thunk") {
		if callee = forwardedTo(callee); callee == nil {
			return nil
		}
	}
	callee = originOf(callee)
	if receiverStruct(callee) == nil || !e.rs.isReceiver(common.Args[0], recv) {
		return nil
	}
	return callee
}

// lockedField returns the receiver lock field a lock operation or try-lock call is made on.
func (e *relockEngine) lockedField(common *ssa.CallCommon, recv *ssa.Parameter) (int, bool) {
	_, _, rv, ok := lockCallSite(e.pc.pass, common)
	if !ok {
		rv, ok = tryLockRecv(e.pc, common)
	}
	if !ok {
		return 0, false
	}
	fa, ok := underlyingFieldAddr(rv)
	if !ok || !e.rs.isReceiver(fa.X, recv) {
		return 0, false
	}
	return fa.Field, true
}

// eachCall visits the lock operations on the receiver, the other uses of its lock
// addresses, and the calls and method values of its own methods in a body and its
// closures, until visit returns true.
func (e *relockEngine) eachCall(body *ssa.Function, recv *ssa.Parameter, visit func(field int, callee *ssa.Function) bool) bool {
	for _, block := range body.Blocks {
		for _, inst := range block.Instrs {
			switch x := inst.(type) {
			case *ssa.FieldAddr:
				if e.strayLockUse(x, recv) && visit(x.Field, nil) {
					return true
				}
				continue
			case *ssa.MakeClosure:
				if callee := e.boundOwnMethod(x, recv); callee != nil && visit(-1, callee) {
					return true
				}
				continue
			}
			call, ok := inst.(ssa.CallInstruction)
			if !ok {
				continue
			}
			common := call.Common()
			if f, ok := e.lockedField(common, recv); ok {
				if visit(f, nil) {
					return true
				}
				continue
			}
			if callee := e.ownCallee(common, recv); callee != nil && visit(-1, callee) {
				return true
			}
		}
	}
	for _, anon := range body.AnonFuncs {
		if e.eachCall(anon, recv, visit) {
			return true
		}
	}
	return false
}

// computeTouches fills touches for every method.
func (e *relockEngine) computeTouches(fns []*ssa.Function) {
	e.touches = make(map[*ssa.Function]map[int]bool)
	callees := make(map[*ssa.Function][]*ssa.Function)
	for _, fn := range fns {
		recv := receiverStruct(fn)
		if recv == nil || len(fn.Blocks) == 0 {
			continue
		}
		e.eachCall(fn, recv, func(field int, callee *ssa.Function) bool {
			if callee != nil {
				callees[fn] = append(callees[fn], callee)
				return false
			}
			if e.touches[fn] == nil {
				e.touches[fn] = make(map[int]bool)
			}
			e.touches[fn][field] = true
			return false
		})
	}
	for changed := true; changed; {
		changed = false
		for fn, cs := range callees {
			for _, c := range cs {
				for f := range e.touches[c] {
					if e.touches[fn] == nil {
						e.touches[fn] = make(map[int]bool)
					}
					if !e.touches[fn][f] {
						e.touches[fn][f] = true
						changed = true
					}
				}
			}
		}
	}
}

// closureTouches reports whether a closure of a method has a lock operation on
// the receiver's field or calls a method of the receiver that touches it.
func (e *relockEngine) closureTouches(anon *ssa.Function, recv *ssa.Parameter, field int) bool {
	return e.eachCall(anon, recv, func(f int, callee *ssa.Function) bool {
		if callee != nil {
			return e.touches[callee][field]
		}
		return f == field
	})
}

// accepts reports whether a method, entered with the lock held for writing,
// holds it for writing again at every return, with exact unlock-then-lock
// steps and nothing else touching it.
func (e *relockEngine) accepts(fn *ssa.Function, field int) bool {
	recv := receiverStruct(fn)
	if recv == nil || len(fn.Blocks) == 0 {
		return false
	}
	if fn.Recover != nil && !e.deferSafe(fn) {
		return false
	}
	state := make([]relockState, len(fn.Blocks))
	state[0] = relockHeld
	work := []*ssa.BasicBlock{fn.Blocks[0]}
	returned := false
	for len(work) > 0 {
		b := work[len(work)-1]
		work = work[:len(work)-1]
		s := state[b.Index]
		for _, inst := range b.Instrs {
			var ok bool
			if s, ok = e.step(fn, recv, field, inst, s); !ok {
				return false
			}
			if _, isReturn := inst.(*ssa.Return); isReturn {
				if s != relockHeld {
					return false
				}
				returned = true
			}
		}
		for _, succ := range b.Succs {
			switch state[succ.Index] {
			case relockUnseen:
				state[succ.Index] = s
				work = append(work, succ)
			case s:
			default:
				return false
			}
		}
	}
	return returned
}

// step moves a path across one instruction. It reports false when the
// instruction touches the lock in a way the method may not.
func (e *relockEngine) step(fn *ssa.Function, recv *ssa.Parameter, field int, inst ssa.Instruction, s relockState) (relockState, bool) {
	switch x := inst.(type) {
	case *ssa.FieldAddr:
		return s, x.Field != field || !e.strayLockUse(x, recv)
	case *ssa.MakeClosure:
		if anon, ok := x.Fn.(*ssa.Function); ok && anon.Parent() != nil {
			return s, !e.closureTouches(anon, recv, field)
		}
		callee := e.boundOwnMethod(x, recv)
		return s, callee == nil || !e.touches[callee][field]
	}
	call, ok := inst.(ssa.CallInstruction)
	if !ok {
		return s, true
	}
	_, plain := inst.(*ssa.Call)
	common := call.Common()
	if lfn, _, rv, ok := lockCallSite(e.pc.pass, common); ok {
		fa, ok := underlyingFieldAddr(rv)
		if !ok || fa.Field != field {
			return s, true
		}
		if !e.rs.isReceiver(fa.X, recv) {
			return s, !types.Identical(deref(fa.X.Type()), deref(recv.Type()))
		}
		if !plain {
			return s, false
		}
		switch lfn.Name() {
		case "Unlock", "NestedUnlock":
			return relockReleased, s == relockHeld
		case "Lock", "NestedLock":
			return relockHeld, s == relockReleased
		}
		return s, false
	}
	if lockNamedCall(common) {
		return s, false
	}
	if e.movesLock(common) && e.handsReceiver(common, recv) {
		return s, false
	}
	if callee := e.ownCallee(common, recv); callee != nil && e.touches[callee][field] {
		return s, plain && s == relockHeld && e.accepted[relockKey{callee, field}]
	}
	return s, true
}

// strayLockUse reports whether the address of a receiver's lock field is used
// other than as the receiver of a plain lock call.
func (e *relockEngine) strayLockUse(fa *ssa.FieldAddr, recv *ssa.Parameter) bool {
	st, ok := deref(fa.X.Type()).Underlying().(*types.Struct)
	if !ok || fa.Field >= st.NumFields() || !isLockTypeIn(e.pc.pass, st.Field(fa.Field).Type()) {
		return false
	}
	return e.rs.isReceiver(fa.X, recv) && !onlyLockCalls(e.pc, fa)
}

// onlyLockCalls reports whether the address of a lock field is used only as
// the receiver of plain lock calls.
func onlyLockCalls(pc *passContext, fa *ssa.FieldAddr) bool {
	refs := fa.Referrers()
	if refs == nil {
		return true
	}
	for _, r := range *refs {
		if _, debug := r.(*ssa.DebugRef); debug {
			continue
		}
		call, ok := r.(*ssa.Call)
		if !ok {
			return false
		}
		common := call.Common()
		if _, _, rv, ok := lockCallSite(pc.pass, common); !ok || common.Method != nil || rv != ssa.Value(fa) || slices.Contains(common.Args[1:], ssa.Value(fa)) {
			return false
		}
	}
	return true
}

// movesLock reports whether the callee is annotated to acquire or release a lock.
func (e *relockEngine) movesLock(common *ssa.CallCommon) bool {
	obj := common.Method
	if obj == nil {
		callee := common.StaticCallee()
		if callee == nil {
			return false
		}
		obj, _ = callee.Object().(*types.Func)
	}
	if obj == nil {
		return false
	}
	if moves, ok := e.moves[obj]; ok {
		return moves
	}
	var lff lockFunctionFacts
	e.pc.importLockFunctionFacts(obj, &lff)
	moves := false
	for name := range lff.HeldOnExit {
		if _, both := lff.HeldOnEntry[name]; !both {
			moves = true
		}
	}
	for name := range lff.HeldOnEntry {
		if _, both := lff.HeldOnExit[name]; !both {
			moves = true
		}
	}
	e.moves[obj] = moves
	return moves
}

// handsReceiver reports whether a call is given the receiver.
func (e *relockEngine) handsReceiver(common *ssa.CallCommon, recv *ssa.Parameter) bool {
	if common.Method != nil && e.rs.isReceiver(common.Value, recv) {
		return true
	}
	for _, arg := range common.Args {
		if e.rs.isReceiver(arg, recv) {
			return true
		}
	}
	return false
}

// deferSafe reports whether every call a method defers, including those in
// range-over-func bodies, is one that cannot recover or touch the lock unseen.
func (e *relockEngine) deferSafe(fn *ssa.Function) bool {
	safe := true
	var visit func(body *ssa.Function, own bool)
	visit = func(body *ssa.Function, own bool) {
		for _, block := range body.Blocks {
			for _, inst := range block.Instrs {
				if d, ok := inst.(*ssa.Defer); ok && (own || d.DeferStack != nil) && !e.deferOK(fn, d.Common()) {
					safe = false
				}
			}
		}
		for _, anon := range body.AnonFuncs {
			visit(anon, false)
		}
	}
	visit(fn, true)
	return safe
}

// deferOK reports whether a deferred call is a lock operation, a builtin other
// than recover, or a source function of the package that never recovers.
func (e *relockEngine) deferOK(fn *ssa.Function, common *ssa.CallCommon) bool {
	if common.IsInvoke() {
		return false
	}
	if _, _, _, ok := lockCallSite(e.pc.pass, common); ok {
		return true
	}
	var target *ssa.Function
	switch v := common.Value.(type) {
	case *ssa.Builtin:
		return v.Name() != "recover"
	case *ssa.Function:
		target = v
	case *ssa.MakeClosure:
		target, _ = v.Fn.(*ssa.Function)
	}
	if target == nil || target.Pkg != fn.Pkg || target.Synthetic != "" || len(target.Blocks) == 0 {
		return false
	}
	for _, block := range target.Blocks {
		for _, inst := range block.Instrs {
			if call, ok := inst.(ssa.CallInstruction); ok {
				if b, ok := call.Common().Value.(*ssa.Builtin); ok && b.Name() == "recover" {
					return false
				}
			}
		}
	}
	return true
}
