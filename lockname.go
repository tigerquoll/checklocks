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
	"strings"
)

// isLockType reports whether a type is a lock by its own named type: sync.Locker, or a name
// ending in "Mutex" unless the type is a lease. Type arguments and the package path do not
// count; an unnamed type is not a lock.
func isLockType(t types.Type) bool {
	named, ok := namedOf(t)
	if !ok {
		return false
	}
	obj := named.Origin().Obj()
	inSync := obj.Pkg() != nil && obj.Pkg().Path() == "sync"
	switch {
	case inSync && obj.Name() == "Locker":
		return true
	case !strings.HasSuffix(obj.Name(), "Mutex"):
		return false
	case inSync:
		return true
	}
	return !isLease(named.Origin())
}

// isLease reports whether a type recognised by name only has a release method that returns
// an error, as a lease that can expire does.
func isLease(named *types.Named) bool {
	if iface, ok := named.Underlying().(*types.Interface); ok {
		for i := 0; i < iface.NumExplicitMethods(); i++ {
			if releasesWithError(iface.ExplicitMethod(i)) {
				return true
			}
		}
		return false
	}
	for i := 0; i < named.NumMethods(); i++ {
		if releasesWithError(named.Method(i)) {
			return true
		}
	}
	return false
}

func releasesWithError(fn *types.Func) bool {
	return lockOpName(fn.Name()) == opRelease && lastResultIsError(fn.Type().(*types.Signature))
}

// lastResultIsError reports whether a signature's last result is the error type.
func lastResultIsError(sig *types.Signature) bool {
	n := sig.Results().Len()
	return n > 0 && types.Identical(sig.Results().At(n-1).Type(), types.Universe.Lookup("error").Type())
}
