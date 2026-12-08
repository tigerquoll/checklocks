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

	"golang.org/x/tools/go/ssa"
)

// onceClosure is a literal that is only called or deferred and runs its body once behind a flag: its entry block
// tests the flag, the true arm only returns, the false arm stores true to the flag on every path to a return.
type onceClosure struct {
	mc    *ssa.MakeClosure
	fv    *ssa.FreeVar
	alloc *ssa.Alloc
	set   ssa.Value
}

func (pc *passContext) onceOf(fn *ssa.Function) *onceClosure {
	if o, ok := pc.onces[fn]; ok {
		return o
	}
	o := recogniseOnce(fn)
	if pc.onces == nil {
		pc.onces = make(map[*ssa.Function]*onceClosure)
	}
	pc.onces[fn] = o
	return o
}

func recogniseOnce(fn *ssa.Function) *onceClosure {
	parent := fn.Parent()
	if parent == nil || fn.Recover != nil || len(fn.Blocks) == 0 || len(fn.Blocks[0].Preds) != 0 {
		return nil
	}
	var mc *ssa.MakeClosure
	for _, b := range parent.Blocks {
		for _, inst := range b.Instrs {
			if m, ok := inst.(*ssa.MakeClosure); ok && m.Fn == ssa.Value(fn) {
				if mc != nil {
					return nil
				}
				mc = m
			}
		}
	}
	if mc == nil || !onlyCalled(mc) {
		return nil
	}
	entry := fn.Blocks[0]
	cond, ok := entry.Instrs[len(entry.Instrs)-1].(*ssa.If)
	if !ok {
		return nil
	}
	load, ok := cond.Cond.(*ssa.UnOp)
	if !ok || load.Op != token.MUL || load.Block() != entry || !onlyReferrer(load, cond) {
		return nil
	}
	fv, ok := load.X.(*ssa.FreeVar)
	if !ok {
		return nil
	}
	var set ssa.Value
	for _, b := range fn.Blocks {
		for _, inst := range b.Instrs {
			if st, ok := inst.(*ssa.Store); ok && st.Addr == ssa.Value(fv) && set == nil && constBool(st.Val, true) {
				set = st.Val
			}
		}
	}
	if set == nil {
		return nil
	}
	refs := fv.Referrers()
	if refs == nil {
		return nil
	}
	for _, ref := range *refs {
		if st, ok := ref.(*ssa.Store); ok && st.Addr == ssa.Value(fv) && constBool(st.Val, true) {
			continue
		}
		if ref != ssa.Instruction(load) {
			return nil
		}
	}
	alloc, ok := mc.Bindings[indexOfFreeVar(fn, fv)].(*ssa.Alloc)
	if !ok || !alloc.Heap || !flagUsedOnce(alloc, mc) {
		return nil
	}
	if !returnsSoon(cond.Block().Succs[0]) || cond.Block().Succs[0] == cond.Block().Succs[1] {
		return nil
	}
	if returnsUnset(cond.Block().Succs[1], fv) {
		return nil
	}
	return &onceClosure{mc: mc, fv: fv, alloc: alloc, set: set}
}

func indexOfFreeVar(fn *ssa.Function, fv *ssa.FreeVar) int {
	for i, f := range fn.FreeVars {
		if f == fv {
			return i
		}
	}
	return -1
}

func onlyCalled(mc *ssa.MakeClosure) bool {
	refs := mc.Referrers()
	if refs == nil {
		return false
	}
	for _, ref := range *refs {
		var common *ssa.CallCommon
		switch r := ref.(type) {
		case *ssa.Call:
			common = r.Common()
		case *ssa.Defer:
			common = r.Common()
		default:
			return false
		}
		if common.Value != ssa.Value(mc) {
			return false
		}
		for _, arg := range common.Args {
			if arg == ssa.Value(mc) {
				return false
			}
		}
	}
	return true
}

func onlyReferrer(v ssa.Value, inst ssa.Instruction) bool {
	refs := v.Referrers()
	return refs != nil && len(*refs) == 1 && (*refs)[0] == inst
}

