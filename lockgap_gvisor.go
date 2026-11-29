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

// runLockGap is the entrypoint for the lockgap analyzer.
func runLockGap(pass *analysis.Pass) (any, error) {
	pass = withOwnerFacts(pass, Analyzer)
	if !enableLockGap {
		return nil, nil
	}
	pc := &lockGapContext{
		expectations: newExpectations(pass, lockGapAnnotations, true /* reportInvalidPos */),
		pass:         pass,
	}
	pc.extractLineFailures()

	state := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
	for _, fn := range state.SrcFuncs {
		pc.checkFunction(fn)
	}

	pc.checkFailures()
	return nil, nil
}
