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
	"go/types"
	"strings"
)

// freshFunctionFacts reads the two declarations off a function and exports them.
//
// A fresh parameter is named rather than numbered, as every other annotation here names
// what it applies to; the index is what the SSA needs and is resolved once, here.
func (pc *passContext) freshFunctionFacts(d *ast.FuncDecl) {
	var ff freshFacts
	for _, l := range d.Doc.List {
		pc.extractAnnotations(l.Text, map[string]func(string){
			checkLocksReturnsFresh: func(string) { ff.ReturnsFresh = true },
			checkLocksFresh: func(name string) {
				index, ok := parameterIndex(d, strings.TrimSpace(name))
				if !ok {
					pc.maybeFail(d.Pos(), "%s does not name a parameter of %s", strings.TrimSpace(name), d.Name.Name)
					return
				}
				ff.FreshParams = append(ff.FreshParams, index)
			},
		})
	}
	if !ff.ReturnsFresh && len(ff.FreshParams) == 0 {
		return
	}
	funcObj, ok := pc.pass.TypesInfo.Defs[d.Name].(*types.Func)
	if !ok {
		return
	}
	pc.pass.ExportObjectFact(funcObj, &ff)
}