func flagUsedOnce(alloc *ssa.Alloc, mc *ssa.MakeClosure) bool {
	refs := alloc.Referrers()
	if refs == nil {
		return false
	}
	var falseStore *ssa.Store
	inits, closures := 0, 0
	for _, ref := range *refs {
		switch r := ref.(type) {
		case *ssa.Store:
			if r.Addr != ssa.Value(alloc) || !constBool(r.Val, false) {
				return false
			}
			falseStore = r
			inits++
		case *ssa.MakeClosure:
			if r != mc {
				return false
			}
			closures++
		default:
			return false
		}
	}
	return inits == 1 && closures == 1 && precedes(falseStore, mc)
}

func constBool(v ssa.Value, want bool) bool {
	c, ok := v.(*ssa.Const)
	return ok && c.Value != nil && c.Value.Kind() == constant.Bool && constant.BoolVal(c.Value) == want
}

// precedes reports whether st runs before at on every path to at.
func precedes(st *ssa.Store, at ssa.Instruction) bool {
	if st.Block() != at.Block() {
		return st.Block().Dominates(at.Block())
	}
	for _, inst := range st.Block().Instrs {
		switch inst {
		case ssa.Instruction(st):
			return true
		case at:
			return false
		}
	}
	return false
}

func returnsOnly(b *ssa.BasicBlock) bool {
	_, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return)
	return ok && len(b.Instrs) == 1
}

// returnsSoon reports whether b holds just a return, or just a jump to a block holding just a return.
func returnsSoon(b *ssa.BasicBlock) bool {
	if returnsOnly(b) {
		return true
	}
	_, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Jump)
	return ok && len(b.Instrs) == 1 && len(b.Succs) == 1 && returnsOnly(b.Succs[0])
}

// returnsUnset reports whether a return is reachable from start without a store of true to fv.
func returnsUnset(start *ssa.BasicBlock, fv *ssa.FreeVar) bool {
	seen := map[*ssa.BasicBlock]bool{}
	work := []*ssa.BasicBlock{start}
	for len(work) > 0 {
		b := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[b] {
			continue
		}
		seen[b] = true
		if setsFlag(b, fv) {
			continue
		}
		if _, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok {
			return true
		}
		work = append(work, b.Succs...)
	}
	return false
}

func setsFlag(b *ssa.BasicBlock, fv *ssa.FreeVar) bool {
	for _, inst := range b.Instrs {
		if st, ok := inst.(*ssa.Store); ok && st.Addr == ssa.Value(fv) && constBool(st.Val, true) {
			return true
		}
	}
	return false
}

func (pc *passContext) onceFlag(fn *ssa.Function, ls *lockState) (o *onceClosure, flag, known bool) {
	o = pc.onceOf(fn)
	if o == nil {
		return nil, false, false
	}
	ls.oracle.read(o.alloc)
	v, ok := ls.stored[o.alloc]
	if !ok {
		return o, false, false
	}
	c, ok := v.(*ssa.Const)
	if !ok || c.Value == nil || c.Value.Kind() != constant.Bool {
		return o, false, false
	}
	return o, constant.BoolVal(c.Value), true
}

func (pc *passContext) pinnedSucc(wc *walkContext, block *ssa.BasicBlock, ls *lockState) *ssa.BasicBlock {
	if succ := pc.flagSucc(block); succ != nil {
		return succ
	}
	if succ := nonNilSucc(block, ls); succ != nil {
		return succ
	}
	if succ := pc.boolFlagSucc(block, ls); succ != nil {
		return succ
	}
	o := pc.onceOf(wc.fn)
	if o == nil || block != wc.fn.Blocks[0] || ls.stored[o.fv] != ssa.Value(o.alloc) {
		return nil
	}
	_, flag, known := pc.onceFlag(wc.fn, ls)
	if !known {
		return nil
	}
	if flag {
		return block.Succs[0]
	}
	return block.Succs[1]
}
