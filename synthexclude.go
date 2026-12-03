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
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// A method that takes its own receiver's lock cannot be called by anyone
// already holding it: the second acquisition deadlocks. That is exactly what
// +checklocksexclude states, and it is derivable from the body, so it is
// derived rather than restated.
//
// The derivation reports a caller holding a lock the method takes. It is not a
// proof: it does not see every way a method can take its lock, so an
// exclusion can be missed.
//
// The derivation is from the lock the body takes, never from how the method
// happens to be called. Nothing here counts call sites.

var (
	// enableSynthExcludes derives the exclusion of a self-locking method.
	// On by default: it only adds checking.
	enableSynthExcludes = true
)

func init() {
	Analyzer.Flags.BoolVar(&enableSynthExcludes, "synthexcludes", true,
		"derive the caller exclusion of a method that takes its own receiver's lock")
}

// selfLock describes a lock a method takes on its own receiver.
type selfLock struct {
	// field is the index of the lock field on the receiver's struct.
	field int

	// fieldList is the traversal from the receiver to the lock.
	fieldList fieldList

	// exclusive is set when the method takes the lock for writing.
	exclusive bool

	// mustRead is set when a reader takes the lock on every path.
	mustRead bool
}

// synthesizeExcludes derives and exports the exclusions of the package's
// methods.
func (pc *passContext) synthesizeExcludes(fns []*ssa.Function) {
	if !enableSynthExcludes {
		return
	}
	rs := newResolver()
	ft := newFlagTable(pc, fns).solve()
	found := pc.selfLockFixpoint(rs, fns, false, ft)
	foundNoGo := pc.selfLockFixpoint(newResolver(), fns, true, ft)
	pc.markReadReach(fns, found, ft)
	acq := newAcquireFirst(pc)
	kept := make(map[*ssa.Function]map[int]selfLock, len(found))
	for fn, locks := range found {
		kept[fn] = pc.withoutSpawnOnly(fn, locks, found, foundNoGo, acq)
	}
	readers := pc.relockReaders(fns, found, kept, ft)
	for fn, locks := range kept {
		pc.exportSynthesizedExcludes(fn, locks, readers[fn], ft)
	}
	pc.dumpSynthFacts(fns)
	rs.shadowReport(pc.pass.Pkg.Path())
}

// selfLockFixpoint derives the self locks of every method to a fixpoint. With noGo, a
// "go" instruction of a call contributes nothing; a literal started with "go" is
// still walked when the method waits for it.
//
// A fixpoint is needed because the property travels: a method that calls
// another method of the same receiver which takes the lock takes it too, and
// the callee may be analyzed after the caller. The set and each lock's mode
// only grow over a finite set of methods, so it settles.
func (pc *passContext) selfLockFixpoint(rs *resolver, fns []*ssa.Function, noGo bool, ft *flagTable) map[*ssa.Function]map[int]selfLock {
	found := make(map[*ssa.Function]map[int]selfLock)
	for round := 0; round < maxFixpointRounds; round++ {
		changed := false
		for _, fn := range fns {
			locks := pc.selfLocksOf(rs, fn, found, noGo, ft)
			if len(locks) == 0 {
				continue
			}
			// A lock that becomes exclusive in a later round still
			// has to reach callers, so the mode is compared too.
			if before, ok := found[fn]; ok && maps.EqualFunc(before, locks, func(a, b selfLock) bool { return a.exclusive == b.exclusive }) {
				continue
			}
			found[fn] = locks
			changed = true
		}
		if !changed {
			break
		}
	}
	return found
}

// selfLocksOf returns the locks of its own receiver that a method takes,
// directly or through a method of the same receiver.
func (pc *passContext) selfLocksOf(rs *resolver, fn *ssa.Function, found map[*ssa.Function]map[int]selfLock, noGo bool, ft *flagTable) map[int]selfLock {
	recv := receiverStruct(fn)
	if recv == nil {
		return nil
	}
	structType, ok := resolveStruct(recv.Type())
	if !ok || len(fn.Blocks) == 0 {
		return nil
	}
	out := make(map[int]selfLock)
	pc.collectSelfLocks(rs, fn, fn, recv, structType, nil, found, out, 0, noGo, false, ft)
	if len(out) == 0 {
		return nil
	}
	return out
}

