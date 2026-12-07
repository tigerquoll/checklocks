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

// resultTest is a block ending in an If on the result of a TryLock or of an acquire that
// returns an error: the lock is held on the success edge only.
type resultTest struct {
	call      *ssa.Call
	recv      ssa.Value
	exclusive bool
	try       bool
	success   *ssa.BasicBlock
}

// testedCall recognises the If that ends block and decides on the result of a call in block. It
// returns the call, the steps of the test, whether the true edge is the success edge, and whether
// the test compares with nil.
func testedCall(block *ssa.BasicBlock) (call *ssa.Call, steps map[ssa.Instruction]bool, onTrue, compared, ok bool) {
	n := len(block.Instrs)
	if n < 2 || len(block.Succs) != 2 || block.Succs[0] == block.Succs[1] {
		return
	}
	branch, isIf := block.Instrs[n-1].(*ssa.If)
	if !isIf {
		return
	}
	onTrue = true
	steps = make(map[ssa.Instruction]bool)
	v := branch.Cond
	for done := false; !done; {
		switch x := v.(type) {
		case *ssa.UnOp:
			if x.Op != token.NOT || compared {
				return
			}
			steps[x], onTrue, v = true, !onTrue, x.X
		case *ssa.BinOp:
			if compared || (x.Op != token.EQL && x.Op != token.NEQ) {
				return
			}
			switch {
			case isNilConst(x.Y):
				v = x.X
			case isNilConst(x.X):
				v = x.Y
			default:
				return
			}
			steps[x], compared = true, true
			if x.Op == token.NEQ {
				onTrue = !onTrue
			}
		default:
			done = true
		}
	}
	switch x := v.(type) {
	case *ssa.Call:
		call = x
		if compared && call.Call.Signature().Results().Len() != 1 {
			return
		}
	case *ssa.Extract:
		c, isCall := x.Tuple.(*ssa.Call)
		if !isCall || !compared || x.Index != c.Call.Signature().Results().Len()-1 {
			return
		}
		call, steps[x] = c, true
	default:
		return
	}
	ok = call.Block() == block
	return
}

// testedAcquire recognises the If that ends block and decides on the result of the call
// before it, with only values of that result in between.
func (pc *passContext) testedAcquire(block *ssa.BasicBlock) (resultTest, bool) {
	call, steps, onTrue, compared, ok := testedCall(block)
	if !ok || !onlyResultValues(block, call, steps) {
		return resultTest{}, false
	}
	rt := resultTest{call: call, success: block.Succs[1]}
	if onTrue {
		rt.success = block.Succs[0]
	}
	direct := &call.Call
	if c := pc.boundCall(call); c != nil {
		direct = c
	}
	if !compared {
		recv, ok := tryLockRecv(pc, direct)
		if !ok || !tryLockShape(direct) {
			return resultTest{}, false
		}
		rt.recv, rt.try, rt.exclusive = recv, true, tryLockName(direct) == "TryLock"
		return rt, true
	}
	fn, op, recv, ok := lockCallSite(pc.pass, direct)
	if !ok || op != opAcquire || !lastResultIsError(call.Call.Signature()) {
		return resultTest{}, false
	}
	rt.recv, rt.exclusive = recv, !lockOpShared(fn.Name())
	return rt, true
}

// onlyResultValues reports whether every instruction between call and the end of block is a step
// of the test or an Extract of the call.
func onlyResultValues(block *ssa.BasicBlock, call *ssa.Call, steps map[ssa.Instruction]bool) bool {
	after := false
	for _, inst := range block.Instrs[:len(block.Instrs)-1] {
		if inst == ssa.Instruction(call) {
			after = true
			continue
		}
		if !after || steps[inst] {
			continue
		}
		if e, ok := inst.(*ssa.Extract); !ok || e.Tuple != ssa.Value(call) {
			return false
		}
	}
	return after
}

func isNilConst(v ssa.Value) bool {
	c, ok := v.(*ssa.Const)
	return ok && c.IsNil()
}

// nonNilSucc walks only the non-nil arm of a nil test on a pointer that a held lock was reached through:
// reaching it evaluated a field of the pointer, which panics on nil.
func nonNilSucc(block *ssa.BasicBlock, ls *lockState) *ssa.BasicBlock {
	if len(block.Succs) != 2 || len(block.Instrs) == 0 {
		return nil
	}
	ifi, ok := block.Instrs[len(block.Instrs)-1].(*ssa.If)
	if !ok {
		return nil
	}
	b, ok := ifi.Cond.(*ssa.BinOp)
	if !ok || (b.Op != token.EQL && b.Op != token.NEQ) {
		return nil
	}
	v := b.X
	switch {
	case isNilConst(b.Y) && !isNilConst(b.X):
	case isNilConst(b.X) && !isNilConst(b.Y):
		v = b.Y
	default:
		return nil
	}
	if _, ptr := v.Type().Underlying().(*types.Pointer); !ptr {
		return nil
	}
	switch v.(type) {
	case *ssa.Phi, *ssa.Parameter:
	default:
		return nil
	}
	for _, info := range ls.lockedMutexes {
		r := info.path.root
		if info.derefs && len(info.path.steps) > 0 && r.value == v && (r.kind == pathRootParam || r.kind == pathRootValue) {
			if b.Op == token.NEQ {
				return block.Succs[0]
			}
			return block.Succs[1]
		}
	}
	return nil
}

// tryLockName returns the name of the method a recognised TryLock call invokes.
func tryLockName(common *ssa.CallCommon) string {
	if common.Method != nil {
		return common.Method.Name()
	}
	return common.StaticCallee().Name()
}

// tryLockShape reports whether the call takes no argument but its receiver and returns a bool.
func tryLockShape(common *ssa.CallCommon) bool {
	args := len(common.Args)
	if common.Method == nil {
		args--
	}
	res := common.Signature().Results()
	return args == 0 && res.Len() == 1 && types.Identical(res.At(0).Type(), types.Typ[types.Bool])
}

// resultEdge applies what the edge from block to succ says about the lock the block's last call
// tried to take. It never decides or reports, and forks before it writes.
func (pc *passContext) resultEdge(wc *walkContext, block, succ *ssa.BasicBlock, ls *lockState) *lockState {
	rt, ok := pc.testedAcquire(block)
	if !ok || (succ == rt.success) != rt.try {
		return ls
	}
	rv := makeResolvedValue(rt.recv, nil)
	if _, held := ls.isHeld(rv, false); held == rt.try {
		return ls
	}
	s := ls.fork()
	if !rt.try {
		s.unlockField(rv, rt.exclusive)
		return s
	}
	if path, ok := s.lockField(rv, rt.exclusive); ok {
		s.setDerefs(path, reachedThrough(rv.value, path.root.value))
		pc.recordTryGain(wc, rt.call, path)
	}
	return s
}

// recordTryGain records the lock a TryLock took, as recordOpGain does for a direct acquire.
// The edge is walked before the replay, so the replay gate is restated here.
func (pc *passContext) recordTryGain(wc *walkContext, call *ssa.Call, path lockPath) {
	if pc.engine == nil || wc.foreign || pc.foreign || len(pc.records) == 0 {
		return
	}
	top := call.Parent()
	for top.Parent() != nil {
		top = top.Parent()
	}
	if fn := pc.records[0].wc.fn; fn.Parent() == nil && top == fn {
		pc.engine.addOpGain(call, path)
	}
}
