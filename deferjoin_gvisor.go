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
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// runDefers unwinds ls's defers for the return run; with run nil, as at a panic, only the function's own defers run.
// A no-op run as a may entry answers unknown to query at its site, and so does every site of an unwind in which a
// relevant call failed, a relevant deferred literal ran, or a relevant defer is in a cycle.
func (pc *passContext) runDefers(run *ssa.RunDefers, wc *walkContext, ls *lockState) {
	st := ls.deferStack
	var ran []*ssa.Defer
	failed := false
	n := unwindDefers(ls, func(d *ssa.Defer, at *lockState) {
		if run == nil && d.Parent() != wc.fn {
			return
		}
		pc.opFailed = false
		site := newCallSite(d)
		site.run = run
		outer := pc.foreign
		pc.foreign = outer || d.Parent() != wc.fn
		pc.checkCall(site, wc, at)
		pc.foreign = outer
		failed = failed || pc.opFailed && slices.Contains(st.defers, d)
		ran = append(ran, d)
	})
	inexact := failed || slices.ContainsFunc(st.defers, func(d *ssa.Defer) bool {
		return pc.runsLiteral(d) || pc.cfgOf(d.Parent()).cyclic[d.Block()]
	})
	if pc.emit != emitReplay {
		pc.statDeferMay(n)
		return
	}
	marked := false
	approx := pc.engine != nil && wc.fn.Parent() != nil && !pc.engine.recordable(wc.fn)
	for _, d := range ran {
		if inexact || slices.ContainsFunc(st.noops, func(e deferEntry) bool { return e.d == d && e.may }) {
			marked = pc.engine.markInexact(d) || marked
		}
		// Marked after the count above, so that mark does not hide it.
		if approx && d.Parent() == wc.fn {
			pc.engine.markInexact(d)
		}
	}
	if marked {
		pc.statDeferUnknown()
	}
}

// unwindDefers runs ls's relevant defers in reverse rank order, then each no-op entry on a fork of the start
// state holding what the relevant defers in its after left held, applied last to first; a may entry holds every
// lock held at any point. It returns the may entries run.
func unwindDefers(ls *lockState, call func(d *ssa.Defer, at *lockState)) (may int) {
	st := ls.deferStack
	// Emptied before any defer runs, so an inline literal a defer calls does not run its caller's pending defers.
	ls.deferStack = deferStack{}
	if len(st.noops) == 0 {
		for i := len(st.defers) - 1; i >= 0; i-- {
			call(st.defers[i], ls)
		}
		return 0
	}
	start := ls.fork()
	gone := make([]map[pathKey]lockInfo, len(st.defers))
	came := make([]map[pathKey]lockInfo, len(st.defers))
	ever := maps.Clone(ls.lockedMutexes)
	for rank := len(st.defers) - 1; rank >= 0; rank-- {
		before := maps.Clone(ls.lockedMutexes)
		call(st.defers[rank], ls)
		gone[rank], came[rank] = diff(before, ls.lockedMutexes, false), diff(ls.lockedMutexes, before, true)
		maps.Copy(ever, ls.lockedMutexes)
	}
	for _, e := range st.noops {
		held := ever
		if !e.may {
			held = maps.Clone(start.lockedMutexes)
			rs := []rune(e.after)
			for i := len(rs) - 1; i >= 0; i-- {
				maps.Copy(held, came[rs[i]])
				for k := range gone[rs[i]] {
					delete(held, k)
				}
			}
		} else {
			may++
		}
		at := start.fork()
		at.lockedMutexes = held
		call(e.d, at)
	}
	return may
}