// maxClosureDepth bounds the descent into nested closures.
const maxClosureDepth = 4

// collectSelfLocks walks a body and the closures it creates, recording the
// locks of the receiver it takes. A literal started with "go" is walked when the
// method waits after starting it, or when inGo says an enclosing one was.
func (pc *passContext) collectSelfLocks(rs *resolver, fn, body *ssa.Function, recv *ssa.Parameter, structType *types.Struct, captured map[*ssa.FreeVar]ssa.Value, found map[*ssa.Function]map[int]selfLock, out map[int]selfLock, depth int, noGo, inGo bool, ft *flagTable) {
	for _, block := range body.Blocks {
		for _, inst := range block.Instrs {
			call, ok := inst.(ssa.CallInstruction)
			if !ok {
				continue
			}
			if _, isGo := inst.(*ssa.Go); isGo && noGo {
				continue
			}
			common := call.Common()
			if isLockAcquire(pc.pass, common) {
				pc.noteDirectSelfLock(rs, call, recv, structType, captured, out)
				continue
			}
			// A method of the same receiver that takes the lock
			// takes it on this receiver too.
			callee := common.StaticCallee()
			if callee == nil || callee == fn {
				continue
			}
			if !callsOwnMethod(rs, call, recv, captured) {
				continue
			}
			for index, sl := range pc.calleeSelfLocks(callee, found) {
				if ft.skipsCall(callee, index, common) {
					continue
				}
				merge(out, index, sl)
			}
		}
	}
	if depth >= maxClosureDepth {
		return
	}
	for _, anon := range body.AnonFuncs {
		captures, spawned, starts := closureCaptures(body, anon, captured)
		if captures == nil || (spawned && (len(starts) == 0 || !(inGo || rs.goWaited(fn, recv, starts)))) {
			continue
		}
		pc.collectSelfLocks(rs, fn, anon, recv, structType, captures, found, out, depth+1, noGo, inGo || spawned, ft)
	}
}

// noteDirectSelfLock records a lock operation whose receiver is a lock field of
// this method's receiver.
func (pc *passContext) noteDirectSelfLock(rs *resolver, call ssa.CallInstruction, recv *ssa.Parameter, structType *types.Struct, captured map[*ssa.FreeVar]ssa.Value, out map[int]selfLock) {
	common := call.Common()
	args := common.Args
	if common.Method != nil {
		args = append([]ssa.Value{common.Value}, args...)
	}
	if len(args) == 0 {
		return
	}
	fa, ok := underlyingFieldAddr(args[0])
	if !ok {
		return
	}
	rs.shadowDirect(call, fa.X, recv, captured)
	if !rs.isReceiver(fa.X, recv) {
		return
	}
	if fa.Field >= structType.NumFields() {
		return
	}
	field := structType.Field(fa.Field)
	if !isLockTypeIn(pc.pass, field.Type()) {
		return
	}
	merge(out, fa.Field, selfLock{
		field:     fa.Field,
		fieldList: fieldList{pc.fieldEntryFor(field, fa.Field)},
		exclusive: lockOpIsWrite(common),
	})
}

// calleeSelfLocks returns the self locks of a callee, from this package's
// working set or from the fact a previously analyzed package exported.
func (pc *passContext) calleeSelfLocks(callee *ssa.Function, found map[*ssa.Function]map[int]selfLock) map[int]selfLock {
	if locks, ok := found[callee]; ok {
		return locks
	}
	// A callee outside this package carries its exclusions as facts
	// already, and the call site consults them in the ordinary way, so
	// there is nothing to propagate here.
	return nil
}

