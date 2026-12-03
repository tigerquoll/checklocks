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
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strconv"

	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

// An object under construction is not shared, so its guards cannot be violated: nothing
// else can reach it to race with. The suppressions that state this by hand are the largest
// single family in an annotated code base, and each of them silences a line rather than the
// reason for it.
//
// Two annotations state the reason instead. A constructor declares that what it returns is
// unpublished, and a function declares that a parameter must arrive unpublished. Both are
// CHECKED — the first where it is written, the second at every call site — so an object is
// treated as unshared because something proved it, not because something asserted it.
//
// Everything the analysis does not understand publishes. A call with no summary, a value
// used in a way not on the table below, an interface dispatch: all of them end freshness,
// so the failure mode of not knowing is a report rather than a silence.
const (
	// checkLocksReturnsFresh declares that what a function returns cannot be reached by
	// any other goroutine yet:
	//
	//	// +checklocksreturnsfresh
	//	func newQueue() *Queue { ... }
	checkLocksReturnsFresh = "// +checklocksreturnsfresh"

	// checkLocksFresh declares that a parameter must arrive unpublished:
	//
	//	// +checklocksfresh:child
	//	func (q *Queue) addChild(child *Queue) { ... }
	checkLocksFresh = "// +checklocksfresh:"
)

// freshFacts records what a function says, and what it does, about unpublished objects.
type freshFacts struct {
	// ReturnsFresh says the returned object is unpublished: declared and checked, or
	// derived from the body.
	ReturnsFresh bool

	// FreshParams are the parameters declared to arrive unpublished, by index, with the
	// receiver as index zero. Checked at every call site.
	FreshParams []int

	// Publishes are the parameters the function may make reachable by another goroutine,
	// by index. This one is computed rather than declared, and it is what a caller
	// consults to know whether an object it passed is still its own afterwards.
	Publishes []int

	// Analyzed says the body was walked and Publishes is what it found. Without it the
	// absence of a fact would mean two different things — a function that publishes
	// nothing, and a function nothing was known about — and a caller has to treat the
	// second as publishing everything.
	Analyzed bool
}

func (*freshFacts) AFact() {}

func (f *freshFacts) String() string {
	s := ""
	if f.ReturnsFresh {
		s = "returnsfresh"
	}
	if f.Analyzed {
		s += " analyzed"
	}
	if len(f.FreshParams) > 0 {
		s += " fresh:" + intsString(f.FreshParams)
	}
	if len(f.Publishes) > 0 {
		s += " publishes:" + intsString(f.Publishes)
	}
	return s
}

// intsString renders a parameter index set for a fact string.
func intsString(in []int) string {
	out := ""
	for i, n := range in {
		if i > 0 {
			out += ","
		}
		out += strconv.Itoa(n)
	}
	return out
}

// isBoundMethod reports whether fn is the synthetic wrapper of a method value, which takes
// the method's parameters after the receiver.
func isBoundMethod(fn *ssa.Function) bool {
	if len(fn.FreeVars) != 1 || fn.Signature.Recv() != nil {
		return false
	}
	obj := funcObject(fn)
	return obj != nil && obj.Type().(*types.Signature).Recv() != nil
}

// hasIndex reports whether an index set contains n.
func hasIndex(in []int, n int) bool {
	for _, i := range in {
		if i == n {
			return true
		}
	}
	return false
}

// maxPublishRounds bounds the derivation fixpoint, which settles well inside it.
const maxPublishRounds = 100

// escapePoint is one place a value stops being unpublished.
type escapePoint struct {
	// inst is where it happens.
	inst ssa.Instruction
}

// freshState is what a function knows about the objects under construction in it.
type freshState struct {
	// escapes are the points at which each root stops being unpublished.
	escapes map[ssa.Value][]escapePoint

	// roots are the values that start out unpublished.
	roots map[ssa.Value]bool

	// order is the position of each instruction in its block.
	order map[ssa.Instruction]int

	// reaches[a][b] reports whether control can get from block a to block b.
	reaches map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool
}

// isFreshAt reports whether a value is still unpublished at an instruction.
func (fs *freshState) isFreshAt(v ssa.Value, at ssa.Instruction) bool {
	if fs == nil || at == nil {
		return false
	}
	root := freshRootOf(v)
	if !fs.roots[root] {
		return false
	}
	for _, e := range fs.escapes[root] {
		if fs.escapeReaches(root, e, at) {
			return false
		}
	}
	return true
}

// escapeReaches reports whether an escape of root can have happened by the time at runs. A
// deferred call runs at the return, so every other escape in the function precedes it. A
// goroutine runs concurrently, so an escape either side of its go statement can precede it.
func (fs *freshState) escapeReaches(root ssa.Value, e escapePoint, at ssa.Instruction) bool {
	def, _ := root.(ssa.Instruction)
	switch a := at.(type) {
	case *ssa.Defer:
		if e.inst != a {
			return true
		}
	case *ssa.Go:
		if e.inst != a {
			return fs.canReachSameObject(def, e.inst, a) || fs.canReachSameObject(def, a, e.inst)
		}
	}
	return fs.canReachSameObject(def, e.inst, at)
}

