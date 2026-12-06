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
	"container/heap"

	"golang.org/x/tools/go/ssa"
)

// solve transfers every pair reachable from root entered with entry, once each, in a
// record of its own. It stops when the walk gives up or runs out of budget.
func (pc *passContext) solve(wc *walkContext, root *ssa.BasicBlock, entry *lockState) {
	sv := &solver{pc: pc, wc: wc, cfg: pc.cfgOf(wc.fn), seen: make(map[*ssa.BasicBlock]map[string]map[string]*lockState)}
	sv.insert(root, entry)
	for len(sv.work) > 0 && !wc.gaveUp && !pc.overBudget {
		sv.transfer(heap.Pop(&sv.work).(workItem))
	}
}

// insert queues the pair unless it is there already, and returns it. A new class at a cycle block
// past the cap gives the walk up and returns no pair.
func (sv *solver) insert(block *ssa.BasicBlock, s *lockState) pairID {
	class, mark := sv.pc.classKey(sv.wc.fn, s), markerKey(s)
	pair := pairID{block, class + mark}
	classes := sv.seen[block]
	marks, ok := classes[class]
	if kept, ok := marks[mark]; ok {
		sv.pc.cutCheck(sv.wc.fn, kept, s)
		return pair
	}
	if !ok {
		if len(classes) >= maxCycleStates && sv.cfg.cyclic[block] {
			sv.wc.gaveUp = true
			return pairID{}
		}
		if classes == nil {
			classes = make(map[string]map[string]*lockState)
			sv.seen[block] = classes
		}
		marks = make(map[string]*lockState)
		classes[class] = marks
	}
	marks[mark] = s
	sv.seq++
	heap.Push(&sv.work, workItem{rank: workRank(sv.wc.fn, sv.cfg.rpo[block], sv.seq), block: block, state: s, key: pair.key})
	return pair
}

// transfer runs block on parent and sends the result along each edge out of it.
func (sv *solver) transfer(item workItem) {
	pc, wc, block, parent := sv.pc, sv.wc, item.block, item.state
	if pc.walks++; pc.walks > maxFunctionWalks {
		pc.overBudget = true
	}
	pc.statWalk(wc, block, parent)
	rec := &blockRecord{wc: wc, block: block, parent: parent, pair: pairID{block, item.key}}
	pc.records = append(pc.records, rec)
	rec.parity.entered(pc, wc.fn, parent, item.key)
	outerRec, outerEmit := pc.current, pc.emit
	pc.current, pc.emit = rec, emitWalk
	ls, rls := pc.transferBlock(wc, block, parent)
	pc.current, pc.emit = outerRec, outerEmit
	rec.parity.walked(pc, wc.fn, ls)

	if rls != nil {
		text, summary := rls.acquiredString(wc.entryLocks)
		ret, _ := block.Instrs[len(block.Instrs)-1].(*ssa.Return)
		if !isRangeBody(wc.fn) && len(nilRootGuards(wc.lff, ret)) == 0 {
			wc.returnStates[summary] = text
		}
		wc.exits = append(wc.exits, rls)
	}
	succs := succOrder(wc.fn, block)
	if pinned := pc.pinnedSucc(wc, block, ls); pinned != nil {
		succs = []*ssa.BasicBlock{pinned}
	}
	for _, succ := range succs {
		if wc.gaveUp || pc.overBudget {
			return
		}
		rec.outs = append(rec.outs, sv.insert(succ, sv.carry(block, succ, ls)))
	}
}
