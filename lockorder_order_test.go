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
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ssa"
)

// yunikornOrder builds the taxonomy the yunikorn scheduler declares, as the runtime checker
// in its locking package has it. The direction check is off, as it is by default.
func yunikornOrder(t *testing.T) *order {
	t.Helper()
	o := newOrder()
	for _, e := range []orderEdge{
		{Before: "ClusterContext", After: "PartitionContext"},
		{Before: "PartitionContext", After: "Application"},
		{Before: "Application", After: "Queue"},
		{Before: "Application", After: "Node"},
		{Before: "Application", After: "UGMManager"},
		{Before: "UGMManager", After: "UserTracker"},
		{Before: "UGMManager", After: "GroupTracker"},
	} {
		o.addEdge(e)
	}
	o.hierarchical["Queue"] = true
	if err := o.close(); err != nil {
		t.Fatalf("closing the order: %v", err)
	}
	return o
}

func TestOrderClosure(t *testing.T) {
	o := yunikornOrder(t)
	tests := []struct {
		a, b string
		want bool
	}{
		// declared edges
		{"ClusterContext", "PartitionContext", true},
		{"UGMManager", "UserTracker", true},
		// transitive
		{"ClusterContext", "Application", true},
		{"ClusterContext", "UserTracker", true},
		{"PartitionContext", "GroupTracker", true},
		{"Application", "UserTracker", true},
		// reverse never holds
		{"PartitionContext", "ClusterContext", false},
		{"UserTracker", "ClusterContext", false},
		// siblings are unrelated
		{"Queue", "Node", false},
		{"Node", "Queue", false},
		{"UserTracker", "GroupTracker", false},
	}
	for _, tc := range tests {
		if got := o.orders(tc.a, tc.b); got != tc.want {
			t.Errorf("orders(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestViolates(t *testing.T) {
	o := yunikornOrder(t)
	tests := []struct {
		name           string
		held, acquired string
		hierarchy      bool
		want           bool
	}{
		{"downward is allowed", "ClusterContext", "PartitionContext", false, false},
		{"downward transitively", "ClusterContext", "UserTracker", false, false},
		{"upward is a violation", "Application", "PartitionContext", false, true},
		{"upward transitively", "UserTracker", "ClusterContext", false, true},
		{"unrelated pair is silent", "Node", "Queue", false, false},
		{"unrelated pair is silent either way", "Queue", "Node", false, false},
		{"same class nests for a hierarchy under the direction check", "Queue", "Queue", true, false},
		{"same class nests for a hierarchy only under the direction check", "Queue", "Queue", false, true},
		{"same class is otherwise a violation", "Application", "Application", false, true},
		{"same class on an unordered class too", "Node", "Node", false, true},
	}
	for _, tc := range tests {
		o.hierarchyChecked = tc.hierarchy
		if got := o.violates(tc.held, tc.acquired); got != tc.want {
			t.Errorf("%s: violates(%q, %q) = %v, want %v", tc.name, tc.held, tc.acquired, got, tc.want)
		}
	}
}

// TestWithheldSuppressesSameClass pins the state that mirrors the runtime checker: a class
// whose same class rule is withheld must not be reported until the code is fixed.
func TestWithheldSuppressesSameClass(t *testing.T) {
	o := yunikornOrder(t)
	if !o.violates("Application", "Application") {
		t.Fatal("precondition: the application same class rule is enforced by default")
	}
	o.withheld["Application"] = true
	if o.violates("Application", "Application") {
		t.Error("a withheld class must not be reported for same class nesting")
	}
	// Withholding the same class rule must not weaken the ordered pairs of that class.
	if !o.violates("Application", "PartitionContext") {
		t.Error("withholding the same class rule must not affect ordered pairs")
	}
}

func TestAddEdgeRecordsAnIdenticalEdgeOnce(t *testing.T) {
	o := newOrder()
	o.addEdge(orderEdge{Before: "A", After: "B", Pkg: "p"})
	o.addEdge(orderEdge{Before: "A", After: "B", Pkg: "p"})
	o.addEdge(orderEdge{Before: "A", After: "B", Pkg: "q"})
	if len(o.edges) != 2 || !o.orders("A", "B") {
		t.Errorf("edges = %v, want one per declaring package", o.edges)
	}
}

func TestCycleIsReported(t *testing.T) {
	o := newOrder()
	o.addEdge(orderEdge{Before: "A", After: "B"})
	o.addEdge(orderEdge{Before: "B", After: "C"})
	o.addEdge(orderEdge{Before: "C", After: "A"})
	if err := o.close(); err == nil {
		t.Error("a cyclic declaration must be reported")
	}
}

func TestCycleKeepsOffCycleEdges(t *testing.T) {
	o := newOrder()
	for _, e := range []orderEdge{
		{Before: "A", After: "B", Pkg: "q"},
		{Before: "B", After: "A", Pkg: "p"},
		{Before: "X", After: "A", Pkg: "x"},
		{Before: "B", After: "C", Pkg: "x"},
		{Before: "C", After: "D", Pkg: "x"},
	} {
		o.addEdge(e)
	}
	err := o.close()
	want := `lock order declarations contain a cycle through class "A" (declared in p, q)`
	if err == nil || err.Error() != want {
		t.Errorf("close() = %v, want %s", err, want)
	}
	if o.orders("A", "B") || o.orders("B", "A") || o.orders("A", "A") {
		t.Error("an edge on the cycle must be left out of the order")
	}
	if !o.orders("X", "A") || !o.orders("B", "D") {
		t.Error("edges off the cycle must stay in the order")
	}
	if len(o.edges) != 5 {
		t.Errorf("declared edges = %d, want 5", len(o.edges))
	}
}

func TestCycleReportNamesOnlyTheNamedCycle(t *testing.T) {
	o := newOrder()
	for _, e := range []orderEdge{
		{Before: "A", After: "B", Pkg: "p"},
		{Before: "B", After: "A", Pkg: "p"},
		{Before: "M", After: "N", Pkg: "s"},
		{Before: "N", After: "M", Pkg: "s"},
		{Before: "X", After: "A", Pkg: "x"},
	} {
		o.addEdge(e)
	}
	err := o.close()
	want := `lock order declarations contain a cycle through class "A" (declared in p)`
	if err == nil || err.Error() != want {
		t.Errorf("close() = %v, want %s", err, want)
	}
	if o.orders("A", "B") || o.orders("M", "N") {
		t.Error("an edge on a cycle must be left out of the order")
	}
	if !o.orders("X", "A") {
		t.Error("an edge off every cycle must stay in the order")
	}
}

func TestParseOrderEdge(t *testing.T) {
	tests := []struct {
		in      string
		want    orderEdge
		wantErr bool
	}{
		{in: "A < B", want: orderEdge{Before: "A", After: "B"}},
		{in: "  Cluster  <  Partition ", want: orderEdge{Before: "Cluster", After: "Partition"}},
		{in: "A", wantErr: true},
		{in: "A < ", wantErr: true},
		{in: " < B", wantErr: true},
		{in: "A < B < C", wantErr: true},
		{in: "A < A", wantErr: true},
	}
	for _, tc := range tests {
		got, err := parseOrderEdge(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseOrderEdge(%q): want an error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseOrderEdge(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseOrderEdge(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestSummaryFactMerge(t *testing.T) {
	a := &summaryFact{}
	a.addAcquire("Queue", nil)
	a.addAcquire("Application", nil)
	a.addPair("Application", "Queue")

	b := &summaryFact{}
	b.addAcquire("Node", nil)
	b.addAcquire("Queue", nil) // already present in a
	b.addPair("Application", "Node")

	if !a.merge(b) {
		t.Error("merging new content must report a change")
	}
	if got, want := len(a.Acquires), 3; got != want {
		t.Errorf("Acquires = %v, want %d entries", a.Acquires, want)
	}
	// The set must stay sorted so the fact encoding is stable across runs.
	for i := 1; i < len(a.Acquires); i++ {
		if a.Acquires[i-1].Class > a.Acquires[i].Class {
			t.Fatalf("Acquires is not sorted: %v", a.Acquires)
		}
	}
	if len(a.Pairs) != 2 {
		t.Errorf("Pairs = %v, want 2 entries", a.Pairs)
	}
	if a.merge(b) {
		t.Error("merging content that is already present must report no change")
	}
}

func TestCanonHierAcquires(t *testing.T) {
	in := []hierAcquire{{"B", 1, false}, {"A", 0, true}, {"B", 1, false}, {"A", 0, false}, {"A", 2, false}}
	before := slices.Clone(in)
	want := []hierAcquire{{"A", 0, false}, {"A", 0, true}, {"A", 2, false}, {"B", 1, false}}
	got := canonHierAcquires(in)
	if !slices.Equal(got, want) {
		t.Errorf("canonHierAcquires = %v, want %v", got, want)
	}
	if !slices.Equal(in, before) {
		t.Errorf("canonHierAcquires changed its input: %v, was %v", in, before)
	}
	got[0].Class = "Z"
	if in[0].Class != "B" || in[3].Class != "A" {
		t.Errorf("the result aliases the input: %v", in)
	}
}

// TestReleasedBeforeIntersectsOnMerge pins the direction the released sets fold in. A class
// is only released for the call site if every path that acquires it released it first;
// keeping the union would silence the path that still holds the lock.
func TestReleasedBeforeIntersectsOnMerge(t *testing.T) {
	a := &summaryFact{}
	a.addAcquire("Application", []string{"Node", "Task"})

	b := &summaryFact{}
	b.addAcquire("Application", []string{"Task"})

	if !a.merge(b) {
		t.Error("narrowing a released set is a change")
	}
	if len(a.Acquires) != 1 {
		t.Fatalf("Acquires = %v, want one entry", a.Acquires)
	}
	if got, want := a.Acquires[0].ReleasedBefore, []string{"Task"}; !equalClasses(got, want) {
		t.Errorf("ReleasedBefore = %v, want %v", got, want)
	}
	if a.merge(b) {
		t.Error("merging the same released set again must report no change")
	}

	// A path that releases nothing empties the set: nothing may be subtracted.
	if !a.merge(&summaryFact{Acquires: []acquisition{{Class: "Application"}}}) {
		t.Error("emptying a released set is a change")
	}
	if len(a.Acquires[0].ReleasedBefore) != 0 {
		t.Errorf("ReleasedBefore = %v, want empty", a.Acquires[0].ReleasedBefore)
	}
}

// TestRecordLocksAcquireClosesTheGap pins that taking a released lock back drops it from the released set.
func TestRecordLocksAcquireClosesTheGap(t *testing.T) {
	r := &recordLocks{released: map[string]bool{"Task": true}}
	r.acquire("Task")
	if got := r.releasedClasses(); len(got) != 0 {
		t.Errorf("taking the lock back closes the gap, got %v", got)
	}
}

// TestRecordLocksMergeIntersectsReleases pins the join point: a gap on one path only does not
// excuse the path that still holds the lock.
func TestRecordLocksMergeIntersectsReleases(t *testing.T) {
	gap := &recordLocks{released: map[string]bool{"Task": true}}
	gap.merge(&recordLocks{released: map[string]bool{}})
	if got := gap.releasedClasses(); len(got) != 0 {
		t.Errorf("released on one path only, got %v", got)
	}
}

// TestRecordLocksReleaseExportsOnlyTheCallersLocks pins which releases a function exports: its
// caller's lock, not one the function took itself, and not another object's.
func TestRecordLocksReleaseExportsOnlyTheCallersLocks(t *testing.T) {
	const src = `package r

type G struct{}

func h() {}

func f(g *G) { h() }
`
	pkg := buildTestPackage(t, "example.com/r", src)
	fn := pkg.Func("f")
	var call ssa.CallInstruction
	for _, in := range fn.Blocks[0].Instrs {
		if c, ok := in.(ssa.CallInstruction); ok {
			call = c
		}
	}
	held := newLockPath(pathRootParam, fn.Params[0], nil, "g")
	ls := newLockState()
	ls.lockedMutexes[held.Key()] = lockInfo{path: held}

	released := func(atEntry, receiverOwned bool) []string {
		view := &engineView{}
		var entry map[pathKey]lockInfo
		if atEntry {
			entry = ls.lockedMutexes
		}
		view.add(call, ls, entry)
		pass := &analysis.Pass{
			Fset:     pkg.Prog.Fset,
			Pkg:      pkg.Pkg,
			ResultOf: map[*analysis.Analyzer]any{Analyzer: &ownerResult{engine: view}},
			ImportObjectFact: func(obj types.Object, fact analysis.Fact) bool {
				cf, ok := fact.(*classFact)
				if ok && obj.Name() == "G" {
					cf.Class = "Task"
					return true
				}
				return false
			},
		}
		r := (&lockOrderContext{pass: pass}).recordState()
		r.at(fn, call)
		r.release("Task", receiverOwned)
		return r.releasedClasses()
	}
	if got := released(true, true); !equalClasses(got, []string{"Task"}) {
		t.Errorf("releasing the caller's lock: %v, want it exported", got)
	}
	if got := released(false, true); len(got) != 0 {
		t.Errorf("releasing a lock the function took itself: %v, want none", got)
	}
	if got := released(true, false); len(got) != 0 {
		t.Errorf("releasing another object's lock: %v, want none", got)
	}
}

// TestBlockingBitSurvivesMerge pins the hook the blocking-call analyzer rides on: the bit is
// unused here but must not be dropped, or that analyzer needs a fact format migration.
func TestBlockingBitSurvivesMerge(t *testing.T) {
	a := &summaryFact{}
	b := &summaryFact{Blocking: true}
	if !a.merge(b) {
		t.Error("merging a blocking summary into a non blocking one is a change")
	}
	if !a.Blocking {
		t.Error("the blocking bit must survive a merge")
	}
}

func TestAddParamCallKeepsSortedUniqueFirst(t *testing.T) {
	f := &summaryFact{}
	f.addParamCall(1, "Wait", false, nil, "p/a.go:9")
	f.addParamCall(0, "Wait", true, nil, "p/a.go:6")
	f.addParamCall(0, "Wait", false, []string{"Task"}, "p/a.go:5")
	f.addParamCall(0, "Wait", false, nil, "p/a.go:4")
	if f.addParamCall(0, "Wait", false, nil, "p/a.go:7") {
		t.Error("a duplicate must report no change")
	}
	want := []paramCall{
		{Index: 0, Method: "Wait", At: "p/a.go:4"},
		{Index: 0, Method: "Wait", Released: []string{"Task"}, At: "p/a.go:5"},
		{Index: 0, Method: "Wait", OnReceiver: true, At: "p/a.go:6"},
		{Index: 1, Method: "Wait", At: "p/a.go:9"},
	}
	if !slices.EqualFunc(f.ParamCalls, want, func(a, b paramCall) bool {
		return a.Index == b.Index && a.Method == b.Method && a.OnReceiver == b.OnReceiver && a.At == b.At && equalClasses(a.Released, b.Released)
	}) {
		t.Errorf("ParamCalls = %v, want %v", f.ParamCalls, want)
	}
}

func TestEqualSeesParamCalls(t *testing.T) {
	a, b := &summaryFact{}, &summaryFact{}
	if !a.equal(b) {
		t.Fatal("empty summaries are equal")
	}
	b.addParamCall(0, "Wait", false, nil, "p/a.go:4")
	if a.equal(b) {
		t.Error("a ParamCalls difference must be seen")
	}
}
