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

// Package lockhiernoedge is the corpus for the warning on a hierarchical type that has no
// parent edge, run with -lockorder.hierarchy.
//
// +lockhierarchical:Bare
package lockhiernoedge

import (
	"sync"

	_ "github.com/tigerquoll/checklocks/test/lockhiernoedge/dep"
)

// Bare is hierarchical and has no field the direction check can follow.
//
// +lockclass:Bare
type Bare struct { // +lockorderfail=cannot check the direction
	mu sync.Mutex
}

// Tree is declared hierarchical by the imported package and has no edge here.
//
// +lockclass:Tree
type Tree struct { // +lockorderfail=cannot check the direction
	mu sync.Mutex
}
