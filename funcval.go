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

// phiHoldKey names one use of a maker, for the memo of the receiver rule.
type phiHoldKey struct {
	call ssa.CallInstruction
	mc   *ssa.MakeClosure
}

func isFuncPhi(phi *ssa.Phi) bool {
	_, ok := phi.Type().Underlying().(*types.Signature)
	return ok
}

// makerPhi reports whether a func Phi has an operand that may touch a lock: a bound lock method,
// a literal that touches one, or the releaser result of a call.
func (pc *passContext) makerPhi(phi *ssa.Phi) bool {
	if !isFuncPhi(phi) || pc.phiOff[familyRoot(phi.Parent())] {
		return false
	}
	for _, e := range phi.Edges {
		if _, _, ok := pc.releaserMaker(e); ok {
			return true
		}
		mc, ok := e.(*ssa.MakeClosure)
		if !ok {
			continue
		}
		fn := mc.Fn.(*ssa.Function)
		if isBoundMethod(fn) {
			if lockCall(pc.pass, funcObject(fn)) != opNone {
				return true
			}
		} else if pc.literalTouches(fn) {
			return true
		}
	}
	return false
}

// makerValue returns v when it is a func maker: a closure or the releaser result of a call.
func (pc *passContext) makerValue(v ssa.Value) ssa.Value {
	switch x := v.(type) {
	case *ssa.MakeClosure:
		return x
	case *ssa.Extract:
		if _, _, ok := pc.releaserMaker(x); ok {
			return x
		}
	}
	return nil
}

// carryMakers binds each slot Phi of succ to its operand from block when that is a maker, and
// leaves it unbound otherwise. Then it drops the bindings whose Phi or maker is in a block of dies,
// and those from which no use of the Phi is reachable.
func (pc *passContext) carryMakers(fn *ssa.Function, block, succ *ssa.BasicBlock, ls *lockState, dies map[*ssa.BasicBlock]bool) *lockState {
	si := pc.relevantSlots(fn)
	if si == nil || !si.funcPhis {
		return ls
	}
	idx := slices.Index(succ.Preds, block)
	var changes map[*ssa.Phi]ssa.Value
	for slot := range si.slots {
		phi, ok := slot.(*ssa.Phi)
		if !ok || !isFuncPhi(phi) {
			continue
		}
		held := pc.makerValue(ls.stored[phi])
		mc := held
		if phi.Block() == succ {
			mc = pc.makerValue(phi.Edges[idx])
		}
		if mc != nil && (dies[phi.Block()] || dies[mc.(ssa.Instruction).Block()] || !pc.phiLive(phi)[succ]) {
			mc = nil
		}
		if mc != held {
			if changes == nil {
				changes = make(map[*ssa.Phi]ssa.Value)
			}
			changes[phi] = mc
		}
	}
	if changes == nil {
		return ls
	}
	s := ls.fork()
	s.modify()
	for phi, mc := range changes {
		if mc == nil {
			delete(s.stored, phi)
		} else {
			s.stored[phi] = mc
		}
	}
	return s
}

// phiLive returns the blocks from which a use of phi is reachable, over back edges too. A deferred
// call that is resolved at the unwind uses phi in every block.
func (pc *passContext) phiLive(phi *ssa.Phi) map[*ssa.BasicBlock]bool {
	if m, ok := pc.phiLiveness[phi]; ok {
		return m
	}
	m := make(map[*ssa.BasicBlock]bool)
	var work []*ssa.BasicBlock
	for _, r := range *phi.Referrers() {
		switch c := r.(type) {
		case *ssa.Call:
			if c.Call.Value == phi {
				work = append(work, c.Block())
			}
		case *ssa.Defer:
			if c.Call.Value == phi && pc.deferRelevant(c) {
				work = append(work, phi.Parent().Blocks...)
			}
		}
	}
	for len(work) > 0 {
		b := work[len(work)-1]
		work = work[:len(work)-1]
		if !m[b] {
			m[b] = true
			work = append(work, b.Preds...)
		}
	}
	if pc.phiLiveness == nil {
		pc.phiLiveness = make(map[*ssa.Phi]map[*ssa.BasicBlock]bool)
	}
	pc.phiLiveness[phi] = m
	return m
}