// canReachSameObject is canReach restricted to paths that do not run def again, since that
// makes a different object. A root without a defining instruction, such as a parameter, keeps canReach.
func (fs *freshState) canReachSameObject(def, from, to ssa.Instruction) bool {
	if !fs.canReach(from, to) {
		return false
	}
	if def == nil || def.Block() == nil || from.Block() == nil || to.Block() == nil {
		return true
	}
	db, fb, tb := def.Block(), from.Block(), to.Block()
	if !fs.reaches[db][db] {
		return true
	}
	if fb == tb && fs.order[from] < fs.order[to] && !(db == fb && fs.order[from] < fs.order[def] && fs.order[def] < fs.order[to]) {
		return true
	}
	// Otherwise the path leaves from's block and enters to's, through whole blocks that
	// must not include the one defining the root.
	if db == fb && fs.order[def] > fs.order[from] || db == tb && fs.order[def] < fs.order[to] {
		return false
	}
	seen := make(map[*ssa.BasicBlock]bool)
	work := slices.Clone(fb.Succs)
	for len(work) > 0 {
		b := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[b] {
			continue
		}
		seen[b] = true
		if b == tb {
			return true
		}
		if b != db {
			work = append(work, b.Succs...)
		}
	}
	return false
}

// canReach reports whether the first instruction can execute before the second.
func (fs *freshState) canReach(from, to ssa.Instruction) bool {
	fb, tb := from.Block(), to.Block()
	if fb == nil || tb == nil {
		return true // Cannot tell, so assume it does.
	}
	if fb == tb {
		// Within one block, order decides, except that a block reaching itself puts
		// everything in it after everything else on the second time round.
		if fs.reaches[fb][fb] {
			return true
		}
		return fs.order[from] < fs.order[to]
	}
	return fs.reaches[fb][tb]
}

// freshRootOf unwraps a value to the root it is derived from.
//
// A load is deliberately not unwrapped. Reading a pointer out of a local variable produces
// the object it points AT, which has nothing to do with where the pointer was kept, and
// treating the two as one would call an object fresh because the variable holding it is.
func freshRootOf(v ssa.Value) ssa.Value {
	for {
		switch x := v.(type) {
		case *ssa.FieldAddr:
			v = x.X
		case *ssa.Field:
			v = x.X
		case *ssa.ChangeType:
			v = x.X
		case *ssa.Convert:
			v = x.X
		case *ssa.IndexAddr:
			// An element of an array held in an object is part of that object; a slice's
			// backing array is a separate one.
			if !isArrayPointer(x.X.Type()) {
				return v
			}
			v = x.X
		case *ssa.Extract:
			// A reference result of a call is a view of the call's one object.
			if !isReferenceResult(x.Type()) {
				return v
			}
			v = x.Tuple
		default:
			return v
		}
	}
}

// isArrayPointer reports whether t points to an array, whose elements are stored inside the
// object pointed to.
func isArrayPointer(t types.Type) bool {
	p, ok := coreUnderlying(t).(*types.Pointer)
	if !ok {
		return false
	}
	_, ok = coreUnderlying(p.Elem()).(*types.Array)
	return ok
}

// coreUnderlying is the underlying type of t, or for a type parameter the one underlying
// type all its constraint's terms share. It is nil when there is none.
func coreUnderlying(t types.Type) types.Type {
	tp, ok := types.Unalias(t).(*types.TypeParam)
	if !ok {
		return t.Underlying()
	}
	var terms []types.Type
	if !constraintTerms(tp.Constraint(), &terms) || len(terms) == 0 {
		return nil
	}
	for _, term := range terms[1:] {
		if !types.Identical(term, terms[0]) {
			return nil
		}
	}
	return terms[0]
}

// constraintTerms collects the underlying types of the terms of a constraint, reporting
// false for one that names a term it cannot resolve.
func constraintTerms(c types.Type, out *[]types.Type) bool {
	switch x := types.Unalias(c).(type) {
	case *types.TypeParam:
		return false
	case *types.Union:
		for i := range x.Len() {
			if !constraintTerms(x.Term(i).Type(), out) {
				return false
			}
		}
		return true
	case *types.Interface:
		for i := range x.NumEmbeddeds() {
			if !constraintTerms(x.EmbeddedType(i), out) {
				return false
			}
		}
		return true
	default:
		if iface, ok := x.Underlying().(*types.Interface); ok {
			return constraintTerms(iface, out)
		}
		*out = append(*out, x.Underlying())
		return true
	}
}

