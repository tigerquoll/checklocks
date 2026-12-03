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

// A method that touches its receiver's lock only under a bool parameter is judged
// at each call by the argument: the constant that skips the lock is not reported.

// FlagSkip says that with parameter Param at Val the method leaves the lock alone.
// Param indexes ssa.Function.Params, the receiver being 0, and so a call's Args.
type FlagSkip struct {
	Param int
	Val   bool
}

// FlagFact is what a derived exclusion carries about the flag parameters of its method.
type FlagFact struct {
	Skip []FlagSkip

	// ReadsOnTake is set when the method read-locks on every path once each
	// parameter of Skip takes the lock.
	ReadsOnTake bool
}

// flagAny stands for every field of the receiver.
const flagAny = -1

// flagCall is a call or bound method value of an own method; common is nil when
// the arguments are not known.
type flagCall struct {
	callee *ssa.Function
	common *ssa.CallCommon
}

// flagBlock is what one block touches directly and the own methods it calls.
type flagBlock struct {
	direct []int
	calls  []flagCall
}

// flagBody is what a method touches: block by block in its own body, and
// unconditionally in its closures.
type flagBody struct {
	blocks []flagBlock
	always flagBlock

	// ifParams are the parameters tested by an If of the body; cands also
	// has those passed on to a flag position of an own method.
	ifParams map[int]bool
	fwd      []flagFwd
	cands    []int
}

// flagFwd is a parameter passed on at a position of an own method.
type flagFwd struct {
	param  int
	callee *ssa.Function
	pos    int
}

// flagTable holds the flag rule of one pass: what every method touches and
// under which parameter values it touches nothing of a lock.
type flagTable struct {
	e      *relockEngine
	fns    []*ssa.Function
	bodies map[*ssa.Function]*flagBody
	pairs  map[relockKey][]FlagSkip
	touch  map[*ssa.Function]map[int]bool

	// readsOnTake holds the keys that read-lock on every path once their pairs take.
	readsOnTake map[relockKey]bool
}

// newFlagTable scans every method of fns for what it touches.
func newFlagTable(pc *passContext, fns []*ssa.Function) *flagTable {
	ft := &flagTable{
		e:           &relockEngine{pc: pc, rs: newResolver(), moves: make(map[*types.Func]bool)},
		bodies:      make(map[*ssa.Function]*flagBody),
		pairs:       make(map[relockKey][]FlagSkip),
		readsOnTake: make(map[relockKey]bool),
	}
	for _, fn := range fns {
		recv := receiverStruct(fn)
		if recv == nil || len(fn.Blocks) == 0 {
			continue
		}
		ft.fns = append(ft.fns, fn)
		ft.bodies[fn] = ft.scanBody(fn, recv)
	}
	ft.candidates()
	ft.recompute()
	return ft
}

// scanBody records what a method touches.
func (ft *flagTable) scanBody(fn *ssa.Function, recv *ssa.Parameter) *flagBody {
	b := &flagBody{blocks: make([]flagBlock, len(fn.Blocks)), ifParams: make(map[int]bool)}
	params := make(map[ssa.Value]int, len(fn.Params))
	for i, p := range fn.Params {
		if i > 0 && isBoolType(p.Type()) {
			params[p] = i
		}
	}
	for _, blk := range fn.Blocks {
		if ifi, ok := blk.Instrs[len(blk.Instrs)-1].(*ssa.If); ok {
			if i, ok := params[ifi.Cond]; ok {
				b.ifParams[i] = true
			}
		}
		fb := &b.blocks[blk.Index]
		for _, inst := range blk.Instrs {
			field, touched, call := ft.scanInst(inst, recv)
			if touched {
				fb.direct = append(fb.direct, field)
			}
			if call != nil {
				fb.calls = append(fb.calls, *call)
				if call.common != nil {
					for pos, arg := range call.common.Args {
						if i, ok := params[arg]; ok {
							b.fwd = append(b.fwd, flagFwd{i, call.callee, pos})
						}
					}
				}
			}
		}
	}
	var visit func(body *ssa.Function)
	visit = func(body *ssa.Function) {
		for _, blk := range body.Blocks {
			for _, inst := range blk.Instrs {
				field, touched, call := ft.scanInst(inst, recv)
				if touched {
					b.always.direct = append(b.always.direct, field)
				}
				if call != nil {
					b.always.calls = append(b.always.calls, *call)
				}
			}
		}
		for _, anon := range body.AnonFuncs {
			visit(anon)
		}
	}
	for _, anon := range fn.AnonFuncs {
		visit(anon)
	}
	return b
}

