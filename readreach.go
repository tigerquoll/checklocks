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
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// A method that read-locks its receiver's lock on every path, before anything
// unseen, cannot be called by a holder of that lock in any mode. Anything not
// proven keeps the exclusion of a method that reads the lock.

// readState orders what a path has done: dead, nothing seen yet, or locked.
type readState int8

const (
	readDead readState = iota
	readClean
	readProven
)

// lockFieldKinds reports whether a field type is a lock for this rule, and
// whether it is a read-write lock. Only sync's own types and declared types
// count; a type recognised by name does not.
func (pc *passContext) lockFieldKinds(t types.Type) (lock, rw bool) {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false, false
	}
	obj := named.Origin().Obj()
	if obj.Pkg() != nil && obj.Pkg().Path() == "sync" {
		switch obj.Name() {
		case "Mutex":
			return true, false
		case "RWMutex":
			return true, true
		}
	}
	if lpf, ok := lockPrimitiveIn(pc.pass, named); ok {
		return true, lpf.Read
	}
	return false, false
}

// markReadReach records, on each read-only self lock of a method, whether it
// read-locks it on every path, and whether it does once its flag parameters take the lock.
func (pc *passContext) markReadReach(fns []*ssa.Function, found map[*ssa.Function]map[int]selfLock, ft *flagTable) {
	var keys []relockKey
	for _, fn := range fns {
		for field, sl := range found[fn] {
			if !sl.exclusive && pc.readLockKey(fn, field) {
				keys = append(keys, relockKey{fn, field})
			}
		}
	}
	if len(keys) == 0 {
		return
	}
	e := &relockEngine{pc: pc}
	reach := make(map[relockKey]bool)
	for round := 0; round < maxFixpointRounds; round++ {
		changed := false
		for _, k := range keys {
			if !reach[k] && pc.readsOnEveryPath(e, k, reach, ft, nil) {
				reach[k] = true
				changed = true
			}
			if live := ft.takeLive(k); live != nil && !ft.readsOnTake[k] && pc.readsOnEveryPath(e, k, reach, ft, live) {
				ft.readsOnTake[k] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	for k := range reach {
		sl := found[k.fn][k.field]
		sl.mustRead = true
		found[k.fn][k.field] = sl
	}
}

// readLockKey reports whether the field is a by-value read-write lock of a
// pointer receiver.
func (pc *passContext) readLockKey(fn *ssa.Function, field int) bool {
	recv := receiverStruct(fn)
	if recv == nil {
		return false
	}
	if _, ok := types.Unalias(recv.Type()).(*types.Pointer); !ok {
		return false
	}
	st, ok := resolveStruct(recv.Type())
	if !ok || field >= st.NumFields() {
		return false
	}
	_, rw := pc.lockFieldKinds(st.Field(field).Type())
	return rw
}

// readSite is one query: the pass, the receiver and its struct, the lock
// field, and the keys already proven.
type readSite struct {
	pc    *passContext
	recv  *ssa.Parameter
	st    *types.Struct
	field int
	reach map[relockKey]bool
	ft    *flagTable
}

// readsOnEveryPath reports whether every return of the method comes after a
// read-lock of the field, with nothing unseen before it.
func (pc *passContext) readsOnEveryPath(e *relockEngine, k relockKey, reach map[relockKey]bool, ft *flagTable, live func(from, to *ssa.BasicBlock) bool) bool {
	fn := k.fn
	if len(fn.Blocks) == 0 || (fn.Recover != nil && !e.deferSafe(fn)) {
		return false
	}
	recv := receiverStruct(fn)
	st, ok := resolveStruct(recv.Type())
	if !ok {
		return false
	}
	site := &readSite{pc: pc, recv: recv, st: st, field: k.field, reach: reach, ft: ft}

	out, reachable := flowBlocks(fn, site.block, live)
	returned := false
	for _, b := range fn.Blocks {
		if !reachable[b.Index] {
			continue
		}
		if _, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok {
			if out[b.Index] != readProven {
				return false
			}
			returned = true
		}
	}
	return returned
}

// flowBlocks solves a forward must-dataflow over the reachable blocks of fn: the
// entry starts clean, a join takes the lowest state of its reachable predecessors, and
// transfer moves a state across a block.
func flowBlocks(fn *ssa.Function, transfer func(*ssa.BasicBlock, readState) readState, edgeLive ...func(from, to *ssa.BasicBlock) bool) (out []readState, reachable []bool) {
	live := func(from, to *ssa.BasicBlock) bool {
		return len(edgeLive) == 0 || edgeLive[0] == nil || edgeLive[0](from, to)
	}
	reachable = make([]bool, len(fn.Blocks))
	work := []*ssa.BasicBlock{fn.Blocks[0]}
	reachable[0] = true
	for len(work) > 0 {
		b := work[len(work)-1]
		work = work[:len(work)-1]
		for _, s := range b.Succs {
			if !reachable[s.Index] && live(b, s) {
				reachable[s.Index] = true
				work = append(work, s)
			}
		}
	}
	out = make([]readState, len(fn.Blocks))
	for i := range out {
		out[i] = readProven
	}
	for changed := true; changed; {
		changed = false
		for _, b := range fn.Blocks {
			if !reachable[b.Index] {
				continue
			}
			in := readProven
			if b.Index == 0 {
				in = readClean
			}
			for _, p := range b.Preds {
				if reachable[p.Index] && live(p, b) && out[p.Index] < in {
					in = out[p.Index]
				}
			}
			if s := transfer(b, in); s != out[b.Index] {
				out[b.Index] = s
				changed = true
			}
		}
	}
	return out, reachable
}

// block moves a state across a block.
func (r *readSite) block(b *ssa.BasicBlock, s readState) readState {
	for _, inst := range b.Instrs {
		if s != readClean {
			return s
		}
		switch x := inst.(type) {
		case *ssa.Call:
			s = r.call(x)
		// A wait (send, receive, blocking select) or a started goroutine is unseen;
		// close and a select with default cannot wait.
		case *ssa.Go, *ssa.Send:
			s = readDead
		case *ssa.Select:
			if x.Blocking {
				s = readDead
			}
		case *ssa.UnOp:
			if x.Op == token.ARROW {
				s = readDead
			}
		case *ssa.Store:
			if r.isFieldAddr(x.Addr, r.field) || x.Addr == ssa.Value(r.recv) {
				s = readDead
			}
		}
	}
	return s
}

// isFieldAddr reports whether v is the address of a field of the receiver.
func (r *readSite) isFieldAddr(v ssa.Value, field int) bool {
	fa, ok := v.(*ssa.FieldAddr)
	return ok && fa.X == ssa.Value(r.recv) && fa.Field == field
}

// call returns the state after a call made while nothing is yet seen.
func (r *readSite) call(c *ssa.Call) readState {
	common := c.Common()
	// Builtins are a closed class and none of them waits.
	if _, ok := common.Value.(*ssa.Builtin); ok {
		return readClean
	}
	callee := common.StaticCallee()
	if common.Method != nil || callee == nil || callee.Signature.Recv() == nil || len(common.Args) == 0 {
		return readDead
	}
	arg := common.Args[0]
	if fa, ok := arg.(*ssa.FieldAddr); ok && fa.X == ssa.Value(r.recv) {
		switch name := callee.Name(); name {
		case "Lock", "Unlock", "RLock", "RUnlock", "TryLock", "TryRLock":
			if fa.Field == r.field {
				if name == "RLock" {
					return readProven
				}
				return readDead
			}
			if fa.Field < r.st.NumFields() {
				if lock, _ := r.pc.lockFieldKinds(r.st.Field(fa.Field).Type()); lock {
					return readClean
				}
			}
		}
		return readDead
	}
	if arg == ssa.Value(r.recv) && (r.reach[relockKey{callee, r.field}] || r.ft.takes(callee, r.field, common)) {
		return readProven
	}
	return readDead
}
