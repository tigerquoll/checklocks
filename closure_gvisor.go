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
)

// closureFacts reads the annotations of one comment group as the facts of a
// function literal.
//
// The literal is wrapped in a declaration so that the guard resolution used
// for a declared function applies unchanged: a guard names a parameter of the
// literal, or a package-level variable, exactly as it would for a function.
// There is no receiver, and no object to export a fact to, so the facts are
// returned rather than published; a literal is analyzed where it is written.
func (pc *passContext) closureFacts(fl *ast.FuncLit, cg *ast.CommentGroup) *lockFunctionFacts {
	// N.B. FuncDecl.Pos reports the position of the type, so the synthetic
	// declaration reports diagnostics against the literal itself.
	d := &ast.FuncDecl{Type: fl.Type, Body: fl.Body}
	var lff lockFunctionFacts
	found := false
	for _, l := range cg.List {
		pc.extractAnnotations(l.Text, map[string]func(string){
			checkLocksIgnore: func(string) {
				lff.Ignore = true
				found = true
			},
			checkLocksAnnotation: func(g string) {
				lff.addGuardedBy(pc, d, nil, g, true /* exclusive */)
				found = true
			},
			checkLocksAnnotationRead: func(g string) {
				lff.addGuardedBy(pc, d, nil, g, false /* exclusive */)
				found = true
			},
			checkLocksAcquires: func(g string) {
				lff.addAcquires(pc, d, nil, g, true /* exclusive */)
				found = true
			},
			checkLocksAcquiresRead: func(g string) {
				lff.addAcquires(pc, d, nil, g, false /* exclusive */)
				found = true
			},
			checkLocksReleases: func(g string) {
				lff.addReleases(pc, d, nil, g, true /* exclusive */)
				found = true
			},
			checkLocksReleasesRead: func(g string) {
				lff.addReleases(pc, d, nil, g, false /* exclusive */)
				found = true
			},
			checkLocksExcludes: func(g string) {
				lff.addExcludes(pc, d, nil, g, false /* exclusiveOnly */)
				found = true
			},
			checkLocksExcludesWrite: func(g string) {
				lff.addExcludes(pc, d, nil, g, true /* exclusiveOnly */)
				found = true
			},
		})
	}
	if !found {
		return nil
	}
	return &lff
}