// scanInst returns the receiver field an instruction touches, flagAny for all of
// them, and the own method it calls. A use of a receiver value that usesReceiver
// does not exempt touches every field.
func (ft *flagTable) scanInst(inst ssa.Instruction, recv *ssa.Parameter) (field int, touched bool, call *flagCall) {
	field, touched, call = ft.scanKnown(inst, recv)
	if !touched && ft.usesReceiver(inst, recv, call) {
		return flagAny, true, call
	}
	return field, touched, call
}

// scanKnown handles the instructions that name a lock or an own method.
func (ft *flagTable) scanKnown(inst ssa.Instruction, recv *ssa.Parameter) (field int, touched bool, call *flagCall) {
	e := ft.e
	switch x := inst.(type) {
	case *ssa.FieldAddr:
		if e.strayLockUse(x, recv) {
			return x.Field, true, nil
		}
		return 0, false, nil
	case *ssa.MakeClosure:
		if callee := e.boundOwnMethod(x, recv); callee != nil {
			return 0, false, &flagCall{callee: callee}
		}
		if anon, ok := x.Fn.(*ssa.Function); ok && anon.Parent() == nil &&
			slices.ContainsFunc(x.Bindings, func(v ssa.Value) bool { return e.rs.isReceiver(v, recv) }) {
			return flagAny, true, nil
		}
		return 0, false, nil
	}
	ci, ok := inst.(ssa.CallInstruction)
	if !ok {
		return 0, false, nil
	}
	common := ci.Common()
	if _, isGo := inst.(*ssa.Go); isGo && ft.handsReceiver(common, recv) {
		return flagAny, true, nil
	}
	if rv, isOp := ft.lockOperand(common); isOp {
		fa, ok := underlyingFieldAddr(rv)
		switch {
		case !ok:
		case e.rs.isReceiver(fa.X, recv):
			return fa.Field, true, nil
		case types.Identical(deref(fa.X.Type()), deref(recv.Type())):
			return fa.Field, true, nil
		}
		return 0, false, nil
	}
	if e.movesLock(common) && e.handsReceiver(common, recv) {
		return flagAny, true, nil
	}
	if callee := e.ownCallee(common, recv); callee != nil {
		return 0, false, &flagCall{callee: callee, common: common}
	}
	if lockNamedCall(common) {
		return flagAny, true, nil
	}
	if callee := common.StaticCallee(); callee != nil && callee.Signature.Recv() != nil && len(common.Args) > 0 &&
		types.Identical(deref(common.Args[0].Type()), deref(recv.Type())) {
		return flagAny, true, nil
	}
	return 0, false, nil
}

// isRecvValue reports whether v is the receiver, the local it is spilled into,
// a closure's capture of that local, or a load of one.
func (ft *flagTable) isRecvValue(v ssa.Value, recv *ssa.Parameter) bool {
	t := v.Type()
	if !types.Identical(t, recv.Type()) {
		if p, ok := t.(*types.Pointer); !ok || !types.Identical(p.Elem(), recv.Type()) {
			return false
		}
	}
	return ft.e.rs.isReceiver(v, recv)
}

