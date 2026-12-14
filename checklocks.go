// Copyright 2020 The gVisor Authors.
// Modifications copyright 2026 The checklocks Authors.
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

// Package checklocks performs lock analysis to identify and flag unprotected
// access to annotated fields.
//
// For detailed usage refer to README.md in the same directory.
package checklocks

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"runtime/debug"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

// Analyzer is the main entrypoint.
var Analyzer = &analysis.Analyzer{
	Name:       "checklocks",
	Doc:        "checks lock preconditions on functions and fields",
	Run:        run,
	Requires:   []*analysis.Analyzer{buildssa.Analyzer},
	ResultType: ownerResultType,
	FactTypes: []analysis.Fact{
		(*atomicAlignment)(nil),
		(*freshFacts)(nil),
		(*globalAccessorFacts)(nil),
		(*lockGuardFacts)(nil),
		(*lockPrimitiveFacts)(nil),
		(*lockFunctionFacts)(nil),
		(*lockTypeFacts)(nil),
		(*holderFacts)(nil),
	},
}

var (
	enableInferred = true
	enableAtomic   = true
	enableWrappers = true
)

func init() {
	Analyzer.Flags.BoolVar(&enableInferred, "inferred", true, "enable inferred locks")
	Analyzer.Flags.BoolVar(&enableAtomic, "atomic", true, "enable atomic checks")
	Analyzer.Flags.BoolVar(&enableWrappers, "wrappers", true, "report diagnostics that have no source position")
}

// objectObservations tracks lock correlations.
type objectObservations struct {
	counts map[types.Object]int
	total  int
}

// hintBuffer is one top-level function's observations, kept apart from the package's.
type hintBuffer struct {
	observations map[types.Object]*objectObservations
	counted      map[observationKey]struct{}
}

// passContext is a pass with additional expected failures.
//
// The embedded expectations carry the self-check annotations, and are shared
// with the other analyzers in this module; see expectations.go.
type passContext struct {
	*expectations
	pass         *analysis.Pass
	closures     map[*ast.FuncLit]*lockFunctionFacts
	functions    map[*ssa.Function]struct{}
	observations map[types.Object]*objectObservations

	// relevantDefers memoises deferRelevant per defer site.
	relevantDefers map[*ssa.Defer]bool

	// phiHolds memoises the receiver rule per call and maker of a func Phi.
	phiHolds map[phiHoldKey]bool

	// phiOff holds the family roots whose walks solve without func Phi slots, after a give-up with them.
	phiOff map[*ssa.Function]bool

	// cellOff holds the family roots whose walks solve without func cells, after a give-up with them.
	cellOff map[*ssa.Function]bool

	// holderOff holds the family roots whose walks solve without holder slots, after a give-up with them.
	holderOff map[*ssa.Function]bool

	// cellMakers memoises the literal each func variable qualifies as a cell of, nil when it does not.
	cellMakers map[*ssa.Alloc]*ssa.MakeClosure

	// holderOwn memoises holderOwned per holder variable and OnceFunc result.
	holderOwn map[ssa.Value]bool

	// phiLiveness memoises phiLive per func Phi.
	phiLiveness map[*ssa.Phi]map[*ssa.BasicBlock]bool

	// cfgs holds the block graph facts of each function, read by every solve of it.
	cfgs map[*ssa.Function]*cfgFacts

	// marked lists the functions checkFunction added to functions, in order, so a walk
	// that gives up can take back the ones it added.
	marked []*ssa.Function

	// givenUp lists the functions nested walks gave up on, with their closures transitively;
	// they are marked done when the top-level walk ends. givenUpSet is its membership.
	givenUp    []*ssa.Function
	givenUpSet map[*ssa.Function]struct{}

	// slotInfos memoises relevantSlots per function.
	slotInfos map[*ssa.Function]*slotInfo

	// onces memoises onceOf per literal.
	onces map[*ssa.Function]*onceClosure

	// boolFlags memoises boolFlagOf per variable.
	boolFlags   map[*ssa.Alloc]*boolFlag
	boolFlagFVs map[*ssa.FreeVar]*boolFlag

	// flagOff holds the family roots whose walks follow no bool flag, after a give-up with them.
	flagOff map[*ssa.Function]bool

	// walks counts the block walks of the top-level function being checked, and overBudget
	// is set when they pass maxFunctionWalks. Both are cleared when a top-level check starts.
	walks      int
	overBudget bool

	// pflag is the state of the per-value walks of bool lock flags; see paramflag.go.
	pflag pflagState

	// stats is what the tagged build keeps about the walk; see walkstats.go.
	stats walkStats

	// collect holds the reports back until flushReports emits them, and pending is
	// what has been held. Only checklocks' own run collects; see maybeFail.
	collect bool
	pending []pendingReport

	// counted names the observations already recorded for the inferred hints, so
	// that a site the walk reaches again adds nothing; see recordObservation.
	counted map[observationKey]struct{}

	// emit says where reports and observations go; see emitMode.
	emit emitMode

	// records holds the blocks the walk entered, for the replay, and current the one
	// being walked or replayed.
	records []*blockRecord
	current *blockRecord

	// fnHints holds the observations of the top-level function being checked until
	// it finishes; a function that panics leaves nothing behind. See contained.
	fnHints *hintBuffer

	// decisions is what the tagged build keeps about check decisions; see decide.
	decisions decisionState

	// engine is what lockorder and lockblocking read of the held locks; see engineview.go.
	engine *engineView

	// entryGuards names the guards each entry lock of the function being walked came from.
	entryGuards map[pathKey][]string

	// legacyLits is set while a literal is walked again with its caller's pending defers, and every literal it calls inline is walked that way too.
	legacyLits bool

	// foreign is set while a deferred call runs at the return of a function other than the one that deferred it.
	foreign bool

	// unjoined holds the literals walked, in the top function being analyzed, without joining their defer stacks.
	unjoined map[*ssa.Function]bool

	// storeScans holds the storesTracked result per (caller, literal), for the top function being analyzed.
	storeScans map[[2]*ssa.Function]bool

	// opFailed is set when a lock operation's transfer fails, whether or not a report follows.
	opFailed bool
}

