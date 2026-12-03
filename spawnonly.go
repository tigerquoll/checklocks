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
	"strings"

	"golang.org/x/tools/go/ssa"
)

// A method that takes a lock only in goroutines it starts, and never waits, cannot deadlock a
// caller holding it. The check is default-deny: any use of the receiver it does not
// recognise keeps the derived exclusion.

// withoutSpawnOnly drops from locks those a method takes only in goroutines it
// starts and does not wait for.
func (pc *passContext) withoutSpawnOnly(fn *ssa.Function, locks map[int]selfLock, found, foundNoGo map[*ssa.Function]map[int]selfLock, acq *acquireFirst) map[int]selfLock {
	kept := locks
	for index := range locks {
		if _, direct := foundNoGo[fn][index]; direct || !pc.spawnOnly(fn, index, found, acq) {
			continue
		}
		if len(kept) == len(locks) {
			kept = maps.Clone(locks)
		}
		delete(kept, index)
	}
	return kept
}

// spawnStep is an instruction of a function on the way to a spawn point: the
// spawning "go", or a call or defer of a function that contains one.
type spawnStep struct {
	fn *ssa.Function
	in ssa.CallInstruction
}

// spawnGate holds one spawnOnly query: the code the receiver reaches and the
// spawn points found in it.
type spawnGate struct {
	pc    *passContext
	m     *ssa.Function
	named *types.Named
	st    *types.Struct
	field int
	found map[*ssa.Function]map[int]selfLock
	acq   *acquireFirst

	ptrs   map[ssa.Value]bool
	cells  map[ssa.Value]bool
	gated  map[*ssa.Function]ssa.Value
	callee map[ssa.CallInstruction]*ssa.Function
	spawns map[ssa.CallInstruction]bool

	steps     []spawnStep
	reach     map[*ssa.Function]bool
	active    map[*ssa.Function]bool
	recursive bool
	bodyOK    map[*ssa.Function]bool
}

