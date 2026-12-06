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
	"strings"

	"golang.org/x/tools/go/ssa"
)

// acquireSet returns the guards the function takes: HeldOnExit less HeldOnEntry.
func (lff *lockFunctionFacts) acquireSet() map[string]functionGuardInfo {
	set := make(map[string]functionGuardInfo)
	for name, g := range lff.HeldOnExit {
		if _, ok := lff.HeldOnEntry[name]; !ok {
			set[name] = g
		}
	}
	return set
}

// setUnlockFunc validates the +checklocksunlockfunc markers of d and records the releaser.
func (lff *lockFunctionFacts) setUnlockFunc(pc *passContext, d *ast.FuncDecl, names []string) {
	if len(names) == 0 {
		return
	}
	const prefix = "annotation +checklocksunlockfunc"
	if len(names) > 1 {
		pc.maybeFail(d.Pos(), "%s appears more than once", prefix)
		return
	}
	switch set := lff.acquireSet(); {
	case len(set) == 0:
		pc.maybeFail(d.Pos(), "%s needs a +checklocksacquire annotation", prefix)
		return
	case len(set) > 1:
		pc.maybeFail(d.Pos(), "%s needs exactly one acquired lock", prefix)
		return
	}
	index := 0
	if d.Type.Results != nil {
		for _, f := range d.Type.Results.List {
			if len(f.Names) == 0 {
				index++
				continue
			}
			for _, n := range f.Names {
				if n.Name != names[0] {
					index++
					continue
				}
				sig, ok := pc.pass.TypesInfo.TypeOf(f.Type).Underlying().(*types.Signature)
				if !ok || sig.Params().Len() != 0 || sig.Results().Len() != 0 {
					pc.maybeFail(d.Pos(), "%s result %s is not a func()", prefix, names[0])
					return
				}
				lff.UnlockFunc = index + 1
				return
			}
		}
	}
	pc.maybeFail(d.Pos(), "%s names no result %s", prefix, names[0])
}

// releaserCallee returns the acquire set of the callee of c when it declares result k its releaser.
// Only a call of a declared function counts: not one through a method value or an interface.
func (pc *passContext) releaserCallee(c *ssa.Call, k int) (map[string]functionGuardInfo, bool) {
	fn, ok := c.Call.Value.(*ssa.Function)
	if !ok {
		return nil, false
	}
	obj := funcObject(fn)
	if obj == nil {
		return nil, false
	}
	var lff lockFunctionFacts
	pc.importLockFunctionFacts(obj, &lff)
	if lff.UnlockFunc == 0 || (k >= 0 && lff.UnlockFunc != k+1) {
		return nil, false
	}
	set := lff.acquireSet()
	return set, len(set) > 0
}

// releaserMaker returns the call and acquire set of v when v is the releaser result of a call.
func (pc *passContext) releaserMaker(v ssa.Value) (*ssa.Call, map[string]functionGuardInfo, bool) {
	x, ok := v.(*ssa.Extract)
	if !ok {
		return nil, nil, false
	}
	c, ok := x.Tuple.(*ssa.Call)
	if !ok {
		return nil, nil, false
	}
	set, ok := pc.releaserCallee(c, x.Index)
	return c, set, ok
}

// releaserGate reports whether the arguments the parameter-rooted guards of set resolve through
// still name, at the release, what they named when c took the lock.
func releaserGate(site callSite, c *ssa.Call, set map[string]functionGuardInfo) bool {
	for _, g := range set {
		var index int
		switch r := g.Resolver.(type) {
		case *parameterGuard:
			index = r.Index
		case *typeAssertGuard:
			index = r.ParamIndex
		default:
			continue
		}
		chain, ok := chainOf(c.Call.Args[index])
		if !ok {
			return false
		}
		if len(chain.loads) == 0 {
			continue
		}
		fn := c.Parent()
		if familyWrites(fn, chain.loads) {
			return false
		}
		starts, avoid := exits(fn), ssa.Instruction(c)
		if _, deferred := site.instr.(*ssa.Defer); !deferred {
			starts = []flowPos{before(site.instr)}
		} else {
			avoid = nil
		}
		between := flow([]flowPos{after(c)}, true, avoid)
		for in := range flow(starts, false, avoid) {
			st, ok := in.(*ssa.Store)
			if ok && between[in] && slices.ContainsFunc(chain.loads, func(l *ssa.UnOp) bool { return sameCell(st.Addr, l.X) }) {
				return false
			}
		}
	}
	return true
}

// storedReleaser returns the releaser result the func Phi called by site holds in ls.
func (pc *passContext) storedReleaser(site callSite, ls *lockState) *ssa.Extract {
	if site.kind != siteCall || site.held {
		return nil
	}
	phi, ok := site.Common().Value.(*ssa.Phi)
	if !ok {
		return nil
	}
	x, _ := ls.stored[phi].(*ssa.Extract)
	return x
}

