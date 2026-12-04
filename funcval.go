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

// boundCall returns the direct call that a call of a method value stands for. It is nil for any
// other call, and where the receiver may not name the same lock at the call as where the value was made.
func (pc *passContext) boundCall(call ssa.CallInstruction) *ssa.CallCommon {
	common := call.Common()
	mc, ok := common.Value.(*ssa.MakeClosure)
	if !ok {
		return nil
	}
	if !isBoundMethod(mc.Fn.(*ssa.Function)) {
		return nil
	}
	out := bindCall(common, mc)
	if !pc.receiverHolds(call, mc, out) {
		return nil
	}
	return out
}

// bindCall returns the call the wrapper of mc makes, with its receiver and parameters replaced by
// the binding of mc and the arguments of common.
func bindCall(common *ssa.CallCommon, mc *ssa.MakeClosure) *ssa.CallCommon {
	bf := mc.Fn.(*ssa.Function)
	var inner *ssa.CallCommon
	for _, b := range bf.Blocks {
		for _, in := range b.Instrs {
			if c, ok := in.(*ssa.Call); ok {
				inner = c.Common()
			}
		}
	}
	remap := func(v ssa.Value) ssa.Value {
		switch x := v.(type) {
		case *ssa.FreeVar:
			return mc.Bindings[0]
		case *ssa.Parameter:
			return common.Args[slices.Index(bf.Params, x)]
		}
		return v
	}
	out := *inner
	out.Value = remap(inner.Value)
	out.Args = make([]ssa.Value, len(inner.Args))
	for i, a := range inner.Args {
		out.Args[i] = remap(a)
	}
	return &out
}

// receiverChain is the loads and the instructions a receiver is built from.
type receiverChain struct {
	loads []*ssa.UnOp
	nodes map[ssa.Instruction]bool
}

// chainOf walks a receiver over the node kinds the analyzer resolves; ok is false for any other.
func chainOf(v ssa.Value) (receiverChain, bool) {
	c := receiverChain{nodes: make(map[ssa.Instruction]bool)}
	var walk, index func(ssa.Value) bool
	walk = func(v ssa.Value) bool {
		switch x := v.(type) {
		case *ssa.Parameter, *ssa.FreeVar, *ssa.Alloc, *ssa.Global:
			return true
		case *ssa.FieldAddr:
			c.nodes[x] = true
			return walk(x.X)
		case *ssa.Field:
			c.nodes[x] = true
			return walk(x.X)
		case *ssa.IndexAddr:
			c.nodes[x] = true
			return walk(x.X) && index(x.Index)
		case *ssa.Index:
			c.nodes[x] = true
			return walk(x.X) && index(x.Index)
		case *ssa.ChangeType:
			c.nodes[x] = true
			return walk(x.X)
		case *ssa.MakeInterface:
			c.nodes[x] = true
			return walk(x.X)
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
			c.nodes[x] = true
			c.loads = append(c.loads, x)
			return walk(x.X)
		}
		return false
	}
	// An index is one SSA value; only a load in it reads memory at the call.
	index = func(v ssa.Value) bool {
		switch x := v.(type) {
		case *ssa.UnOp:
			if x.Op == token.MUL {
				return walk(x)
			}
		case *ssa.Convert:
			c.nodes[x] = true
			return index(x.X)
		case *ssa.ChangeType:
			c.nodes[x] = true
			return index(x.X)
		}
		return true
	}
	ok := walk(v)
	return c, ok
}

// equalRecv reports whether two receivers are the same value, or are built node for node of the
// same operations and roots, with the same SSA value or constant at each index.
func equalRecv(a, b ssa.Value) bool {
	if a == b {
		return true
	}
	switch x := a.(type) {
	case *ssa.FieldAddr:
		y, ok := b.(*ssa.FieldAddr)
		return ok && x.Field == y.Field && equalRecv(x.X, y.X)
	case *ssa.Field:
		y, ok := b.(*ssa.Field)
		return ok && x.Field == y.Field && equalRecv(x.X, y.X)
	case *ssa.IndexAddr:
		y, ok := b.(*ssa.IndexAddr)
		return ok && equalRecv(x.X, y.X) && equalIndex(x.Index, y.Index)
	case *ssa.Index:
		y, ok := b.(*ssa.Index)
		return ok && equalRecv(x.X, y.X) && equalIndex(x.Index, y.Index)
	case *ssa.ChangeType:
		y, ok := b.(*ssa.ChangeType)
		return ok && types.Identical(x.Type(), y.Type()) && equalRecv(x.X, y.X)
	case *ssa.MakeInterface:
		y, ok := b.(*ssa.MakeInterface)
		return ok && types.Identical(x.Type(), y.Type()) && equalRecv(x.X, y.X)
	case *ssa.UnOp:
		y, ok := b.(*ssa.UnOp)
		return ok && x.Op == token.MUL && y.Op == token.MUL && equalRecv(x.X, y.X)
	}
	return false
}

