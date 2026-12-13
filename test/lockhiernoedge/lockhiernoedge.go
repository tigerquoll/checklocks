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
// +lockhierarchical:R
// +lockhierarchical:D
// +lockhierarchical:AL
// +lockhierarchical:DO
// +lockhierarchical:AS
package lockhiernoedge

import (
	"sync"

	_ "github.com/tigerquoll/checklocks/test/lockhiernoedge/dep"
)

// Bare is hierarchical and has no field the direction check can follow.
//
// +lockclass:Bare
type Bare struct { // +lockorderfail=mark its parent field
	mu sync.Mutex
}

// Tree is declared hierarchical by the imported package and has no edge here.
//
// +lockclass:Tree
type Tree struct { // +lockorderfail=cannot check the direction
	mu sync.Mutex
}

// Root and Leaf are one hierarchical class; only Leaf has the edge, so the direction check
// runs on the class and neither type is warned.
//
// +lockclass:R
type Root struct {
	mu       sync.Mutex
	children []*Leaf
}

// +lockclass:R
type Leaf struct {
	mu sync.Mutex

	// +lockhierarchyedge
	parent *Root
}

// +lockclass:D
type Base struct {
	mu sync.Mutex

	// +lockhierarchyedge
	parent *Base
}

// Derived is not a struct type spec, so it is not a candidate.
//
// +lockclass:D
type Derived Base

// +lockclass:AL
type Real struct {
	mu sync.Mutex

	// +lockhierarchyedge
	parent *Real
}

// Al is an alias of Real, so it is not a candidate.
//
// +lockclass:AL
type Al = Real

// OnlyBase has no class and no edge field.
type OnlyBase struct {
	mu sync.Mutex
}

// OnlyDerived is the only type of its class and is not a struct type spec.
// Limit: the warning is silent for a class made only of derived types or aliases.
//
// +lockclass:DO
type OnlyDerived OnlyBase

// AlLit is an alias of a struct literal, so it is not a candidate.
//
// +lockclass:AS
type AlLit = struct{ mu sync.Mutex }