// unlockCall applies a call of the releaser result x: the lock its call acquired is released.
func (pc *passContext) unlockCall(site callSite, wc *walkContext, ls *lockState, x *ssa.Extract) {
	c, set, ok := pc.releaserMaker(x)
	if !ok || !releaserGate(site, c, set) {
		return
	}
	site.common, site.result = &c.Call, c
	pc.postFunctionCallUpdate(site, &lockFunctionFacts{HeldOnEntry: set, Ignore: wc.lff.Ignore}, ls, wc.context)
}

// nilRootGuards returns the guards ret's function acquires that are rooted at a result ret returns as nil.
func nilRootGuards(lff *lockFunctionFacts, ret *ssa.Return) map[string]functionGuardInfo {
	if lff.UnlockFunc == 0 || ret == nil {
		return nil
	}
	var out map[string]functionGuardInfo
	for name, g := range lff.acquireSet() {
		if r, ok := g.Resolver.(*returnGuard); ok && r.Index < len(ret.Results) && isNilConst(ret.Results[r.Index]) {
			if out == nil {
				out = make(map[string]functionGuardInfo)
			}
			out[name] = g
		}
	}
	return out
}

// checkUnlockFunc reports a return whose releaser result is not the bound release of the one lock
// the function acquires.
func (pc *passContext) checkUnlockFunc(wc *walkContext, ret *ssa.Return, rls *lockState, at decisionAt) {
	k := wc.lff.UnlockFunc - 1
	set := wc.lff.acquireSet()
	names := slices.Sorted(maps.Keys(set))
	ok := len(names) > 0
	for _, name := range names {
		g := set[name]
		rv := g.Resolver.resolveStatic(pc, rls, wc.fn, ret)
		ok = ok && rv.valid() && pc.boundRelease(ret.Results[k], rls, rv, g.Exclusive)
	}
	pc.decide(at, unlockFuncCheck, ok, strings.Join(names, ","))
	if ok {
		return
	}
	if _, forced := pc.forced[pc.positionKey(at.pos)]; forced || wc.lff.Ignore {
		pc.suppressed()
		return
	}
	pc.maybeFailLocks(rls, at.pos, "return value %s is not a releaser of %s (locks: %s)", wc.fn.Signature.Results().At(k).Name(), strings.Join(names, ", "), rls.String())
}

// boundRelease reports whether v is the release of the lock rv names, in the mode it is held.
func (pc *passContext) boundRelease(v ssa.Value, ls *lockState, rv resolvedValue, exclusive bool) bool {
	mc, ok := v.(*ssa.MakeClosure)
	if !ok {
		return false
	}
	bf := mc.Fn.(*ssa.Function)
	if !isBoundMethod(bf) {
		return false
	}
	obj := funcObject(bf)
	if obj == nil || lockCall(pc.pass, obj) != opRelease || lockOpShared(obj.Name()) == exclusive {
		return false
	}
	bound := makeResolvedValue(mc.Bindings[0], nil)
	want, _ := rv.valueAndObject(ls)
	got, _ := bound.valueAndObject(ls)
	return ls.aliasPath(got).Key() == ls.aliasPath(want).Key()
}

// unlockNilEdge drops, on the edge where a releaser call's root result tests nil, the lock that
// call acquired. It never decides or reports, and forks before it writes.
func (pc *passContext) unlockNilEdge(block, succ *ssa.BasicBlock, ls *lockState) *lockState {
	n := len(block.Instrs)
	if n == 0 || len(block.Succs) != 2 {
		return ls
	}
	br, ok := block.Instrs[n-1].(*ssa.If)
	if !ok {
		return ls
	}
	b, ok := br.Cond.(*ssa.BinOp)
	if !ok || (b.Op != token.EQL && b.Op != token.NEQ) {
		return ls
	}
	v := b.X
	switch {
	case isNilConst(b.Y):
	case isNilConst(b.X):
		v = b.Y
	default:
		return ls
	}
	x, ok := v.(*ssa.Extract)
	if !ok {
		return ls
	}
	c, ok := x.Tuple.(*ssa.Call)
	if !ok {
		return ls
	}
	nilSucc := block.Succs[0]
	if b.Op == token.NEQ {
		nilSucc = block.Succs[1]
	}
	if succ != nilSucc {
		return ls
	}
	set, ok := pc.releaserCallee(c, -1)
	if !ok {
		return ls
	}
	out := ls
	for _, name := range slices.Sorted(maps.Keys(set)) {
		g := set[name]
		if r, ok := g.Resolver.(*returnGuard); !ok || r.Index != x.Index {
			continue
		}
		rv := g.Resolver.resolveCall(pc, ls, c.Call.Args, c)
		if !rv.valid() {
			continue
		}
		if _, held := out.isHeld(rv, false); !held {
			continue
		}
		if out == ls {
			out = ls.fork()
		}
		out.unlockField(rv, g.Exclusive)
	}
	return out
}