func equalIndex(a, b ssa.Value) bool {
	ca, ok := a.(*ssa.Const)
	cb, ok2 := b.(*ssa.Const)
	if !ok || !ok2 {
		return a == b
	}
	return types.Identical(ca.Type(), cb.Type()) && (ca.Value == nil && cb.Value == nil ||
		ca.Value != nil && cb.Value != nil && constant.Compare(ca.Value, token.EQL, cb.Value))
}

// receiverHolds reports whether the receiver of mc names, at the call, the lock it named at creation.
// Go fixes it at creation, so a release is right when its receiver is read next to the acquire
// that took the lock and nothing between creation and call touches that lock.
func (pc *passContext) receiverHolds(call ssa.CallInstruction, mc *ssa.MakeClosure, direct *ssa.CallCommon) bool {
	if pc.releaseBeforeTest(mc, direct) {
		return false
	}
	recv := mc.Bindings[0]
	chain, ok := chainOf(recv)
	if !ok {
		return false
	}
	if len(chain.loads) == 0 {
		return true
	}
	fn := mc.Parent()
	if familyWrites(fn, chain.loads) {
		return false
	}
	_, deferred := call.(*ssa.Defer)
	if _, op, _, isLock := lockCallSite(pc.pass, direct); !isLock || op != opRelease {
		return !deferred && pureBetween(mc, call)
	}
	if !pc.acquiredBefore(mc, recv, chain) {
		return false
	}
	var starts []flowPos
	if deferred {
		starts = exits(fn)
	} else {
		starts = []flowPos{before(call)}
	}
	var avoid ssa.Instruction
	if !deferred {
		avoid = mc
	}
	onPath := flow([]flowPos{after(mc)}, true, avoid)
	for in := range flow(starts, false, avoid) {
		if !onPath[in] || in == call {
			continue
		}
		if st, ok := in.(*ssa.Store); ok && slices.ContainsFunc(chain.loads, func(l *ssa.UnOp) bool { return sameCell(st.Addr, l.X) }) {
			return false
		}
		if pc.touchesLock(in, recv) {
			return false
		}
	}
	return true
}

// releaseBeforeTest reports whether mc, a release, is made between an error-returning acquire and
// the If that tests its result. The failure edge does not drop the lock then.
func (pc *passContext) releaseBeforeTest(mc *ssa.MakeClosure, direct *ssa.CallCommon) bool {
	if _, op, _, ok := lockCallSite(pc.pass, direct); !ok || op != opRelease {
		return false
	}
	call, _, _, _, ok := testedCall(mc.Block())
	if !ok || !lastResultIsError(call.Call.Signature()) {
		return false
	}
	b := mc.Block()
	if slices.Index(b.Instrs, ssa.Instruction(call)) > slices.Index(b.Instrs, ssa.Instruction(mc)) {
		return false
	}
	common := &call.Call
	if c := pc.boundCall(call); c != nil {
		common = c
	}
	_, op, _, ok := lockCallSite(pc.pass, common)
	return ok && op == opAcquire
}

// acquiredBefore reports whether an acquire of recv comes before mc with only pure instructions
// between the earliest instruction of either receiver and mc.
func (pc *passContext) acquiredBefore(mc *ssa.MakeClosure, recv ssa.Value, chain receiverChain) bool {
	need := maps.Clone(chain.nodes)
	seen := make(map[ssa.Instruction]bool)
	acquired, bad := false, false
	walkBack(mc, func(in ssa.Instruction) bool {
		delete(need, in)
		seen[in] = true
		if !acquired {
			if r, ok := pc.acquireRecv(in); ok && equalRecv(r, recv) {
				acquired = true
				ac, _ := chainOf(r)
				for n := range ac.nodes {
					if !seen[n] {
						need[n] = true
					}
				}
				return len(need) == 0
			}
		}
		if !pure(in) {
			bad = true
			return true
		}
		return acquired && len(need) == 0
	})
	return acquired && !bad && len(need) == 0
}

