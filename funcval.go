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
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// boundCall returns the direct call that a call of a method value stands for. It is nil for any
// other call, and where the receiver may not name the same lock at the call as where the value was made.
func boundCall(common *ssa.CallCommon) *ssa.CallCommon {
	if common == nil {
		return nil
	}
	mc, ok := common.Value.(*ssa.MakeClosure)
	if !ok {
		return nil
	}
	bf := mc.Fn.(*ssa.Function)
	if !isBoundMethod(bf) || len(common.Args) != len(bf.Params) {
		return nil
	}
	var inner *ssa.CallCommon
	for _, b := range bf.Blocks {
		for _, in := range b.Instrs {
			if c, ok := in.(*ssa.Call); ok {
				if inner != nil {
					return nil
				}
				inner = c.Common()
			}
		}
	}
	if inner == nil || !(&receiverFamily{fn: mc.Parent()}).stable(mc.Bindings[0]) {
		return nil
	}
	ok = true
	remap := func(v ssa.Value) ssa.Value {
		switch x := v.(type) {
		case *ssa.FreeVar:
			return mc.Bindings[0]
		case *ssa.Parameter:
			if i := slices.Index(bf.Params, x); i >= 0 {
				return common.Args[i]
			}
		case ssa.Instruction:
			if x.Parent() == bf {
				ok = false
			}
		}
		return v
	}
	out := *inner
	out.Value = remap(inner.Value)
	out.Args = make([]ssa.Value, len(inner.Args))
	for i, a := range inner.Args {
		out.Args[i] = remap(a)
	}
	if !ok {
		return nil
	}
	return &out
}

// receiverFamily is the function a method value is made in and the literals nested in it,
// whose stores can change what a load in the receiver reads.
type receiverFamily struct {
	fn     *ssa.Function
	stored []types.Type
	listed bool
}

// writes reports whether a store in the family writes an address of type t.
func (f *receiverFamily) writes(t types.Type) bool {
	if !f.listed {
		f.listed = true
		var collect func(*ssa.Function)
		collect = func(fn *ssa.Function) {
			for _, b := range fn.Blocks {
				for _, in := range b.Instrs {
					if st, ok := in.(*ssa.Store); ok {
						f.stored = append(f.stored, st.Addr.Type())
					}
				}
			}
			for _, lit := range fn.AnonFuncs {
				collect(lit)
			}
		}
		collect(f.fn)
	}
	return slices.ContainsFunc(f.stored, func(s types.Type) bool { return types.Identical(s, t) })
}

// stable reports whether the receiver v names one lock from where the method value is made
// to where it is called: it is built only from parameters, free variables and address roots,
// and no store in the family can change a load in it.
func (f *receiverFamily) stable(v ssa.Value) bool {
	switch x := v.(type) {
	case *ssa.Parameter, *ssa.FreeVar, *ssa.Alloc, *ssa.Global:
		return true
	case *ssa.FieldAddr:
		return f.stable(x.X)
	case *ssa.Field:
		return f.stable(x.X)
	case *ssa.IndexAddr:
		return f.stable(x.X) && f.stableIndex(x.Index)
	case *ssa.Index:
		return f.stable(x.X) && f.stableIndex(x.Index)
	case *ssa.ChangeType:
		return f.stable(x.X)
	case *ssa.MakeInterface:
		return f.stable(x.X)
	case *ssa.UnOp:
		return x.Op == token.MUL && !f.writes(x.X.Type()) && f.stable(x.X)
	}
	return false
}

func (f *receiverFamily) stableIndex(v ssa.Value) bool {
	_, isConst := v.(*ssa.Const)
	return isConst || f.stable(v)
}
