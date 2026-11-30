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
	"cmp"
	"fmt"
	"go/token"
	"go/types"
	"strings"
)

// unexpectedAtomicCall is the verdict on a sync/atomic call on a field that is not annotated
// +checkatomic.
const unexpectedAtomicCall = "unexpected call to atomic function"

// atomicFieldText is the one row a field with no annotation gets, however many calls reach it.
//
// The remedies are quoted so that the text survives the " +" split of an expectation comment.
func atomicFieldText(field types.Object) string {
	name := field.Name()
	if tn := declaringType(field); tn != nil {
		name = tn.Name() + "." + name
	}
	return fmt.Sprintf("%s on field %s, which has no annotation: mark it '+checkatomic' if every access is atomic, otherwise '+checklocksignore'", unexpectedAtomicCall, name)
}

// atomicRowBefore says whether the call at a is a better place for a field's row than the one at b:
// a file that is not a test first, then the earlier position.
func atomicRowBefore(fset *token.FileSet, a, b token.Pos) bool {
	test := func(pos token.Pos) bool { return strings.HasSuffix(fset.Position(pos).Filename, "_test.go") }
	if ta, tb := test(a), test(b); ta != tb {
		return tb
	}
	return comparePos(fset, a, b) < 0
}

// compareFields orders reports on a field before reports on none, then fields by declaration.
func compareFields(a, b types.Object) int {
	if a == nil || b == nil {
		return cmp.Compare(btoi(a == nil), btoi(b == nil))
	}
	return cmp.Or(cmp.Compare(a.Pos(), b.Pos()), strings.Compare(a.Pkg().Path(), b.Pkg().Path()), strings.Compare(a.Name(), b.Name()))
}

// declaringType is the named type whose declaration holds the struct that declares field, or nil for
// a struct with no name. For `type U T` it is T: it is the nearest declaration before the field.
func declaringType(field types.Object) *types.TypeName {
	if field.Pkg() == nil {
		return nil
	}
	var best *types.TypeName
	var visit func(*types.Scope)
	visit = func(scope *types.Scope) {
		for _, name := range scope.Names() {
			tn, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || tn.IsAlias() || tn.Pos() > field.Pos() || (best != nil && tn.Pos() < best.Pos()) {
				continue
			}
			if named, ok := tn.Type().(*types.Named); ok && structHolds(named.Underlying(), field) {
				best = tn
			}
		}
		for i := 0; i < scope.NumChildren(); i++ {
			visit(scope.Child(i))
		}
	}
	visit(field.Pkg().Scope())
	return best
}

// structHolds says whether typ is a struct with field, directly or in a struct type written inside it.
func structHolds(typ types.Type, field types.Object) bool {
	st, ok := types.Unalias(typ).(*types.Struct)
	if !ok {
		return false
	}
	for i := 0; i < st.NumFields(); i++ {
		if f := st.Field(i); f == field || structHolds(f.Type(), field) {
			return true
		}
	}
	return false
}