// usesReceiver reports whether an instruction uses a receiver value other than as a
// field address, a closure binding, a comparison operand, the spill into its local,
// a load of that local or the receiver argument of the own call it makes.
func (ft *flagTable) usesReceiver(inst ssa.Instruction, recv *ssa.Parameter, call *flagCall) bool {
	var buf [8]*ssa.Value
	for _, op := range inst.Operands(buf[:0]) {
		if *op == nil || !ft.isRecvValue(*op, recv) {
			continue
		}
		switch x := inst.(type) {
		case *ssa.DebugRef, *ssa.FieldAddr, *ssa.MakeClosure:
			continue
		case *ssa.BinOp:
			if x.Op == token.EQL || x.Op == token.NEQ {
				continue
			}
		case *ssa.UnOp:
			if x.Op == token.MUL && !types.Identical(x.X.Type(), recv.Type()) {
				continue
			}
		case *ssa.Store:
			if p, ok := x.Addr.Type().(*types.Pointer); ok && types.Identical(p.Elem(), recv.Type()) && ft.e.rs.isReceiver(x.Addr, recv) {
				continue
			}
		case ssa.CallInstruction:
			if call != nil && call.common != nil && op == &call.common.Args[0] {
				continue
			}
		}
		return true
	}
	return false
}

// lockOperand returns the lock a lock operation or a try-lock is made on.
func (ft *flagTable) lockOperand(common *ssa.CallCommon) (ssa.Value, bool) {
	if _, _, rv, ok := lockCallSite(ft.e.pc.pass, common); ok {
		return rv, true
	}
	return tryLockRecv(ft.e.pc, common)
}

// handsReceiver reports whether a call is given the receiver, or a closure holding it.
func (ft *flagTable) handsReceiver(common *ssa.CallCommon, recv *ssa.Parameter) bool {
	if ft.e.handsReceiver(common, recv) {
		return true
	}
	mc, ok := common.Value.(*ssa.MakeClosure)
	return ok && slices.ContainsFunc(mc.Bindings, func(v ssa.Value) bool { return ft.e.rs.isReceiver(v, recv) })
}

// isBoolType reports whether a type is a bool, named or not.
func isBoolType(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Kind() == types.Bool
}

// candidates settles which parameters of each method are flag parameters.
func (ft *flagTable) candidates() {
	cands := make(map[*ssa.Function]map[int]bool)
	for _, fn := range ft.fns {
		cands[fn] = maps.Clone(ft.bodies[fn].ifParams)
	}
	for changed := true; changed; {
		changed = false
		for _, fn := range ft.fns {
			for _, f := range ft.bodies[fn].fwd {
				if cands[f.callee][f.pos] && !cands[fn][f.param] {
					cands[fn][f.param] = true
					changed = true
				}
			}
		}
	}
	for _, fn := range ft.fns {
		b := ft.bodies[fn]
		for i := range cands[fn] {
			b.cands = append(b.cands, i)
		}
		slices.Sort(b.cands)
	}
}

// touches reports whether a method touches a field, with the pairs known so far.
func (ft *flagTable) touches(fn *ssa.Function, field int) bool {
	m := ft.touch[fn]
	return m[field] || m[flagAny]
}

// recompute fills touch from the direct touches and the calls, a call that
// passes the callee's skip constant touching nothing.
func (ft *flagTable) recompute() {
	ft.touch = make(map[*ssa.Function]map[int]bool, len(ft.fns))
	for _, fn := range ft.fns {
		m := make(map[int]bool)
		b := ft.bodies[fn]
		for _, blk := range b.blocks {
			for _, f := range blk.direct {
				m[f] = true
			}
		}
		for _, f := range b.always.direct {
			m[f] = true
		}
		ft.touch[fn] = m
	}
	for changed := true; changed; {
		changed = false
		for _, fn := range ft.fns {
			b := ft.bodies[fn]
			add := func(c flagCall) {
				set := func(f int) {
					if !ft.touch[fn][f] {
						ft.touch[fn][f] = true
						changed = true
					}
				}
				if ft.bodies[c.callee] == nil {
					set(flagAny)
					return
				}
				for f := range ft.touch[c.callee] {
					switch {
					case f == flagAny:
						if !ft.skipsAny(c.callee, c.common, nil, nil) {
							set(f)
						}
					case !ft.skips(c.callee, f, c.common, nil, nil):
						set(f)
					}
				}
			}
			for _, blk := range b.blocks {
				for _, c := range blk.calls {
					add(c)
				}
			}
			for _, c := range b.always.calls {
				add(c)
			}
		}
	}
}

