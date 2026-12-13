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

// Hierarchical ordering within a single class.
//
// A hierarchical class is exempt from the same-class rule while this check runs, because
// instances of it nest legitimately: a tree walks itself. What the class-level check cannot
// see is the DIRECTION of that nesting. Both sides are the same class, so parent-then-child
// and child-then-parent are indistinguishable to it, and only one of them is safe.
//
// This recovers the direction from the structure. The edge from an instance to its parent is
// a field, so an acquisition whose receiver was reached through that field of an instance
// whose lock is already held is a child-then-parent nesting, and that is the violation.
//
// The check follows a call through a fact per function: the acquisitions of a hierarchical
// class the function makes on an instance tied to one of its parameters, itself or reached
// from it up the parent edge. A call site matches those against the instances it holds. What
// cannot be tied to a parameter or an argument is not reported. It is off by default, since
// the approximation accepts escapes.

package checklocks

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ssa"
)

// lockHierarchyEdge marks the field linking an instance to its parent.
const lockHierarchyEdge = "// +lockhierarchyedge"

var (
	// enableHierarchy turns the check on. It is off by default: the analysis is an
	// approximation with known escapes, so it is opt-in rather than something an
	// existing user starts seeing without asking.
	enableHierarchy = false

	// enableHierarchyInfer treats a field of the type's own type as the parent edge when
	// no field is annotated. Convenient on a code base that has not annotated yet, but a
	// self-typed field is not necessarily a parent link, so it is separately opt-in.
	enableHierarchyInfer = false
)

func init() {
	LockOrderAnalyzer.Flags.BoolVar(&enableHierarchy, "hierarchy", false,
		"check parent-before-child ordering within a hierarchical class")
	LockOrderAnalyzer.Flags.BoolVar(&enableHierarchyInfer, "hierarchyinfer", false,
		"with -hierarchy, treat a self-typed field as the parent edge when none is annotated")
}

// hierarchyEdgeFact records the field that links an instance to its parent.
type hierarchyEdgeFact struct {
	// Field is the name of the field holding the parent.
	Field string
}

// AFact implements analysis.Fact.AFact.
func (*hierarchyEdgeFact) AFact() {}

// edgeFieldName returns the name of the parent field of a struct type.
//
// An annotated field wins. Failing that, and only when inference is enabled, a single field
// whose type is the struct's own type is taken to be the parent link; more than one such
// field is ambiguous and is left alone.
func edgeFieldName(st *ast.StructType, obj *types.TypeName) string {
	for _, field := range st.Fields.List {
		for _, cg := range []*ast.CommentGroup{field.Doc, field.Comment} {
			if cg == nil {
				continue
			}
			for _, c := range cg.List {
				if !hasAnnotation(c.Text, lockHierarchyEdge) {
					continue
				}
				if len(field.Names) != 1 {
					continue
				}
				return field.Names[0].Name
			}
		}
	}
	if !enableHierarchyInfer {
		return ""
	}
	named, ok := types.Unalias(obj.Type()).(*types.Named)
	if !ok {
		return ""
	}
	st2, ok := named.Underlying().(*types.Struct)
	if !ok {
		return ""
	}
	found := ""
	for i := 0; i < st2.NumFields(); i++ {
		field := st2.Field(i)
		fieldNamed, ok := namedOf(field.Type())
		if !ok || !isSelfType(fieldNamed, named) {
			continue
		}
		if found != "" {
			// Ambiguous: two self-typed fields, and nothing says which is the parent.
			return ""
		}
		found = field.Name()
	}
	return found
}

// isSelfType reports whether t is the type named itself, with a generic type's own type
// parameters as its arguments in order.
func isSelfType(t, named *types.Named) bool {
	if t.Origin() != named.Origin() || t.TypeArgs().Len() != named.TypeParams().Len() {
		return false
	}
	for i := 0; i < t.TypeArgs().Len(); i++ {
		if !types.Identical(t.TypeArgs().At(i), named.TypeParams().At(i)) {
			return false
		}
	}
	return true
}

// hasAnnotation reports whether a comment carries the given annotation.
func hasAnnotation(text, annotation string) bool {
	found := false
	extractAnnotations(text, map[string]func(string){
		annotation: func(string) { found = true },
	})
	return found
}