// isReferenceResult reports whether a result type can carry an object a constructor made: a
// reference that is not an error.
func isReferenceResult(t types.Type) bool {
	return isPointerLike(t) && !isErrorType(t)
}

// isErrorType reports whether t is the predeclared error type.
func isErrorType(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

// computeFresh works out which objects in a function start unpublished, and where each of
// them stops being so.
func (pc *passContext) computeFresh(fn *ssa.Function, outer *freshState) *freshState {
	fs := &freshState{
		escapes: make(map[ssa.Value][]escapePoint),
		roots:   make(map[ssa.Value]bool),
		order:   make(map[ssa.Instruction]int),
	}
	if fn.Blocks == nil {
		return fs
	}
	for _, b := range fn.Blocks {
		for i, inst := range b.Instrs {
			fs.order[inst] = i
		}
	}
	fs.reaches = blockReachability(fn)

	// A parameter declared to arrive unpublished starts as a root. A bound-method wrapper
	// has no receiver parameter, so the method's indices do not apply to it.
	if obj := funcObject(fn); obj != nil && !isBoundMethod(fn) {
		var ff freshFacts
		if pc.pass.ImportObjectFact(obj, &ff) {
			for _, index := range ff.FreshParams {
				if index < len(fn.Params) {
					fs.roots[fn.Params[index]] = true
				}
			}
		}
	}

	// An allocation, and the result of a function that returns an unpublished object, are the other two roots.
	for _, b := range fn.Blocks {
		for _, inst := range b.Instrs {
			switch x := inst.(type) {
			case *ssa.Alloc:
				fs.roots[x] = true
			case *ssa.Call:
				if pc.returnsFresh(x.Common()) {
					fs.roots[x] = true
				}
			}
		}
	}

	view := fs
	if outer != nil {
		view = &freshState{roots: maps.Clone(outer.roots)}
		maps.Copy(view.roots, fs.roots)
	}
	for root := range fs.roots {
		fs.escapes[root] = pc.escapesOf(root, false /* forExport */, view, make(map[ssa.Value]bool))
	}
	return fs
}

// returnsFresh reports whether a call is to a function that returns an unpublished object.
func (pc *passContext) returnsFresh(common *ssa.CallCommon) bool {
	callee := common.StaticCallee()
	if callee == nil {
		return false
	}
	obj := funcObject(callee)
	if obj == nil {
		return false
	}
	var ff freshFacts
	if !pc.pass.ImportObjectFact(obj, &ff) {
		return false
	}
	return ff.ReturnsFresh
}

// escapesOf collects the points at which a value stops being unpublished.
//
// forExport asks the question a CALLER needs answered rather than the one the function
// itself needs: whether the value is reachable by another goroutine once this function
// returns. The two differ for a publication into a container the function holds the lock
// of, which is safe for the rest of the function.
func (pc *passContext) escapesOf(v ssa.Value, forExport bool, unpublished *freshState, seen map[ssa.Value]bool) []escapePoint {
	if seen[v] {
		return nil
	}
	seen[v] = true
	refs := v.Referrers()
	if refs == nil {
		return nil
	}
	var out []escapePoint
	escape := func(inst ssa.Instruction) {
		out = append(out, escapePoint{inst: inst})
	}
	for _, ref := range *refs {
		switch x := ref.(type) {
		case *ssa.FieldAddr:
			// A field address publishes the whole object, except to the calls exemptFieldCall
			// lists: they keep no receiver, and a declared lock type is trusted by declaration.
			out = append(out, pc.escapesOf(x, forExport, unpublished, seen)...)
		case *ssa.IndexAddr:
			out = append(out, pc.escapesOf(x, forExport, unpublished, seen)...)
		case *ssa.ChangeType:
			out = append(out, pc.escapesOf(x, forExport, unpublished, seen)...)
		case *ssa.Convert:
			out = append(out, pc.escapesOf(x, forExport, unpublished, seen)...)
		case *ssa.Extract:
			// A reference result is a view of the call's object; any other
			// component carries nothing of it.
			if isReferenceResult(x.Type()) {
				out = append(out, pc.escapesOf(x, forExport, unpublished, seen)...)
			}
		case *ssa.BinOp:
			// A comparison yields a bool and hands the object to no one.
			if x.Op != token.EQL && x.Op != token.NEQ {
				escape(x)
			}
		case *ssa.UnOp:
			if x.Op == token.MUL && x.X == v {
				// A load through the pointer produces the value of a field,
				// which is a different object.
				continue
			}
			escape(x)
		case *ssa.Store:
			if x.Val != v {
				// A store INTO the object, which does not publish it.
				continue
			}
			if !forExport && pc.protectedPublication(x, x.Addr, unpublished) {
				continue
			}
			escape(x)
		case *ssa.MapUpdate:
			if x.Value != v && x.Key != v {
				continue
			}
			if !forExport && pc.protectedPublication(x, x.Map, unpublished) {
				continue
			}
			escape(x)
		case *ssa.Send:
			escape(x)
		case *ssa.MakeInterface:
			// An interface value can be stored anywhere, and what it is passed
			// to is usually not analyzable.
			escape(x)
		case *ssa.MakeClosure:
			escape(x)
		case *ssa.Go:
			escape(x)
		case *ssa.Defer:
			if !pc.exemptFieldCall(x, v) {
				escape(x)
			}
		case *ssa.Return:
			// The caller can hand the value on, so a function returning its parameter publishes it,
			// and a goroutine started before the return can race with whoever receives it.
			for _, r := range x.Results {
				if r == v {
					escape(x)
					break
				}
			}
		case ssa.CallInstruction:
			if pc.exemptFieldCall(x, v) {
				continue
			}
			if pc.callPublishes(x, v) {
				escape(x)
			}
		case ssa.Instruction:
			// Anything the table does not name publishes: not knowing has to
			// produce a report rather than a silence.
			escape(x)
		}
	}
	return out
}

// protectedPublication reports whether a store into dst leaves the value unpublished for the
// rest of the function. That holds only for a container that is shared memory the lock
// protects, and whose field guard resolves here: see sharedContainer.
func (pc *passContext) protectedPublication(inst ssa.Instruction, dst ssa.Value, unpublished *freshState) bool {
	fa, ok := dstFieldAddr(dst)
	if !ok {
		return false
	}
	// An unpublished container has no lock held on it, and its own publication would have to
	// end the freshness of what is inside it, which this analysis does not track.
	root := freshRootOf(fa.X)
	if unpublished != nil && unpublished.roots[root] {
		return false
	}
	if !sharedContainer(fa.X) {
		return false
	}
	fieldObj, ok := findField(fa.X.Type(), fa.Field)
	if !ok {
		return false
	}
	var lgf lockGuardFacts
	pc.importLockGuardFacts(fieldObj, &lgf)
	for _, guard := range lgf.GuardedBy {
		// Vet cannot resolve an unexported guard of another package, so such a store is unchecked.
		switch g := guard.(type) {
		case *fieldGuard:
			return true
		case *globalGuard:
			if !g.resolveCommon(pc, nil).unavailable {
				return true
			}
		}
	}
	return false
}

// sharedContainer reports whether v leads, through fields and array elements only, to a
// parameter, a global or a captured variable, or to a load through a global or captured pointer.
func sharedContainer(v ssa.Value) bool {
	for {
		switch x := v.(type) {
		case *ssa.FieldAddr:
			v = x.X
		case *ssa.Field:
			v = x.X
		case *ssa.ChangeType:
			v = x.X
		case *ssa.IndexAddr:
			if !isArrayPointer(x.X.Type()) {
				return false
			}
			v = x.X
		case *ssa.Index:
			if _, ok := coreUnderlying(x.X.Type()).(*types.Array); !ok {
				return false
			}
			v = x.X
		case *ssa.Parameter, *ssa.Global, *ssa.FreeVar:
			return true
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
			switch x.X.(type) {
			case *ssa.Global, *ssa.FreeVar:
				return true
			}
			return false
		default:
			return false
		}
	}
}

// dstFieldAddr unwraps a store or map destination to the field it names.
func dstFieldAddr(dst ssa.Value) (*ssa.FieldAddr, bool) {
	for {
		switch x := dst.(type) {
		case *ssa.FieldAddr:
			return x, true
		case *ssa.UnOp:
			dst = x.X
		case *ssa.IndexAddr:
			dst = x.X
		default:
			return nil, false
		}
	}
}

// callPublishes reports whether passing a value to a call makes it reachable elsewhere.
//
// A call this analysis has no summary for publishes everything it is given. That is the
// conservative direction: an interface dispatch, or a function outside the analyzed
// packages, could store the object anywhere.
func (pc *passContext) callPublishes(call ssa.CallInstruction, v ssa.Value) bool {
	common := call.Common()
	callee := common.StaticCallee()
	if callee == nil {
		return true
	}
	obj := funcObject(callee)
	if obj == nil {
		return true
	}
	var ff freshFacts
	if !pc.pass.ImportObjectFact(obj, &ff) || !ff.Analyzed {
		// Nothing is known about this function, so it may do anything with what it
		// is given. An interface dispatch and a function outside the analyzed
		// packages both land here.
		return true
	}
	// A bound wrapper's arguments leave out the receiver, which the method's indices count.
	offset := 0
	if isBoundMethod(callee) {
		offset = 1
	}
	args := common.Args
	published := false
	for i, arg := range args {
		if arg != v {
			continue
		}
		if hasIndex(ff.Publishes, i+offset) {
			published = true
		}
	}
	return published
}

// exemptFieldCall reports whether a direct or deferred call taking the field address v first
// does not publish it: a listed sync or sync/atomic call, which keeps nothing of v, or a lock
// operation on a sync lock or on a declared lock type, which is trusted by its declaration.
func (pc *passContext) exemptFieldCall(call ssa.CallInstruction, v ssa.Value) bool {
	x, ok := v.(*ssa.FieldAddr)
	if !ok {
		return false
	}
	common := call.Common()
	fn, ok := common.Value.(*ssa.Function)
	if !ok || len(common.Args) == 0 || common.Args[0] != x {
		return false
	}
	for _, arg := range common.Args[1:] {
		if arg == x {
			return false
		}
	}
	if origin := fn.Origin(); origin != nil {
		fn = origin
	}
	name := fn.Name()
	recv := fn.Signature.Recv()
	if recv == nil {
		obj := fn.Object()
		return obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == "sync/atomic" && obj.Exported()
	}
	recvNamed, ok := namedOf(recv.Type())
	if !ok || recvNamed.Obj().Pkg() == nil {
		return false
	}
	recvPkg, recvType := recvNamed.Obj().Pkg().Path(), recvNamed.Obj().Name()
	switch {
	case lockOpName(name) != opNone || name == "TryLock" || name == "TryRLock":
		fieldType := x.Type().Underlying().(*types.Pointer).Elem()
		if named, ok := namedOf(fieldType); ok && named.Origin().Obj().Pkg() != nil && named.Origin().Obj().Pkg().Path() == "sync" {
			return true
		}
		_, declared := lockPrimitiveIn(pc.pass, fieldType)
		return declared
	case recvPkg == "sync/atomic":
		switch name {
		case "Load", "Store", "Swap", "CompareAndSwap", "Add", "And", "Or":
			return true
		}
	case recvPkg == "sync":
		switch recvType + "." + name {
		case "WaitGroup.Add", "WaitGroup.Done", "WaitGroup.Wait", "Once.Do",
			"Map.Load", "Map.Store", "Map.LoadOrStore", "Map.LoadAndDelete", "Map.Delete", "Map.Swap",
			"Map.CompareAndSwap", "Map.CompareAndDelete", "Map.Range", "Map.Clear":
			return true
		}
	}
	return false
}

// blockReachability returns, for every block, the blocks control can get to from it.
func blockReachability(fn *ssa.Function) map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool {
	out := make(map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool, len(fn.Blocks))
	for _, b := range fn.Blocks {
		seen := make(map[*ssa.BasicBlock]bool)
		var walk func(*ssa.BasicBlock)
		walk = func(b *ssa.BasicBlock) {
			for _, succ := range b.Succs {
				if seen[succ] {
					continue
				}
				seen[succ] = true
				walk(succ)
			}
		}
		walk(b)
		out[b] = seen
	}
	return out
}

// parameterIndex resolves a parameter name to the index the SSA gives it, counting the
// receiver as zero.
func parameterIndex(d *ast.FuncDecl, name string) (int, bool) {
	index := 0
	if d.Recv != nil {
		for _, f := range d.Recv.List {
			for _, n := range f.Names {
				if n.Name == name {
					return index, true
				}
				index++
			}
			if len(f.Names) == 0 {
				index++
			}
		}
	}
	if d.Type.Params == nil {
		return 0, false
	}
	for _, f := range d.Type.Params.List {
		for _, n := range f.Names {
			if n.Name == name {
				return index, true
			}
			index++
		}
		if len(f.Names) == 0 {
			index++
		}
	}
	return 0, false
}

// computePublishes works out which parameters a function makes reachable elsewhere, and
// reports whether that changed the fact.
func (pc *passContext) computePublishes(fn *ssa.Function) bool {
	obj := funcObject(fn)
	if obj == nil || fn.Blocks == nil {
		return false
	}
	var ff freshFacts
	pc.pass.ImportObjectFact(obj, &ff)

	before := len(ff.Publishes)
	for i, param := range fn.Params {
		if hasIndex(ff.Publishes, i) {
			continue
		}
		b, isBasic := types.Unalias(param.Type()).Underlying().(*types.Basic)
		isHandle := isBasic && (b.Kind() == types.UnsafePointer || b.Info()&(types.IsInteger|types.IsFloat) != 0)
		if !isPointerLike(param.Type()) && !isHandle {
			continue
		}
		if len(pc.escapesOf(param, true /* forExport */, nil, make(map[ssa.Value]bool))) > 0 {
			ff.Publishes = append(ff.Publishes, i)
		}
	}
	if len(ff.Publishes) == before {
		return false
	}
	pc.pass.ExportObjectFact(obj, &ff)
	return true
}

// seedPublishes records that a function's body is available to be analyzed, which is what
// separates "publishes nothing" from "nothing is known".
//
// The fixpoint below starts from there and grows: a package's functions begin as publishing
// nothing and are found out one round at a time, which is the least answer consistent with
// the bodies. Starting from the other end, where an unvisited callee publishes everything,
// would fix the first round's guess forever, since the sets only grow.
func (pc *passContext) seedPublishes(fn *ssa.Function) {
	obj := funcObject(fn)
	if obj == nil || fn.Blocks == nil {
		return
	}
	var ff freshFacts
	pc.pass.ImportObjectFact(obj, &ff)
	ff.Analyzed = true
	pc.pass.ExportObjectFact(obj, &ff)
}

// isPointerLike reports whether a value of this type can carry a reference to an object.
func isPointerLike(t types.Type) bool {
	switch types.Unalias(t).Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Map, *types.Slice, *types.Chan, *types.Signature:
		return true
	}
	return false
}