// emitMode says what maybeFail and recordObservation do with what they are given.
type emitMode int

const (
	// emitDirect reports at once, or holds the report for flushReports.
	emitDirect emitMode = iota
	// emitWalk drops the report: the replay raises it.
	emitWalk
	// emitReplay reports as emitDirect does; checkFunction returns at once in it, so
	// the replay never re-enters a nested walk.
	emitReplay
)

// decisionKind names what a check decides.
type decisionKind string

const (
	guardResolve       decisionKind = "guardResolve"
	guardHeld          decisionKind = "guardHeld"
	atomicAccess       decisionKind = "atomicAccess"
	atomicWrite        decisionKind = "atomicWrite"
	goHeld             decisionKind = "goHeld"
	goRelease          decisionKind = "goRelease"
	effectResolve      decisionKind = "effectResolve"
	release            decisionKind = "release"
	acquire            decisionKind = "acquire"
	acquireDiscarded   decisionKind = "acquireDiscarded"
	callExcluded       decisionKind = "callExcluded"
	callHeld           decisionKind = "callHeld"
	freshArg           decisionKind = "freshArg"
	lockOpLock         decisionKind = "lockOpLock"
	lockOpUnlock       decisionKind = "lockOpUnlock"
	lockOpDowngrade    decisionKind = "lockOpDowngrade"
	returnResolve      decisionKind = "returnResolve"
	returnHeld         decisionKind = "returnHeld"
	returnCount        decisionKind = "returnCount"
	rangeLockLost      decisionKind = "rangeLockLost"
	entryResolve       decisionKind = "entryResolve"
	entryDuplicate     decisionKind = "entryDuplicate"
	incompatibleReturn decisionKind = "incompatibleReturn"
	returnNilRoot      decisionKind = "returnNilRoot"
	unlockFuncCheck    decisionKind = "unlockFuncCheck"
	loopOverflow       decisionKind = "loopOverflow"
)

// decisionAt says where a check was made: the instruction checked or, for a check of a
// whole function, the function, a label and an index; the position it reports at; and its context.
type decisionAt struct {
	inst    ssa.Instruction
	fn      *ssa.Function
	label   string
	index   int
	pos     token.Pos
	context string
}