// walkMark is the walk state checkFunction takes back to solve a function again.
type walkMark struct {
	records, pending, decisions, marked, givenUp, walks, gaveUps int
	overBudget                                                   bool
	unjoined                                                     map[*ssa.Function]bool
	engineGaveUp                                                 map[*ssa.Function]string
	opGains                                                      map[ssa.Instruction]map[pathKey]lockPath
}

func (pc *passContext) markWalk() walkMark {
	m := walkMark{len(pc.records), len(pc.pending), pc.decisionMark(), len(pc.marked), len(pc.givenUp), pc.walks, pc.pflag.gaveUps, pc.overBudget, maps.Clone(pc.unjoined), nil, nil}
	if pc.engine != nil {
		m.engineGaveUp = maps.Clone(pc.engine.gaveUp)
		for inst, gains := range pc.engine.opGains {
			if m.opGains == nil {
				m.opGains = make(map[ssa.Instruction]map[pathKey]lockPath)
			}
			m.opGains[inst] = maps.Clone(gains)
		}
	}
	return m
}

func (pc *passContext) rewindWalk(m walkMark) {
	pc.records, pc.pending = pc.records[:m.records], pc.pending[:m.pending]
	pc.withdrawDecisions(m.decisions)
	for _, f := range pc.marked[m.marked:] {
		delete(pc.functions, f)
	}
	pc.marked = pc.marked[:m.marked]
	for _, f := range pc.givenUp[m.givenUp:] {
		delete(pc.givenUpSet, f)
	}
	pc.givenUp = pc.givenUp[:m.givenUp]
	pc.unjoined = m.unjoined
	if pc.engine != nil {
		pc.engine.gaveUp, pc.engine.opGains = m.engineGaveUp, m.opGains
	}
	pc.walks, pc.overBudget, pc.pflag.gaveUps = m.walks, m.overBudget, m.gaveUps
}

// familyRoot returns the top-level function enclosing fn: the root of the family slotPass solves.
func familyRoot(fn *ssa.Function) *ssa.Function {
	for fn.Parent() != nil {
		fn = fn.Parent()
	}
	return fn
}

// withoutFuncPhis turns func Phi slots off for good in fn's whole family, and drops what was built
// with them, so every later walk of a member solves as it would without them.
func (pc *passContext) withoutFuncPhis(fn *ssa.Function) {
	if pc.phiOff == nil {
		pc.phiOff = make(map[*ssa.Function]bool)
	}
	root := familyRoot(fn)
	pc.phiOff[root] = true
	for work := []*ssa.Function{root}; len(work) > 0; {
		f := work[len(work)-1]
		work = append(work[:len(work)-1], f.AnonFuncs...)
		delete(pc.slotInfos, f)
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				if d, ok := in.(*ssa.Defer); ok {
					if _, isPhi := d.Call.Value.(*ssa.Phi); isPhi {
						delete(pc.relevantDefers, d)
					}
				}
			}
		}
	}
	pc.storeScans = nil
}

// familyFuncPhis reports whether a member of fn's family has a func Phi, func cell or holder slot.
func (pc *passContext) familyFuncPhis(fn *ssa.Function) bool {
	for work := []*ssa.Function{familyRoot(fn)}; len(work) > 0; {
		f := work[len(work)-1]
		work = append(work[:len(work)-1], f.AnonFuncs...)
		if si := pc.relevantSlots(f); si != nil && (si.funcPhis || si.holders || pc.cellSlots(si)) {
			return true
		}
	}
	return false
}

