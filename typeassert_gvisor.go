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
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// resolveAssertedLock finds the lock named by the trailing path on the
// asserted type.
func (pc *passContext) resolveAssertedLock(pos token.Pos, guard, typeName string, rest []string) (types.Object, fieldList, bool) {
	bare := strings.TrimPrefix(typeName, "*")
	if i := strings.LastIndex(bare, "."); i >= 0 {
		bare = bare[i+1:]
	}
	obj := pc.pass.Pkg.Scope().Lookup(bare)
	if obj == nil {
		// The type is not declared here. The assertion in the body is
		// still matched, but the lock cannot be validated, so the
		// annotation is refused rather than silently doing nothing.
		pc.maybeFail(pos, "annotation %s asserts a type that is not declared in this package", guard)
		return nil, nil, false
	}
	structType, ok := resolveStruct(obj.Type())
	if !ok {
		pc.maybeFail(pos, "annotation %s asserts a type that is not a struct", guard)
		return nil, nil, false
	}
	if len(rest) == 0 {
		pc.maybeFail(pos, "annotation %s does not name a lock on the asserted type", guard)
		return nil, nil, false
	}
	fl, _, objs, ok := pc.resolveFieldListParts(pos, structType, rest)
	if !ok {
		return nil, nil, false
	}
	lockObj := objs[len(objs)-1]
	if pc.lockKind(pos, lockObj) == nil {
		return nil, nil, false
	}
	return lockObj, fl, true
}

// resolveStatic implements functionGuardResolver.resolveStatic.
//
// The guard is matched against the assertions the body performs. Every
// assertion of the named type on the named path is bound: the first is the
// value the lock is recorded against, and any others are aliased to it, so
// that a body which recovers its subject on more than one path is covered
// while the lock is still counted once.
func (g *typeAssertGuard) resolveStatic(pc *passContext, ls *lockState, fn *ssa.Function, _ any) resolvedValue {
	matches := g.matchingAsserts(fn)
	if len(matches) == 0 {
		// The body performs no assertion the guard describes, so there
		// is nothing to record it against. This is not reported here:
		// the accesses the annotation was meant to cover are reported
		// in their own right, which says the same thing at the place
		// the reader needs it.
		return makeUnavailableValue()
	}
	first := makeResolvedValue(matches[0], g.FieldList)
	for _, other := range matches[1:] {
		ls.addAlias(first, makeResolvedValue(other, g.FieldList))
	}
	return first
}

// resolveCall implements functionGuardResolver.resolveCall.
//
// A guard of this form describes what the body of a literal may assume, not a
// precondition a caller can be checked against: the caller of a callback is
// the library that invokes it. There is nothing to resolve at a call site.
// A go of a literal reports such a guard at the go statement, since the new
// goroutine holds nothing.
func (g *typeAssertGuard) resolveCall(_ *passContext, _ *lockState, _ []ssa.Value, _ ssa.Value) resolvedValue {
	return makeUnavailableValue()
}

// tracesToParam reports whether v is reached from the parameter by the given
// steps.
func tracesToParam(v ssa.Value, param *ssa.Parameter, steps []assertStep) bool {
	var seen []assertStep
	cur := v
	for i := 0; i < maxAssertSteps; i++ {
		switch x := unwrapAssertValue(cur).(type) {
		case *ssa.Parameter:
			if x != param {
				return false
			}
			// The steps were collected from the value back to the
			// parameter, so compare them reversed.
			if len(seen) != len(steps) {
				return false
			}
			for j, s := range steps {
				if seen[len(seen)-1-j] != s {
					return false
				}
			}
			return true
		case *ssa.FieldAddr:
			structType, ok := resolveStruct(x.X.Type())
			if !ok || x.Field >= structType.NumFields() {
				return false
			}
			seen = append(seen, assertStep{Field: structType.Field(x.Field).Name()})
			cur = x.X
		case *ssa.Field:
			structType, ok := resolveStruct(x.X.Type())
			if !ok || x.Field >= structType.NumFields() {
				return false
			}
			seen = append(seen, assertStep{Field: structType.Field(x.Field).Name()})
			cur = x.X
		case *ssa.IndexAddr:
			n, ok := constIndex(x.Index)
			if !ok {
				return false
			}
			seen = append(seen, assertStep{Index: n, IsIndex: true})
			cur = x.X
		case *ssa.Index:
			n, ok := constIndex(x.Index)
			if !ok {
				return false
			}
			seen = append(seen, assertStep{Index: n, IsIndex: true})
			cur = x.X
		default:
			return false
		}
	}
	return false
}
