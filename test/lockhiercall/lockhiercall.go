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

// Package lockhiercall is the corpus for the hierarchical direction check across calls and
// loops up the parent edge, run with -lockorder.hierarchy.
//
// +lockhierarchical:Q
package lockhiercall

import (
	"sync"

	"github.com/tigerquoll/checklocks/test/lockhiercall/dep"
)

// +lockclass:Q
type Q struct {
	mu  sync.RWMutex
	aux sync.Mutex

	// +lockhierarchyedge
	parent *Q
}

var global *Q

// +checklocksignore +checklocksacquire:q.mu
func (q *Q) Lock() { q.mu.Lock() }

// +checklocksignore +checklocksrelease:q.mu
func (q *Q) Unlock() { q.mu.Unlock() }

// +checklocksignore +checklocksacquireread:q.mu
func (q *Q) RLock() { q.mu.RLock() }

// +checklocksignore +checklocksreleaseread:q.mu
func (q *Q) RUnlock() { q.mu.RUnlock() }

// +checklocksignore +checklocksrelease:q.mu
func (q *Q) unlockSelf() { q.mu.Unlock() }

// +checklocksignore +checklocksrelease:q.aux
func (q *Q) unlockAux() { q.aux.Unlock() }

func (q *Q) removeChild(name string) {
	q.Lock()
	q.Unlock()
}

// Row 1: parent then child is the sanctioned direction.
func parentThenChild(c *Q) {
	p := c.parent
	p.Lock()
	c.Lock()
	c.Unlock()
	p.Unlock()
}

// Row 4: child then every ancestor, through a loop up the parent edge.
func childThenAncestor(c *Q) {
	c.Lock()
	defer c.Unlock()
	for p := c.parent; p != nil; p = p.parent {
		p.Lock() // +lockorderfail=parent first
		p.Unlock()
	}
}

// Row 4b: child then grandparent, two hops and no loop.
func childThenGrandparent(c *Q) {
	c.Lock()
	defer c.Unlock()
	g := c.parent.parent
	g.Lock() // +lockorderfail=parent first
	g.Unlock()
}

// Row 5: the parent lock is taken in a callee.
func (c *Q) removeQueue() {
	c.RLock()
	defer c.RUnlock()
	if c.parent != nil {
		c.parent.removeChild("x") // +lockorderfail=parent first
	}
}

// Row 6: recursion up the parent edge while holding.
func (q *Q) lockUp() {
	q.Lock()
	defer q.Unlock()
	if q.parent != nil {
		q.parent.lockUp() // +lockorderfail=parent first
	}
}

// Row 7: the callee drops its receiver before it locks the parent, so the caller's lock is
// not held across it.
//
// +checklocksignore
func (q *Q) gapThenParent() {
	q.Unlock()
	q.parent.Lock()
	q.parent.Unlock()
	q.Lock()
}

func callsGap(c *Q) {
	c.Lock()
	c.gapThenParent()
	c.Unlock()
}

// Row 8: the callee locks the parent of its argument.
func lockParentOf(q *Q) {
	q.parent.Lock()
	q.parent.Unlock()
}

func callsParentOf(c *Q) {
	c.Lock()
	lockParentOf(c) // +lockorderfail=parent first
	c.Unlock()
}

// Row 9: two calls deep.
func (q *Q) wrap() { q.removeChild("y") }

func (c *Q) twoLevels() {
	c.Lock()
	defer c.Unlock()
	c.parent.wrap() // +lockorderfail=parent first
}

// Row 10: the lock is taken on the child or its parent, by the path.
func mixedPhi(c *Q, up bool) {
	c.Lock()
	p := c
	if up {
		p = c.parent
	}
	p.Lock() // +lockorderfail=parent first
	p.Unlock()
	c.Unlock()
}

// Row 11: every ancestor is locked and held on the way up, which is one value in the loop.
// Limit: a lock held by a climbing loop is not compared with the one the next turn takes.
func climbHold(c *Q) {
	var held []*Q
	for p := c; p != nil; p = p.parent {
		p.Lock()
		held = append(held, p)
	}
	for _, p := range held {
		p.Unlock()
	}
}

// Row 12: the callee locks a child, which is the sanctioned direction.
func (q *Q) lockChild(ch *Q) {
	ch.Lock()
	ch.Unlock()
}

func (q *Q) parentThenChildCallee(ch *Q) {
	q.Lock()
	defer q.Unlock()
	q.lockChild(ch)
}

// Row 13: the callee loops up from its receiver's parent.
func (q *Q) lockAncestors() {
	for p := q.parent; p != nil; p = p.parent {
		p.Lock()
		p.Unlock()
	}
}