// edgeFieldIndex returns the index of the parent field for a value's type.
func (pc *lockOrderContext) edgeFieldIndex(typ types.Type) (int, string, bool) {
	named, ok := namedOf(typ)
	if !ok {
		return 0, "", false
	}
	obj := named.Obj()
	if obj == nil {
		return 0, "", false
	}
	var hef hierarchyEdgeFact
	if !pc.pass.ImportObjectFact(obj, &hef) {
		return 0, "", false
	}
	st, ok := named.Underlying().(*types.Struct)
	if !ok {
		return 0, "", false
	}
	for i := 0; i < st.NumFields(); i++ {
		if st.Field(i).Name() == hef.Field {
			return i, hef.Field, true
		}
	}
	return 0, "", false
}

// instanceSet tracks which instances are holding a lock, for the classes where the instance
// matters. It is kept beside the class set rather than inside it: the class set is what the
// summaries are built from, and an instance is meaningless outside the function it occurs in.
//
// A lock is keyed by the instance that owns it and the lock field, with the number of times
// it is held, so that two loads of one lock name one entry.
type instanceSet struct {
	held map[instanceKey]heldInstance

	// released holds the locks of a hierarchical class that this function did not take and
	// has released since, on an instance that is one of its parameters, with their class.
	released map[instanceKey]string
}

// instanceKey is a lock: the instance that owns it, and the lock field, -1 when the instance
// is the lock or forwards to it.
type instanceKey struct {
	owner ssa.Value
	field int
}

type heldInstance struct {
	class string
	n     int
}

func newInstanceSet() *instanceSet {
	return &instanceSet{held: make(map[instanceKey]heldInstance), released: make(map[instanceKey]string)}
}

// fork copies the set, for the separate paths of a branch.
func (is *instanceSet) fork() *instanceSet {
	return &instanceSet{held: maps.Clone(is.held), released: maps.Clone(is.released)}
}

// acquire records that a lock has been taken.
func (is *instanceSet) acquire(k instanceKey, class string) {
	if k.owner == nil || class == "" {
		return
	}
	is.held[k] = heldInstance{class: class, n: is.held[k].n + 1}
	delete(is.released, k)
}

// release records that a lock has been dropped, and says whether it was held.
func (is *instanceSet) release(k instanceKey) bool {
	h, ok := is.held[k]
	if !ok {
		return false
	}
	if h.n <= 1 {
		delete(is.held, k)
	} else {
		is.held[k] = heldInstance{class: h.class, n: h.n - 1}
	}
	return true
}

// dropped says whether a lock of the class is in released.
func (is *instanceSet) dropped(class string) bool {
	for _, c := range is.released {
		if c == class {
			return true
		}
	}
	return false
}

// merge folds another set into this one.
//
// A lock held on either path into a block is treated as held afterwards, as many times as on
// the path holding it most, which matches how the class set merges and errs towards reporting
// rather than towards silence. A lock counts as released only when it is on every path.
func (is *instanceSet) merge(other *instanceSet) {
	for k, h := range other.held {
		if h.n > is.held[k].n {
			is.held[k] = h
		}
	}
	for k := range is.released {
		if _, ok := other.released[k]; !ok {
			delete(is.released, k)
		}
	}
}

// lockKey returns the lock a lock operation's receiver names.
func (pc *lockOrderContext) lockKey(recv ssa.Value) instanceKey {
	owner, field := lockOwner(pc.pass, recv)
	return instanceKey{owner: owner, field: field}
}

// dropInstance releases a lock in the instance set. A lock of a hierarchical class that the
// set does not hold, on a parameter of fn, is one the caller took, so it is marked released.
func (pc *lockOrderContext) dropInstance(fn *ssa.Function, is *instanceSet, k instanceKey, class string) {
	if k.owner == nil || is.release(k) || !pc.order.hierarchical[class] {
		return
	}
	field := -1
	if i, _, ok := pc.edgeFieldIndex(k.owner.Type()); ok {
		field = i
	}
	if _, hops, ok := hierParamTie(fn, k.owner, field); ok && hops == 0 {
		is.released[k] = class
	}
}

