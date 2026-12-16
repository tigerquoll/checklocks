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
	"cmp"
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// slotPos is a source position carried in a fact, which a token.Pos cannot be.
type slotPos struct {
	File string
	Line int
	Col  int
}

func compareSlotPos(a, b slotPos) int {
	return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
}

// short renders the position as base filename and line.
func (p slotPos) short() string {
	return filepath.Base(p.File) + ":" + strconv.Itoa(p.Line)
}

func (pc *lockOrderContext) slotPosAt(pos token.Pos) slotPos {
	p := pc.pass.Fset.Position(pos)
	return slotPos{File: p.Filename, Line: p.Line, Col: p.Column}
}

// slotClass is a class held while a function value is called, with where.
type slotClass struct {
	Class string
	At    slotPos
}

// slotParam says what a function does with its func-typed parameter Index: the classes held
// when it calls the value, or when a field it was stored in is called.
type slotParam struct {
	// Index counts the receiver as 0.
	Index int

	// Direct says the function calls the parameter itself, on the calling goroutine.
	Direct bool

	// Released is what the function had released at every direct call, and At is the
	// first of them. Both are meaningful only when Direct.
	Released []string
	At       slotPos

	// Classes is sorted by class.
	Classes []slotClass
}

// slotFact lists the usage records of a function's func-typed parameters, sorted by index.
// It is exported only when non-empty.
type slotFact struct {
	Params []slotParam
}

// AFact implements analysis.Fact.AFact.
func (*slotFact) AFact() {}

func (f *slotFact) String() string {
	parts := make([]string, 0, len(f.Params))
	for _, p := range f.Params {
		s := "param" + strconv.Itoa(p.Index)
		if p.Direct {
			s += "(direct,releases:" + strings.Join(p.Released, "+") + ")"
		}
		for _, c := range p.Classes {
			s += " " + c.Class
		}
		parts = append(parts, s)
	}
	return "slots:" + strings.Join(parts, ",")
}

func (f *slotFact) equal(o *slotFact) bool {
	return slices.EqualFunc(f.Params, o.Params, func(a, b slotParam) bool {
		return a.Index == b.Index && a.Direct == b.Direct && equalClasses(a.Released, b.Released) && a.At == b.At &&
			slices.Equal(a.Classes, b.Classes)
	})
}

// slotRecords builds the records of one function during a walk.
type slotRecords map[int]*slotParam

func (r slotRecords) param(i int) *slotParam {
	p := r[i]
	if p == nil {
		p = &slotParam{Index: i}
		r[i] = p
	}
	return p
}

// addClass adds a class to parameter i, keeping the earliest witness.
func (r slotRecords) addClass(i int, class string, at slotPos) {
	p := r.param(i)
	j, found := slices.BinarySearchFunc(p.Classes, class, func(c slotClass, class string) int { return strings.Compare(c.Class, class) })
	if !found {
		p.Classes = slices.Insert(p.Classes, j, slotClass{Class: class, At: at})
		return
	}
	if compareSlotPos(at, p.Classes[j].At) < 0 {
		p.Classes[j].At = at
	}
}

// markDirect records a direct call of parameter i. The first one sets Released and later ones
// intersect it.
func (r slotRecords) markDirect(i int, released []string, at slotPos) {
	p := r.param(i)
	if !p.Direct {
		p.Direct, p.Released, p.At = true, slices.Clone(released), at
		return
	}
	p.Released = intersectClasses(p.Released, released)
	if compareSlotPos(at, p.At) < 0 {
		p.At = at
	}
}

// fact returns the records sorted by index, or nil when there are none.
func (r slotRecords) fact() *slotFact {
	if len(r) == 0 {
		return nil
	}
	f := &slotFact{}
	for _, p := range r {
		f.Params = append(f.Params, *p)
	}
	slices.SortFunc(f.Params, func(a, b slotParam) int { return cmp.Compare(a.Index, b.Index) })
	return f
}