// merge folds a lock into the set, keeping the stronger exclusivity.
func merge(out map[int]selfLock, index int, sl selfLock) {
	if prev, ok := out[index]; ok {
		sl.exclusive = sl.exclusive || prev.exclusive
	}
	out[index] = sl
}

// callsOwnMethod reports whether a call is a method call on this receiver.
func callsOwnMethod(rs *resolver, call ssa.CallInstruction, recv *ssa.Parameter, captured map[*ssa.FreeVar]ssa.Value) bool {
	common := call.Common()
	args := common.Args
	if common.Method != nil {
		args = append([]ssa.Value{common.Value}, args...)
	}
	if len(args) == 0 {
		return false
	}
	rs.shadowOwn(call, args[0], recv, captured)
	return rs.isReceiver(args[0], recv)
}

// lockOpIsWrite reports whether a lock operation takes the lock for writing.
func lockOpIsWrite(common *ssa.CallCommon) bool {
	var fn *types.Func
	if common.Method != nil {
		fn = common.Method
	} else if sf, ok := common.Value.(*ssa.Function); ok && sf.Object() != nil {
		fn, _ = sf.Object().(*types.Func)
	}
	if fn == nil {
		return false
	}
	switch fn.Name() {
	case "Lock", "NestedLock":
		return true
	}
	return false
}

// receiverStruct returns the receiver parameter of a method.
func receiverStruct(fn *ssa.Function) *ssa.Parameter {
	if fn.Signature.Recv() == nil || len(fn.Params) == 0 {
		return nil
	}
	return fn.Params[0]
}

// exportSynthesizedExcludes adds the derived exclusions to a method's facts.
func (pc *passContext) exportSynthesizedExcludes(fn *ssa.Function, locks map[int]selfLock, readers map[int]bool, ft *flagTable) {
	funcObj, lff, _, changed := pc.planSynthesizedExcludes(fn, locks, readers, ft)
	if changed {
		pc.pass.ExportObjectFact(funcObj, lff)
	}
}

// planSynthesizedExcludes returns a method's facts with its derived exclusions
// and the locks whose exclusion is new. An annotation on the method wins; a
// lock in readers is excluded only for callers holding it for reading.
func (pc *passContext) planSynthesizedExcludes(fn *ssa.Function, locks map[int]selfLock, readers map[int]bool, ft *flagTable) (*types.Func, *lockFunctionFacts, map[int]bool, bool) {
	obj := fn.Object()
	if obj == nil {
		return nil, nil, nil, false
	}
	funcObj, ok := obj.(*types.Func)
	if !ok {
		return nil, nil, nil, false
	}
	var lff lockFunctionFacts
	pc.importLockFunctionFacts(funcObj, &lff)
	if lff.Ignore {
		return nil, nil, nil, false
	}
	recv := receiverStruct(fn)
	structType, ok := resolveStruct(recv.Type())
	if !ok {
		return nil, nil, nil, false
	}
	lff.ExcludedOnEntry = maps.Clone(lff.ExcludedOnEntry)
	created := make(map[int]bool)
	fk := &frameKeys{fn: fn}
	held := make(map[pathKey]struct{})
	for _, m := range []map[string]functionGuardInfo{lff.HeldOnEntry, lff.HeldOnExit} {
		for _, g := range m {
			if key, ok := fk.key(pc, g.Resolver); ok {
				held[key] = struct{}{}
			}
		}
	}
	excluded := make(map[pathKey]string)
	for name, g := range lff.ExcludedOnEntry {
		if key, ok := fk.key(pc, g.Resolver); ok {
			excluded[key] = name
		}
	}
	changed := false
	for index, sl := range locks {
		name := recv.Name() + "." + structType.Field(index).Name()
		guard := &parameterGuard{Index: 0, FieldList: sl.fieldList}
		if key, ok := fk.key(pc, guard); ok {
			if _, dup := held[key]; dup {
				continue
			}
			if declared, dup := excluded[key]; dup {
				info := lff.ExcludedOnEntry[declared]
				if info.Exclusive && (sl.exclusive || sl.mustRead) {
					info.Exclusive = false
					lff.ExcludedOnEntry[declared] = info
					changed = true
				}
				continue
			}
		}
		if _, held := lff.HeldOnEntry[name]; held {
			continue
		}
		if _, held := lff.HeldOnExit[name]; held {
			continue
		}
		if _, already := lff.ExcludedOnEntry[name]; already {
			continue
		}
		if lff.ExcludedOnEntry == nil {
			lff.ExcludedOnEntry = make(map[string]functionGuardInfo)
		}
		lff.ExcludedOnEntry[name] = functionGuardInfo{
			Resolver: guard,
			// A writer or an always-reader excludes a holder in any
			// mode; other readers exclude a writing holder only.
			Exclusive:   !sl.exclusive && !sl.mustRead,
			ReadersOnly: readers[index],
			Flag:        ft.fact(relockKey{fn, index}),
		}
		created[index] = true
		changed = true
	}
	return funcObj, &lff, created, changed
}

