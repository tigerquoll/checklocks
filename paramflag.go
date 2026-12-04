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
	"go/token"
	"maps"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// A function that locks under a bool flag is walked once per value of the flag, and the
// reports of the walks are united. The flag is an SSA value that never changes in a call.

// maxPinnedFlags is the most flags of one function that are walked in every combination.
const maxPinnedFlags = 2

type pflagState struct {
	// pins holds the value each flag is walked under.
	pins map[ssa.Value]bool

	// owned is set while a function is walked per value; the walks inside it decide nothing.
	owned bool

	// gaveUps counts the walks recorded as given up; a nested walk over budget is seen through
	// overBudget.
	gaveUps int

	roots  map[*ssa.Function][]ssa.Value
	cells  map[*ssa.FreeVar]ssa.Value
	chains map[chainKey]int
}

// chainKey names the walk reached from the walk path by instr.
type chainKey struct {
	path  int
	instr ssa.CallInstruction
}

// retKey names a function as walked from one chain of call sites in one entry lock state,
// the same under every assignment.
type retKey struct {
	fn    *ssa.Function
	path  int
	entry string
}

// returnNote is what one walk returned, held in pending for the owner.
type returnNote struct {
	key     retKey
	ignore  bool
	index   int
	context string
	exits   map[string]string
}

// pathOf returns the chain of call sites that reaches a walk entered from outer at site.
func (pc *passContext) pathOf(outer *walkContext, site callSite) int {
	if outer == nil || !pc.pflag.owned {
		return 0
	}
	k := chainKey{outer.path, site.instr}
	if id, ok := pc.pflag.chains[k]; ok {
		return id
	}
	if pc.pflag.chains == nil {
		pc.pflag.chains = make(map[chainKey]int)
	}
	id := len(pc.pflag.chains) + 1
	pc.pflag.chains[k] = id
	return id
}

// flagSucc returns the successor of an If on a pinned flag.
func (pc *passContext) flagSucc(block *ssa.BasicBlock) *ssa.BasicBlock {
	if len(pc.pflag.pins) == 0 {
		return nil
	}
	ifi, ok := block.Instrs[len(block.Instrs)-1].(*ssa.If)
	if !ok {
		return nil
	}
	val, ok := pc.pflag.pins[pc.flagRoot(ifi.Cond)]
	switch {
	case !ok:
		return nil
	case val:
		return block.Succs[0]
	}
	return block.Succs[1]
}

// flagRoot names the flag an If condition tests: a parameter, the cell a parameter was
// spilled to, or the value itself.
func (pc *passContext) flagRoot(cond ssa.Value) ssa.Value {
	switch c := cond.(type) {
	case *ssa.Parameter:
		return c
	case *ssa.UnOp:
		if c.Op != token.MUL {
			return c
		}
		switch x := c.X.(type) {
		case *ssa.Alloc:
			return x
		case *ssa.FreeVar:
			return pc.cellOf(x)
		}
		return nil
	case ssa.Instruction:
		return cond
	}
	return nil
}

// cellOf returns the cell every closure creation binds to fv, or nil where they differ.
func (pc *passContext) cellOf(fv *ssa.FreeVar) ssa.Value {
	if cell, ok := pc.pflag.cells[fv]; ok {
		return cell
	}
	var cell ssa.Value
	lit := fv.Parent()
	i := slices.Index(lit.FreeVars, fv)
	conflict := false
	if parent := lit.Parent(); parent != nil {
		for _, blk := range parent.Blocks {
			for _, inst := range blk.Instrs {
				mc, ok := inst.(*ssa.MakeClosure)
				if !ok || mc.Fn != ssa.Value(lit) {
					continue
				}
				var c ssa.Value
				switch b := mc.Bindings[i].(type) {
				case *ssa.Alloc:
					c = b
				case *ssa.FreeVar:
					c = pc.cellOf(b)
				}
				conflict = conflict || c == nil || cell != nil && c != cell
				cell = c
			}
		}
	}
	if conflict {
		cell = nil
	}
	if pc.pflag.cells == nil {
		pc.pflag.cells = make(map[*ssa.FreeVar]ssa.Value)
	}
	pc.pflag.cells[fv] = cell
	return cell
}

