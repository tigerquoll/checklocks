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
	"fmt"
	"slices"
	"sort"
	"strings"
)

// order is the declared partial order over lock classes, closed transitively.
//
// A pair that the closure does not relate is not checked: the taxonomy says nothing about
// it, and guessing would only produce noise.
type order struct {
	// precedes[a][b] means a must be acquired before b, so acquiring a while b is held is
	// a violation.
	precedes map[string]map[string]bool

	// hierarchical holds the classes whose locks may nest with each other by design; the
	// exemption applies only when hierarchyChecked is set.
	hierarchical map[string]bool

	// hierarchyChecked is whether the direction check runs, which is what lets a
	// hierarchical class nest with itself.
	hierarchyChecked bool

	// withheld holds the classes whose same class rule is not enforced yet.
	withheld map[string]bool

	// edges is the declared set, kept for diagnostics and for the cycle report.
	edges []orderEdge
}

func newOrder() *order {
	return &order{
		precedes:     make(map[string]map[string]bool),
		hierarchical: make(map[string]bool),
		withheld:     make(map[string]bool),
	}
}

// addEdge records a declared edge once.
func (o *order) addEdge(e orderEdge) {
	if slices.Contains(o.edges, e) {
		return
	}
	o.edges = append(o.edges, e)
	if o.precedes[e.Before] == nil {
		o.precedes[e.Before] = make(map[string]bool)
	}
	o.precedes[e.Before][e.After] = true
}

// classes returns every class named by an edge or by a class level annotation, sorted so
// that the closure and any diagnostics are deterministic.
func (o *order) classes() []string {
	seen := make(map[string]bool)
	for _, e := range o.edges {
		seen[e.Before] = true
		seen[e.After] = true
	}
	for c := range o.hierarchical {
		seen[c] = true
	}
	for c := range o.withheld {
		seen[c] = true
	}
	out := make([]string, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// close computes the transitive closure of the declared edges. If the declarations contain a cycle, it returns an
// error naming it and the packages that declared the cycle through the named class, and closes only the edges
// that lie on no cycle: a cycle would make every acquisition of the classes involved a violation. The declared
// edges are kept whole for export.
func (o *order) close() error {
	cs := o.classes()
	for _, k := range cs {
		for _, i := range cs {
			if !o.orders(i, k) {
				continue
			}
			for _, j := range cs {
				if o.orders(k, j) {
					if o.precedes[i] == nil {
						o.precedes[i] = make(map[string]bool)
					}
					o.precedes[i][j] = true
				}
			}
		}
	}
	for _, c := range cs {
		if !o.orders(c, c) {
			continue
		}
		// An edge is on a cycle when its reverse is in the closure. Only the edges off every
		// cycle are closed again; the declared list is restored whole for export.
		closure, declared := o.precedes, o.edges
		o.precedes, o.edges = make(map[string]map[string]bool), nil
		dropped := make(map[string]bool)
		for _, e := range declared {
			if closure[e.After][e.Before] {
				if closure[c][e.Before] && closure[e.After][c] {
					dropped[e.Pkg] = true
				}
			} else {
				o.addEdge(e)
			}
		}
		// The kept edges are acyclic: an edge on any cycle of theirs would have had its reverse in the first closure.
		_ = o.close()
		o.edges = declared
		pkgs := make([]string, 0, len(dropped))
		for p := range dropped {
			pkgs = append(pkgs, p)
		}
		sort.Strings(pkgs)
		return fmt.Errorf("lock order declarations contain a cycle through class %q (declared in %s)", c, strings.Join(pkgs, ", "))
	}
	return nil
}

// orders reports whether a must be acquired before b.
func (o *order) orders(a, b string) bool {
	m := o.precedes[a]
	if m == nil {
		return false
	}
	return m[b]
}

// violates reports whether acquiring class acquired while holding class held breaks the
// order, and is the single place the policy lives.
func (o *order) violates(held, acquired string) bool {
	if held == acquired {
		// Nesting two locks of one class: by design for a hierarchy while the direction
		// check runs, not enforced for a class whose rule is withheld, a violation otherwise.
		return !(o.hierarchyChecked && o.hierarchical[held]) && !o.withheld[held]
	}
	// Acquiring upward: the class being taken comes before one that is already held.
	return o.orders(acquired, held)
}