// checkHierarchy reports an acquisition that runs up the hierarchy while a lower instance is
// held.
func (pc *lockOrderContext) checkHierarchy(pos token.Pos, acquired ssa.Value, class, via string, is *instanceSet, report bool) {
	// The walk is shared with the blocking analyzer, which asks its own question of it;
	// the direction of a nesting is this analyzer's to report on.
	if !enableHierarchy || !report || pc.check != checkOrder || acquired == nil {
		return
	}
	if !pc.order.hierarchical[class] {
		// Only a hierarchical class has a direction to get wrong. Two instances of a
		// class that is not hierarchical are the same-class case, which the class level
		// check already owns.
		return
	}
	// Normalise both sides to the instance that owns the lock, since the hierarchy is
	// defined over instances rather than over the lock fields inside them.
	acquiredOwner, _ := lockOwner(pc.pass, acquired)
	index, fieldName, ok := pc.edgeFieldIndex(acquiredOwner.Type())
	if !ok {
		return
	}
	for k, h := range is.held {
		if h.class != class || k.owner == acquiredOwner {
			continue
		}
		if derivesFromParent(acquiredOwner, k.owner, index) == 0 {
			continue
		}
		pc.maybeFail(pos, "acquiring %s through the %s field of an instance whose lock is held (via %s): a hierarchical class must be locked parent first", class, fieldName, via)
		return
	}
}

// hierParamTie ties an instance to a parameter of fn: the parameter itself, with no hops, or an
// instance reached from it through the parent edge, with the number of hops taken.
func hierParamTie(fn *ssa.Function, v ssa.Value, field int) (param, hops int, ok bool) {
	v = unwrapConversions(v)
	for i, p := range fn.Params {
		if v == p {
			return i, 0, true
		}
	}
	for i, p := range fn.Params {
		if n := derivesFromParent(v, p, field); n > 0 {
			return i, n, true
		}
	}
	return 0, 0, false
}

// checkCalleeHierarchy runs the direction check against the hierarchical acquisitions of a
// statically called function, and carries those tied to this function's parameters into
// this function's own set.
func (pc *lockOrderContext) checkCalleeHierarchy(fn *ssa.Function, call ssa.CallInstruction, callee *ssa.Function, cur *recordLocks, curInst *instanceSet, report bool) {
	if !enableHierarchy || pc.check != checkOrder {
		return
	}
	switch callee.Synthetic {
	case "", "from type information", "from type information (on demand)":
	default:
		return
	}
	obj := funcObject(callee)
	if obj == nil {
		return
	}
	var hf hierFact
	if !pc.pass.ImportObjectFact(obj, &hf) {
		return
	}
	var ff funcFact
	if pc.pass.ImportObjectFact(obj, &ff) && ff.Ignore {
		return
	}
	want := callee.Signature.Params().Len()
	if callee.Signature.Recv() != nil {
		want++
	}
	args := call.Common().Args
	if len(args) != want {
		return
	}
	var reported []string
	for _, h := range hf.Acquires {
		if !pc.order.hierarchical[h.Class] || h.Param >= len(args) {
			continue
		}
		arg := unwrapConversions(args[h.Param])
		field, fieldName, hasEdge := pc.edgeFieldIndex(arg.Type())
		if !hasEdge {
			field = -1
		}
		if pc.hierAcc != nil && !curInst.dropped(h.Class) {
			if j, m, ok := hierParamTie(fn, arg, field); ok {
				*pc.hierAcc = append(*pc.hierAcc, hierAcquire{Class: h.Class, Param: j, Above: h.Above || m >= 1})
			}
		}
		if !report || !hasEdge || slices.Contains(reported, h.Class) {
			continue
		}
		// A class the engine no longer sees held was released by an annotated function.
		if _, ok := cur.record(); ok && !slices.Contains(cur.held(), h.Class) {
			continue
		}
		for k, held := range curInst.held {
			if held.class != h.Class {
				continue
			}
			owner := k.owner
			if (arg == owner && h.Above) || (arg != owner && derivesFromParent(arg, owner, field) > 0) {
				pc.maybeFail(call.Pos(), "acquiring %s through the %s field of an instance whose lock is held (via %s): a hierarchical class must be locked parent first", h.Class, fieldName, displayName(callee))
				reported = append(reported, h.Class)
				break
			}
		}
	}
}

// lockOwner returns the instance whose lock a receiver refers to.
//
// A lock held as a field of a struct, reached by a promoted or forwarded method, has that
// struct as its owner, and the struct is what the hierarchy is defined over. Only a lock
// field is stripped: any other field on the way is part of how the instance was reached, and
// removing it would erase the very step this analysis looks for.
//
// A type that wraps its own lock and forwards to it is already the owner. The second result
// is the index of the lock field stripped, or -1 when none was.
func lockOwner(pass *analysis.Pass, v ssa.Value) (ssa.Value, int) {
	fa, ok := underlyingFieldAddr(v)
	if !ok {
		return unwrapConversions(v), -1
	}
	named, _, ok := ownerOf(fa)
	if !ok {
		return unwrapConversions(v), -1
	}
	st, ok := named.Underlying().(*types.Struct)
	if !ok || fa.Field >= st.NumFields() {
		return unwrapConversions(v), -1
	}
	if !isLockTypeIn(pass, st.Field(fa.Field).Type()) {
		return unwrapConversions(v), -1
	}
	return unwrapConversions(fa.X), fa.Field
}