// callTouches reports whether a call touches the field: its callee does, or
// touches every field, and the call does not pass a value the callee skips under.
func (ft *flagTable) callTouches(c flagCall, field int, caller *ssa.Function, assume *FlagSkip) bool {
	if ft.bodies[c.callee] == nil {
		return true
	}
	t := ft.touch[c.callee]
	if t[field] && !ft.skips(c.callee, field, c.common, caller, assume) {
		return true
	}
	return t[flagAny] && !ft.skipsAny(c.callee, c.common, caller, assume)
}

// skipsAny reports whether a call passes a skip value of the callee for any field;
// under it the callee touches no field through the receiver as a whole.
func (ft *flagTable) skipsAny(callee *ssa.Function, common *ssa.CallCommon, caller *ssa.Function, assume *FlagSkip) bool {
	for k := range ft.pairs {
		if k.fn == callee && ft.skips(callee, k.field, common, caller, assume) {
			return true
		}
	}
	return false
}

// skips reports whether a call passes a skip value of the callee for the field: a
// constant, or the caller's own parameter fixed by assume.
func (ft *flagTable) skips(callee *ssa.Function, field int, common *ssa.CallCommon, caller *ssa.Function, assume *FlagSkip) bool {
	if common == nil {
		return false
	}
	for _, s := range ft.pairs[relockKey{callee, field}] {
		if s.Param >= len(common.Args) {
			continue
		}
		arg := common.Args[s.Param]
		if v, ok := boolConst(arg); ok && v == s.Val {
			return true
		}
		if assume != nil && arg == ssa.Value(caller.Params[assume.Param]) && assume.Val == s.Val {
			return true
		}
	}
	return false
}

// boolConst returns the value of a constant bool.
func boolConst(v ssa.Value) (val, ok bool) {
	c, isConst := v.(*ssa.Const)
	if !isConst || c.Value == nil || c.Value.Kind() != constant.Bool {
		return false, false
	}
	return constant.BoolVal(c.Value), true
}

// flagLive reports whether an edge is taken with the parameters fixed: of an If on
// a fixed parameter, only the successor its value selects.
func flagLive(fn *ssa.Function, assume []FlagSkip) func(from, to *ssa.BasicBlock) bool {
	return func(from, to *ssa.BasicBlock) bool {
		ifi, ok := from.Instrs[len(from.Instrs)-1].(*ssa.If)
		if !ok {
			return true
		}
		for _, a := range assume {
			if ifi.Cond == ssa.Value(fn.Params[a.Param]) {
				if a.Val {
					return to == from.Succs[0]
				}
				return to == from.Succs[1]
			}
		}
		return true
	}
}

// holds reports whether, with the parameter fixed, nothing reachable from the
// entry and no closure touches the field.
func (ft *flagTable) holds(fn *ssa.Function, field int, a FlagSkip) bool {
	b := ft.bodies[fn]
	if slices.ContainsFunc(b.always.direct, func(f int) bool { return f == field || f == flagAny }) {
		return false
	}
	for _, c := range b.always.calls {
		if ft.callTouches(c, field, fn, nil) {
			return false
		}
	}
	live := flagLive(fn, []FlagSkip{a})
	seen := make([]bool, len(fn.Blocks))
	work := []*ssa.BasicBlock{fn.Blocks[0]}
	seen[0] = true
	for len(work) > 0 {
		blk := work[len(work)-1]
		work = work[:len(work)-1]
		fb := b.blocks[blk.Index]
		if slices.ContainsFunc(fb.direct, func(f int) bool { return f == field || f == flagAny }) {
			return false
		}
		for _, c := range fb.calls {
			if ft.callTouches(c, field, fn, &a) {
				return false
			}
		}
		for _, s := range blk.Succs {
			if !seen[s.Index] && live(blk, s) {
				seen[s.Index] = true
				work = append(work, s)
			}
		}
	}
	return true
}