// contained runs the check of one top-level function; only the top-level loops call it.
// A panic in it fails that function alone, with the walk state reset; with recoverPanics
// off the panic propagates.
func (pc *passContext) contained(fn *ssa.Function, check func()) {
	pc.fnHints = &hintBuffer{
		observations: make(map[types.Object]*objectObservations),
		counted:      make(map[observationKey]struct{}),
	}
	if !recoverPanics {
		check()
		pc.mergeHints()
		return
	}
	done := false
	defer func() {
		r := recover()
		if done {
			return
		}
		pc.fnHints = nil
		pc.current, pc.emit, pc.records, pc.unjoined, pc.storeScans = nil, emitDirect, nil, nil, nil
		pc.foreign, pc.legacyLits = false, false
		pc.engine.giveUp(fn, "analysis panicked")
		// Loop B must not analyze the closures of a failed function out of context.
		for work := []*ssa.Function{fn}; len(work) > 0; {
			f := work[len(work)-1]
			work = append(work[:len(work)-1], f.AnonFuncs...)
			pc.functions[f] = struct{}{}
		}
		fmt.Fprintf(os.Stderr, "checklocks: analysis of %s panicked: %v\n%s", fn, r, debug.Stack())
		pc.pass.Report(analysis.Diagnostic{
			Pos:     fn.Pos(),
			Message: fmt.Sprintf("analysis of %s failed with an internal error; its diagnostics may be incomplete", fn),
		})
	}()
	check()
	pc.mergeHints()
	done = true
}

// mergeHints adds the finished function's observations to the package's.
func (pc *passContext) mergeHints() {
	buf := pc.fnHints
	pc.fnHints = nil
	for obj, src := range buf.observations {
		dst := pc.observationsFor(&pc.observations, obj)
		dst.total += src.total
		for lock, n := range src.counts {
			dst.counts[lock] += n
		}
	}
	if pc.counted == nil {
		pc.counted = make(map[observationKey]struct{})
	}
	for key := range buf.counted {
		pc.counted[key] = struct{}{}
	}
}

// pendingReport is a report held back by the collector.
type pendingReport struct {
	pos token.Pos
	msg string

	// clause is the lost-lock text for the end of msg's lock list; see lostClause.
	clause string

	// field is the origin of the unannotated field a grouped atomic report names, else nil.
	field types.Object

	// ret, when set, is a walk's return states for the owner of the per-value walks, not a report.
	ret *returnNote
}

// withClause puts clause inside the closing parenthesis of msg.
func withClause(msg, clause string) string {
	if clause == "" {
		return msg
	}
	return strings.TrimSuffix(msg, ")") + clause + ")"
}

// maybeFail collects a potential failure where this pass collects, and otherwise
// reports it immediately as the embedded expectations do.
func (pc *passContext) maybeFail(pos token.Pos, fmtStr string, args ...any) {
	pc.maybeFailClause(pos, "", nil, fmtStr, args...)
}

// maybeFailLocks is maybeFail for a report ending in the lock list of ls, which gains ls's lost locks.
func (pc *passContext) maybeFailLocks(ls *lockState, pos token.Pos, fmtStr string, args ...any) {
	clause := ""
	if ls.markerSet() {
		clause = pc.lostClause(ls, pos)
	}
	pc.maybeFailClause(pos, clause, nil, fmtStr, args...)
}

// maybeFailClause collects a failure; field, when set, names the unannotated field it stands for.
func (pc *passContext) maybeFailClause(pos token.Pos, clause string, field types.Object, fmtStr string, args ...any) {
	msg := fmt.Sprintf(fmtStr, args...)
	pc.parityFinding(pos, "%s", withClause(msg, clause))
	if pc.emit == emitWalk {
		return
	}
	if !pc.collect {
		pc.expectations.maybeFail(pos, "%s", withClause(msg, clause))
		return
	}
	pc.pending = append(pc.pending, pendingReport{pos: pos, msg: msg, clause: clause, field: field})
}

