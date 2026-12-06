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
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Holder roles; roleOnce is the built-in holder of sync.OnceFunc.
const (
	roleMake = "make"
	roleAdd  = "add"
	roleRun  = "run"
	roleDrop = "drop"
	roleOnce = "once"
)

// holderFacts names the role a function plays for a holder type.
type holderFacts struct {
	Role string
}

// AFact implements analysis.Fact.AFact.
func (*holderFacts) AFact() {}

// holderEmpty is the value of a holder with no funcs. It equals no SSA value of the program.
var holderEmpty = ssa.NewConst(constant.MakeString("checklocks: empty holder"), types.Typ[types.String])

// roleFunc is a function named by a marker and the role it plays.
type roleFunc struct {
	role string
	fn   *types.Func
}

// holderTypeFacts exports the role facts of a type marked +checklocksfuncs.
func (pc *passContext) holderTypeFacts(ts *ast.TypeSpec, decl *ast.GenDecl) {
	spec, marked := "", false
	docs := []*ast.CommentGroup{ts.Doc, ts.Comment}
	if len(decl.Specs) == 1 {
		docs = append(docs, decl.Doc)
	}
	for _, cg := range docs {
		if cg == nil {
			continue
		}
		for _, c := range cg.List {
			pc.extractAnnotations(c.Text, map[string]func(string){
				checkLocksFuncs: func(p string) { spec, marked = p, true },
			})
		}
	}
	if !marked {
		return
	}
	spec, colon := strings.CutPrefix(spec, ":")
	if !colon && spec != "" {
		return
	}
	obj, ok := pc.pass.TypesInfo.Defs[ts.Name].(*types.TypeName)
	if !ok {
		return
	}
	named, ok := obj.Type().(*types.Named)
	if !ok || obj.IsAlias() {
		pc.maybeFail(ts.Pos(), "annotation %s is only valid on named types", checkLocksFuncs)
		return
	}
	roles, problem := pc.holderMarker(named, spec)
	if problem != "" {
		pc.maybeFail(ts.Pos(), "annotation %s: %s", checkLocksFuncs, problem)
		return
	}
	for _, r := range roles {
		pc.pass.ExportObjectFact(r.fn, &holderFacts{Role: r.role})
	}
}

// holderMarker resolves the keys of a marker, returning the first problem found.
func (pc *passContext) holderMarker(named *types.Named, spec string) ([]roleFunc, string) {
	var keys, names []string
	if spec != "" {
		for _, kv := range strings.Split(spec, ",") {
			key, name, _ := strings.Cut(strings.TrimSpace(kv), "=")
			if !slices.Contains([]string{roleMake, roleAdd, roleRun, roleDrop}, key) {
				return nil, fmt.Sprintf("unknown key %q", key)
			}
			if name == "" {
				return nil, fmt.Sprintf("key %q has no function name", key)
			}
			if slices.Contains(keys, key) {
				return nil, fmt.Sprintf("%q is used twice", key)
			}
			keys, names = append(keys, key), append(names, name)
		}
	}
	for _, required := range []string{roleAdd, roleRun} {
		if !slices.Contains(keys, required) {
			return nil, fmt.Sprintf("required key %q is missing", required)
		}
	}
	var roles []roleFunc
	seen := map[*types.Func]bool{}
	for i, key := range keys {
		fn := pc.holderFunc(named, key, names[i])
		if fn == nil {
			return nil, fmt.Sprintf("no function %q declared for %s", names[i], key)
		}
		sig := fn.Type().(*types.Signature)
		if !holderSignature(sig, key, named) {
			return nil, fmt.Sprintf("function %q has the wrong signature for %s", names[i], key)
		}
		if _, ptr := types.Unalias(recvType(sig)).(*types.Pointer); key != roleMake && !ptr {
			return nil, fmt.Sprintf("method %q has a value receiver", names[i])
		}
		if seen[fn] {
			return nil, fmt.Sprintf("function %q is used twice", names[i])
		}
		seen[fn] = true
		roles = append(roles, roleFunc{key, fn})
	}
	return roles, ""
}

func recvType(sig *types.Signature) types.Type {
	if sig.Recv() == nil {
		return types.Typ[types.Invalid]
	}
	return sig.Recv().Type()
}