// maxParentHops bounds the walk up a parent chain. A chain longer than this in one function
// is not a shape worth chasing, and the bound keeps a malformed graph from spinning.
const maxParentHops = 16

// derivesFromParent returns how many parent hops lead from acquired to base, or 0 when
// acquired was not reached from base by following the parent field one or more times.
//
// Only the shapes a field read produces are followed: the load of a pointer field, a field of
// a struct value, and the conversions that do not change a value. A parent that arrived by
// any other route, notably as a function result or through a variable this walk cannot tie
// back, is not recognised, and the acquisition is not reported. That is the main escape.
//
// A Phi derives when any of its non-nil incoming values does, which is how a loop up the
// chain is followed. A Phi already on the walk is not a witness by itself.
func derivesFromParent(acquired, base ssa.Value, field int) int {
	base = unwrapConversions(base)
	type visit struct {
		phi *ssa.Phi
		up  bool
	}
	seen := make(map[visit]bool)
	var walk func(v ssa.Value, hops, depth int) int
	walk = func(v ssa.Value, hops, depth int) int {
		if depth > maxParentHops {
			return 0
		}
		v = unwrapConversions(v)
		if hops > 0 && v == base {
			return hops
		}
		if phi, ok := v.(*ssa.Phi); ok {
			key := visit{phi, hops > 0}
			if seen[key] {
				return 0
			}
			seen[key] = true
			for _, e := range phi.Edges {
				if c, ok := e.(*ssa.Const); ok && c.IsNil() {
					continue
				}
				if n := walk(e, hops, depth+1); n > 0 {
					return n
				}
			}
			return 0
		}
		next, ok := stripParentField(v, field)
		if !ok {
			return 0
		}
		return walk(next, hops+1, depth+1)
	}
	return walk(acquired, 0, 0)
}

// stripParentField peels one read of the parent field off a value.
func stripParentField(v ssa.Value, field int) (ssa.Value, bool) {
	switch x := unwrapConversions(v).(type) {
	case *ssa.UnOp:
		// The load of a pointer typed parent field.
		if x.Op != token.MUL {
			return nil, false
		}
		if fa, ok := unwrapConversions(x.X).(*ssa.FieldAddr); ok && fa.Field == field {
			return unwrapConversions(fa.X), true
		}
	case *ssa.FieldAddr:
		// The address of the parent field, for a struct valued parent.
		if x.Field == field {
			return unwrapConversions(x.X), true
		}
	case *ssa.Field:
		if x.Field == field {
			return unwrapConversions(x.X), true
		}
	}
	return nil, false
}

// reportHierarchyWithoutEdge warns at each struct type of a hierarchical class when no
// struct type of that class in the package has a parent edge, since the direction check
// cannot run on the class.
func (pc *lockOrderContext) reportHierarchyWithoutEdge() {
	if !enableHierarchy {
		return
	}
	type candidate struct {
		ts    *ast.TypeSpec
		class string
	}
	var candidates []candidate
	hasEdge := make(map[string]bool)
	for _, f := range pc.pass.Files {
		for _, decl := range f.Decls {
			d, ok := decl.(*ast.GenDecl)
			if !ok || d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if _, ok := ts.Type.(*ast.StructType); !ok {
					continue
				}
				obj, ok := pc.pass.TypesInfo.Defs[ts.Name].(*types.TypeName)
				if !ok || obj.IsAlias() {
					continue
				}
				var cf classFact
				if !pc.pass.ImportObjectFact(obj, &cf) || !pc.order.hierarchical[cf.Class] {
					continue
				}
				if pc.pass.ImportObjectFact(obj, &hierarchyEdgeFact{}) {
					hasEdge[cf.Class] = true
				}
				candidates = append(candidates, candidate{ts, cf.Class})
			}
		}
	}
	for _, c := range candidates {
		if hasEdge[c.class] {
			continue
		}
		pc.maybeFail(c.ts.Pos(), "%s is declared +lockhierarchical but type %s has no single parent edge field: -lockorder.hierarchy cannot check the direction of its nesting; mark its parent field +lockhierarchyedge", c.class, c.ts.Name.Name)
	}
}