// flushReports emits the collected reports. The walk reaches a site once per path, in
// block-graph order, so exact repeats are dropped and the rest sorted by position. A report
// on an unannotated field passes every site through consider, and prints once per field at
// the surviving site atomicRowBefore prefers. Where such a report shares a position with a
// by-value one, it absorbs it, and keeps the old text if the field's row is elsewhere.
func (pc *passContext) flushReports() {
	pending := pc.pending
	pc.pending = nil
	slices.SortStableFunc(pending, func(a, b pendingReport) int {
		return cmp.Or(comparePos(pc.pass.Fset, a.pos, b.pos), cmp.Compare(a.pos, b.pos), strings.Compare(a.msg, b.msg), strings.Compare(a.clause, b.clause), compareFields(a.field, b.field))
	})
	byValue := make(map[token.Pos]bool)
	for _, r := range pending {
		if r.field == nil && r.msg == unexpectedAtomicCall {
			byValue[r.pos] = true
		}
	}
	// A report seen in a known state and a lost one prints once, without the clause.
	pending = slices.CompactFunc(pending, func(a, b pendingReport) bool { return a.pos == b.pos && a.msg == b.msg })
	type row struct {
		pos   token.Pos
		msg   string
		field types.Object
	}
	var rows []row
	chosen := make(map[types.Object]int)
	texts := make(map[types.Object]string)
	for _, r := range pending {
		msg := withClause(r.msg, r.clause)
		if r.field != nil {
			if texts[r.field] == "" {
				texts[r.field] = atomicFieldText(r.field)
			}
			msg = texts[r.field]
		}
		msg, ok := pc.consider(r.pos, "%s", msg)
		if !ok {
			continue
		}
		rows = append(rows, row{r.pos, msg, r.field})
		if r.field == nil {
			continue
		}
		if i, seen := chosen[r.field]; !seen || atomicRowBefore(pc.pass.Fset, r.pos, rows[i].pos) {
			chosen[r.field] = len(rows) - 1
		}
	}
	for i, r := range rows {
		switch {
		case r.field == nil || chosen[r.field] == i:
		case byValue[r.pos]:
			r.msg = unexpectedAtomicCall
		default:
			continue
		}
		pc.pass.Report(analysis.Diagnostic{Pos: r.pos, Message: r.msg})
	}
}

// observationsFor retrieves the given object's entry in observations, creating it.
func (pc *passContext) observationsFor(observations *map[types.Object]*objectObservations, obj types.Object) *objectObservations {
	obj = originObject(obj)
	if *observations == nil {
		*observations = make(map[types.Object]*objectObservations)
	}
	oo, ok := (*observations)[obj]
	if !ok {
		oo = &objectObservations{
			counts: make(map[types.Object]int),
		}
		(*observations)[obj] = oo
	}
	return oo
}

// forAllGlobals applies the given function to all globals.
func (pc *passContext) forAllGlobals(fn func(ts *ast.ValueSpec, decl *ast.GenDecl)) {
	for _, f := range pc.pass.Files {
		for _, decl := range f.Decls {
			d, ok := decl.(*ast.GenDecl)
			if !ok || d.Tok != token.VAR {
				continue
			}
			for _, gs := range d.Specs {
				fn(gs.(*ast.ValueSpec), d)
			}
		}
	}
}

// forAllTypes applies the given function over all types.
func (pc *passContext) forAllTypes(fn func(ts *ast.TypeSpec, decl *ast.GenDecl)) {
	for _, f := range pc.pass.Files {
		for _, decl := range f.Decls {
			d, ok := decl.(*ast.GenDecl)
			if !ok || d.Tok != token.TYPE {
				continue
			}
			for _, gs := range d.Specs {
				fn(gs.(*ast.TypeSpec), d)
			}
		}
	}
}

// forAllFunctions applies the given function over all functions.
func (pc *passContext) forAllFunctions(fn func(fn *ast.FuncDecl)) {
	for _, f := range pc.pass.Files {
		for _, decl := range f.Decls {
			d, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			fn(d)
		}
	}
}