// holderFunc returns the package function named for make, or the method declared on named.
func (pc *passContext) holderFunc(named *types.Named, key, name string) *types.Func {
	if key == roleMake {
		fn, _ := pc.pass.Pkg.Scope().Lookup(name).(*types.Func)
		return fn
	}
	for i := 0; i < named.NumMethods(); i++ {
		if m := named.Method(i); m.Name() == name {
			return m
		}
	}
	return nil
}

// holderSignature reports whether sig fits the role.
func holderSignature(sig *types.Signature, role string, named *types.Named) bool {
	if sig.Variadic() {
		return false
	}
	params, results := sig.Params(), sig.Results()
	switch role {
	case roleMake:
		if sig.Recv() != nil || params.Len() != 1 || results.Len() != 1 || !isNilaryFunc(params.At(0).Type()) {
			return false
		}
		res, ok := types.Unalias(results.At(0).Type()).(*types.Named)
		return ok && res.Obj() == named.Obj()
	case roleAdd:
		return params.Len() == 1 && isNilaryFunc(params.At(0).Type()) && results.Len() == 0
	case roleRun:
		return params.Len() == 0 && results.Len() == 0
	}
	return params.Len() == 0 && (results.Len() == 0 || results.Len() == 1 && isFuncType(results.At(0).Type()))
}

func isFuncType(t types.Type) bool {
	_, ok := t.Underlying().(*types.Signature)
	return ok
}

func isNilaryFunc(t types.Type) bool {
	sig, ok := t.Underlying().(*types.Signature)
	return ok && sig.Params().Len() == 0 && sig.Results().Len() == 0
}

// holderRole returns the role of the static callee of common, or "".
func (pc *passContext) holderRole(common *ssa.CallCommon) string {
	if common == nil || common.IsInvoke() {
		return ""
	}
	fn, ok := common.Value.(*ssa.Function)
	if !ok {
		return ""
	}
	obj := funcObject(fn)
	if obj == nil {
		return ""
	}
	if obj.Pkg() != nil && obj.Pkg().Path() == "sync" && obj.Name() == "OnceFunc" {
		return roleOnce
	}
	var hf holderFacts
	if !pc.pass.ImportObjectFact(obj, &hf) {
		return ""
	}
	return hf.Role
}

// onceRun returns the owned sync.OnceFunc call whose result common calls.
func (pc *passContext) onceRun(common *ssa.CallCommon) *ssa.Call {
	if common == nil || common.IsInvoke() {
		return nil
	}
	c, ok := common.Value.(*ssa.Call)
	if ok && pc.holderRole(c.Common()) == roleOnce && pc.holderOwned(c) {
		return c
	}
	return nil
}

// holderOwned reports whether v, a holder variable or the result of sync.OnceFunc, is followed: used
// only in ways the tracking follows, with a func that can touch a lock, and not turned off by a retry.
func (pc *passContext) holderOwned(v ssa.Value) bool {
	if pc.holderOff[familyRoot(v.(ssa.Instruction).Parent())] {
		return false
	}
	if owned, ok := pc.holderOwn[v]; ok {
		return owned
	}
	owned := pc.holderVerdict(v)
	if pc.holderOwn == nil {
		pc.holderOwn = map[ssa.Value]bool{}
	}
	pc.holderOwn[v] = owned
	return owned
}

func (pc *passContext) holderVerdict(v ssa.Value) bool {
	refs := v.Referrers()
	if refs == nil {
		return false
	}
	_, isAlloc := v.(*ssa.Alloc)
	uses, live := 0, false
	if c, ok := v.(*ssa.Call); ok {
		live = pc.holderLive(c.Call.Args[0])
	}
	for _, ref := range *refs {
		switch r := ref.(type) {
		case *ssa.Store:
			if !isAlloc || r.Addr != v || r.Val == v {
				return false
			}
			if c, ok := r.Val.(*ssa.Call); ok && pc.holderRole(c.Common()) == roleMake && pc.holderLive(c.Call.Args[0]) {
				live = true
			}
		case *ssa.Call, *ssa.Defer:
			common := r.(ssa.CallInstruction).Common()
			_, deferred := r.(*ssa.Defer)
			if isAlloc {
				role := pc.holderRole(common)
				if len(common.Args) == 0 || common.Args[0] != v || slices.Contains(common.Args[1:], v) ||
					role != roleAdd && role != roleRun && role != roleDrop || deferred && role != roleRun {
					return false
				}
				live = live || role == roleAdd && pc.holderLive(common.Args[1])
			} else if common.IsInvoke() || common.Value != v || slices.Contains(common.Args, v) {
				return false
			}
			uses++
		default:
			return false
		}
	}
	return uses > 0 && live
}