// flagRuns returns the flag assignments to walk fn under, or nil for the plain walk.
// A walk with a parent state, or inside an owner, runs under the owner's assignment.
func (pc *passContext) flagRuns(fn *ssa.Function, parent *lockState) []map[ssa.Value]bool {
	if parent != nil || pc.pflag.owned {
		return nil
	}
	roots := pc.flagRoots(fn)
	if len(roots) == 0 || len(roots) > maxPinnedFlags {
		return nil
	}
	asgs := make([]map[ssa.Value]bool, 1<<len(roots))
	for mask := range asgs {
		asgs[mask] = make(map[ssa.Value]bool, len(roots))
		for i, r := range roots {
			asgs[mask][r] = mask&(1<<i) != 0
		}
	}
	return asgs
}

// flagRoots returns the flags of fn that qualify: tested by two Ifs, one of which
// dominates a block that holds a lock operation.
func (pc *passContext) flagRoots(fn *ssa.Function) []ssa.Value {
	if roots, ok := pc.pflag.roots[fn]; ok {
		return roots
	}
	var roots []ssa.Value
	defer func() {
		if pc.pflag.roots == nil {
			pc.pflag.roots = make(map[*ssa.Function][]ssa.Value)
		}
		pc.pflag.roots[fn] = roots
	}()
	if len(fn.Blocks) == 0 {
		return nil
	}
	cfg := pc.cfgOf(fn)
	type ifSite struct {
		fn  *ssa.Function
		blk *ssa.BasicBlock
	}
	sites := make(map[ssa.Value][]ifSite)
	var order []ssa.Value
	scan := func(g *ssa.Function) {
		for _, blk := range g.Blocks {
			ifi, ok := blk.Instrs[len(blk.Instrs)-1].(*ssa.If)
			if !ok {
				continue
			}
			root := pc.flagRoot(ifi.Cond)
			valid := false
			switch r := root.(type) {
			case nil:
			case *ssa.Parameter:
				valid = g == fn
			case *ssa.Alloc:
				valid = r.Parent() == fn && paramCell(fn, r)
			case ssa.Instruction:
				valid = g == fn && r.Parent() == fn && !cfg.cyclic[r.Block()]
			}
			if !valid {
				continue
			}
			if _, seen := sites[root]; !seen {
				order = append(order, root)
			}
			sites[root] = append(sites[root], ifSite{g, blk})
		}
	}
	scan(fn)
	for work := slices.Clone(fn.AnonFuncs); len(work) > 0; {
		g := work[0]
		work = append(work[1:], g.AnonFuncs...)
		scan(g)
	}
	for _, root := range order {
		if len(sites[root]) >= 2 && slices.ContainsFunc(sites[root], func(s ifSite) bool { return pc.guardsLock(s.fn, s.blk) }) {
			roots = append(roots, root)
		}
	}
	return roots
}

// guardsLock reports whether a successor of blk dominates a block holding a lock operation.
func (pc *passContext) guardsLock(fn *ssa.Function, blk *ssa.BasicBlock) bool {
	for _, b := range fn.Blocks {
		if !slices.ContainsFunc(b.Instrs, func(inst ssa.Instruction) bool {
			var common *ssa.CallCommon
			switch x := inst.(type) {
			case *ssa.Call:
				common = &x.Call
			case *ssa.Defer:
				common = &x.Call
			default:
				return false
			}
			_, _, _, ok := lockCallSite(pc.pass, common)
			return ok
		}) {
			continue
		}
		if slices.ContainsFunc(blk.Succs, func(s *ssa.BasicBlock) bool { return s.Dominates(b) }) {
			return true
		}
	}
	return false
}

// paramCell reports whether cell holds a parameter of fn stored once at entry and is
// otherwise only loaded or bound to closures that only load it.
func paramCell(fn *ssa.Function, cell *ssa.Alloc) bool {
	var rest []ssa.Instruction
	stores := 0
	for _, ref := range *cell.Referrers() {
		st, ok := ref.(*ssa.Store)
		if !ok || st.Addr != ssa.Value(cell) {
			rest = append(rest, ref)
			continue
		}
		if p, isParam := st.Val.(*ssa.Parameter); !isParam || p.Parent() != fn || st.Block() != fn.Blocks[0] {
			return false
		}
		stores++
	}
	return stores == 1 && loadsOnly(cell, rest)
}

