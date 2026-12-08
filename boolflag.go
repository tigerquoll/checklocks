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
	"slices"

	"golang.org/x/tools/go/ssa"
)

// boolFlag is a local bool declared outside any cycle and stored only with constants by its own
// function, whose literals are called or deferred outside any cycle, each testing it once at its
// entry. A deferred literal reads it at the return, so the walk's value there picks its arm.
type boolFlag struct {
	alloc *ssa.Alloc

	// fvs holds each literal's free variable bound to the flag.
	fvs map[*ssa.FreeVar]bool

	// vals holds the flag's false and true, one value each, so that two stores of one constant
	// are one element of the walk.
	vals [2]*ssa.Const
}

func (pc *passContext) boolFlagOf(a *ssa.Alloc) *boolFlag {
	if pc.flagOff[familyRoot(a.Parent())] {
		return nil
	}
	if f, ok := pc.boolFlags[a]; ok {
		return f
	}
	f := pc.recogniseBoolFlag(a)
	if pc.boolFlags == nil {
		pc.boolFlags = make(map[*ssa.Alloc]*boolFlag)
	}
	pc.boolFlags[a] = f
	return f
}

// boolFlagOfFreeVar returns the flag the creation of fv's literal binds fv to, or nil.
func (pc *passContext) boolFlagOfFreeVar(fv *ssa.FreeVar) *boolFlag {
	if pc.flagOff[familyRoot(fv.Parent())] {
		return nil
	}
	if f, ok := pc.boolFlagFVs[fv]; ok {
		return f
	}
	var f *boolFlag
	if lit := fv.Parent(); lit.Parent() != nil {
		if mc := closureOf(lit.Parent(), lit); mc != nil {
			if a, ok := mc.Bindings[slices.Index(lit.FreeVars, fv)].(*ssa.Alloc); ok {
				if f = pc.boolFlagOf(a); f != nil && !f.fvs[fv] {
					f = nil
				}
			}
		}
	}
	if pc.boolFlagFVs == nil {
		pc.boolFlagFVs = make(map[*ssa.FreeVar]*boolFlag)
	}
	pc.boolFlagFVs[fv] = f
	return f
}

func (pc *passContext) recogniseBoolFlag(a *ssa.Alloc) *boolFlag {
	fn := a.Parent()
	if !a.Heap {
		return nil
	}
	ptr, ok := a.Type().Underlying().(*types.Pointer)
	if !ok {
		return nil
	}
	if b, ok := ptr.Elem().Underlying().(*types.Basic); !ok || b.Info()&types.IsBoolean == 0 {
		return nil
	}
	cyclic := pc.cfgOf(fn).cyclic
	if cyclic[a.Block()] {
		return nil
	}
	refs := a.Referrers()
	if refs == nil {
		return nil
	}
	f := &boolFlag{alloc: a, fvs: map[*ssa.FreeVar]bool{}}
	guards := false
	for _, ref := range *refs {
		switch r := ref.(type) {
		case *ssa.Store:
			if r.Addr != ssa.Value(a) || !isBoolConst(r.Val) {
				return nil
			}
		case *ssa.UnOp:
			if r.Op != token.MUL {
				return nil
			}
		case *ssa.MakeClosure:
			lit, ok := r.Fn.(*ssa.Function)
			if !ok || !onlyCalled(r) {
				return nil
			}
			for _, use := range *r.Referrers() {
				if cyclic[use.Block()] {
					return nil
				}
			}
			for i, b := range r.Bindings {
				if b != ssa.Value(a) {
					continue
				}
				fv := lit.FreeVars[i]
				if !testedAtEntry(lit, fv) {
					return nil
				}
				f.fvs[fv] = true
				guards = guards || pc.guardsLock(lit, lit.Blocks[0])
			}
		case *ssa.DebugRef:
		default:
			return nil
		}
	}
	if len(f.fvs) == 0 || !guards {
		return nil
	}
	elem := ptr.Elem()
	f.vals = [2]*ssa.Const{ssa.NewConst(constant.MakeBool(false), elem), ssa.NewConst(constant.MakeBool(true), elem)}
	return f
}