// solve finds the pairs to a fixpoint. They only grow, and the touches shrink
// with them. It returns nil when no method has a flag parameter.
func (ft *flagTable) solve() *flagTable {
	flagged := false
	for _, fn := range ft.fns {
		flagged = flagged || len(ft.bodies[fn].cands) > 0
	}
	if !flagged {
		return nil
	}
	for round := 0; round < maxFixpointRounds; round++ {
		changed := false
		for _, fn := range ft.fns {
			b := ft.bodies[fn]
			if len(b.cands) == 0 {
				continue
			}
			var fields []int
			for f := range ft.touch[fn] {
				if f >= 0 {
					fields = append(fields, f)
				}
			}
			slices.Sort(fields)
			for _, f := range fields {
				k := relockKey{fn, f}
				for _, p := range b.cands {
					for _, v := range [2]bool{true, false} {
						a := FlagSkip{p, v}
						if !slices.Contains(ft.pairs[k], a) && ft.holds(fn, f, a) {
							ft.pairs[k] = append(ft.pairs[k], a)
							changed = true
						}
					}
				}
			}
		}
		if !changed {
			break
		}
		ft.recompute()
	}
	ft.dropBoth()
	return ft
}

// dropBoth removes the pairs of a parameter whose both values hold, and sorts the rest.
func (ft *flagTable) dropBoth() {
	for k, s := range ft.pairs {
		s = slices.DeleteFunc(slices.Clone(s), func(a FlagSkip) bool {
			return slices.Contains(ft.pairs[k], FlagSkip{a.Param, !a.Val})
		})
		slices.SortFunc(s, func(a, b FlagSkip) int { return a.Param - b.Param })
		ft.pairs[k] = s
	}
	ft.recompute()
}

// skipsCall reports whether a same-receiver call passes a skip constant of the
// callee for the field, so that it adds nothing to the caller's locks.
func (ft *flagTable) skipsCall(callee *ssa.Function, field int, common *ssa.CallCommon) bool {
	return ft != nil && ft.skips(originOf(callee), field, common, nil, nil)
}

// takeLive prunes the edges a key's pairs rule out once they take the lock.
func (ft *flagTable) takeLive(k relockKey) func(from, to *ssa.BasicBlock) bool {
	if ft == nil || len(ft.pairs[k]) == 0 {
		return nil
	}
	pairs := ft.pairs[k]
	take := make([]FlagSkip, len(pairs))
	for i, s := range pairs {
		take[i] = FlagSkip{s.Param, !s.Val}
	}
	return flagLive(k.fn, take)
}

// takes reports whether a call proves a read-lock of the field: its callee
// reads on take, and every argument at a pair is the constant that takes.
func (ft *flagTable) takes(callee *ssa.Function, field int, common *ssa.CallCommon) bool {
	if ft == nil {
		return false
	}
	k := relockKey{originOf(callee), field}
	if !ft.readsOnTake[k] {
		return false
	}
	for _, s := range ft.pairs[k] {
		if s.Param >= len(common.Args) {
			return false
		}
		if v, ok := boolConst(common.Args[s.Param]); !ok || v == s.Val {
			return false
		}
	}
	return true
}

// fact returns what a derived exclusion records about its flag parameters.
func (ft *flagTable) fact(k relockKey) *FlagFact {
	if ft == nil || (len(ft.pairs[k]) == 0 && !ft.readsOnTake[k]) {
		return nil
	}
	return &FlagFact{Skip: slices.Clone(ft.pairs[k]), ReadsOnTake: ft.readsOnTake[k]}
}

// judgeFlagCall adjusts a derived exclusion by the arguments of the call: skipped
// when one is the constant its method skips the lock under, and the exclusion
// widened to any mode when the method reads on take.
func judgeFlagCall(at decisionAt, fg functionGuardInfo) (functionGuardInfo, bool) {
	ff := fg.Flag
	if ff == nil {
		return fg, false
	}
	call, ok := at.inst.(ssa.CallInstruction)
	if !ok || call.Common().IsInvoke() {
		return fg, false
	}
	args := call.Common().Args
	for _, s := range ff.Skip {
		if s.Param < len(args) {
			if v, ok := boolConst(args[s.Param]); ok && v == s.Val {
				return fg, true
			}
		}
	}
	if ff.ReadsOnTake {
		fg.Exclusive, fg.ReadersOnly = false, false
	}
	return fg, false
}