// slotState is the per pass state of the check.
type slotState struct {
	// acc collects the records of the function being walked in phase one; it is nil elsewhere,
	// where nothing is recorded.
	acc slotRecords

	// fields holds, per unexported func field, the classes held where it is called. It only
	// grows, and grew says it did since the round began.
	fields map[*types.Var]map[string]slotPos
	grew   bool

	// seen holds the rows already reported, so a deferred binding reports once.
	seen map[string]bool
}

func (s *slotState) feed(field *types.Var, class string, at slotPos) {
	m := s.fields[field]
	if m == nil {
		if s.fields == nil {
			s.fields = make(map[*types.Var]map[string]slotPos)
		}
		m = make(map[string]slotPos)
		s.fields[field] = m
	}
	if prev, ok := m[class]; !ok || compareSlotPos(at, prev) < 0 {
		m[class] = at
		s.grew = true
	}
}

// slotField returns the unexported func field of this package that v addresses or reads.
func (pc *lockOrderContext) slotField(v ssa.Value) *types.Var {
	var x ssa.Value
	var index int
	switch t := unwrapConversions(v).(type) {
	case *ssa.FieldAddr:
		x, index = t.X, t.Field
	case *ssa.Field:
		x, index = t.X, t.Field
	default:
		return nil
	}
	typ := types.Unalias(x.Type())
	if p, ok := typ.Underlying().(*types.Pointer); ok {
		typ = p.Elem()
	}
	st, ok := typ.Underlying().(*types.Struct)
	if !ok || index >= st.NumFields() {
		return nil
	}
	field := st.Field(index)
	if field.Exported() || field.Pkg() != pc.pass.Pkg || !isFuncType(field.Type()) {
		return nil
	}
	return field.Origin()
}

// slotCall records a call of a func value that is not a static callee: a call of one of
// fn's own parameters, and a call of an unexported func field, whose held classes reach the
// functions that store a parameter into that field.
func (pc *lockOrderContext) slotCall(fn *ssa.Function, call ssa.CallInstruction, cur *recordLocks) {
	acc := pc.slots.acc
	if acc == nil || call.Common().IsInvoke() {
		return
	}
	value := unwrapConversions(call.Common().Value)
	if p, ok := value.(*ssa.Parameter); ok {
		if i := slices.Index(fn.Params, p); i >= 0 {
			at := pc.slotPosAt(call.Pos())
			acc.markDirect(i, cur.releasedClasses(), at)
			for _, c := range cur.held() {
				acc.addClass(i, c, at)
			}
		}
		return
	}
	load, ok := value.(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return
	}
	if field := pc.slotField(load.X); field != nil && !pc.ignoredAround(fn) {
		at := pc.slotPosAt(call.Pos())
		for _, c := range cur.held() {
			pc.slots.feed(field, c, at)
		}
	}
}

// slotStore carries the classes held where a field is called to a parameter stored into it.
func (pc *lockOrderContext) slotStore(fn *ssa.Function, st *ssa.Store) {
	acc := pc.slots.acc
	if acc == nil {
		return
	}
	p, ok := unwrapConversions(st.Val).(*ssa.Parameter)
	if !ok || !isFuncType(p.Type()) {
		return
	}
	i := slices.Index(fn.Params, p)
	field := pc.slotField(st.Addr)
	if i < 0 || field == nil {
		return
	}
	held := pc.slots.fields[field]
	for _, class := range slices.Sorted(maps.Keys(held)) {
		acc.addClass(i, class, held[class])
	}
}