// spawnOnly reports whether every acquire of the lock field in m is in a goroutine m starts and nothing m runs afterwards can wait for it.
func (pc *passContext) spawnOnly(m *ssa.Function, field int, found map[*ssa.Function]map[int]selfLock, acq *acquireFirst) bool {
	recv := receiverStruct(m)
	if recv == nil {
		return false
	}
	ptr, ok := types.Unalias(recv.Type()).(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(ptr.Elem()).(*types.Named)
	if !ok {
		return false
	}
	st, ok := resolveStruct(recv.Type())
	if !ok || field >= st.NumFields() || m.Pkg == nil {
		return false
	}
	g := &spawnGate{
		pc: pc, m: m, named: named, st: st, field: field, found: found, acq: acq,
		ptrs:   make(map[ssa.Value]bool),
		cells:  make(map[ssa.Value]bool),
		gated:  make(map[*ssa.Function]ssa.Value),
		callee: make(map[ssa.CallInstruction]*ssa.Function),
		spawns: make(map[ssa.CallInstruction]bool),
		reach:  make(map[*ssa.Function]bool),
		active: make(map[*ssa.Function]bool),
		bodyOK: make(map[*ssa.Function]bool),
	}
	if !g.gate(m, recv) || !g.reaches(m) || g.recursive {
		return false
	}
	for _, s := range g.steps {
		if !g.tailOK(s) {
			return false
		}
	}
	return true
}

// gate checks every use of the value the function was handed and every
// instruction of the function, and does the same for each function it hands it on to.
func (g *spawnGate) gate(fn *ssa.Function, root ssa.Value) bool {
	if prev, ok := g.gated[fn]; ok {
		return prev == root
	}
	if len(fn.Blocks) == 0 {
		return false
	}
	g.gated[fn] = root
	if _, isCell := root.(*ssa.FreeVar); isCell {
		return g.useCell(root) && g.scan(fn)
	}
	g.ptrs[root] = true
	return g.usePtr(root) && g.scan(fn)
}

// usePtr checks the uses of a value that is the receiver pointer.
func (g *spawnGate) usePtr(v ssa.Value) bool {
	refs := v.Referrers()
	if refs == nil {
		return true
	}
	for _, r := range *refs {
		switch x := r.(type) {
		case *ssa.FieldAddr:
			if !g.useField(x) {
				return false
			}
		case *ssa.BinOp:
			if x.Op != token.EQL && x.Op != token.NEQ {
				return false
			}
		case *ssa.Store:
			if !g.spill(x, v) {
				return false
			}
		case *ssa.Call, *ssa.Defer, *ssa.Go:
			if !g.useAsArg(r.(ssa.CallInstruction), v) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// spill checks the store of the receiver into its own local, and that local's uses.
func (g *spawnGate) spill(st *ssa.Store, v ssa.Value) bool {
	alloc, ok := st.Addr.(*ssa.Alloc)
	if !ok || st.Val != v {
		return false
	}
	if only, ok := singleStore(alloc); !ok || only != v {
		return false
	}
	return g.useCell(alloc)
}

// useCell checks the uses of the local the receiver is spilled to, or of a
// free variable bound to it.
func (g *spawnGate) useCell(cell ssa.Value) bool {
	g.cells[cell] = true
	refs := cell.Referrers()
	if refs == nil {
		return true
	}
	for _, r := range *refs {
		switch x := r.(type) {
		case *ssa.Store:
			if _, isAlloc := cell.(*ssa.Alloc); !isAlloc || x.Addr != cell || !g.ptrs[x.Val] {
				return false
			}
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != cell {
				return false
			}
			g.ptrs[x] = true
			if !g.usePtr(x) {
				return false
			}
		case *ssa.MakeClosure:
			if !g.bindsCell(x, cell) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// bindsCell checks a closure created over the cell.
func (g *spawnGate) bindsCell(mc *ssa.MakeClosure, cell ssa.Value) bool {
	fn, ok := mc.Fn.(*ssa.Function)
	if !ok {
		return false
	}
	idx := -1
	for i, b := range mc.Bindings {
		if b != cell {
			continue
		}
		if idx >= 0 {
			return false
		}
		idx = i
	}
	if idx < 0 || idx >= len(fn.FreeVars) {
		return false
	}
	return g.useClosure(mc, fn, fn.FreeVars[idx])
}

// useClosure checks that a closure value is only called, deferred or started.
func (g *spawnGate) useClosure(v ssa.Value, fn *ssa.Function, fv *ssa.FreeVar) bool {
	refs := v.Referrers()
	if refs == nil {
		return true
	}
	for _, r := range *refs {
		switch x := r.(type) {
		case *ssa.ChangeType:
			if !g.useClosure(x, fn, fv) {
				return false
			}
		case *ssa.Call, *ssa.Defer, *ssa.Go:
			call := r.(ssa.CallInstruction)
			common := call.Common()
			if common.Value != v || common.Method != nil || slices.Contains(common.Args, v) {
				return false
			}
			if _, spawned := r.(*ssa.Go); spawned {
				if !g.goLiteralOK(fn) {
					return false
				}
				continue
			}
			g.callee[call] = fn
			if !g.gate(fn, fv) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// useAsArg checks the receiver handed to a call.
func (g *spawnGate) useAsArg(call ssa.CallInstruction, v ssa.Value) bool {
	common := call.Common()
	idx := -1
	for i, a := range common.Args {
		if a != v {
			continue
		}
		if idx >= 0 {
			return false
		}
		idx = i
	}
	if idx < 0 || common.Value == v {
		return false
	}
	if goCall, ok := call.(*ssa.Go); ok {
		return g.noteGoSpawn(goCall, idx, v)
	}
	callee, ok := common.Value.(*ssa.Function)
	if !ok || callee.Pkg != g.m.Pkg || callee.Synthetic != "" || idx >= len(callee.Params) || !types.Identical(callee.Params[idx].Type(), v.Type()) {
		return false
	}
	g.callee[call] = callee
	return g.gate(callee, callee.Params[idx])
}

// noteGoSpawn accepts only a "go" of a method of the receiver that cannot release the
// lock before taking it, and records it as a spawn point when it takes the lock.
func (g *spawnGate) noteGoSpawn(call *ssa.Go, idx int, v ssa.Value) bool {
	callee, ok := call.Call.Value.(*ssa.Function)
	if !ok || idx != 0 || callee.Signature.Recv() == nil || len(callee.Params) == 0 || !types.Identical(callee.Params[0].Type(), v.Type()) {
		return false
	}
	if g.acq.summary(callee, callee.Params[0], g.field) == readDead {
		return false
	}
	if _, takes := g.found[callee][g.field]; takes {
		g.spawns[call] = true
	}
	return true
}

// goLiteralOK reports whether a literal started with "go" cannot release the lock
// before taking it. It is read against the receiver its outermost function was gated on.
func (g *spawnGate) goLiteralOK(lit *ssa.Function) bool {
	outer := lit
	for outer.Parent() != nil {
		outer = outer.Parent()
	}
	root, ok := g.gated[outer].(*ssa.Parameter)
	return ok && g.acq.summary(lit, root, g.field) != readDead
}

// useField checks the address of a field of the receiver. Only the address of
// a lock field is followed.
func (g *spawnGate) useField(fa *ssa.FieldAddr) bool {
	if fa.Field >= g.st.NumFields() {
		return false
	}
	ft := g.st.Field(fa.Field).Type()
	if !isLockTypeIn(g.pc.pass, ft) {
		return true
	}
	refs := fa.Referrers()
	if refs == nil {
		return true
	}
	for _, r := range *refs {
		switch x := r.(type) {
		case *ssa.Call, *ssa.Defer, *ssa.Go:
			if !g.lockUse(r.(ssa.CallInstruction), fa, fa.Field) {
				return false
			}
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != fa {
				return false
			}
			switch ft.Underlying().(type) {
			case *types.Pointer, *types.Interface:
			default:
				return false
			}
			loaded := x.Referrers()
			if loaded == nil || len(*loaded) != 1 {
				return false
			}
			call, ok := (*loaded)[0].(ssa.CallInstruction)
			if !ok || !g.lockUse(call, x, fa.Field) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// lockUse checks a lock operation on recv, which is the lock field. A call or
// defer on the field being derived is refused; a "go" that acquires it is a spawn point.
func (g *spawnGate) lockUse(call ssa.CallInstruction, recv ssa.Value, field int) bool {
	common := call.Common()
	_, op, got, ok := lockCallSite(g.pc.pass, common)
	if !ok {
		got, ok = tryLockRecv(g.pc, common)
	}
	if !ok || got != recv {
		return false
	}
	if field != g.field {
		return true
	}
	if _, isGo := call.(*ssa.Go); isGo && op == opAcquire {
		g.spawns[call] = true
		return true
	}
	return false
}

// tryLockRecv returns the lock a TryLock or TryRLock call is made on.
func tryLockRecv(pc *passContext, common *ssa.CallCommon) (ssa.Value, bool) {
	var fn *types.Func
	var recv ssa.Value
	if common.Method != nil {
		fn, recv = common.Method, common.Value
	} else if sf, ok := common.Value.(*ssa.Function); ok && sf.Object() != nil && len(common.Args) > 0 {
		fn, _ = sf.Object().(*types.Func)
		recv = common.Args[0]
	}
	if fn == nil || (fn.Name() != "TryLock" && fn.Name() != "TryRLock") || !isStandardLock(pc.pass, fn) {
		return nil, false
	}
	return recv, true
}

// scan checks every instruction of a function the receiver reaches.
func (g *spawnGate) scan(fn *ssa.Function) bool {
	for _, block := range fn.Blocks {
		for _, in := range block.Instrs {
			switch x := in.(type) {
			case ssa.CallInstruction:
				common := x.Common()
				if common.Method != nil && g.stray(common.Value) {
					return false
				}
				if slices.ContainsFunc(common.Args, g.stray) {
					return false
				}
				if _, isGo := in.(*ssa.Go); !isGo && !g.callAllowed(common) {
					return false
				}
			case *ssa.FieldAddr:
				if g.stray(x.X) && x.Field < g.st.NumFields() && isLockTypeIn(g.pc.pass, g.st.Field(x.Field).Type()) {
					return false
				}
			case *ssa.MakeInterface:
				if g.stray(x.X) {
					return false
				}
			case *ssa.MakeClosure:
				if slices.ContainsFunc(x.Bindings, g.stray) {
					return false
				}
			case *ssa.Send:
				return false
			case *ssa.Select:
				if x.Blocking {
					return false
				}
			case *ssa.UnOp:
				if x.Op == token.ARROW {
					return false
				}
			}
		}
	}
	return true
}

// callAllowed reports whether code the receiver reaches may make a call: a builtin, an interface
// call or a static callee that is not a bound method, a Wait, a lock-named call or an acquire
// otherAcquireOK refuses. A static callee that is not gated is allowed without its body being read.
func (g *spawnGate) callAllowed(common *ssa.CallCommon) bool {
	if _, ok := common.Value.(*ssa.Builtin); ok {
		return true
	}
	if common.IsInvoke() {
		return common.Method.Name() != "Wait" && g.lockNamedOK(common)
	}
	callee := common.StaticCallee()
	if callee == nil || strings.HasSuffix(callee.Name(), "$bound") || waitsCallee(callee) {
		return false
	}
	return g.lockNamedOK(common)
}

// lockNamedOK refuses a call named like an acquire unless it is a recognised one that
// otherAcquireOK accepts.
func (g *spawnGate) lockNamedOK(common *ssa.CallCommon) bool {
	if lockNamedCall(common) {
		if _, acquire := g.acquireOf(common); !acquire {
			return false
		}
	}
	return g.otherAcquireOK(common)
}

// lockNamedCall reports whether a call carries the name of an acquire or a try-lock.
func lockNamedCall(common *ssa.CallCommon) bool {
	name := calledName(common)
	return lockOpName(name) == opAcquire || name == "TryLock" || name == "TryRLock"
}

// calledName returns the name of the function or method a call names.
func calledName(common *ssa.CallCommon) string {
	if common.Method != nil {
		return common.Method.Name()
	}
	callee := common.StaticCallee()
	if callee == nil {
		return ""
	}
	if obj := callee.Object(); obj != nil {
		return obj.Name()
	}
	return strings.TrimSuffix(strings.TrimSuffix(callee.Name(), "$thunk"), "$bound")
}

// waitsCallee reports whether a static callee is a Wait method, or its bound or
// thunk form.
func waitsCallee(callee *ssa.Function) bool {
	switch callee.Name() {
	case "Wait$bound", "Wait$thunk":
		return true
	case "Wait":
		return callee.Signature.Recv() != nil
	}
	return false
}

// otherAcquireOK reports whether a call is not an acquire of a lock other than
// a plain sync mutex field of the receiver. Such a lock may be the one a caller
// holds, so taking it before the spawn deadlocks that caller.
func (g *spawnGate) otherAcquireOK(common *ssa.CallCommon) bool {
	got, acquire := g.acquireOf(common)
	if !acquire {
		return true
	}
	fa, ok := got.(*ssa.FieldAddr)
	if !ok || !isSyncMutex(deref(fa.Type())) || !isSyncMutex(g.st.Field(g.field).Type()) {
		return false
	}
	for {
		if g.ptrs[fa.X] {
			return true
		}
		next, ok := fa.X.(*ssa.FieldAddr)
		if !ok {
			return false
		}
		if _, isStruct := deref(next.Type()).Underlying().(*types.Struct); !isStruct {
			return false
		}
		fa = next
	}
}

// acquireOf returns the lock a call acquires, taking TryLock as an acquire.
func (g *spawnGate) acquireOf(common *ssa.CallCommon) (ssa.Value, bool) {
	if _, op, got, ok := lockCallSite(g.pc.pass, common); ok {
		return got, op == opAcquire
	}
	return tryLockRecv(g.pc, common)
}

// isSyncMutex reports whether t is sync.Mutex or sync.RWMutex.
func isSyncMutex(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "sync" {
		return false
	}
	return named.Obj().Name() == "Mutex" || named.Obj().Name() == "RWMutex"
}

// deref returns the element type of a pointer type.
func deref(t types.Type) types.Type {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		return p.Elem()
	}
	return t
}

// stray reports whether v is not derived from the receiver but is a value of its type.
func (g *spawnGate) stray(v ssa.Value) bool {
	return !g.ptrs[v] && !g.cells[v] && g.ownNest(v.Type())
}

// ownNest reports whether t is the receiver's named type, or a pointer, slice,
// array, map or channel of it, to any depth.
func (g *spawnGate) ownNest(t types.Type) bool {
	for {
		switch x := types.Unalias(t).(type) {
		case *types.Pointer:
			t = x.Elem()
		case *types.Slice:
			t = x.Elem()
		case *types.Array:
			t = x.Elem()
		case *types.Chan:
			t = x.Elem()
		case *types.Map:
			if g.ownNest(x.Key()) {
				return true
			}
			t = x.Elem()
		default:
			return types.Identical(x, g.named)
		}
	}
}

// reaches reports whether fn holds a spawn point, directly or through a gated
// callee, and records the instruction of each function that starts one.
func (g *spawnGate) reaches(fn *ssa.Function) bool {
	if done, ok := g.reach[fn]; ok {
		return done
	}
	if g.active[fn] {
		g.recursive = true
		return false
	}
	g.active[fn] = true
	found := false
	for _, block := range fn.Blocks {
		for _, in := range block.Instrs {
			switch x := in.(type) {
			case *ssa.Go:
				if g.spawns[x] {
					g.steps = append(g.steps, spawnStep{fn, x})
					found = true
				}
			case *ssa.Call, *ssa.Defer:
				call := in.(ssa.CallInstruction)
				if callee := g.callee[call]; callee != nil && g.reaches(callee) {
					g.steps = append(g.steps, spawnStep{fn, call})
					found = true
				}
			}
		}
	}
	delete(g.active, fn)
	g.reach[fn] = found
	return found
}

// spawnInstrs counts the instructions of fn that start a spawn.
func (g *spawnGate) spawnInstrs(fn *ssa.Function) int {
	n := 0
	for _, s := range g.steps {
		if s.fn == fn {
			n++
		}
	}
	return n
}

// tailOK checks everything that runs after a spawn step.
func (g *spawnGate) tailOK(s spawnStep) bool {
	if d, ok := s.in.(*ssa.Defer); ok {
		return g.deferTailOK(s.fn, d)
	}
	return g.afterOK(s.fn, s.in)
}

// afterOK checks what runs in fn after a "go" or a call in it.
func (g *spawnGate) afterOK(fn *ssa.Function, in ssa.CallInstruction) bool {
	block := in.Block()
	if g.pc.cfgOf(fn).cyclic[block] {
		return false
	}
	i := slices.Index(block.Instrs, ssa.Instruction(in))
	for _, rest := range block.Instrs[i+1:] {
		if !g.instrOK(rest) {
			return false
		}
	}
	if !g.reachOK(fn, block.Succs) {
		return false
	}
	if fn.Recover != nil && !g.reachOK(fn, []*ssa.BasicBlock{fn.Recover}) {
		return false
	}
	for _, b := range fn.Blocks {
		for _, rest := range b.Instrs {
			if d, ok := rest.(*ssa.Defer); ok && !g.instrOK(d) {
				return false
			}
		}
	}
	return true
}

// deferTailOK checks what runs after a spawn made by a deferred call: the
// defers pushed before it, and the recovery path. A spawning defer must be the
// function's only spawn and run once.
func (g *spawnGate) deferTailOK(fn *ssa.Function, d *ssa.Defer) bool {
	if g.pc.cfgOf(fn).cyclic[d.Block()] || g.spawnInstrs(fn) != 1 {
		return false
	}
	if fn.Recover != nil && !g.reachOK(fn, []*ssa.BasicBlock{fn.Recover}) {
		return false
	}
	for _, b := range fn.Blocks {
		for _, in := range b.Instrs {
			if d2, ok := in.(*ssa.Defer); ok && d2 != d && runsBefore(d2, d) && !g.instrOK(d2) {
				return false
			}
		}
	}
	return true
}

// runsBefore reports whether a runs before b on some path.
func runsBefore(a, b ssa.Instruction) bool {
	if a.Block() == b.Block() {
		return slices.Index(a.Block().Instrs, a) < slices.Index(a.Block().Instrs, b)
	}
	seen := map[*ssa.BasicBlock]bool{}
	work := slices.Clone(a.Block().Succs)
	for len(work) > 0 {
		blk := work[len(work)-1]
		work = work[:len(work)-1]
		if blk == b.Block() {
			return true
		}
		if !seen[blk] {
			seen[blk] = true
			work = append(work, blk.Succs...)
		}
	}
	return false
}

// reachOK checks the blocks reachable from the given ones.
func (g *spawnGate) reachOK(fn *ssa.Function, starts []*ssa.BasicBlock) bool {
	cyclic := g.pc.cfgOf(fn).cyclic
	seen := map[*ssa.BasicBlock]bool{}
	work := slices.Clone(starts)
	for len(work) > 0 {
		blk := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[blk] {
			continue
		}
		seen[blk] = true
		if cyclic[blk] {
			return false
		}
		for _, in := range blk.Instrs {
			if !g.instrOK(in) {
				return false
			}
		}
		work = append(work, blk.Succs...)
	}
	return true
}

// instrOK reports whether an instruction cannot block on the goroutine
// started before it.
func (g *spawnGate) instrOK(in ssa.Instruction) bool {
	switch x := in.(type) {
	case *ssa.Go, *ssa.Return, *ssa.Jump, *ssa.If, *ssa.Phi, *ssa.Store, *ssa.MapUpdate, *ssa.RunDefers, *ssa.Panic:
		return true
	case ssa.CallInstruction:
		return g.callOK(x)
	case *ssa.UnOp:
		return x.Op != token.ARROW
	case ssa.Value:
		return true
	}
	return false
}

// callOK reports whether a call or defer in the tail cannot block: a builtin,
// a lock release, or a function handed the receiver whose whole body cannot.
func (g *spawnGate) callOK(call ssa.CallInstruction) bool {
	common := call.Common()
	if _, ok := common.Value.(*ssa.Builtin); ok {
		return true
	}
	if _, op, _, ok := lockCallSite(g.pc.pass, common); ok && op == opRelease {
		return true
	}
	callee := g.callee[call]
	if callee == nil {
		return false
	}
	if ok, seen := g.bodyOK[callee]; seen {
		return ok
	}
	g.bodyOK[callee] = false
	cyclic := g.pc.cfgOf(callee).cyclic
	for _, block := range callee.Blocks {
		if cyclic[block] {
			return false
		}
		for _, in := range block.Instrs {
			if !g.instrOK(in) {
				return false
			}
		}
	}
	g.bodyOK[callee] = true
	return true
}

// acquireFirst summarises, per function and lock field, whether the function can release
// the lock before it first takes it. A summary is dead if it can release first, proven if every
// return follows an acquire that no recovery can skip, and clean otherwise.
type acquireFirst struct {
	e      *relockEngine
	memo   map[acqKey]readState
	active map[acqKey]bool
}

// acqKey is one summary: a function or literal, the receiver it is read against, and the lock field.
type acqKey struct {
	fn    *ssa.Function
	recv  *ssa.Parameter
	field int
}

func newAcquireFirst(pc *passContext) *acquireFirst {
	return &acquireFirst{
		e:      &relockEngine{pc: pc, rs: newResolver()},
		memo:   make(map[acqKey]readState),
		active: make(map[acqKey]bool),
	}
}

// summary returns the summary of fn against recv. A call into a cycle is dead.
func (a *acquireFirst) summary(fn *ssa.Function, recv *ssa.Parameter, field int) readState {
	k := acqKey{fn, recv, field}
	if s, ok := a.memo[k]; ok {
		return s
	}
	if recv == nil || a.active[k] || len(fn.Blocks) == 0 {
		return readDead
	}
	a.active[k] = true
	out, reachable := flowBlocks(fn, func(b *ssa.BasicBlock, s readState) readState {
		for _, inst := range b.Instrs {
			if s != readClean {
				break
			}
			s = a.step(recv, field, inst)
		}
		return s
	})
	delete(a.active, k)
	res := readProven
	capped := fn.Recover != nil && !a.e.deferSafe(fn)
	returned := false
	for _, b := range fn.Blocks {
		if !reachable[b.Index] {
			continue
		}
		if out[b.Index] == readDead {
			res = readDead
			break
		}
		if _, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok {
			returned = true
			if out[b.Index] != readProven {
				res = readClean
			}
		}
	}
	if res == readProven && (!returned || capped) {
		res = readClean
	}
	a.memo[k] = res
	return res
}

// step moves a path that has not yet touched the lock across one instruction.
func (a *acquireFirst) step(recv *ssa.Parameter, field int, inst ssa.Instruction) readState {
	e := a.e
	switch x := inst.(type) {
	case *ssa.FieldAddr:
		if x.Field == field && e.strayLockUse(x, recv) && !lockOpsOnly(e.pc, x) {
			return readDead
		}
		return readClean
	case *ssa.Store:
		if types.Identical(x.Addr.Type(), recv.Type()) && e.rs.isReceiver(x.Addr, recv) {
			return readDead
		}
		return readClean
	case *ssa.MakeClosure:
		if anon, ok := x.Fn.(*ssa.Function); ok && anon.Parent() != nil {
			return unlessDead(a.summary(anon, recv, field))
		}
		if callee := e.boundOwnMethod(x, recv); callee != nil {
			return unlessDead(a.summary(callee, receiverStruct(callee), field))
		}
		return readClean
	}
	call, ok := inst.(ssa.CallInstruction)
	if !ok {
		return readClean
	}
	_, plain := inst.(*ssa.Call)
	common := call.Common()
	if heldInReceiver(e, common, recv) {
		return readDead
	}
	callee := e.ownCallee(common, recv)
	hasBody := callee != nil && len(callee.Blocks) > 0
	if _, op, rv, ok := lockCallSite(e.pc.pass, common); ok {
		fa, ok := underlyingFieldAddr(rv)
		if !ok && e.rs.isReceiver(rv, recv) {
			if !hasBody {
				return readDead
			}
			return a.ownCall(callee, common, recv, field, plain)
		}
		if !ok || fa.Field != field {
			return readClean
		}
		if !e.rs.isReceiver(fa.X, recv) {
			if types.Identical(deref(fa.X.Type()), deref(recv.Type())) {
				return readDead
			}
			return readClean
		}
		if plain && op == opAcquire {
			return readProven
		}
		return readDead
	}
	if hasBody {
		return a.ownCall(callee, common, recv, field, plain)
	}
	if lockNamedCall(common) || e.handsReceiver(common, recv) {
		return readDead
	}
	return readClean
}

// ownCall judges a call of an own method with a body: dead if it hands the receiver on or its
// summary is dead, the summary if the call is plain, and clean otherwise.
func (a *acquireFirst) ownCall(callee *ssa.Function, common *ssa.CallCommon, recv *ssa.Parameter, field int, plain bool) readState {
	if slices.ContainsFunc(common.Args[1:], func(v ssa.Value) bool { return a.e.rs.isReceiver(v, recv) }) {
		return readDead
	}
	s := a.summary(callee, receiverStruct(callee), field)
	if s == readDead || plain {
		return s
	}
	return readClean
}

// heldInReceiver reports whether a call's function value is loaded from a field of the receiver.
func heldInReceiver(e *relockEngine, common *ssa.CallCommon, recv *ssa.Parameter) bool {
	load, ok := common.Value.(*ssa.UnOp)
	if !ok || common.Method != nil || load.Op != token.MUL {
		return false
	}
	fa, ok := load.X.(*ssa.FieldAddr)
	return ok && e.rs.isReceiver(fa.X, recv)
}

// unlessDead maps a summary to the state after creating the function it describes.
func unlessDead(s readState) readState {
	if s == readDead {
		return readDead
	}
	return readClean
}

// lockOpsOnly reports whether the address of a lock field is used only as the lock of calls
// or defers of lock operations, directly or through a pointer loaded from a pointer field.
func lockOpsOnly(pc *passContext, fa *ssa.FieldAddr) bool {
	_, isPtr := types.Unalias(deref(fa.Type())).(*types.Pointer)
	return onlyLockOps(pc, fa, isPtr)
}

func onlyLockOps(pc *passContext, v ssa.Value, loads bool) bool {
	refs := v.Referrers()
	if refs == nil {
		return true
	}
	for _, r := range *refs {
		switch x := r.(type) {
		case *ssa.DebugRef:
		case *ssa.Call, *ssa.Defer:
			common := r.(ssa.CallInstruction).Common()
			if _, _, rv, ok := lockCallSite(pc.pass, common); !ok || common.Method != nil || rv != v || slices.Contains(common.Args[1:], v) {
				return false
			}
		case *ssa.UnOp:
			if !loads || x.Op != token.MUL || !onlyLockOps(pc, x, false) {
				return false
			}
		default:
			return false
		}
	}
	return true
}