// testedAtEntry reports whether fv's only use in lit is one load that only the If ending lit's
// entry block tests.
func testedAtEntry(lit *ssa.Function, fv *ssa.FreeVar) bool {
	if len(lit.Blocks) == 0 || len(lit.Blocks[0].Preds) != 0 {
		return false
	}
	entry := lit.Blocks[0]
	ifi, ok := entry.Instrs[len(entry.Instrs)-1].(*ssa.If)
	if !ok {
		return false
	}
	refs := fv.Referrers()
	if refs == nil || len(*refs) != 1 {
		return false
	}
	load, ok := (*refs)[0].(*ssa.UnOp)
	return ok && load.Op == token.MUL && load.Block() == entry && ifi.Cond == ssa.Value(load) && onlyReferrer(load, ifi)
}

func isBoolConst(v ssa.Value) bool {
	c, ok := v.(*ssa.Const)
	return ok && c.Value != nil && c.Value.Kind() == constant.Bool
}

// boolFlagZero stores false to a flag where it is declared.
func (pc *passContext) boolFlagZero(a *ssa.Alloc, ls *lockState) {
	if f := pc.boolFlagOf(a); f != nil {
		ls.store(a, f.vals[0])
	}
}

// boolFlagStore replaces a constant stored to a flag with the flag's one value for it.
func (pc *passContext) boolFlagStore(st *ssa.Store, ls *lockState) {
	a, ok := st.Addr.(*ssa.Alloc)
	if !ok {
		return
	}
	if f := pc.boolFlagOf(a); f != nil {
		if constant.BoolVal(st.Val.(*ssa.Const).Value) {
			ls.store(a, f.vals[1])
		} else {
			ls.store(a, f.vals[0])
		}
	}
}

// boolFlagSucc returns the successor of a literal's entry If on a flag, where the walk binds the
// literal's free variable to the flag and holds a constant for it; otherwise nil, and both arms are walked.
func (pc *passContext) boolFlagSucc(block *ssa.BasicBlock, ls *lockState) *ssa.BasicBlock {
	if block.Index != 0 || len(block.Succs) != 2 {
		return nil
	}
	ifi, ok := block.Instrs[len(block.Instrs)-1].(*ssa.If)
	if !ok {
		return nil
	}
	load, ok := ifi.Cond.(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return nil
	}
	fv, ok := load.X.(*ssa.FreeVar)
	if !ok {
		return nil
	}
	// The flag is found from the literal's creation before any stored read: a literal that stores
	// to its own free variable, as an unlock-once closure does, does not mark it relevant.
	f := pc.boolFlagOfFreeVar(fv)
	if f == nil {
		return nil
	}
	ls.oracle.read(fv)
	if ls.stored[fv] != ssa.Value(f.alloc) {
		return nil
	}
	ls.oracle.read(f.alloc)
	a := f.alloc
	c, ok := ls.stored[a].(*ssa.Const)
	if !ok || (c != f.vals[0] && c != f.vals[1]) {
		return nil
	}
	if c == f.vals[1] {
		return block.Succs[0]
	}
	return block.Succs[1]
}

// familyFlags reports whether fn's family has a flag that is still followed.
func (pc *passContext) familyFlags(fn *ssa.Function) bool {
	for work := []*ssa.Function{familyRoot(fn)}; len(work) > 0; {
		f := work[len(work)-1]
		work = append(work[:len(work)-1], f.AnonFuncs...)
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				if a, ok := in.(*ssa.Alloc); ok && pc.boolFlagOf(a) != nil {
					return true
				}
			}
		}
	}
	return false
}

// flagsOff stops following flags in fn's whole family and drops the slots built with them.
func (pc *passContext) flagsOff(fn *ssa.Function) {
	if pc.flagOff == nil {
		pc.flagOff = make(map[*ssa.Function]bool)
	}
	root := familyRoot(fn)
	pc.flagOff[root] = true
	pc.dropFamilySlots(root)
}
