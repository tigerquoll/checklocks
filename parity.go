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

//go:build checklocks_parity

package checklocks

import (
	"fmt"
	"go/token"
	"go/types"
	"hash/fnv"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// decisionLogDir is where the decision log goes; empty writes none.
var decisionLogDir = os.Getenv("CHECKLOCKS_DECISION_LOG")

// markerBoundOn is false when CHECKLOCKS_MARKER_BOUND is "off": markers then keep every dropped key.
var markerBoundOn = os.Getenv("CHECKLOCKS_MARKER_BOUND") != "off"

// walkOrder picks the order the walk visits successors in: empty for SSA order, "reverse", or a decimal seed.
var walkOrder = os.Getenv("CHECKLOCKS_WALK_ORDER")

// succOrder is the order the walk visits a block's successors in.
func succOrder(fn *ssa.Function, block *ssa.BasicBlock) []*ssa.BasicBlock {
	return permuteSuccs(walkOrder, fn, block)
}

// permuteSuccs returns block's successors in the given order, never changing block.Succs.
// A seed flips a per-block coin, so the same seed gives the same order in every process.
func permuteSuccs(order string, fn *ssa.Function, block *ssa.BasicBlock) []*ssa.BasicBlock {
	reversed := false
	switch order {
	case "":
	case "reverse":
		reversed = true
	default:
		h := fnv.New64a()
		fmt.Fprintf(h, "%d\x00%s\x00%d", walkSeed(order), fn.String(), block.Index)
		reversed = h.Sum64()&1 == 1
	}
	if !reversed {
		return block.Succs
	}
	out := slices.Clone(block.Succs)
	slices.Reverse(out)
	return out
}

func walkSeed(order string) uint64 {
	seed, err := strconv.ParseUint(order, 10, 64)
	if err != nil {
		panic(fmt.Sprintf("CHECKLOCKS_WALK_ORDER %q is not empty, \"reverse\" or a decimal seed", order))
	}
	return seed
}

// workRank orders the worklist: as untagged for SSA order, newest first for "reverse", by a
// seeded hash of the arrival number for a seed.
func workRank(fn *ssa.Function, rpo, seq int) [2]int {
	switch walkOrder {
	case "":
		return [2]int{rpo, seq}
	case "reverse":
		return [2]int{0, -seq}
	}
	h := fnv.New64a()
	fmt.Fprintf(h, "%d\x00%s\x00%d", walkSeed(walkOrder), fn.String(), seq)
	return [2]int{int(h.Sum64() >> 1), seq}
}

// parityCheckEntry panics unless an entry's path has the key it is held under and its cached key matches a
// fresh encoding.
func parityCheckEntry(key pathKey, info lockInfo) {
	if fresh := info.path.freshKey(); info.path.Key() != key || key != fresh {
		panic(fmt.Sprintf("lock table parity: key %q, path key %q, fresh %q", key, info.path.Key(), fresh))
	}
}

// parityCheckMarked panics unless two paths under one marker key read the same in a report.
func parityCheckMarked(key pathKey, a, b lockPath) {
	if a.Key() != key || b.Key() != key || a.String() != b.String() {
		panic(fmt.Sprintf("marker parity: key %q, paths %q and %q", key, a.String(), b.String()))
	}
}

const replayRuns = 2

// blockCapture is what one transfer of a block produced.
type blockCapture struct {
	findings     []string
	observations []string
	decisions    []string
	state        string
}

// blockParity holds the walk's capture of a block and that of the replay run in progress.
type blockParity struct {
	walk, run blockCapture

	// out is the state the solve ended the block in.
	out *lockState

	// runs counts the replay runs that ended.
	runs int

	// wantIn and wantOut are the defer stacks the replay must start and end the block with once the join has run.
	wantIn, wantOut *deferStack

	// insertKey is the element key of the parent when it was queued, outKey that of out.
	insertKey, outKey string
}

func (pc *passContext) capture() *blockCapture {
	switch pc.emit {
	case emitWalk:
		return &pc.current.parity.walk
	case emitReplay:
		return &pc.current.parity.run
	}
	return nil
}

// parityFinding records a report, and panics if a check region raises one its last decision
// does not cover.
func (pc *passContext) parityFinding(pos token.Pos, fmtStr string, args ...any) {
	if pc.current != nil || pc.decisions.region > 0 {
		if last := pc.decisions.last; !last.open || last.pos != pos {
			panic(fmt.Sprintf("decision log: report without decision at %s", pc.pass.Fset.Position(pos)))
		}
		pc.decisions.last.open = false
	}
	if c := pc.capture(); c != nil {
		c.findings = append(c.findings, fmt.Sprintf("%d: %s", pos, fmt.Sprintf(fmtStr, args...)))
	}
}

func (pc *passContext) parityObservation(inst almostInst, accessObj types.Object, ls *lockState) {
	if c := pc.capture(); c != nil {
		c.observations = append(c.observations, fmt.Sprintf("%d %v %s", inst.Pos(), accessObj, ls.identitySummary(func(lockInfo) bool { return true })))
	}
}

// entered panics unless the parent still has the key it was queued under.
func (p *blockParity) entered(pc *passContext, fn *ssa.Function, parent *lockState, key string) {
	p.insertKey = key
	if now := pc.elementKey(fn, parent); now != key {
		panic(fmt.Sprintf("block solve parity: %s: the parent changed after it was queued: %q, now %q", fn.String(), key, now))
	}
}

func (p *blockParity) walked(pc *passContext, fn *ssa.Function, ls *lockState) {
	p.walk.state = ls.identitySummary(func(lockInfo) bool { return true })
	p.out = ls
	p.outKey = pc.elementKey(fn, ls)
}

func (p *blockParity) joined(in, out deferStack) { p.wantIn, p.wantOut = &in, &out }

// replayed panics unless the replay run that just ended matches the walk's capture.
func (p *blockParity) replayed(pc *passContext, r *blockRecord, ls *lockState, grew bool) {
	where := fmt.Sprintf("%s block %d run %d", r.wc.fn.String(), r.block.Index, p.runs)
	p.runs++
	if now := pc.elementKey(r.wc.fn, r.parent); now != p.insertKey {
		panic(fmt.Sprintf("block replay parity: %s: the parent changed before its replay: %q, now %q", where, p.insertKey, now))
	}
	if grew {
		panic(fmt.Sprintf("block replay parity: %s: replay entered a nested walk", where))
	}
	p.run.state = ls.identitySummary(func(lockInfo) bool { return true })
	run, walk := p.run, p.walk
	p.run = blockCapture{}
	slices.Sort(run.findings)
	slices.Sort(walk.findings)
	slices.Sort(run.observations)
	slices.Sort(walk.observations)
	slices.Sort(run.decisions)
	slices.Sort(walk.decisions)
	if d := firstDifference(walk.findings, run.findings); d != "" {
		panic(fmt.Sprintf("block replay parity: %s: findings: %s", where, d))
	}
	if d := firstDifference(walk.observations, run.observations); d != "" {
		panic(fmt.Sprintf("block replay parity: %s: observations: %s", where, d))
	}
	if d := firstDifference(walk.decisions, run.decisions); d != "" {
		panic(fmt.Sprintf("block replay parity: %s: decisions: %s", where, d))
	}
	if run.state != walk.state {
		panic(fmt.Sprintf("block replay parity: %s: state: walk %q, replay %q", where, walk.state, run.state))
	}
	if !pc.sameElement(r.wc.fn, p.out, ls) {
		panic(fmt.Sprintf("block replay parity: %s: the replay's out is not the solve's", where))
	}
	if key := pc.elementKey(r.wc.fn, ls); key != p.outKey {
		panic(fmt.Sprintf("block replay parity: %s: the replay's out key %q is not the solve's %q", where, key, p.outKey))
	}
	if msg := p.deferStacksOff(r.parent.deferStack, ls.deferStack); msg != "" {
		panic(fmt.Sprintf("block replay parity: %s: %s", where, msg))
	}
}

// firstDifference describes the first place two sorted lists differ, or returns "".
func firstDifference(walk, run []string) string {
	for i := 0; i < max(len(walk), len(run)); i++ {
		switch {
		case i >= len(walk):
			return fmt.Sprintf("replay has extra %q", run[i])
		case i >= len(run):
			return fmt.Sprintf("replay lacks %q", walk[i])
		case walk[i] != run[i]:
			return fmt.Sprintf("walk %q, replay %q", walk[i], run[i])
		}
	}
	return ""
}

// decisionState is what the tagged build keeps about check decisions.
type decisionState struct {
	// last is the latest decision; it is open while it failed and no report has used it.
	last struct {
		pos  token.Pos
		open bool
	}

	// region is the number of checkFunction calls under way, whose reports each need a decision.
	region int

	lines map[string]struct{}

	// logged lists the lines in the order they entered lines.
	logged []string
}

func (d *decisionState) enter() { d.region++ }
func (d *decisionState) leave() { d.region-- }

// suppressed closes the last decision, whose failure is silenced and so has no report.
func (pc *passContext) suppressed() { pc.decisions.last.open = false }

// decide records the answer of one check. A walk keeps it for the block's parity; a
// replay run keeps it too and, like a direct check, logs it.
func (pc *passContext) decide(at decisionAt, kind decisionKind, ok bool, subject ...any) {
	line := pc.decisionLine(at, kind, ok, subject)
	pc.decisions.last.pos, pc.decisions.last.open = at.pos, !ok
	if c := pc.capture(); c != nil {
		c.decisions = append(c.decisions, line)
	}
	if pc.emit != emitWalk && decisionLogDir != "" {
		if pc.decisions.lines == nil {
			pc.decisions.lines = make(map[string]struct{})
		}
		if _, ok := pc.decisions.lines[line]; !ok {
			pc.decisions.lines[line] = struct{}{}
			pc.decisions.logged = append(pc.decisions.logged, line)
		}
	}
}

// decisionMark returns a point withdrawDecisions can return the log to.
func (pc *passContext) decisionMark() int { return len(pc.decisions.logged) }

// withdrawDecisions drops the lines first logged since mark.
func (pc *passContext) withdrawDecisions(mark int) {
	for _, line := range pc.decisions.logged[mark:] {
		delete(pc.decisions.lines, line)
	}
	pc.decisions.logged = pc.decisions.logged[:mark]
}

func (pc *passContext) decisionLine(at decisionAt, kind decisionKind, ok bool, subject []any) string {
	fn, coord := at.fn, at.label
	if at.inst != nil {
		fn, coord = instCoord(at.inst)
	} else if at.label == "exit" {
		coord += ":" + strconv.Itoa(at.index)
	}
	pos := "-:0:0"
	if at.pos.IsValid() {
		p := pc.pass.Fset.PositionFor(at.pos, true)
		pos = fmt.Sprintf("%s:%d:%d", filepath.Base(p.Filename), p.Line, p.Column)
	}
	parts := make([]string, len(subject))
	for i, s := range subject {
		parts[i] = fmt.Sprint(s)
	}
	return strings.Join([]string{pos, relFuncName(fn), coord, string(kind), strings.Join(parts, " "), at.context, strconv.FormatBool(ok)}, "\t")
}

// instCoord returns the function holding inst and its place in it as block and index.
func instCoord(inst ssa.Instruction) (*ssa.Function, string) {
	if w, ok := inst.(noReferrers); ok {
		inst = w.Instruction
	}
	return inst.Parent(), fmt.Sprintf("b%d.i%d", inst.Block().Index, slices.Index(inst.Block().Instrs, inst))
}

// qualifiedName names an accessed object by its package if it is a global, or by its struct
// type if it is a field, so a global and a field of one name differ.
func qualifiedName(from ssa.Value, obj types.Object) string {
	if v, ok := obj.(*types.Var); !ok || !v.IsField() {
		return obj.Pkg().Name() + "." + obj.Name()
	}
	typ := from.Type()
	if p, ok := typ.Underlying().(*types.Pointer); ok {
		typ = p.Elem()
	}
	return types.TypeString(typ, func(p *types.Package) string { return p.Name() }) + "." + obj.Name()
}

// inlineContext names a walk by the top-level function and the call sites inlined to reach it.
// A walk with no call site of its own, a top-level or MakeClosure one, is named by its function.
func inlineContext(outer *walkContext, site callSite, fn *ssa.Function) string {
	if outer == nil || site.instr == nil {
		return relFuncName(fn)
	}
	_, coord := instCoord(site.instr)
	return outer.context + ">" + coord
}

// writeDecisions writes the sorted, deduplicated decisions of this vet unit to its own file
// in the decision log directory.
func (pc *passContext) writeDecisions() {
	if decisionLogDir == "" {
		return
	}
	name := url.PathEscape(pc.pass.Pkg.Path())
	for _, f := range pc.pass.Files {
		if strings.HasSuffix(pc.pass.Fset.File(f.Pos()).Name(), "_test.go") {
			name += "@test"
			break
		}
	}
	var out strings.Builder
	for _, line := range slices.Sorted(maps.Keys(pc.decisions.lines)) {
		out.WriteString(line + "\n")
	}
	tmp, err := os.CreateTemp(decisionLogDir, name+".tmp*")
	if err == nil {
		_, err = tmp.WriteString(out.String())
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(tmp.Name(), filepath.Join(decisionLogDir, name+".log"))
		}
		if err != nil {
			os.Remove(tmp.Name())
		}
	}
	if err != nil {
		panic(fmt.Sprintf("decision log: %v", err))
	}
}

// recoverPanics is off so that a panic fails the parity build loudly.
var recoverPanics = false

// deferStacksOff describes how the replay's start and end defer stacks differ from the joined ones, or returns "".
func (p *blockParity) deferStacksOff(in, out deferStack) string {
	for i, e := range out.noops {
		if slices.Contains(out.noops[:i], e) {
			return "a no-op entry is on the stack twice"
		}
	}
	switch {
	case p.wantIn != nil && !in.equal(*p.wantIn):
		return "the replay started on a defer stack that is not the joined one"
	case p.wantOut != nil && !out.equal(*p.wantOut):
		return "the replay's defer stack is not the joined one"
	}
	return ""
}