func (c *Q) holdsThenAncestors() {
	c.Lock()
	defer c.Unlock()
	c.lockAncestors() // +lockorderfail=parent first
}

// Row 14: the child is released before the parent is taken.
func releasedThenParent(c *Q) {
	c.mu.Lock()
	c.mu.Unlock()
	c.parent.mu.Lock()
	c.parent.mu.Unlock()
}

// Row 15: the same, with the parent locked in a callee.
func (c *Q) releasedThenParentCallee() {
	c.mu.Lock()
	c.mu.Unlock()
	c.parent.removeChild("w")
}

// K1: releasing one of two lock fields of an instance leaves the other held.
//
// +checklocksignore
func twoFields(c *Q) {
	c.mu.Lock()
	c.aux.Lock()
	c.aux.Unlock()
	c.parent.mu.Lock() // +lockorderfail=parent first
	c.parent.mu.Unlock()
	c.mu.Unlock()
}

// +checklocksignore
func twoFieldsCallee(c *Q) {
	c.mu.Lock()
	c.aux.Lock()
	c.aux.Unlock()
	c.parent.removeChild("k") // +lockorderfail=parent first
	c.mu.Unlock()
}

// K2: a read lock taken twice and released once is still held.
//
// +checklocksignore
func readTwice(c *Q) {
	c.mu.RLock()
	c.mu.RLock()
	c.mu.RUnlock()
	c.parent.mu.Lock() // +lockorderfail=parent first
	c.parent.mu.Unlock()
	c.mu.RUnlock()
}

// KF: releasing the other lock field through an annotated function leaves the first held.
//
// +checklocksignore
func releasedAux(c *Q) {
	c.mu.Lock()
	c.unlockAux()
	c.parent.mu.Lock() // +lockorderfail=parent first
	c.parent.mu.Unlock()
	c.mu.Unlock()
}

// KF: releasing a lock field this function never took leaves the first one held.
//
// +checklocksignore
func releasedOtherField(c *Q) {
	c.mu.Lock()
	c.aux.Unlock()
	c.parent.mu.Lock() // +lockorderfail=parent first
	c.parent.mu.Unlock()
	c.mu.Unlock()
}

// B1: the child is released through an annotated function, which the instance set does not
// see; the engine does, so the callee is not a nesting.
func (c *Q) releasedByAnnotation() {
	c.Lock()
	c.unlockSelf()
	c.parent.removeChild("b")
}

// M1: a function that locks through its own receiver's parent, called while holding.
func (q *Q) upRemove() { q.parent.removeChild("m") }

func (c *Q) callsUpRemove() {
	c.Lock()
	defer c.Unlock()
	c.upRemove() // +lockorderfail=parent first
}

// G1: the callee is an instance of a generic function.
// Limit: a generic instance is not followed.
func lockUpGeneric[T any](q *Q, _ T) {
	q.parent.Lock()
	q.parent.Unlock()
}

func callsGeneric(c *Q) {
	c.Lock()
	defer c.Unlock()
	lockUpGeneric(c, 1)
}

// BM1: the callee is a bound method value.
// Limit: a bound method value is not followed.
func (c *Q) callsBound() {
	c.Lock()
	defer c.Unlock()
	f := c.parent.removeChild
	f("x")
}

// CH: the set of a function grows a round after its callee's, and the functions between do
// not tie Q to a parameter of their own, so no summary changes in those rounds. They are
// declared caller first.
func chainOuter(c *Q) {
	c.Lock()
	defer c.Unlock()
	chainA(c) // +lockorderfail=parent first
}

func chainA(q *Q) {
	global.Lock()
	global.Unlock()
	chainB(q)
}

func chainB(q *Q) {
	global.Lock()
	global.Unlock()
	chainC(q)
}

func chainC(q *Q) {
	global.Lock()
	global.Unlock()
	chainD(q)
}

func chainD(q *Q) {
	global.Lock()
	global.Unlock()
	q.parent.Lock()
	q.parent.Unlock()
}

// The three calls below reach a function of another package, which locks the parent.
func crossRemove(c *dep.T) {
	c.Lock()
	defer c.Unlock()
	c.Parent.RemoveChild() // +lockorderfail=parent first
}

func crossLockUp(c *dep.T) {
	c.Lock()
	defer c.Unlock()
	c.LockUp() // +lockorderfail=parent first
}

func crossParentOf(c *dep.T) {
	c.Lock()
	defer c.Unlock()
	dep.LockParentOf(c) // +lockorderfail=parent first
}
