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

// isLockType reports whether a type is a lock by its own named type: sync.Locker, a sync type
// whose name ends in "Mutex", or another such name unless the type is a lease. Type arguments
// do not count; an unnamed type is not a lock.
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

// isLease reports whether every lock method of a type returns error, with at least one acquire
// and one release among them, read from its declared methods or an interface's explicit methods.
func isLease(named *types.Named) bool {
	var acquires, releases, plain bool
	note := func(fn *types.Func) {
		op := lockOpName(fn.Name())
		if op != opAcquire && op != opRelease {
			return
		}
		if !lastResultIsError(fn.Type().(*types.Signature)) {
			plain = true
		} else if op == opAcquire {
			acquires = true
		} else {
			releases = true
		}
	}
	if iface, ok := named.Underlying().(*types.Interface); ok {
		for i := 0; i < iface.NumExplicitMethods(); i++ {
			note(iface.ExplicitMethod(i))
		}
	} else {
		for i := 0; i < named.NumMethods(); i++ {
			note(named.Method(i))
		}
	}
	return acquires && releases && !plain
}

// lastResultIsError reports whether a signature's last result is the error type.
func lastResultIsError(sig *types.Signature) bool {
	n := sig.Results().Len()
	return n > 0 && types.Identical(sig.Results().At(n-1).Type(), types.Universe.Lookup("error").Type())
}
