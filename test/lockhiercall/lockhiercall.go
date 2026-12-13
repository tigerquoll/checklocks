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

// Releasing a lock field this function never took leaves the other one held.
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

// F1: read locks released on both arms of a branch, then once more, leave nothing held.
func e7(o, c *Q, x bool) {
	o.Lock()
	c.mu.RLock()
	c.mu.RLock() // +checklocksfail
	if x {
		c.mu.RUnlock()
	} else {
		c.mu.RUnlock()
	}
	c.mu.RUnlock() // +checklocksfail
	c.parent.removeChild("")
	o.Unlock()
}

// F2: a lock taken on both arms of a branch and released once is not held.
func e1(o, c *Q, x bool) {
	o.Lock()
	if x {
		c.mu.Lock()
	} else {
		c.mu.Lock()
	}
	c.mu.Unlock()
	c.parent.removeChild("")
	o.Unlock()
}

// D1: the same, with the parent locked directly.
func d1(c *Q, x bool) {
	if x {
		c.mu.Lock()
	} else {
		c.mu.Lock()
	}
	c.mu.Unlock()
	c.parent.mu.Lock()
	c.parent.mu.Unlock()
}

// D1b: a read or write lock by mode, released by mode.
func d1b(c *Q, ro bool) {
	if ro {
		c.mu.RLock()
	} else {
		c.mu.Lock()
	}
	if ro {
		c.mu.RUnlock()
	} else {
		c.mu.Unlock()
	}
	c.parent.mu.Lock()
	c.parent.mu.Unlock()
}

// D7: read locks released on both arms of a branch, then once more, then the parent.
func d7(c *Q, x bool) {
	c.mu.RLock()
	c.mu.RLock() // +checklocksfail
	if x {
		c.mu.RUnlock()
	} else {
		c.mu.RUnlock()
	}
	c.mu.RUnlock() // +checklocksfail
	c.parent.mu.Lock()
	c.parent.mu.Unlock()
}

// F5: the callee releases its receiver, which the caller took, before it locks above it.
func (q *Q) m() {
	q.Unlock()
	p := q.parent
	p.Lock()
	p.Unlock()
	g := p.parent
	g.Lock()
	g.Unlock()
	q.Lock()
} // +checklocksfail

func gcall(c *Q) {
	c.Lock()
	c.m() // +checklocksfail
	c.Unlock()
}

// F6: a plain function releases the caller's child and locks the parent.
func swap(child, parent *Q) {
	child.mu.Unlock() // +checklocksfail
	parent.mu.Lock()
	parent.mu.Unlock()
}

func p5(c *Q) {
	c.mu.Lock()
	swap(c, c.parent)
} // +checklocksfail

// RT: the callee releases its receiver and takes it back before it locks the parent.
func (q *Q) relock() {
	q.Unlock()
	q.Lock()
	q.parent.Lock() // +lockorderfail=parent first
	q.parent.Unlock()
} // +checklocksfail

func r1(c *Q) {
	c.Lock()
	c.relock() // +lockorderfail=parent first +checklocksfail
	c.Unlock()
}

// OP: the callee releases its receiver on one path only.
func (q *Q) maybeDrop(x bool) {
	if x {
		q.Unlock()
	}
	q.parent.Lock()
	q.parent.Unlock()
}

func r2(c *Q, x bool) {
	c.Lock()
	c.maybeDrop(x) // +lockorderfail=parent first
} // +checklocksfail

// G1b: the callee releases one instance's parent, then locks another's.
func two(a, b *Q) {
	a.parent.mu.Lock()
	a.parent.mu.Unlock()
	b.parent.mu.Lock()
	b.parent.mu.Unlock()
}

func g1(a, b *Q) {
	b.mu.Lock()
	two(a, b) // +lockorderfail=parent first
	b.mu.Unlock()
}

// G3: the callee releases its receiver's parent, then locks the grandparent.
func (q *Q) upPast() {
	q.parent.mu.Unlock() // +checklocksfail
	q.parent.parent.mu.Lock()
	q.parent.parent.mu.Unlock()
}

func g3(c *Q) {
	c.parent.mu.Lock()
	c.mu.Lock()
	c.upPast() // +lockorderfail=parent first
	c.mu.Unlock()
} // +checklocksfail

// F3: the child is released by an annotated function while another instance is held.
// Limit: a release through another function is not seen by the check in the caller.
func p3(o, c *Q) {
	o.Lock()
	c.Lock()
	c.unlockSelf()
	c.parent.removeChild("") // +lockorderfail=parent first
	o.Unlock()
}

// F4: the callee releases its receiver by an annotated function, then locks the parent.
// Limit: a release through another function is not seen by the check in the caller.
func (q *Q) handoff() {
	q.unlockSelf()
	q.parent.Lock()
	q.parent.Unlock()
}

func f2(c *Q) {
	c.Lock()
	c.handoff() // +lockorderfail=parent first
} // +checklocksfail

// U1: the callee releases its receiver by an unannotated function, then locks the parent.
// Limit: a release through another function is not seen by the check in the caller.
func (q *Q) drop() { q.mu.Unlock() } // +checklocksfail

func (q *Q) h() {
	q.drop()
	q.parent.Lock()
	q.parent.Unlock()
}

func u1(c *Q) {
	c.Lock()
	c.h() // +lockorderfail=parent first
} // +checklocksfail

// U2: the caller releases the child by an unannotated function, then calls the parent's.
// Limit: a release through another function is not seen by the check in the caller.
func u2(c *Q) {
	c.Lock()
	c.drop()
	c.parent.removeChild("") // +lockorderfail=parent first
} // +checklocksfail

// G2: the callee releases one instance's parent, then locks another's.
// Limit: two arguments that alias are not told apart.
func swap2(d, x *Q) {
	d.parent.mu.Unlock() // +checklocksfail
	x.parent.mu.Lock()
	x.parent.mu.Unlock()
}

func g2(d, x *Q) {
	x.mu.Lock()
	swap2(d, x) // +lockorderfail=parent first
} // +checklocksfail

// K2c: two read locks released once, then the callee that locks the parent.
// Limit: the engine counts the read locks as released, so the true report is hidden.
func k2c(c *Q) {
	c.mu.RLock()
	c.mu.RLock() // +checklocksfail
	c.mu.RUnlock()
	c.parent.removeChild("")
	c.mu.RUnlock() // +checklocksfail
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