// checkFreshReturns checks a function that is declared or derived to return an unpublished
// object. A call site trusts the fact, so it is verified here against the same rules that
// decide freshness anywhere else.
func (pc *passContext) checkFreshReturns(fn *ssa.Function) {
	obj := funcObject(fn)
	if obj == nil || fn.Blocks == nil {
		return
	}
	var ff freshFacts
	if !pc.pass.ImportObjectFact(obj, &ff) || !ff.ReturnsFresh {
		return
	}
	fs := pc.computeFresh(fn, nil)
	// A parent's lock does not protect what is reachable through it after the return.
	for root := range fs.roots {
		fs.escapes[root] = pc.escapesOf(root, true /* forExport */, nil, make(map[ssa.Value]bool))
	}
	multi := fn.Signature.Results().Len() > 1
	notFresh := func(ret *ssa.Return) {
		pc.maybeFail(ret.Pos(), "%s returns an object that is not fresh, but is declared to: it is either not allocated here nor from a constructor declaring one, or it is published before the return", fn.Name())
	}
	for _, b := range fn.Blocks {
		ret, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return)
		if !ok {
			continue
		}
		for i, res := range ret.Results {
			// A result that is not a reference, or is an error on a function with several
			// results, is not checked: an error carries no object unless one is made into it,
			// which the escape rules already see.
			if !isPointerLike(res.Type()) || multi && isErrorType(fn.Signature.Results().At(i).Type()) {
				// The object may not leave through a result the caller does not track.
				if multi && fs.roots[unindexedRoot(res)] {
					pc.maybeFail(ret.Pos(), "%s returns its fresh object through a result that is not checked; return it only as a pointer", fn.Name())
				}
				continue
			}
			// There is no object behind a nil.
			if c, ok := res.(*ssa.Const); ok && c.IsNil() {
				continue
			}
			// A caller cannot tie a result to the argument it came from.
			if multi {
				root := freshRootOf(res)
				if _, ok := root.(*ssa.Parameter); ok {
					notFresh(ret)
					continue
				}
			}
			if fs.isFreshAt(res, ret) {
				continue
			}
			notFresh(ret)
		}
	}
}

