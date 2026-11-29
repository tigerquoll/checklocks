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
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
)

// runLockBlocking is the entrypoint for the lockblocking analyzer.
func runLockBlocking(pass *analysis.Pass) (any, error) {
	pass = withOwnerFacts(pass, Analyzer, LockOrderAnalyzer)
	// The walk, the class resolution and the summaries are the ordering analyzer's, which
	// has already run over this package and exported them; only the question asked at a
	// call site is this analyzer's. The order itself is not consulted, so it is left empty.
	pc := &lockOrderContext{
		expectations: newExpectations(pass, lockBlockingAnnotations, true /* reportInvalidPos */),
		pass:         pass,
		order:        newOrder(),
		check:        checkBlocking,
	}
	pc.extractLineFailures()

	state := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
	for _, fn := range state.SrcFuncs {
		pc.analyzeFunction(fn, &summaryFact{}, true)
	}
	pc.summaryDump(nil, nil)

	pc.reportWrappers()
	pc.flushGroups()
	pc.checkFailures()
	return nil, nil
}