// loadsOnly reports whether refs, the referrers of val, only load it or bind it to closures that do.
func loadsOnly(val ssa.Value, refs []ssa.Instruction) bool {
	for _, ref := range refs {
		switch r := ref.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			if r.Op != token.MUL {
				return false
			}
		case *ssa.MakeClosure:
			for i, b := range r.Bindings {
				if fv := r.Fn.(*ssa.Function).FreeVars[i]; b == val && !loadsOnly(fv, *fv.Referrers()) {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

// walkPinned walks the function once per assignment, from root, and decides the return states of
// every walk on their union. It reports false, with the walk state as it found it, where a walk gives up.
func (pc *passContext) walkPinned(asgs []map[ssa.Value]bool, wc *walkContext, root *ssa.BasicBlock, ls *lockState) bool {
	recordsAt, pendingAt, decisionsAt, markedAt, givenUpAt, walksAt := len(pc.records), len(pc.pending), pc.decisionMark(), len(pc.marked), len(pc.givenUp), pc.walks
	overBudgetAt, gaveUpsAt := pc.overBudget, pc.pflag.gaveUps
	unjoined := maps.Clone(pc.unjoined)
	var gaveUp map[*ssa.Function]string
	if pc.engine != nil {
		gaveUp = maps.Clone(pc.engine.gaveUp)
	}
	pc.pflag.owned = true
	if pc.pflag.pins == nil {
		pc.pflag.pins = make(map[ssa.Value]bool)
	}
	defer func() {
		pc.pflag.owned = false
		clear(pc.pflag.pins)
		if pendingAt <= len(pc.pending) {
			rest := slices.DeleteFunc(pc.pending[pendingAt:], func(r pendingReport) bool { return r.ret != nil })
			pc.pending = pc.pending[:pendingAt+len(rest)]
		}
	}()
	var collected []*ssa.Function
	withdraw := func() {
		for _, f := range pc.marked[markedAt:] {
			delete(pc.functions, f)
			collected = append(collected, f)
		}
		pc.marked = pc.marked[:markedAt]
	}
	for _, asg := range asgs {
		withdraw()
		pc.walks = walksAt
		w := *wc
		w.returnStates, w.exits = make(map[string]string), nil
		from := len(pc.records)
		maps.Copy(pc.pflag.pins, asg)
		pc.solve(&w, root, ls.fork())
		if w.gaveUp || pc.overBudget || pc.pflag.gaveUps > gaveUpsAt {
			pc.records, pc.pending = pc.records[:recordsAt], pc.pending[:pendingAt]
			pc.withdrawDecisions(decisionsAt)
			withdraw()
			for _, f := range pc.givenUp[givenUpAt:] {
				delete(pc.givenUpSet, f)
			}
			pc.givenUp = pc.givenUp[:givenUpAt]
			pc.unjoined = unjoined
			if pc.engine != nil {
				pc.engine.gaveUp = gaveUp
			}
			pc.walks, pc.overBudget = walksAt, overBudgetAt
			return false
		}
		pc.noteReturns(&w, root.Index)
		pc.joinDefers(&w, from)
	}
	for _, f := range collected {
		if _, ok := pc.functions[f]; !ok {
			pc.functions[f] = struct{}{}
			pc.marked = append(pc.marked, f)
		}
	}
	pc.decideNotes(pendingAt)
	return true
}

// noteReturns holds what wc returned, for the owner to decide on.
func (pc *passContext) noteReturns(wc *walkContext, index int) {
	n := &returnNote{
		key:     retKey{wc.fn, wc.path, entryText(wc.entryLocks)},
		ignore:  wc.lff.Ignore,
		index:   index,
		context: wc.context,
		exits:   wc.returnStates,
	}
	pc.pending = append(pc.pending, pendingReport{pos: wc.fn.Pos(), ret: n})
}

// entryText names the locks a walk was entered with, by identity.
func entryText(entry map[pathKey]bool) string {
	parts := make([]string, 0, len(entry))
	for k, x := range entry {
		parts = append(parts, fmt.Sprintf("%q %t", string(k), x))
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// decideNotes decides each walked function once per site chain and entry state, as incompatible
// if the walks of all assignments returned two states, and withdraws the notes from pending.
func (pc *passContext) decideNotes(from int) {
	type union struct {
		first *returnNote
		all   map[string]string
	}
	var order []*union
	byKey := make(map[retKey]*union)
	kept := pc.pending[:from]
	for _, r := range pc.pending[from:] {
		n := r.ret
		if n == nil {
			kept = append(kept, r)
			continue
		}
		u := byKey[n.key]
		if u == nil {
			u = &union{first: n, all: make(map[string]string)}
			byKey[n.key] = u
			order = append(order, u)
		}
		maps.Copy(u.all, n.exits)
	}
	pc.pending = kept
	for _, u := range order {
		n := u.first
		pc.decideReturns(n.key.fn, n.ignore, n.context, n.index, u.all)
	}
}