// acquireRecv returns the lock a call acquires or tries to acquire, directly or through a method value.
func (pc *passContext) acquireRecv(in ssa.Instruction) (ssa.Value, bool) {
	call, ok := in.(*ssa.Call)
	if !ok {
		return nil, false
	}
	common := call.Common()
	if c := pc.boundCall(call); c != nil {
		common = c
	}
	if _, op, recv, ok := lockCallSite(pc.pass, common); ok && op == opAcquire {
		return recv, true
	}
	return tryLockRecv(pc, common)
}

// touchesLock reports whether in operates on the lock recv, or may take or drop a lock. A nil recv
// matches any lock operation.
func (pc *passContext) touchesLock(in ssa.Instruction, recv ssa.Value) bool {
	call, ok := in.(ssa.CallInstruction)
	if !ok {
		return false
	}
	common := call.Common()
	same := func(c *ssa.CallCommon) bool {
		_, _, r, ok := lockCallSite(pc.pass, c)
		return ok && (recv == nil || equalRecv(r, recv))
	}
	for _, a := range common.Args {
		if lit := literalOf(a); lit != nil && pc.literalTouches(lit) {
			return true
		}
	}
	if lit := literalOf(common.Value); lit != nil {
		return pc.literalTouches(lit)
	}
	if mc, ok := common.Value.(*ssa.MakeClosure); ok {
		bf := mc.Fn.(*ssa.Function)
		if obj := funcObject(bf); obj != nil && pc.carriesLockFacts(obj) {
			return true
		}
		return same(bindCall(common, mc))
	}
	if same(common) {
		return true
	}
	callee := common.StaticCallee()
	if callee == nil {
		_, builtin := common.Value.(*ssa.Builtin)
		return !builtin
	}
	if obj, ok := callee.Object().(*types.Func); ok {
		return pc.carriesLockFacts(obj)
	}
	return false
}

// literalOf returns the function literal v makes or names, or nil.
func literalOf(v ssa.Value) *ssa.Function {
	switch x := v.(type) {
	case *ssa.MakeClosure:
		if fn := x.Fn.(*ssa.Function); !isBoundMethod(fn) {
			return fn
		}
	case *ssa.Function:
		if x.Parent() != nil {
			return x
		}
	}
	return nil
}

// literalTouches reports whether the literal fn, or a literal it makes, holds any lock operation
// or any call that touchesLock counts.
func (pc *passContext) literalTouches(fn *ssa.Function) bool {
	for _, b := range fn.Blocks {
		for _, in := range b.Instrs {
			if pc.touchesLock(in, nil) {
				return true
			}
		}
	}
	return slices.ContainsFunc(fn.AnonFuncs, pc.literalTouches)
}

// carriesLockFacts reports whether fn has a lock fact or is marked to be ignored.
func (pc *passContext) carriesLockFacts(fn *types.Func) bool {
	var lff lockFunctionFacts
	pc.importLockFunctionFacts(fn, &lff)
	return lff.Ignore || len(lff.HeldOnEntry) != 0 || len(lff.HeldOnExit) != 0
}

// pure reports whether in neither writes memory nor runs code that may.
func pure(in ssa.Instruction) bool {
	switch x := in.(type) {
	case *ssa.Store, *ssa.MapUpdate, *ssa.Call, *ssa.Go, *ssa.Defer, *ssa.Send, *ssa.Select, *ssa.Panic, *ssa.RunDefers:
		return false
	case *ssa.UnOp:
		return x.Op != token.ARROW
	}
	return true
}

// pureBetween reports whether every instruction between mc and call is pure, on the one path
// from one to the other.
func pureBetween(mc *ssa.MakeClosure, call ssa.CallInstruction) bool {
	found := false
	walkBack(call, func(in ssa.Instruction) bool {
		found = in == mc
		return found || !pure(in)
	})
	return found
}

// walkBack visits the instructions before from, going into a predecessor block only when the
// block has one, until visit returns true.
func walkBack(from ssa.Instruction, visit func(ssa.Instruction) bool) {
	b := from.Block()
	i := slices.Index(b.Instrs, from)
	seen := map[*ssa.BasicBlock]bool{b: true}
	for {
		for i--; i >= 0; i-- {
			if visit(b.Instrs[i]) {
				return
			}
		}
		if len(b.Preds) != 1 || seen[b.Preds[0]] {
			return
		}
		b = b.Preds[0]
		seen[b] = true
		i = len(b.Instrs)
	}
}