// phiRoots visits, for a call of a func Phi of makers, what a direct call of each operand visits.
func (pc *passContext) phiRoots(call ssa.CallInstruction, phi *ssa.Phi, args []ssa.Value, visit, load func(ssa.Value), sub func(*ssa.Function) *slotInfo, aliasArgs func()) {
	if _, isGo := call.(*ssa.Go); isGo || !pc.makerPhi(phi) {
		return
	}
	for _, e := range phi.Edges {
		mc, ok := e.(*ssa.MakeClosure)
		if !ok {
			continue
		}
		clfn := mc.Fn.(*ssa.Function)
		for i, fv := range clfn.FreeVars {
			if sub(clfn).loaded[fv] || pc.hasAliasFacts(fv) {
				load(mc.Bindings[i])
				visit(mc.Bindings[i])
			}
		}
		visitParamArgs(sub(clfn), clfn, args, visit)
	}
	aliasArgs()
}

// phiCall returns the maker the func Phi or func cell called by call holds in ls. For a bound maker whose receiver
// holds at the call it also returns the direct call it stands for; where the rule fails it returns neither.
func (pc *passContext) phiCall(call ssa.CallInstruction, ls *lockState) (*ssa.MakeClosure, *ssa.CallCommon) {
	if u, ok := call.Common().Value.(*ssa.UnOp); ok {
		return pc.cellCall(call, u, ls), nil
	}
	phi, ok := call.Common().Value.(*ssa.Phi)
	if !ok {
		return nil, nil
	}
	// A no-op defer's replay state is not the state it was pushed in.
	if d, ok := call.(*ssa.Defer); ok && !pc.deferRelevant(d) {
		return nil, nil
	}
	mc, _ := ls.stored[phi].(*ssa.MakeClosure)
	if mc == nil {
		return nil, nil
	}
	if !isBoundMethod(mc.Fn.(*ssa.Function)) {
		return mc, nil
	}
	direct := bindCall(call.Common(), mc)
	key := phiHoldKey{call, mc}
	holds, ok := pc.phiHolds[key]
	if !ok {
		holds = pc.receiverHolds(call, mc, direct)
		if pc.phiHolds == nil {
			pc.phiHolds = make(map[phiHoldKey]bool)
		}
		pc.phiHolds[key] = holds
	}
	if !holds {
		return nil, nil
	}
	return mc, direct
}

// deferredMakerPhi reports whether d defers a slot Phi of bound makers only, off every cycle, so
// the binding at the unwind is the one the Phi had at the defer.
func (pc *passContext) deferredMakerPhi(d *ssa.Defer, phi *ssa.Phi) bool {
	fn := d.Parent()
	if si := pc.relevantSlots(fn); si == nil || !si.slots[phi] || pc.cfgOf(fn).cyclic[d.Block()] {
		return false
	}
	for _, e := range phi.Edges {
		if mc, ok := e.(*ssa.MakeClosure); !ok || !isBoundMethod(mc.Fn.(*ssa.Function)) {
			return false
		}
	}
	return true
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
// matches any lock operation. A call with no static callee is taken to touch no lock.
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
		return false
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

// retryFamily readies fn's family for the solve that follows a give-up. Each call turns off one
// kind of slot the family still has: holder slots, then func cells, then func Phis. It reports
// whether the family still has slots to give up.
func (pc *passContext) retryFamily(fn *ssa.Function) bool {
	root := familyRoot(fn)
	if !pc.holderOff[root] && pc.familyHolders(fn) {
		pc.dropFamilySlots(root)
		pc.holderOff[root] = true
		return pc.familyFuncPhis(fn)
	}
	if !pc.familyCells(fn) {
		pc.withoutFuncPhis(fn)
		return false
	}
	if pc.cellOff == nil {
		pc.cellOff = make(map[*ssa.Function]bool)
	}
	pc.dropFamilySlots(root)
	pc.cellOff[root] = true
	pc.holderOff[root] = true
	return pc.familyFuncPhis(fn)
}

// dropFamilySlots forgets the slot tables and holder run defers of root's family, and the scans
// that read them.
func (pc *passContext) dropFamilySlots(root *ssa.Function) {
	if pc.holderOff == nil {
		pc.holderOff = make(map[*ssa.Function]bool)
	}
	for work := []*ssa.Function{root}; len(work) > 0; {
		f := work[len(work)-1]
		work = append(work[:len(work)-1], f.AnonFuncs...)
		delete(pc.slotInfos, f)
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				if d, ok := in.(*ssa.Defer); ok && pc.holderRunDefer(d.Common()) {
					delete(pc.relevantDefers, d)
				}
			}
		}
	}
	pc.storeScans = nil
}