// holderElems returns the funcs the head names, last added first, and whether the list is whole.
func (pc *passContext) holderElems(head ssa.Value, ls *lockState) ([]ssa.Value, bool) {
	var elems []ssa.Value
	for range 256 {
		if head == ssa.Value(holderEmpty) {
			return elems, true
		}
		c, ok := head.(*ssa.Call)
		if !ok {
			return elems, false
		}
		switch pc.holderRole(c.Common()) {
		case roleMake, roleOnce:
			return append(elems, c.Call.Args[0]), true
		case roleAdd:
			elems = append(elems, c.Call.Args[1])
			ls.oracle.read(c)
			next, ok := ls.stored[c]
			if !ok {
				return elems, false
			}
			head = next
		default:
			return elems, false
		}
	}
	return elems, false
}

// holderLate reports whether common runs or drops a holder; that effect follows the method's own checks.
func (pc *passContext) holderLate(common *ssa.CallCommon) bool {
	r := pc.holderRole(common)
	return r == roleRun || r == roleDrop
}

// holderLive reports whether running e can have a lock effect: a bound lock method or one with lock
// facts, or a literal that touches a lock.
func (pc *passContext) holderLive(e ssa.Value) bool {
	switch x := e.(type) {
	case *ssa.MakeClosure:
		fn := x.Fn.(*ssa.Function)
		if isBoundMethod(fn) {
			return lockCall(pc.pass, funcObject(fn)) != opNone || pc.carriesLockFacts(funcObject(fn))
		}
		return pc.literalTouches(fn)
	case *ssa.Function:
		return x.Parent() != nil && pc.literalTouches(x)
	}
	return false
}

// holderCall applies the holder effect of a call that creates, adds to, runs or drops a holder.
func (pc *passContext) holderCall(site callSite, wc *walkContext, ls *lockState) {
	common := site.instr.Common()
	if c := pc.onceRun(common); c != nil {
		ls.oracle.read(c)
		if head, ok := ls.stored[c]; ok {
			elems, _ := pc.holderElems(head, ls)
			ls.store(c, holderEmpty)
			pc.runElems(site, wc, elems, ls)
		}
		return
	}
	role := pc.holderRole(common)
	if role == roleOnce {
		if c, ok := site.instr.(*ssa.Call); ok && pc.holderOwned(c) {
			ls.store(c, c)
		}
		return
	}
	if role != roleAdd && role != roleRun && role != roleDrop {
		return
	}
	a, ok := common.Args[0].(*ssa.Alloc)
	if !ok || !pc.holderOwned(a) {
		return
	}
	ls.oracle.read(a)
	head, known := ls.stored[a]
	switch role {
	case roleAdd:
		if !known {
			return
		}
		c, isCall := site.instr.(*ssa.Call)
		if !isCall || pc.cfgOf(site.instr.Parent()).cyclic[site.instr.Block()] {
			ls.modify()
			delete(ls.stored, a)
			return
		}
		if !pc.holderLive(common.Args[1]) {
			return
		}
		ls.store(c, head)
		ls.store(a, c)
	case roleRun:
		var elems []ssa.Value
		if known {
			elems, _ = pc.holderElems(head, ls)
		}
		ls.store(a, holderEmpty)
		pc.runElems(site, wc, elems, ls)
	case roleDrop:
		ls.store(a, holderEmpty)
	}
}

// runElems runs each element whose effect is definite, last added first. Any other element is
// unknown on its own and the rest still run.
func (pc *passContext) runElems(site callSite, wc *walkContext, elems []ssa.Value, ls *lockState) {
	for k, e := range elems {
		if !pc.holderLive(e) {
			continue
		}
		sub := site
		sub.elem = k + 1
		sub.held = true
		switch x := e.(type) {
		case *ssa.MakeClosure:
			fn := x.Fn.(*ssa.Function)
			if isBoundMethod(fn) {
				direct := bindCall(&ssa.CallCommon{Value: x}, x)
				if !pc.receiverHolds(site.instr, x, direct) {
					continue
				}
				sub.common = direct
				pc.checkCall(sub, wc, ls)
				continue
			}
			sub.common = &ssa.CallCommon{Value: x}
			markedAt := len(pc.marked)
			pc.checkClosure(sub, wc, x, ls)
			pc.holderUnmark(markedAt)
		case *ssa.Function:
			sub.common = &ssa.CallCommon{Value: x}
			markedAt := len(pc.marked)
			pc.checkCall(sub, wc, ls)
			pc.holderUnmark(markedAt)
		}
	}
}