// deriveReturnsFresh gives ReturnsFresh to an undeclared function that returns only a new
// object it has just filled in, and reports whether it did.
func (pc *passContext) deriveReturnsFresh(fn *ssa.Function) bool {
	obj := funcObject(fn)
	if obj == nil || fn.Blocks == nil || fn.Signature.Results().Len() != 1 {
		return false
	}
	if _, isPtr := coreUnderlying(fn.Signature.Results().At(0).Type()).(*types.Pointer); !isPtr {
		return false
	}
	var ff freshFacts
	pc.pass.ImportObjectFact(obj, &ff)
	if ff.ReturnsFresh {
		return false
	}
	someNonNil := false
	for _, b := range fn.Blocks {
		ret, isRet := b.Instrs[len(b.Instrs)-1].(*ssa.Return)
		if !isRet {
			continue
		}
		res := ret.Results[0]
		if c, isConst := res.(*ssa.Const); isConst && c.IsNil() {
			continue
		}
		if !pc.derivationRoot(res) || !onlyFilledIn(res) {
			return false
		}
		someNonNil = true
	}
	if !someNonNil {
		return false
	}
	ff.ReturnsFresh = true
	pc.pass.ExportObjectFact(obj, &ff)
	return true
}

// derivationRoot reports whether v is an allocation, or the result of a function that returns
// an unpublished object and takes no unpublished parameter, so its result is not one of them.
func (pc *passContext) derivationRoot(v ssa.Value) bool {
	switch x := v.(type) {
	case *ssa.Alloc:
		return true
	case *ssa.Call:
		callee := x.Common().StaticCallee()
		if callee == nil {
			return false
		}
		obj := funcObject(callee)
		var ff freshFacts
		return obj != nil && pc.pass.ImportObjectFact(obj, &ff) && ff.ReturnsFresh && len(ff.FreshParams) == 0
	}
	return false
}

