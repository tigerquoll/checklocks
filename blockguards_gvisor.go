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
)

// structGuardFor reads the guard declared on a structure, if there is one.
//
// The annotation is accepted in either place a type's documentation can be, as the other
// type level annotations are: on the specification, and on a declaration that holds only
// that specification.
func (pc *passContext) structGuardFor(structType *types.Struct, docs []*ast.CommentGroup) *structGuard {
	var (
		out   *structGuard
		found bool
	)
	set := func(name string, strict bool, pos token.Pos) {
		if found {
			pc.maybeFail(pos, "structure guard specified more than once")
			return
		}
		found = true
		fl, _, objs, ok := pc.resolveFieldListParts(pos, structType, splitGuardName(name))
		if !ok {
			pc.maybeFail(pos, "annotation %s cannot be resolved", name)
			return
		}
		lockObj := objs[len(objs)-1]
		if !pc.validateMutex(pos, lockObj, true /* exclusive */) {
			return
		}
		out = &structGuard{
			name:     name,
			resolver: &fieldGuard{FieldList: fl},
			lockObj:  lockObj,
			strict:   strict,
			pos:      pos,
		}
	}
	for _, cg := range docs {
		if cg == nil {
			continue
		}
		for _, l := range cg.List {
			pos := l.Pos()
			pc.extractAnnotations(l.Text, map[string]func(string){
				checkLocksStruct:    func(name string) { set(name, false /* strict */, pos) },
				checkLocksGuardedBy: func(name string) { set(name, true /* strict */, pos) },
			})
		}
	}
	return out
}

// applyStructGuard gives a field the structure's guard, unless the field has said
// otherwise.
//
// The fact it produces is the one a per field annotation produces, so everything that
// consumes field guards — the access checks, and the analyses that derive preconditions
// and exclusions from them — sees a structure guard and a hand written one as the same
// thing.
func (pc *passContext) applyStructGuard(fieldObj *types.Var, field *ast.Field, lgf *lockGuardFacts, sg *structGuard) {
	exempt := fieldHasAnnotation(field, checkLocksUnguarded)
	if sg == nil {
		if exempt {
			pc.maybeFail(fieldObj.Pos(), "annotation %s has nothing to exempt this field from: the structure declares no guard", checkLocksUnguarded)
		}
		return
	}
	if exempt {
		return
	}
	// A lock does not guard itself, and no other lock in the structure is guarded by it
	// either. A lock is not data: putting one under another declares an order between
	// them, which is a statement about how they nest and not one the structure's guard
	// was making. Locking the second lock would need the first one held, which is the
	// opposite of what the code that declared them is doing.
	if fieldObj == sg.lockObj || pc.isLockField(fieldObj) {
		return
	}
	if _, ok := lgf.GuardedBy[sg.name]; ok {
		if sg.strict {
			pc.maybeFail(fieldObj.Pos(), "annotation %s is redundant, the structure is guarded by %s", sg.name, sg.name)
		}
		return
	}
	if len(lgf.GuardedBy) > 0 {
		// The field named a different lock, which is more specific than the rule for
		// the structure and wins.
		return
	}
	if lgf.GuardedBy == nil {
		lgf.GuardedBy = make(map[string]fieldGuardResolver)
	}
	lgf.GuardedBy[sg.name] = sg.resolver
	pc.pass.ExportObjectFact(fieldObj, lgf)
}