// familyHolders reports whether a member of fn's family has a holder slot.
func (pc *passContext) familyHolders(fn *ssa.Function) bool {
	for work := []*ssa.Function{familyRoot(fn)}; len(work) > 0; {
		f := work[len(work)-1]
		work = append(work[:len(work)-1], f.AnonFuncs...)
		if si := pc.relevantSlots(f); si != nil && si.holders {
			return true
		}
	}
	return false
}

// familyCells reports whether a member of fn's family has a func cell or holder slot.
func (pc *passContext) familyCells(fn *ssa.Function) bool {
	for work := []*ssa.Function{familyRoot(fn)}; len(work) > 0; {
		f := work[len(work)-1]
		work = append(work[:len(work)-1], f.AnonFuncs...)
		if si := pc.relevantSlots(f); si != nil && (si.holders || pc.cellSlots(si)) {
			return true
		}
	}
	return false
}

// cellSlots reports whether si holds a func cell slot.
func (pc *passContext) cellSlots(si *slotInfo) bool {
	for slot := range si.slots {
		if a, ok := slot.(*ssa.Alloc); ok && pc.cellMaker(a) != nil {
			return true
		}
	}
	return false
}

// cellAlloc returns the variable v names, following free variables to the variable they capture.
func cellAlloc(v ssa.Value) *ssa.Alloc {
	for range 64 {
		switch x := v.(type) {
		case *ssa.Alloc:
			return x
		case *ssa.FreeVar:
			g := x.Parent()
			if g.Parent() == nil {
				return nil
			}
			mc := closureOf(g.Parent(), g)
			if mc == nil {
				return nil
			}
			v = mc.Bindings[slices.Index(g.FreeVars, x)]
		default:
			return nil
		}
	}
	return nil
}

// isFuncCell reports whether v is the address of a func variable.
func isFuncCell(v ssa.Value) bool {
	ptr, ok := v.Type().Underlying().(*types.Pointer)
	if !ok {
		return false
	}
	_, ok = ptr.Elem().Underlying().(*types.Signature)
	return ok
}

// cellMaker returns the literal the func variable a holds when a is a cell: stored once, with a
// literal that touches a lock, off every cycle, and otherwise only loaded. The literal captures
// no func variable and no variable written through a free variable, and takes no flag parameter.
func (pc *passContext) cellMaker(a *ssa.Alloc) *ssa.MakeClosure {
	if !isFuncCell(a) || pc.cellOff[familyRoot(a.Parent())] {
		return nil
	}
	if mc, ok := pc.cellMakers[a]; ok {
		return mc
	}
	mc := pc.cellVerdict(a)
	if pc.cellMakers == nil {
		pc.cellMakers = make(map[*ssa.Alloc]*ssa.MakeClosure)
	}
	pc.cellMakers[a] = mc
	return mc
}

func (pc *passContext) cellVerdict(a *ssa.Alloc) *ssa.MakeClosure {
	var st *ssa.Store
	var rest []ssa.Instruction
	stores := 0
	for _, ref := range *a.Referrers() {
		if s, ok := ref.(*ssa.Store); ok && s.Addr == ssa.Value(a) {
			st = s
			stores++
		} else {
			rest = append(rest, ref)
		}
	}
	if stores != 1 || !loadsOnly(a, rest) {
		return nil
	}
	mc, ok := st.Val.(*ssa.MakeClosure)
	if !ok {
		return nil
	}
	lit := mc.Fn.(*ssa.Function)
	if isBoundMethod(lit) || !pc.literalTouches(lit) || len(pc.flagRoots(lit)) != 0 || slices.ContainsFunc(mc.Bindings, isFuncCell) {
		return nil
	}
	cyclic := pc.cfgOf(a.Parent()).cyclic
	if cyclic[st.Block()] || cyclic[mc.Block()] || cyclic[a.Block()] {
		return nil
	}
	for _, b := range mc.Bindings {
		if root := cellAlloc(b); root != nil {
			b = root
		}
		if storedThrough(b) {
			return nil
		}
	}
	return mc
}