// onlyFilledIn reports whether v, and every field or array element address taken from it, is
// only stored into, loaded through, compared or returned. A returned field or element address is
// refused by deriveReturnsFresh's derivationRoot check, which sees it only because of the one-result gate.
func onlyFilledIn(v ssa.Value) bool {
	refs := v.Referrers()
	if refs == nil {
		return true
	}
	for _, ref := range *refs {
		switch x := ref.(type) {
		case *ssa.FieldAddr:
			if !onlyFilledIn(x) {
				return false
			}
		case *ssa.IndexAddr:
			if !isArrayPointer(x.X.Type()) || !onlyFilledIn(x) {
				return false
			}
		case *ssa.Store:
			if x.Addr != v || x.Val == v {
				return false
			}
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
		case *ssa.BinOp:
			if x.Op != token.EQL && x.Op != token.NEQ {
				return false
			}
		case *ssa.Return:
		default:
			return false
		}
	}
	return true
}

// computeFreshFacts works out the facts about unpublished objects for a package: what each
// function publishes, which functions return an unpublished object, and whether those
// that do are right.
func (pc *passContext) computeFreshFacts(funcs []*ssa.Function) {
	// A caller consults Publishes to know whether an object it passed is still unreachable
	// afterwards. This is a fixpoint: a function publishes what its callees publish.
	for _, fn := range funcs {
		pc.seedPublishes(fn)
	}
	// Publishes only grows and is bounded by the parameters, so this ends without a round bound.
	for changed := true; changed; {
		changed = false
		for _, fn := range funcs {
			if pc.computePublishes(fn) {
				changed = true
			}
		}
	}

	// Facts only grow, so the result does not depend on the order of funcs when this
	// converges within the bound.
	for round := 0; round < maxPublishRounds; round++ {
		changed := false
		for _, fn := range funcs {
			if pc.deriveReturnsFresh(fn) {
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	for _, fn := range funcs {
		pc.checkFreshReturns(fn)
	}
}

// unindexedRoot is freshRootOf that also steps through a slice element's address, so a
// pointer into a slice resolves to the value it was indexed from.
func unindexedRoot(v ssa.Value) ssa.Value {
	for {
		root := freshRootOf(v)
		ia, ok := root.(*ssa.IndexAddr)
		if !ok {
			return root
		}
		v = ia.X
	}
}

// freshArgument reports whether a call's lock precondition is held directly in the fields of
// an argument nothing else can reach yet. A lock reached through a pointer is not the
// object's own.
func (pc *passContext) freshArgument(wc *walkContext, site callSite, fg functionGuardInfo) bool {
	pg, ok := fg.Resolver.(*parameterGuard)
	if !ok {
		return false
	}
	common := site.Common()
	args := common.Args
	if common.Method != nil {
		args = append([]ssa.Value{common.Value}, args...)
	}
	if pg.Index >= len(args) {
		return false
	}
	for _, e := range pg.FieldList {
		if _, ok := e.(*fieldStruct); !ok {
			return false
		}
	}
	return wc.fresh.isFreshAt(args[pg.Index], site.instr)
}

// checkFreshArgs checks, at a call site, that what is passed to a parameter declared to
// arrive unpublished is an object nothing else can reach yet. suppress withholds the
// report, as force or ignore does.
func (pc *passContext) checkFreshArgs(wc *walkContext, call ssa.CallInstruction, suppress bool) {
	// The calls of a method value judge the arguments its wrapper passes on.
	if isBoundMethod(call.Parent()) {
		return
	}
	common := call.Common()
	callee := common.StaticCallee()
	if callee == nil {
		return
	}
	obj := funcObject(callee)
	if obj == nil {
		return
	}
	var ff freshFacts
	if !pc.pass.ImportObjectFact(obj, &ff) || len(ff.FreshParams) == 0 {
		return
	}
	args, name := common.Args, callee.Name()
	if isBoundMethod(callee) {
		name = obj.Name()
		mc, ok := common.Value.(*ssa.MakeClosure)
		if !ok {
			return
		}
		args = append([]ssa.Value{mc.Bindings[0]}, args...)
	}
	for _, index := range ff.FreshParams {
		if index >= len(args) {
			continue
		}
		arg := args[index]
		fresh := wc.fresh.isFreshAt(arg, call)
		pc.decide(decisionAt{inst: call, pos: call.Pos(), context: wc.context}, freshArg, fresh, name, index)
		if fresh {
			continue
		}
		if suppress {
			pc.suppressed()
			continue
		}
		pc.maybeFail(call.Pos(), "%s requires an unpublished object for parameter %d, and this one is not provably unpublished here", name, index)
	}
}

// checkFreshEscape reports a method value of a method with fresh parameters that is used
// other than as the function of a call, go or defer: its callers' arguments cannot be seen.
func (pc *passContext) checkFreshEscape(wc *walkContext, mc *ssa.MakeClosure) {
	fn := mc.Fn.(*ssa.Function)
	if !isBoundMethod(fn) {
		return
	}
	refs := mc.Referrers()
	if refs == nil {
		return
	}
	escapes := false
	for _, ref := range *refs {
		// Passing f to its own call needs a recursive named or interface type, so that
		// argument is a conversion, which is a referrer of its own.
		if c, ok := ref.(ssa.CallInstruction); ok && c.Common().Value == ssa.Value(mc) {
			continue
		}
		escapes = true
	}
	if !escapes {
		return
	}
	obj := funcObject(fn)
	var ff freshFacts
	if !pc.pass.ImportObjectFact(obj, &ff) {
		return
	}
	var lff lockFunctionFacts
	pc.importLockFunctionFacts(obj, &lff)
	_, forced := pc.forced[pc.positionKey(mc.Pos())]
	for _, index := range ff.FreshParams {
		pc.decide(decisionAt{inst: mc, pos: mc.Pos(), context: wc.context}, freshArg, false, obj.Name(), index)
		if forced || lff.Ignore || wc.lff.Ignore {
			pc.suppressed()
			continue
		}
		pc.maybeFail(mc.Pos(), "%s requires an unpublished object for parameter %d, and this method value is called where its arguments cannot be seen", obj.Name(), index)
	}
}

// freshFuncOperands reports a function with fresh parameters used as a value: any operand but
// the function of a call, go or defer, or of a method value's closure.
func (pc *passContext) freshFuncOperands(wc *walkContext, inst ssa.Instruction, ops []*ssa.Value) {
	for _, v := range ops {
		if v == nil {
			continue
		}
		f, ok := (*v).(*ssa.Function)
		if !ok {
			continue
		}
		if c, ok := inst.(ssa.CallInstruction); ok && v == &c.Common().Value {
			continue
		}
		if mc, ok := inst.(*ssa.MakeClosure); ok && v == &mc.Fn {
			continue
		}
		obj := funcObject(f)
		if obj == nil {
			continue
		}
		var ff freshFacts
		if !pc.pass.ImportObjectFact(obj, &ff) || len(ff.FreshParams) == 0 {
			continue
		}
		var lff lockFunctionFacts
		pc.importLockFunctionFacts(obj, &lff)
		pos := inst.Pos()
		if val, ok := inst.(ssa.Value); ok && !pos.IsValid() && val.Referrers() != nil {
			for _, r := range *val.Referrers() {
				if r.Pos().IsValid() {
					pos = r.Pos()
					break
				}
			}
		}
		if !pos.IsValid() {
			pos = wc.fn.Pos()
		}
		_, forced := pc.forced[pc.positionKey(pos)]
		for _, index := range ff.FreshParams {
			pc.decide(decisionAt{inst: inst, pos: pos, context: wc.context}, freshArg, false, obj.Name(), index)
			if forced || lff.Ignore || wc.lff.Ignore {
				pc.suppressed()
				continue
			}
			pc.maybeFail(pos, "%s requires an unpublished object for parameter %d, and this function value is called where its arguments cannot be seen", obj.Name(), index)
		}
	}
}

// checkInitFresh runs the fresh-parameter checks over the package initializer's own
// instructions. Its statements are not walked for locks.
func (pc *passContext) checkInitFresh(pkg *ssa.Package) {
	initFn := pkg.Func("init")
	if initFn == nil || initFn.Blocks == nil {
		return
	}
	pc.contained(initFn, func() {
		pc.decisions.enter()
		defer pc.decisions.leave()
		wc := &walkContext{fn: initFn, lff: &lockFunctionFacts{}, fresh: pc.computeFresh(initFn, nil)}
		for _, b := range initFn.Blocks {
			for _, inst := range b.Instrs {
				var stack [16]*ssa.Value
				pc.freshFuncOperands(wc, inst, inst.Operands(stack[:0]))
				switch x := inst.(type) {
				case *ssa.MakeClosure:
					pc.checkFreshEscape(wc, x)
				case ssa.CallInstruction:
					var lff lockFunctionFacts
					if callee := x.Common().StaticCallee(); callee != nil && funcObject(callee) != nil {
						pc.importLockFunctionFacts(funcObject(callee), &lff)
					}
					_, forced := pc.forced[pc.positionKey(x.Pos())]
					pc.checkFreshArgs(wc, x, forced || lff.Ignore)
				}
			}
		}
	})
}

// withInitLiterals returns the package's source functions followed by the literals made in the
// package initializer, each before the literals nested in it.
func (pc *passContext) withInitLiterals(state *buildssa.SSA) []*ssa.Function {
	funcs := slices.Clone(state.SrcFuncs)
	if initFn := state.Pkg.Func("init"); initFn != nil {
		start := len(funcs)
		funcs = append(funcs, initFn.AnonFuncs...)
		for i := start; i < len(funcs); i++ {
			funcs = append(funcs, funcs[i].AnonFuncs...)
		}
	}
	return funcs
}
