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

// Package lockhierinfer is the corpus for a hierarchical type whose parent edge is inferred
// from its one self-typed field, run with -lockorder.hierarchy and -lockorder.hierarchyinfer.
//
// +lockhierarchical:Node
// +lockhierarchical:G
// +lockhierarchical:GU
// +lockhierarchical:GT
package lockhierinfer

import "sync"

// +lockclass:Node
type Node struct {
	mu     sync.Mutex
	parent *Node
}

// +lockclass:G
type Gen[T any] struct {
	mu     sync.Mutex
	parent *Gen[T]
	v      T
}

// GenUp's only field of its own generic type is another instance, so no edge is inferred.
//
// +lockclass:GU
type GenUp[T any] struct { // +lockorderfail=mark its parent field
	mu sync.Mutex
	up *GenUp[int]
}

// GenTwo's parent field is the only one typed by its own parameters.
//
// +lockclass:GT
type GenTwo[T any] struct {
	mu     sync.Mutex
	parent *GenTwo[T]
	cache  *GenTwo[string]
}