// closureCaptures returns the free variables of an anonymous function bound to
// the values the enclosing function passed, whether someone else runs it, and the
// "go" instructions that are its only starts. One that is invoked counts as run.
func closureCaptures(parent *ssa.Function, anon *ssa.Function, outer map[*ssa.FreeVar]ssa.Value) (map[*ssa.FreeVar]ssa.Value, bool, []*ssa.Go) {
	for _, block := range parent.Blocks {
		for _, inst := range block.Instrs {
			mc, ok := inst.(*ssa.MakeClosure)
			if !ok || mc.Fn != ssa.Value(anon) {
				continue
			}
			invoked, escapes := false, false
			var starts []*ssa.Go
			if refs := mc.Referrers(); refs != nil {
				for _, ref := range *refs {
					switch r := ref.(type) {
					case *ssa.Call:
						if r.Common().Value == ssa.Value(mc) {
							invoked = true
						} else {
							escapes = true
						}
					case *ssa.Defer:
						if r.Common().Value == ssa.Value(mc) {
							invoked = true
						} else {
							escapes = true
						}
					case *ssa.Go:
						if r.Common().Value == ssa.Value(mc) {
							starts = append(starts, r)
						} else {
							escapes = true
						}
					default:
						escapes = true
					}
				}
			}
			spawned := !invoked || escapes
			if invoked || escapes {
				starts = nil
			}
			captures := make(map[*ssa.FreeVar]ssa.Value, len(anon.FreeVars))
			for i, fv := range anon.FreeVars {
				if i < len(mc.Bindings) {
					captures[fv] = mc.Bindings[i]
				}
			}
			// A capture may itself be a free variable of the
			// enclosing closure.
			for fv, v := range outer {
				if _, ok := captures[fv]; !ok {
					captures[fv] = v
				}
			}
			return captures, spawned, starts
		}
	}
	return nil, false, nil
}

// waitScan is one search for a wait in the code a method runs.
type waitScan struct {
	rs    *resolver
	pkg   *ssa.Package
	seen  map[waitKey]bool
	depth int
}

// waitKey is a function scanned for a wait on one receiver-derived parameter
// (for a closure, its enclosing function's), at one closure depth.
type waitKey struct {
	fn    *ssa.Function
	param *ssa.Parameter
	depth int
}

// goWaited reports whether the method waits after it starts a literal with one
// of the go instructions.
func (rs *resolver) goWaited(fn *ssa.Function, recv *ssa.Parameter, starts []*ssa.Go) bool {
	w := &waitScan{rs: rs, pkg: fn.Pkg, seen: make(map[waitKey]bool)}
	for _, s := range starts {
		if w.waitsAfter(fn, s.Parent(), s, recv) {
			return true
		}
	}
	return false
}