// holderUnmark takes back the walked-once marks of a holder-run walk, so the literal still gets
// its out-of-context walk.
func (pc *passContext) holderUnmark(markedAt int) {
	if markedAt > len(pc.marked) {
		return
	}
	for _, f := range pc.marked[markedAt:] {
		delete(pc.functions, f)
	}
	pc.marked = pc.marked[:markedAt]
}

// holderZero records an owned zero holder as empty.
func (pc *passContext) holderZero(a *ssa.Alloc, ls *lockState) {
	if pc.holderOwned(a) {
		ls.store(a, holderEmpty)
	}
}

// holderStore makes an owned holder unknown unless the value stored is a Make call.
func (pc *passContext) holderStore(st *ssa.Store, ls *lockState) {
	a, ok := st.Addr.(*ssa.Alloc)
	if !ok || !pc.holderOwned(a) {
		return
	}
	if c, ok := st.Val.(*ssa.Call); ok && pc.holderRole(c.Common()) == roleMake {
		return
	}
	ls.modify()
	delete(ls.stored, a)
}

// holderSlots adds the holder and link slots of inst.
func (pc *passContext) holderSlots(inst ssa.Instruction, si *slotInfo) {
	switch x := inst.(type) {
	case *ssa.Alloc:
		if pc.holderOwned(x) {
			si.slots[x] = true
			si.holders = true
		}
	case ssa.CallInstruction:
		common := x.Common()
		if c := pc.onceRun(common); c != nil {
			si.slots[c] = true
			si.holders = true
			return
		}
		c, isCall := x.(*ssa.Call)
		switch role := pc.holderRole(common); role {
		case roleOnce:
			if isCall && pc.holderOwned(c) {
				si.slots[c] = true
				si.holders = true
			}
		case roleAdd, roleRun, roleDrop:
			if a, ok := common.Args[0].(*ssa.Alloc); ok && pc.holderOwned(a) {
				si.slots[a] = true
				si.holders = true
				if isCall && role == roleAdd && pc.holderLive(common.Args[1]) {
					si.slots[c] = true
				}
			}
		}
	}
}

// holderRunDefer reports whether the deferred call is the run of an owned holder.
func (pc *passContext) holderRunDefer(common *ssa.CallCommon) bool {
	if pc.onceRun(common) != nil {
		return true
	}
	if pc.holderRole(common) != roleRun {
		return false
	}
	a, ok := common.Args[0].(*ssa.Alloc)
	return ok && pc.holderOwned(a)
}

// holderTracked reports whether call makes, adds to or creates a holder that is followed.
func (pc *passContext) holderTracked(call ssa.CallInstruction, role string) bool {
	c, isCall := call.(*ssa.Call)
	switch role {
	case roleAdd:
		a, ok := call.Common().Args[0].(*ssa.Alloc)
		return ok && pc.holderOwned(a)
	case roleOnce:
		return isCall && pc.holderOwned(c)
	case roleMake:
		if !isCall || c.Referrers() == nil {
			return false
		}
		for _, ref := range *c.Referrers() {
			if st, ok := ref.(*ssa.Store); ok {
				if a, ok := st.Addr.(*ssa.Alloc); ok && pc.holderOwned(a) {
					return true
				}
			}
		}
	}
	return false
}

// holderArgRoots visits the captures of the funcs a followed make, add or OnceFunc call takes.
func (pc *passContext) holderArgRoots(call ssa.CallInstruction, visit, load func(ssa.Value), sub func(*ssa.Function) *slotInfo) {
	common := call.Common()
	if !pc.holderTracked(call, pc.holderRole(common)) {
		return
	}
	for _, arg := range common.Args {
		mc, ok := arg.(*ssa.MakeClosure)
		if !ok || !pc.holderLive(mc) {
			continue
		}
		clfn := mc.Fn.(*ssa.Function)
		for i, fv := range clfn.FreeVars {
			if sub(clfn).loaded[fv] || pc.hasAliasFacts(fv) || isBoundMethod(clfn) {
				load(mc.Bindings[i])
				visit(mc.Bindings[i])
			}
		}
	}
}