type flowPos struct {
	b *ssa.BasicBlock
	i int
}

func after(in ssa.Instruction) flowPos {
	return flowPos{in.Block(), slices.Index(in.Block().Instrs, in) + 1}
}
func before(in ssa.Instruction) flowPos {
	return flowPos{in.Block(), slices.Index(in.Block().Instrs, in) - 1}
}

// exits returns the places a function leaves, each counted from the exit itself.
func exits(fn *ssa.Function) []flowPos {
	var out []flowPos
	for _, b := range fn.Blocks {
		if len(b.Instrs) == 0 {
			continue
		}
		switch b.Instrs[len(b.Instrs)-1].(type) {
		case *ssa.Return, *ssa.Panic:
			out = append(out, flowPos{b, len(b.Instrs) - 1})
		}
	}
	return out
}

// flow returns the instructions reached from the positions, forward or backward, without
// passing avoid.
func flow(starts []flowPos, forward bool, avoid ssa.Instruction) map[ssa.Instruction]bool {
	seen := make(map[ssa.Instruction]bool)
	whole := make(map[*ssa.BasicBlock]bool)
	step := 1
	if !forward {
		step = -1
	}
	work := slices.Clone(starts)
	for len(work) > 0 {
		p := work[len(work)-1]
		work = work[:len(work)-1]
		if p.i == 0 && forward || p.i == len(p.b.Instrs)-1 && !forward {
			if whole[p.b] {
				continue
			}
			whole[p.b] = true
		}
		blocked := false
		for i := p.i; i >= 0 && i < len(p.b.Instrs); i += step {
			if p.b.Instrs[i] == avoid {
				blocked = true
				break
			}
			seen[p.b.Instrs[i]] = true
		}
		if blocked {
			continue
		}
		next := p.b.Succs
		if !forward {
			next = p.b.Preds
		}
		for _, n := range next {
			if forward {
				work = append(work, flowPos{n, 0})
			} else {
				work = append(work, flowPos{n, len(n.Instrs) - 1})
			}
		}
	}
	return seen
}

// closureOf returns the MakeClosure in g that creates the literal c.
func closureOf(g, c *ssa.Function) *ssa.MakeClosure {
	for _, b := range g.Blocks {
		for _, in := range b.Instrs {
			if mc, ok := in.(*ssa.MakeClosure); ok && mc.Fn == c {
				return mc
			}
		}
	}
	return nil
}

// cellRoot follows a free variable to the variable it captures.
func cellRoot(v ssa.Value) ssa.Value {
	for {
		fv, ok := v.(*ssa.FreeVar)
		if !ok {
			return v
		}
		g := fv.Parent()
		v = closureOf(g.Parent(), g).Bindings[slices.Index(g.FreeVars, fv)]
	}
}

// sameCell reports whether two addresses are one variable or one global.
func sameCell(a, b ssa.Value) bool {
	if a == b {
		return true
	}
	ra, rb := cellRoot(a), cellRoot(b)
	switch ra.(type) {
	case *ssa.Alloc, *ssa.Global:
		return ra == rb
	}
	return false
}

// familyWrites reports whether another function of fn's family, the outermost function and every
// literal in it at any depth, stores to a variable one of the loads reads. A store in an
// enclosing function counts only when it can run after the literal is made.
func familyWrites(fn *ssa.Function, loads []*ssa.UnOp) bool {
	later := make(map[*ssa.Function]map[ssa.Instruction]bool)
	top := fn
	for top.Parent() != nil {
		if mc := closureOf(top.Parent(), top); mc != nil {
			later[top.Parent()] = flow([]flowPos{after(mc)}, true, nil)
		}
		top = top.Parent()
	}
	var scan func(*ssa.Function) bool
	scan = func(g *ssa.Function) bool {
		if g != fn {
			for _, b := range g.Blocks {
				for _, in := range b.Instrs {
					if st, ok := in.(*ssa.Store); ok && (later[g] == nil || later[g][in]) &&
						slices.ContainsFunc(loads, func(l *ssa.UnOp) bool { return sameCell(st.Addr, l.X) }) {
						return true
					}
				}
			}
		}
		return slices.ContainsFunc(g.AnonFuncs, scan)
	}
	return scan(top)
}