// waitsAfter reports whether a wait follows in in f, or, when f is a closure the
// method calls in place, after a call of f in the function that holds it.
func (w *waitScan) waitsAfter(root, f *ssa.Function, in ssa.Instruction, recv *ssa.Parameter) bool {
	if w.tailWaits(f, in, recv) {
		return true
	}
	p := f.Parent()
	if f == root || p == nil {
		return false
	}
	for _, block := range p.Blocks {
		for _, inst := range block.Instrs {
			if call, ok := inst.(*ssa.Call); ok && call.Common().StaticCallee() == f && w.waitsAfter(root, p, call, recv) {
				return true
			}
		}
	}
	return false
}

// tailWaits reports whether a wait runs after in in f: later in its block, in a
// block reachable from it that does not dominate it, or in a defer on a path
// through it.
func (w *waitScan) tailWaits(f *ssa.Function, in ssa.Instruction, recv *ssa.Parameter) bool {
	b := in.Block()
	for _, rest := range b.Instrs[slices.Index(b.Instrs, in)+1:] {
		if w.instrWaits(rest, recv) {
			return true
		}
	}
	seen := map[*ssa.BasicBlock]bool{}
	work := slices.Clone(b.Succs)
	for len(work) > 0 {
		blk := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[blk] {
			continue
		}
		seen[blk] = true
		if !blk.Dominates(b) {
			for _, rest := range blk.Instrs {
				if w.instrWaits(rest, recv) {
					return true
				}
			}
		}
		work = append(work, blk.Succs...)
	}
	for _, blk := range f.Blocks {
		for _, d := range blk.Instrs {
			if _, ok := d.(*ssa.Defer); ok && (runsBefore(d, in) || runsBefore(in, d)) && w.instrWaits(d, recv) {
				return true
			}
		}
	}
	return false
}

// instrWaits reports whether an instruction blocks for another goroutine, or
// calls code that does.
func (w *waitScan) instrWaits(in ssa.Instruction, recv *ssa.Parameter) bool {
	switch x := in.(type) {
	case *ssa.Go:
		return false
	case *ssa.Send:
		return true
	case *ssa.Select:
		return x.Blocking
	case *ssa.UnOp:
		return x.Op == token.ARROW
	case ssa.CallInstruction:
		return w.callWaits(x.Common(), recv)
	}
	return false
}

// callWaits reports whether a call is a wait, runs a closure that waits, or
// hands the receiver to a function of the package that waits.
func (w *waitScan) callWaits(common *ssa.CallCommon, recv *ssa.Parameter) bool {
	if waitCall(common) {
		return true
	}
	callee := common.StaticCallee()
	if callee == nil {
		return false
	}
	if callee.Parent() != nil {
		if w.depth >= maxClosureDepth {
			return false
		}
		w.depth++
		defer func() { w.depth-- }()
		return w.bodyWaits(callee, recv)
	}
	if callee.Pkg != w.pkg {
		return false
	}
	for i, arg := range common.Args {
		if i < len(callee.Params) && w.rs.isReceiver(arg, recv) && w.bodyWaits(callee, callee.Params[i]) {
			return true
		}
	}
	return false
}

// bodyWaits reports whether any instruction of fn waits, once per function,
// receiver parameter and depth.
func (w *waitScan) bodyWaits(fn *ssa.Function, recv *ssa.Parameter) bool {
	key := waitKey{fn, recv, w.depth}
	if w.seen[key] {
		return false
	}
	w.seen[key] = true
	for _, block := range fn.Blocks {
		for _, in := range block.Instrs {
			if w.instrWaits(in, recv) {
				return true
			}
		}
	}
	return false
}

// waitCall reports whether a call is a Wait: a method, an interface method, a
// bound or thunk form, or a function of that name.
func waitCall(common *ssa.CallCommon) bool {
	if common.IsInvoke() {
		return common.Method.Name() == "Wait"
	}
	callee := common.StaticCallee()
	if callee == nil {
		return false
	}
	return waitsCallee(callee) || (callee.Name() == "Wait" && callee.Signature.Recv() == nil)
}
