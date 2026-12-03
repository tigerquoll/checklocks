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
func (pc *passContext) withoutSpawnOnly(fn *ssa.Function, locks map[int]selfLock, found, foundNoGo map[*ssa.Function]map[int]selfLock) map[int]selfLock {
	kept := locks
	for index := range locks {
		if _, direct := foundNoGo[fn][index]; direct || !pc.spawnOnly(fn, index, found) {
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
func (pc *passContext) spawnOnly(m *ssa.Function, field int, found map[*ssa.Function]map[int]selfLock) bool {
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
		pc: pc, m: m, named: named, st: st, field: field, found: found,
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
		g.noteGoSpawn(goCall, idx, v)
		return true
	}
	callee, ok := common.Value.(*ssa.Function)
	if !ok || callee.Pkg != g.m.Pkg || callee.Synthetic != "" || idx >= len(callee.Params) || !types.Identical(callee.Params[idx].Type(), v.Type()) {
		return false
	}
	g.callee[call] = callee
	return g.gate(callee, callee.Params[idx])
}

// noteGoSpawn records a "go" of a method of the receiver that takes the lock.
func (g *spawnGate) noteGoSpawn(call *ssa.Go, idx int, v ssa.Value) {
	callee, ok := call.Call.Value.(*ssa.Function)
	if !ok || idx != 0 || callee.Signature.Recv() == nil || len(callee.Params) == 0 || !types.Identical(callee.Params[0].Type(), v.Type()) {
		return
	}
	if _, takes := g.found[callee][g.field]; takes {
		g.spawns[call] = true
	}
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
