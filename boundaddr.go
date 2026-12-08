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

	"golang.org/x/tools/go/ssa"
)

// boundAddr follows x's binding through enclosing literals' free variables to the
// address of the variable in its declaring frame, when that address holds no stored value.
func (l *lockState) boundAddr(x *ssa.FreeVar) (ssa.Value, bool) {
	k := ssa.Value(x)
	for range 64 {
		l.oracle.read(k)
		b, ok := l.stored[k]
		if !ok || b == nil || !types.Identical(b.Type(), k.Type()) {
			return nil, false
		}
		if fv, ok := b.(*ssa.FreeVar); ok {
			k = fv
			continue
		}
		// Only an Alloc: a bound method's receiver loaded or computed elsewhere is a value
		// fixed when the method value was made.
		if _, ok := b.(*ssa.Alloc); !ok {
			return nil, false
		}
		l.oracle.read(b)
		if _, ok := l.stored[b]; ok {
			return nil, false
		}
		return b, true
	}
	return nil, false
}
