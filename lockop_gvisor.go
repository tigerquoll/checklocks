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
	"go/types"
	"strings"
)

// isStandardLockType reports whether a type is a standard lock, judged by its own named
// type alone: a name that is or ends in "Mutex", or sync.Locker. Neither the package path
// nor a type argument counts, and an unnamed type is not a lock.
func isStandardLockType(t types.Type) bool {
	named, ok := namedOf(t)
	if !ok {
		return false
	}
	obj := named.Origin().Obj()
	if strings.HasSuffix(obj.Name(), "Mutex") {
		return true
	}
	return obj.Name() == "Locker" && obj.Pkg() != nil && obj.Pkg().Path() == "sync"
}