// checkCalleeSlots forwards the records of a statically called function to this function's
// parameters, and checks the ones whose argument is a declared function.
func (pc *lockOrderContext) checkCalleeSlots(fn *ssa.Function, call ssa.CallInstruction, callee *ssa.Function, cur *recordLocks, report bool) {
	if pc.check != checkOrder {
		return
	}
	switch callee.Synthetic {
	case "", "from type information", "from type information (on demand)":
	default:
		return
	}
	obj := funcObject(callee)
	if obj == nil {
		return
	}
	var sf slotFact
	if !pc.pass.ImportObjectFact(obj, &sf) {
		return
	}
	var ff funcFact
	if pc.pass.ImportObjectFact(obj, &ff) && ff.Ignore {
		return
	}
	want := callee.Signature.Params().Len()
	if callee.Signature.Recv() != nil {
		want++
	}
	args := call.Common().Args
	if len(args) != want {
		return
	}
	onReceiver := false
	if recv, ok := receiverOf(call); ok {
		onReceiver = isReceiver(fn, recv)
	}
	for _, rec := range sf.Params {
		if rec.Index >= len(args) {
			continue
		}
		arg := unwrapConversions(args[rec.Index])
		if acc := pc.slots.acc; acc != nil {
			if p, ok := arg.(*ssa.Parameter); ok {
				if i := slices.Index(fn.Params, p); i >= 0 {
					pc.slotForward(acc, i, rec, call, cur, onReceiver)
				}
			}
		}
		if report {
			pc.slotBinding(call, callee, rec, arg, cur.held())
		}
	}
}

// slotForward adds the record of a callee's parameter to this function's parameter i, which is
// the argument.
func (pc *lockOrderContext) slotForward(acc slotRecords, i int, rec slotParam, call ssa.CallInstruction, cur *recordLocks, onReceiver bool) {
	for _, c := range rec.Classes {
		acc.addClass(i, c.Class, c.At)
	}
	if !rec.Direct {
		return
	}
	released := cur.releasedClasses()
	if onReceiver {
		released = unionClasses(released, rec.Released)
	}
	acc.markDirect(i, released, rec.At)
	at := pc.slotPosAt(call.Pos())
	for _, c := range subtractClasses(cur.held(), rec.Released) {
		acc.addClass(i, c, at)
	}
}

// boundFunction returns the declared function an argument names: the function itself, a method
// expression, or a bound method value. A literal, a variable, a field read and a call result
// name none.
func boundFunction(arg ssa.Value) *ssa.Function {
	switch t := arg.(type) {
	case *ssa.Function:
		return t
	case *ssa.MakeClosure:
		if fn, ok := t.Fn.(*ssa.Function); ok {
			return fn
		}
	}
	return nil
}

// slotBinding reports the acquisitions of the function passed as an argument that the record
// says are made while a class declared after them is held. It only reports: the binder's own
// summary is not touched.
func (pc *lockOrderContext) slotBinding(call ssa.CallInstruction, callee *ssa.Function, rec slotParam, arg ssa.Value, held []string) {
	bound := boundFunction(arg)
	bobj := funcObject(bound)
	if bobj == nil {
		return
	}
	var bf funcFact
	if pc.pass.ImportObjectFact(bobj, &bf) && bf.Ignore {
		return
	}
	var bs summaryFact
	if !pc.pass.ImportObjectFact(bobj, &bs) {
		return
	}
	pos := pc.pass.Fset.Position(call.Pos()).String()
	for _, a := range bs.Acquires {
		witness := make(map[string]slotPos)
		for _, c := range rec.Classes {
			if !slices.Contains(a.ReleasedBefore, c.Class) {
				witness[c.Class] = c.At
			}
		}
		if rec.Direct {
			for _, c := range subtractClasses(held, rec.Released) {
				if _, ok := witness[c]; !ok {
					witness[c] = rec.At
				}
			}
		}
		for _, h := range slices.Sorted(maps.Keys(witness)) {
			if h == a.Class || !pc.order.orders(a.Class, h) {
				continue
			}
			msg := fmt.Sprintf("acquiring %s (via %s, passed to %s and called at %s) while holding %s: the declared order has %s before %s",
				a.Class, displayName(bound), displayName(callee), witness[h].short(), h, a.Class, h)
			if pc.slots.seen[pos+"\x00"+msg] {
				continue
			}
			if pc.slots.seen == nil {
				pc.slots.seen = make(map[string]bool)
			}
			pc.slots.seen[pos+"\x00"+msg] = true
			pc.report("slot:"+pos+"\x00"+calleeKey(bound)+"\x00"+a.Class+"\x00"+h, call.Pos(), "%s", msg)
		}
	}
}