// run is the main entrypoint.
func run(pass *analysis.Pass) (any, error) {
	pc := &passContext{
		expectations: newExpectations(pass, checkLocksAnnotations, enableWrappers),
		pass:         pass,
		functions:    make(map[*ssa.Function]struct{}),
		collect:      true,
		engine:       &engineView{},
	}

	// Find all line failure annotations.
	pc.extractLineFailures()

	// Find all struct declarations and export relevant facts.
	pc.forAllGlobals(func(vs *ast.ValueSpec, decl *ast.GenDecl) {
		if ss, ok := vs.Type.(*ast.StructType); ok {
			structType := pc.pass.TypesInfo.TypeOf(vs.Type).Underlying().(*types.Struct)
			docs := []*ast.CommentGroup{vs.Doc}
			if len(decl.Specs) == 1 {
				docs = append(docs, decl.Doc)
			}
			pc.structLockGuardFacts(structType, ss, docs...)
		}
		pc.globalLockGuardFacts(vs, decl)
	})
	pc.forAllTypes(func(ts *ast.TypeSpec, decl *ast.GenDecl) {
		if ss, ok := ts.Type.(*ast.StructType); ok {
			structType := pc.pass.TypesInfo.TypeOf(ts.Name).Underlying().(*types.Struct)
			// A single type declaration attaches its documentation to the
			// declaration rather than to the specification inside it, so a
			// guard declared for the structure is looked for in both.
			docs := []*ast.CommentGroup{ts.Doc}
			if len(decl.Specs) == 1 {
				docs = append(docs, decl.Doc)
			}
			pc.structLockGuardFacts(structType, ss, docs...)
		}
		pc.typeAliasFacts(ts, decl)
		pc.lockPrimitiveTypeFacts(ts, decl)
		pc.holderTypeFacts(ts, decl)
	})

	// Check all alignments.
	pc.forAllTypes(func(ts *ast.TypeSpec, _ *ast.GenDecl) {
		typ, ok := types.Unalias(pass.TypesInfo.TypeOf(ts.Name)).(*types.Named)
		if !ok {
			return
		}
		pc.checkTypeAlignment(pass.Pkg, typ)
	})

	// Find all function declarations and export relevant facts.
	pc.forAllFunctions(func(fn *ast.FuncDecl) {
		pc.functionFacts(fn)
	})

	// Resolve the annotations on function literals. These are not facts:
	// a literal has no object to attach one to, and is analyzed only where
	// it is written.
	pc.closures = pc.closureAnnotations()

	// Mark the functions that do nothing but return a package-level
	// variable. This must precede the scan below, which resolves calls to
	// them using the facts exported here.
	state := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
	for _, fn := range state.SrcFuncs {
		pc.globalAccessorFactsFor(fn)
	}

	pc.computeFreshFacts(state.SrcFuncs)

	// Derive the exclusions of the methods that take their own receiver's
	// lock. This must precede the scan, which consults the facts at each
	// call site.
	pc.synthesizeExcludes(state.SrcFuncs)

	// Mark the annotated acquirers that take their locks only on success. This must
	// precede the scan, which consults the facts at the edges after each call.
	pc.deriveTryWraps(state.SrcFuncs)

	// Scan all code looking for invalid accesses.
	for _, fn := range state.SrcFuncs {
		// Import function facts generated above.
		//
		// Note that anonymous(closures) functions do not have an
		// object but do show up in the SSA. They can only be invoked
		// by named functions in the package, and they are analyzing
		// inline on every call. Thus we skip the analysis here. They
		// will be hit on calls, or picked up in the pass below.
		obj := fn.Object()
		if obj == nil {
			continue
		}
		// The body of a lock primitive is the implementation of the
		// lock, not a critical section: it takes a lock and does not
		// release it, which is exactly what it is for. Analyzing it
		// reports a balance error against the wrapper's author, and
		// silencing that with an ignore would suppress the call site
		// checks for every user of the lock.
		if pc.isLockPrimitiveMethod(obj.(*types.Func)) {
			continue
		}

		var lff lockFunctionFacts
		pc.importLockFunctionFacts(obj.(*types.Func), &lff)

		// Check the basic blocks in the function.
		pc.contained(fn, func() {
			pc.checkFunction(callSite{kind: siteEntry}, nil, fn, &lff, nil, false /* force */)
		})
	}
	for _, fn := range pc.withInitLiterals(state) {
		// Ensure all anonymous functions are hit. An unannotated literal
		// used other than by a call is also walked where it is built.
		if obj := fn.Object(); obj != nil {
			continue
		}
		// An annotated literal is analyzed with the state its
		// annotation describes, which is what lets a callback invoked
		// by machinery this analysis cannot follow state the lock its
		// caller holds.
		lff := &lockFunctionFacts{}
		if annotated, ok := pc.closureFactsFor(fn.Syntax()); ok {
			lff = annotated
		}
		pc.contained(fn, func() {
			if pc.literalIgnored(fn) && !lff.Ignore {
				c := *lff
				c.Ignore = true
				lff = &c
			}
			pc.checkFunction(callSite{kind: siteEntry}, nil, fn, lff, nil, false /* force */)
		})
	}

	pc.checkInitFresh(state.Pkg)
	// Check for inferred checklocks annotations.
	if enableInferred {
		pc.checkInferred()
	}

	pc.flushReports()
	pc.writeDecisions()
	pc.writeWalkStats()
	pc.writeSiteDump()

	// Check for expected failures.
	pc.checkFailures()

	res := snapshotOf(pass)
	res.engine = pc.engine
	return res, nil
}
