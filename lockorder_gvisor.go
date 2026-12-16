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

package checklocks

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

// LockOrderAnalyzer checks that lock classes are acquired in the declared order.
var LockOrderAnalyzer = &analysis.Analyzer{
	Name:       "lockorder",
	Doc:        "checks that lock classes are acquired in the declared order",
	Run:        runLockOrder,
	Requires:   []*analysis.Analyzer{buildssa.Analyzer, Analyzer},
	ResultType: ownerResultType,
	FactTypes: []analysis.Fact{
		(*classFact)(nil),
		(*hierarchyEdgeFact)(nil),
		(*orderFact)(nil),
		(*summaryFact)(nil),
		(*hierFact)(nil),
		(*slotFact)(nil),
		(*funcFact)(nil),
	},
}

// lockOrderContext carries the per pass state.
//
// The expectation machinery is shared with the other analyzers in this package, so a corpus
// can state expectations for this analyzer without the others acting on them.
type lockOrderContext struct {
	*expectations
	pass *analysis.Pass

	// order is the taxonomy, assembled from the declarations of this package and the
	// order facts of its dependencies.
	order *order

	// check is the analyzer the walk is reporting for.
	check checkKind

	// witness collects the waits and the calls that reach one, and is set only for the
	// extra walk the witness derivation makes.
	witness *witnessGraph

	// hierAcc collects the hierarchical acquisitions of the function being walked in phase
	// one; it is nil elsewhere, where nothing is recorded.
	hierAcc *[]hierAcquire

	// slots is the state of the function values passed as arguments check.
	slots slotState

	// records is the sites with no engine record; see lockorder_engine_state.go.
	records recordCounts

	// entries caches what the engine entered each function with; see engineEntry.
	entries map[*ssa.Function]map[pathKey]string

	// labelSets caches the classes each function's calls acquired each lock under; see labels.
	labelSets map[*ssa.Function]map[pathKey]map[string]struct{}

	// covers caches ignoreCovers per function.
	covers map[*ssa.Function]bool

	// wrappers holds the lock methods known by class alone that carry no annotation.
	wrappers map[*types.Func]*wrapperSite
}

// run is the main entrypoint.
func runLockOrder(pass *analysis.Pass) (any, error) {
	own := pass
	pass = withOwnerFacts(pass, Analyzer)
	pc := &lockOrderContext{
		expectations: newExpectations(pass, lockOrderAnnotations, true /* reportInvalidPos */),
		pass:         pass,
		order:        newOrder(),
		check:        checkOrder,
	}
	pc.order.hierarchyChecked = enableHierarchy
	pc.extractLineFailures()

	// Assemble the taxonomy: the declarations in this package, then the ones imported
	// from dependencies.
	pc.loadDeclaredOrder()
	pc.importOrderFacts()
	if err := pc.order.close(); err != nil {
		// A cycle is a declaration bug rather than a finding in the analyzed code, so it is reported against the
		// package, here and in every importer, whose order also leaves the cycle's edges out.
		pc.pass.Reportf(token.NoPos, "%s", err.Error())
	}
	pc.exportOrderFact()

	// Class declarations on the types of this package.
	pc.loadDeclaredClasses()

	// The parent edge of each hierarchical type, for the intra-function direction check.
	pc.loadHierarchyEdges()
	pc.reportHierarchyWithoutEdge()

	// Function level annotations.
	pc.loadFunctionAnnotations()

	// Walk the package to a fixpoint and report against the settled summaries.
	state := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
	pc.analyzePackage(state.SrcFuncs)

	pc.reportWrappers()
	pc.flushGroups()
	pc.checkFailures()
	return snapshotOf(own), nil
}

// loadDeclaredClasses reads the class declarations on the types of this package and exports
// them as facts.
func (pc *lockOrderContext) loadDeclaredClasses() {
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
				// A single type declaration attaches its doc to the declaration, a
				// grouped one to the spec; check both or the annotation is silently
				// dropped.
				pc.classFromDoc(ts, ts.Doc)
				if len(d.Specs) == 1 {
					pc.classFromDoc(ts, d.Doc)
				}
			}
		}
	}
}
