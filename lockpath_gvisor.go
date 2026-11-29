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
	"fmt"
	"strconv"
)

func (r lockRoot) render() string {
	switch r.kind {
	case pathRootParam:
		return fmt.Sprintf("{param:%s}", r.name)
	case pathRootGlobal:
		return fmt.Sprintf("{global:%s}", r.name)
	case pathRootFreeVar:
		return fmt.Sprintf("{freevar:%s}", r.name)
	}
	return r.name
}

func (s lockStep) key(index pathKey) string {
	switch s.kind {
	case stepDeref:
		return "D"
	case stepField:
		return "F" + keyPart(strconv.Itoa(s.n)) + keyPart(s.field.Name())
	case stepFieldAddr:
		return "A" + keyPart(strconv.Itoa(s.n)) + keyPart(s.field.Name())
	case stepIndex:
		return "I" + keyPart(string(index))
	case stepIndexAddr:
		return "X" + keyPart(string(index))
	case stepLookup:
		return "L" + keyPart(string(index))
	case stepConstIndex:
		return "C" + keyPart(strconv.Itoa(s.n))
	}
	panic(fmt.Sprintf("unknown lock path step kind %d", s.kind))
}

// render returns the step applied to base, with index the rendering of the step's index.
func (s lockStep) render(base, index string) string {
	switch s.kind {
	case stepDeref:
		return fmt.Sprintf("*(%s)", base)
	case stepField:
		return fmt.Sprintf("%s.%s", base, s.field.Name())
	case stepFieldAddr:
		return fmt.Sprintf("&(%s.%s)", base, s.field.Name())
	case stepIndex:
		return fmt.Sprintf("%s[%s]", base, index)
	case stepIndexAddr:
		return fmt.Sprintf("&(%s[%s])", base, index)
	case stepLookup:
		return fmt.Sprintf("%s[%s]", base, index)
	case stepConstIndex:
		return fmt.Sprintf("%s[%d]", base, s.n)
	}
	panic(fmt.Sprintf("unknown lock path step kind %d", s.kind))
}