// storedThrough reports whether a literal stores through a free variable that captures v.
func storedThrough(v ssa.Value) bool {
	refs := v.Referrers()
	if refs == nil {
		return false
	}
	for _, ref := range *refs {
		mc, ok := ref.(*ssa.MakeClosure)
		if !ok {
			continue
		}
		for i, b := range mc.Bindings {
			if b != v {
				continue
			}
			fv := mc.Fn.(*ssa.Function).FreeVars[i]
			for _, r := range *fv.Referrers() {
				if st, ok := r.(*ssa.Store); ok && st.Addr == ssa.Value(fv) {
					return true
				}
			}
			if storedThrough(fv) {
				return true
			}
		}
	}
	return false
}

// cellLoad returns the variable and literal that the call of the loaded value u resolves to: a call
// of a cell, and in the cell's own function only after its store.
func (pc *passContext) cellLoad(call ssa.CallInstruction, u *ssa.UnOp) (*ssa.Alloc, *ssa.MakeClosure) {
	a := cellAlloc(u.X)
	if _, ok := call.(*ssa.Call); !ok || u.Op != token.MUL || a == nil {
		return nil, nil
	}
	mc := pc.cellMaker(a)
	if mc == nil {
		return nil, nil
	}
	if u.Parent() == a.Parent() {
		for _, ref := range *a.Referrers() {
			if st, ok := ref.(*ssa.Store); ok && st.Addr == ssa.Value(a) && !precedes(st, u) {
				return nil, nil
			}
		}
	}
	return a, mc
}

// cellRoots visits, for a call of a cell, the cell and what a direct call of its literal visits.
func (pc *passContext) cellRoots(call ssa.CallInstruction, u *ssa.UnOp, args []ssa.Value, visit, load func(ssa.Value), sub func(*ssa.Function) *slotInfo, aliasArgs func()) {
	_, mc := pc.cellLoad(call, u)
	if mc == nil {
		return
	}
	load(u.X)
	clfn := mc.Fn.(*ssa.Function)
	visitParamArgs(sub(clfn), clfn, args, visit)
	aliasArgs()
}

// makerRoots visits, for the literal a cell holds, what a direct call of it visits of its captures.
func (pc *passContext) makerRoots(mc *ssa.MakeClosure, visit, load func(ssa.Value), sub func(*ssa.Function) *slotInfo) {
	held := false
	for _, ref := range *mc.Referrers() {
		if st, ok := ref.(*ssa.Store); ok && st.Val == ssa.Value(mc) {
			a, isAlloc := st.Addr.(*ssa.Alloc)
			held = held || isAlloc && pc.cellMaker(a) == mc
		}
	}
	if !held {
		return
	}
	clfn := mc.Fn.(*ssa.Function)
	for i, fv := range clfn.FreeVars {
		if sub(clfn).loaded[fv] || pc.hasAliasFacts(fv) {
			load(mc.Bindings[i])
			visit(mc.Bindings[i])
		}
	}
}

// cellCall returns the literal the call of the loaded value u runs in ls, or nil where the state does
// not show the cell holding it.
func (pc *passContext) cellCall(call ssa.CallInstruction, u *ssa.UnOp, ls *lockState) *ssa.MakeClosure {
	a, mc := pc.cellLoad(call, u)
	if mc == nil {
		return nil
	}
	v := u.X
	for range 64 {
		if v == ssa.Value(a) {
			break
		}
		fv, ok := v.(*ssa.FreeVar)
		if !ok {
			return nil
		}
		ls.oracle.read(fv)
		if v, ok = ls.stored[fv]; !ok {
			return nil
		}
	}
	if v != ssa.Value(a) {
		return nil
	}
	ls.oracle.read(a)
	if ls.stored[a] != ssa.Value(mc) {
		return nil
	}
	return mc
}
