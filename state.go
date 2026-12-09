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
	"cmp"
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/tools/go/ssa"
)

// lockInfo describes a held lock.
type lockInfo struct {
	exclusive bool
	object    types.Object

	// assumed marks a lock held by assertion rather than by acquisition: a force
	// or an ignore inserted it, so a return does not count it as left held.
	assumed bool

	// derefs marks a lock whose acquisition evaluated a step off the path's root, so the root was not nil.
	derefs bool

	// tryCall is the call to a function whose acquire holds only on success that took this lock,
	// set until the edges of the If testing its result; see trywrap.go.
	tryCall *ssa.Call

	// path is the lock's name; its key is the key the lock is held under.
	path lockPath
}

// lockState tracks the locking state and aliases.
type lockState struct {
	// lockedMutexes is used to track which mutexes in a given struct are
	// currently locked. Note that most of the heavy lifting is done by
	// valueAndObject below, which maps to specific structure fields, etc.
	//
	// The value indicates whether this is an exclusive lock.
	lockedMutexes map[pathKey]lockInfo

	// aliases maps a path to the canonical path it was redirected to.
	aliases map[pathKey]lockPath

	// stored stores values that have been stored in memory, and the values
	// bound to FreeVars.
	stored map[ssa.Value]ssa.Value

	// bound maps a Parameter to the argument it was invoked with.
	bound map[ssa.Value]ssa.Value

	// used is a temporary map, used only for valueAndObject. It prevents
	// multiple use of the same memory location.
	used map[ssa.Value]struct{}

	// cut marks a free variable whose resolution came back to it. Like used, it is
	// temporary, and it is made on first use.
	cut map[ssa.Value]struct{}

	// substitutions overrides the resolution of a value. It is used for
	// the result of a call to a function that returns a package-level
	// variable, which resolves to that variable. See accessor.go.
	substitutions map[ssa.Value]substitution

	// consts names the constants reached by the functions analyzed so far.
	// It is read-only here and shared by every fork; see nameConstants.
	consts map[*ssa.Const]string

	// deferStack is the defers that have been pushed.
	deferStack

	// marker holds the lock dropped at a loop's back edge, with the regions of its path's
	// values and the path for reports: a later release of it that is not held may have
	// meant it. It is copied on write like the held map.
	marker map[pathKey]markedLock

	// markerTop means more than markerBound locks were dropped and marker names none;
	// topRegions are the regions their paths' values were defined in.
	markerTop  bool
	topRegions regionSet

	// oracle is the parity build's check of the walk's stored reads.
	oracle oracleRef

	// refs indicates the number of references on this structure. If it's
	// greater than one, we will do copy-on-write.
	refs *int32
}

// newLockState makes a new lockState.
func newLockState() *lockState {
	refs := int32(1) // Not shared.
	return &lockState{
		lockedMutexes: make(map[pathKey]lockInfo),
		aliases:       make(map[pathKey]lockPath),
		used:          make(map[ssa.Value]struct{}),
		stored:        make(map[ssa.Value]ssa.Value),
		bound:         make(map[ssa.Value]ssa.Value),
		substitutions: make(map[ssa.Value]substitution),
		refs:          &refs,
	}
}

// fork forks the locking state. When a lockState is forked, any modifications
// will cause maps to be copied.
func (l *lockState) fork() *lockState {
	if l == nil {
		return newLockState()
	}
	atomic.AddInt32(l.refs, 1)
	return &lockState{
		lockedMutexes: l.lockedMutexes,
		aliases:       l.aliases,
		used:          make(map[ssa.Value]struct{}),
		stored:        l.stored,
		bound:         l.bound,
		substitutions: l.substitutions,
		consts:        l.consts,
		deferStack:    l.deferStack,
		marker:        l.marker,
		markerTop:     l.markerTop,
		topRegions:    l.topRegions,
		oracle:        l.oracle,
		refs:          l.refs,
	}
}

// modify indicates that this state will be modified.
func (l *lockState) modify() {
	if atomic.LoadInt32(l.refs) > 1 {
		// Copy the lockedMutexes.
		l.lockedMutexes = maps.Clone(l.lockedMutexes)

		// Copy the aliases.
		l.aliases = maps.Clone(l.aliases)

		// Copy the stored values.
		l.stored = maps.Clone(l.stored)

		// Copy the parameter bindings.
		l.bound = maps.Clone(l.bound)

		// Copy the substitutions.
		l.substitutions = maps.Clone(l.substitutions)

		// Reset the used values.
		clear(l.used)

		// Copy the dropped locks.
		l.marker = maps.Clone(l.marker)

		// Drop our reference.
		atomic.AddInt32(l.refs, -1)
		newRefs := int32(1) // Not shared.
		l.refs = &newRefs
	}
}

// isHeld indicates whether the field is held is not.
//
// Precondition: rv must be valid.
func (l *lockState) isHeld(rv resolvedValue, exclusiveRequired bool) (lockPath, bool) {
	if !rv.valid() {
		panic("invalid resolvedValue passed to isHeld")
	}
	path, _ := rv.valueAndObject(l)
	path = l.aliasPath(path)
	info, ok := l.lockedMutexes[path.Key()]
	if !ok {
		return path, false
	}
	// Accept a weaker lock if exclusiveRequired is false.
	if exclusiveRequired && !info.exclusive {
		return path, false
	}
	return path, true
}

// lockField locks the given field.
//
// If false is returned, the field was already locked.
//
// Precondition: rv must be valid.
func (l *lockState) lockField(rv resolvedValue, exclusive bool) (lockPath, bool) {
	if !rv.valid() {
		panic("invalid resolvedValue passed to isHeld")
	}
	path, obj := rv.valueAndObject(l)
	path = l.aliasPath(path)
	key := path.Key()
	if _, ok := l.lockedMutexes[key]; ok {
		return path, false
	}
	l.modify()
	info := lockInfo{
		exclusive: exclusive,
		object:    obj,
		path:      path,
	}
	parityCheckEntry(key, info)
	l.lockedMutexes[key] = info
	return path, true
}

// unlockField unlocks the given field.
//
// If false is returned, the field was not locked.
//
// Precondition: rv must be valid.
func (l *lockState) unlockField(rv resolvedValue, exclusive bool) (lockPath, bool) {
	if !rv.valid() {
		panic("invalid resolvedValue passed to isHeld")
	}
	path, _ := rv.valueAndObject(l)
	path = l.aliasPath(path)
	key := path.Key()
	info, ok := l.lockedMutexes[key]
	if !ok {
		return path, false
	}
	if info.exclusive != exclusive {
		return path, false
	}
	l.modify()
	delete(l.lockedMutexes, key)
	return path, true
}

// downgradeField downgrades the given field.
//
// If false was returned, the field was not downgraded.
//
// Precondition: rv must be valid.
func (l *lockState) downgradeField(rv resolvedValue) (lockPath, bool) {
	if !rv.valid() {
		panic("invalid resolvedValue passed to isHeld")
	}
	path, _ := rv.valueAndObject(l)
	path = l.aliasPath(path)
	key := path.Key()
	info, ok := l.lockedMutexes[key]
	if !ok {
		return path, false
	}
	if !info.exclusive {
		return path, false
	}
	l.modify()
	info.exclusive = false
	parityCheckEntry(key, info)
	l.lockedMutexes[key] = info // Downgraded.
	return path, true
}

// setAssumed marks a held lock as assumed or as acquired. The map is shared with the
// solver's pairs and with sibling branches, so the write copies it first.
func (l *lockState) setAssumed(path lockPath, assumed bool) {
	key := path.Key()
	info, ok := l.lockedMutexes[key]
	if !ok || info.assumed == assumed {
		return
	}
	l.modify()
	info.assumed = assumed
	parityCheckEntry(key, info)
	l.lockedMutexes[key] = info
}

// setDerefs records whether a held lock was acquired through a step off its root.
func (l *lockState) setDerefs(path lockPath, derefs bool) {
	key := path.Key()
	info, ok := l.lockedMutexes[key]
	if !ok || info.derefs == derefs {
		return
	}
	l.modify()
	info.derefs = derefs
	parityCheckEntry(key, info)
	l.lockedMutexes[key] = info
}

// reachedThrough reports whether v is a field address or load chain of at least one step down from
// root, a Phi or a parameter, so evaluating v panics on a nil root.
func reachedThrough(v, root ssa.Value) bool {
	switch root.(type) {
	case *ssa.Phi, *ssa.Parameter:
	default:
		return false
	}
	steps := 0
	for {
		switch x := v.(type) {
		case *ssa.FieldAddr:
			v = x.X
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
			v = x.X
		default:
			return steps > 0 && v == root
		}
		steps++
	}
}

// store records an alias.
func (l *lockState) store(addr ssa.Value, v ssa.Value) {
	l.modify()
	l.stored[addr] = v
}

// bind records the argument a parameter was invoked with.
func (l *lockState) bind(p *ssa.Parameter, v ssa.Value) {
	l.modify()
	l.bound[p] = v
}

// substitution is a resolution override for a single value.
type substitution struct {
	path lockPath
	obj  types.Object
}

// substitute records that v resolves to the given path and object.
func (l *lockState) substitute(v ssa.Value, path lockPath, obj types.Object) {
	l.modify()
	l.substitutions[v] = substitution{path: path, obj: obj}
}

func (l *lockState) addAlias(left, right resolvedValue) {
	leftPath, _ := left.valueAndObject(l)
	rightPath, _ := right.valueAndObject(l)
	leftRoot := l.aliasPath(leftPath)
	rightRoot := l.aliasPath(rightPath)
	leftKey, rightKey := leftRoot.Key(), rightRoot.Key()
	if leftKey == rightKey {
		return
	}
	l.modify()
	l.aliases[leftKey] = rightRoot
	if leftInfo, ok := l.lockedMutexes[leftKey]; ok {
		if rightInfo, ok := l.lockedMutexes[rightKey]; ok {
			switch {
			case leftInfo.assumed && !rightInfo.assumed:
				leftInfo = rightInfo
			case leftInfo.assumed == rightInfo.assumed:
				leftInfo.exclusive = leftInfo.exclusive || rightInfo.exclusive
				leftInfo.derefs = leftInfo.derefs && rightInfo.derefs
			}
		}
		leftInfo.path = rightRoot
		parityCheckEntry(rightKey, leftInfo)
		l.lockedMutexes[rightKey] = leftInfo
		delete(l.lockedMutexes, leftKey)
	}
}

// aliasPath follows the alias chain from p to the canonical path.
func (l *lockState) aliasPath(p lockPath) lockPath {
	for {
		target, ok := l.aliases[p.Key()]
		if !ok {
			return p
		}
		p = target
	}
}

// isSubset indicates other holds all the locks held by l.
func (l *lockState) isSubset(other *lockState) bool {
	for k, info := range l.lockedMutexes {
		otherInfo, otherOk := other.lockedMutexes[k]
		if !otherOk {
			return false
		}
		// Accept weaker locks as a subset.
		if info.exclusive && !otherInfo.exclusive {
			return false
		}
		// An assumed lock and an acquired one part ways at the return, so a block
		// reached with one is not covered by a walk that reached it with the other.
		if info.assumed != otherInfo.assumed {
			return false
		}
	}
	return true
}

// count indicates the number of locks held.
func (l *lockState) count() int {
	return len(l.lockedMutexes)
}

// countOnReturn counts the locks a return leaves held. An assumed lock was never
// acquired, and a lock in entry arrived with the caller of an inline body, so
// neither is this return's to release.
func (l *lockState) countOnReturn(entry map[pathKey]bool) int {
	n := 0
	for k, info := range l.lockedMutexes {
		if info.assumed {
			continue
		}
		// A lock whose mode the body changed is not the one it was entered with.
		if exclusive, ok := entry[k]; ok && exclusive == info.exclusive {
			continue
		}
		n++
	}
	return n
}

// foldExit continues l after a call that ended in exit: an assumed lock stays, another keeps exit's entry if exit holds it, and every other lock goes.
func (l *lockState) foldExit(exit *lockState) {
	l.modify()
	held := make(map[pathKey]lockInfo, len(l.lockedMutexes))
	for key, info := range l.lockedMutexes {
		e, ok := exit.lockedMutexes[key]
		switch {
		case info.assumed:
			held[key] = info
		case ok:
			held[key] = e
		}
	}
	l.lockedMutexes = held
}

// isCompatible returns true if the states are compatible.
func (l *lockState) isCompatible(other *lockState) bool {
	return l.isSubset(other) && other.isSubset(l)
}

// elemType is a type that implements the Elem function.
type elemType interface {
	Elem() types.Type
}

// valueAndObject returns a path for a given value, along with a source level
// object (if available and relevant).
//
// This decomposes the value into the simplest possible representation in terms
// of parameters, free variables and globals. During resolution, stored values
// may be transferred, as well as bound free variables and parameters.
//
// Nil may not be passed here.
func (l *lockState) valueAndObject(v ssa.Value) (lockPath, types.Object) {
	// An overridden value resolves to whatever it was substituted with,
	// regardless of its shape. See accessor.go.
	if s, ok := l.substitutions[v]; ok {
		return s.path, s.obj
	}
	switch x := v.(type) {
	case *ssa.Parameter:
		// Was this provided as a parameter for a local anonymous
		// function invocation?
		v, ok := l.bound[x]
		if ok {
			return l.valueAndObject(v)
		}
		return newLockPath(pathRootParam, x, x.Object(), x.Name()), x.Object()
	case *ssa.Global:
		return newLockPath(pathRootGlobal, x, x.Object(), x.Name()), x.Object()
	case *ssa.FreeVar:
		if alloc, ok := l.boundAddr(x); ok {
			return l.valueAndObject(alloc)
		}
		// A resolution that comes back to x while resolving what x holds marks x, and x is
		// then named by that value.
		if _, ok := l.used[x]; ok {
			l.markCut(x)
			return newLockPath(pathRootFreeVar, x, nil, x.Name()), nil
		}
		l.used[x] = struct{}{}
		defer func() {
			delete(l.used, x)
			delete(l.cut, x)
		}()
		// Attempt to resolve this, in case we are being invoked in a
		// scope where all the variables are bound.
		l.oracle.read(x)
		v, ok := l.stored[x]
		if ok {
			// The FreeVar is typically bound to a location, so we
			// check what's been stored there. Note that the second
			// may map to the same FreeVar, which we can check.
			l.oracle.read(v)
			stored, ok := l.stored[v]
			if ok {
				// x is named by what its binding holds, unless that comes back to x. Then,
				// after a store through x in this literal, v is x's value.
				p, obj := l.valueAndObject(stored)
				if _, cut := l.cut[x]; !cut {
					return p, obj
				}
				delete(l.cut, x)
				if v != nil && !types.Identical(v.Type(), x.Type()) {
					return l.heldBy(x, v)
				}
				return newLockPath(pathRootValue, stored, nil, l.valueToken(stored)), nil
			}
		}
		// A closure nested in another captures the enclosing closure's own
		// free variable: both name one variable.
		if fv, ok := v.(*ssa.FreeVar); ok && fv.Parent() == x.Parent().Parent() {
			return l.valueAndObject(fv)
		}
		// FreeVar does not have a corresponding source-level object
		// that we can return here.
		return newLockPath(pathRootFreeVar, x, nil, x.Name()), nil
	case *ssa.Convert:
		// Just disregard conversion.
		return l.valueAndObject(x.X)
	case *ssa.ChangeType:
		// Ditto, disregard.
		return l.valueAndObject(x.X)
	case *ssa.UnOp:
		if x.Op != token.MUL {
			break
		}
		// Is this loading a free variable? If yes, then this can be
		// resolved in the original isAlias function.
		if fv, ok := x.X.(*ssa.FreeVar); ok {
			if alloc, ok := l.boundAddr(fv); ok {
				s, obj := l.valueAndObject(alloc)
				return s.extend(lockStep{kind: stepDeref}), obj
			}
			return l.valueAndObject(fv)
		}
		// Should be try to resolve via a memory address? This needs to
		// be done since a memory location can hold its own value.
		if _, ok := l.used[x.X]; !ok {
			// Check if we know what the accessed location holds.
			// This is used to disambiguate memory locations.
			l.oracle.read(x.X)
			v, ok := l.stored[x.X]
			if ok {
				l.used[x.X] = struct{}{}
				defer func() { delete(l.used, x.X) }()
				return l.valueAndObject(v)
			}
		}
		// x.X.Type is pointer. We must construct this type
		// dynamically, since the ssa.Value could be synthetic.
		s, obj := l.valueAndObject(x.X)
		return s.extend(lockStep{kind: stepDeref}), obj
	case *ssa.Field:
		structType, ok := resolveStruct(x.X.Type())
		if !ok {
			// This should not happen.
			panic(fmt.Sprintf("structType not available for struct: %#v", x.X))
		}
		fieldObj := structType.Field(x.Field)
		s, _ := l.valueAndObject(x.X)
		return s.extend(lockStep{kind: stepField, field: fieldObj, n: x.Field}), fieldObj
	case *ssa.FieldAddr:
		structType, ok := resolveStruct(x.X.Type())
		if !ok {
			// This should not happen.
			panic(fmt.Sprintf("structType not available for struct: %#v", x.X))
		}
		fieldObj := structType.Field(x.Field)
		s, _ := l.valueAndObject(x.X)
		return s.extend(lockStep{kind: stepFieldAddr, field: fieldObj, n: x.Field}), fieldObj
	case *ssa.Index:
		s, _ := l.valueAndObject(x.X)
		i, _ := l.valueAndObject(x.Index)
		return s.extend(lockStep{kind: stepIndex, index: i}), nil
	case *ssa.IndexAddr:
		s, _ := l.valueAndObject(x.X)
		i, _ := l.valueAndObject(x.Index)
		return s.extend(lockStep{kind: stepIndexAddr, index: i}), nil
	case *ssa.Lookup:
		s, _ := l.valueAndObject(x.X)
		i, _ := l.valueAndObject(x.Index)
		return s.extend(lockStep{kind: stepLookup, index: i}), nil
	case *ssa.Extract:
		s, _ := l.valueAndObject(x.Tuple)
		return s.extend(lockStep{kind: stepConstIndex, n: x.Index}), nil
	}

	// Any other value (an alloc, a return value, ...) is named by its place in the
	// ssa graph, which is unique and the same in every run.
	return newLockPath(pathRootValue, v, nil, l.valueToken(v)), nil
}

// markCut records that the resolution of x came back to x.
func (l *lockState) markCut(x ssa.Value) {
	if l.cut == nil {
		l.cut = make(map[ssa.Value]struct{})
	}
	l.cut[x] = struct{}{}
}

// heldBy resolves h, the value x holds. If that came back to x, x is named by h itself.
func (l *lockState) heldBy(x, h ssa.Value) (lockPath, types.Object) {
	p, obj := l.valueAndObject(h)
	if _, ok := l.cut[x]; ok {
		return newLockPath(pathRootValue, h, nil, l.valueToken(h)), nil
	}
	return p, obj
}

// valueToken names a value that decomposes no further.
//
// The name is the identity of a lock rooted at the value, so it must be distinct for
// distinct values, and it is printed in diagnostics, so it must not vary between runs.
func (l *lockState) valueToken(v ssa.Value) string {
	if c, ok := v.(*ssa.Const); ok {
		if token, ok := l.consts[c]; ok {
			return token
		}
		// A constant no analyzed function reached is named by its value, which can
		// merge two of them; nameConstants covers every function that is walked.
		return fmt.Sprintf("{%T:%s}", v, c.String())
	}
	if inst, ok := v.(ssa.Instruction); ok && inst.Block() == nil {
		// Parent panics on an instruction outside a block, which a built function
		// has none of; the position is all there is to name such a value by.
		return fmt.Sprintf("{%T:%d}", v, int(v.Pos()))
	}
	if fn := v.Parent(); fn != nil {
		// A register is unique only within its function: without the function, a
		// closure's t2 would be the same lock as its caller's t2.
		return fmt.Sprintf("{%T:%s:%s}", v, relFuncName(fn), v.Name())
	}
	// A top-level function or a builtin belongs to no function, and its own name is
	// already unique.
	return fmt.Sprintf("{%T:%s}", v, v.String())
}

// nameConstants names fn's constants by order of first use, the same in every run. A lifted
// local's constant serves all its uses, so naming by site would split one lock. Names a caller
// recorded are kept: a constant passed into a closure is one constant.
func (l *lockState) nameConstants(fn *ssa.Function) {
	var (
		stackLocal [16]*ssa.Value
		named      map[*ssa.Const]string
	)
	for _, block := range fn.Blocks {
		for _, inst := range block.Instrs {
			for _, v := range inst.Operands(stackLocal[:0]) {
				if v == nil {
					continue
				}
				c, ok := (*v).(*ssa.Const)
				if !ok {
					continue
				}
				if _, ok := l.consts[c]; ok {
					continue
				}
				if _, ok := named[c]; ok {
					continue
				}
				if named == nil {
					named = make(map[*ssa.Const]string)
				}
				named[c] = fmt.Sprintf("{%T:%s:k%d}", c, relFuncName(fn), len(named))
			}
		}
	}
	if named == nil {
		return
	}
	// The table is shared with every state forked from this one, so it is replaced
	// rather than written to.
	consts := make(map[*ssa.Const]string, len(l.consts)+len(named))
	maps.Copy(consts, l.consts)
	maps.Copy(consts, named)
	l.consts = consts
}

// relFuncName names a function relative to its own package, which keeps the package path
// out of the name without dropping the receiver or the enclosing function.
func relFuncName(fn *ssa.Function) string {
	if fn.Pkg != nil {
		return fn.RelString(fn.Pkg.Pkg)
	}
	return fn.String()
}

// String returns the full lock state.
func (l *lockState) String() string {
	if l.count() == 0 {
		return "no locks held"
	}
	keys := make([]string, 0, len(l.lockedMutexes))
	for _, info := range l.lockedMutexes {
		// Include the exclusive status of each lock.
		keys = append(keys, fmt.Sprintf("%s %s", info.path.String(), exclusiveStr(info.exclusive)))
	}
	slices.Sort(keys) // The map order is not an order; the text must be one.
	return strings.Join(keys, ",")
}

// identitySummary renders the identity and mode of each kept lock, as text two states
// share only when they hold the same locks in the same modes.
func (l *lockState) identitySummary(keep func(lockInfo) bool) string {
	var parts []string
	for _, info := range l.lockedMutexes {
		if keep(info) {
			parts = append(parts, fmt.Sprintf("%q %t", string(info.path.Key()), info.exclusive))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// acquiredString renders the locks a return state is compared by, in String()'s format,
// and returns the identity summary of the same locks. An assumed lock is left out unless
// an inline body's entry held it in the same mode.
func (l *lockState) acquiredString(entry map[pathKey]bool) (string, string) {
	keep := func(info lockInfo) bool {
		exclusive, ok := entry[info.path.Key()]
		return !info.assumed || ok && exclusive == info.exclusive
	}
	held := make(map[pathKey]lockInfo, len(l.lockedMutexes))
	for k, info := range l.lockedMutexes {
		if keep(info) {
			held[k] = info
		}
	}
	return (&lockState{lockedMutexes: held}).String(), l.identitySummary(keep)
}

// pushDefer pushes d. A no-op adds the entry (d, no after) if absent; a relevant defer, new or again,
// joins the after of each no-op entry lacking it.
func (l *lockState) pushDefer(d *ssa.Defer, relevant bool) {
	l.deferStack = l.deferStack.push(d, relevant)
}

// pathHasValue reports whether p's root, or the root of an index it passes through, is a
// value defined in a block that in accepts.
func pathHasValue(p lockPath, in func(*ssa.BasicBlock) bool) bool {
	if inst, ok := p.root.value.(ssa.Instruction); ok && p.root.kind == pathRootValue && inst.Block() != nil && in(inst.Block()) {
		return true
	}
	return slices.ContainsFunc(p.steps, func(s lockStep) bool { return pathHasValue(s.index, in) })
}

// pathDies reports whether p names a value defined in body, which the next iteration redefines.
func pathDies(p lockPath, body map[*ssa.BasicBlock]bool) bool {
	return pathHasValue(p, func(b *ssa.BasicBlock) bool { return body[b] })
}

// markerBound is the number of dropped locks a marker names before it becomes top.
const markerBound = 1

// markedLock is a marker entry: the regions of the dropped path's values, and the path for reports.
// Only the regions are identity.
type markedLock struct {
	regions regionSet
	path    lockPath
}

// droppedKey is a dropped lock's key, the regions of its path's values, and the path for reports.
type droppedKey struct {
	key     pathKey
	regions regionSet
	path    lockPath
}

// regionsOf returns the regions of the values p is built from that are defined on a cycle of their function.
func (pc *passContext) regionsOf(p lockPath) regionSet {
	var rs regionSet
	// The predicate never accepts, so pathHasValue visits every value-rooted part.
	pathHasValue(p, func(b *ssa.BasicBlock) bool {
		if r, ok := pc.cfgOf(b.Parent()).region[b]; ok {
			rs = rs.with(r)
		}
		return false
	})
	return rs
}

// dropDead removes the held locks whose paths die. Dropping one that was acquired adds it to the
// marker. It returns the size of the marker that went to top, or 0 if it did not.
func (l *lockState) dropDead(dies func(lockPath) bool, regionsOf func(lockPath) regionSet) int {
	var dead []pathKey
	for k, info := range l.lockedMutexes {
		if dies(info.path) {
			dead = append(dead, k)
		}
	}
	if len(dead) == 0 {
		return 0
	}
	l.modify()
	var dropped []droppedKey
	for _, k := range dead {
		if info := l.lockedMutexes[k]; !info.assumed {
			dropped = append(dropped, droppedKey{k, regionsOf(info.path), info.path})
		}
		delete(l.lockedMutexes, k)
	}
	return l.markDropped(dropped)
}

// markDropped adds keys to the marker, which becomes top past markerBound keys. Top absorbs
// further keys but takes their regions. It returns the size that tipped it, or 0. The caller
// has made the state writable.
func (l *lockState) markDropped(keys []droppedKey) int {
	if l.markerTop {
		for _, d := range keys {
			l.topRegions = l.topRegions.union(d.regions)
		}
		return 0
	}
	if l.marker == nil && len(keys) > 0 {
		l.marker = make(map[pathKey]markedLock)
	}
	for _, d := range keys {
		old, seen := l.marker[d.key]
		if seen {
			parityCheckMarked(d.key, old.path, d.path)
		}
		l.marker[d.key] = markedLock{old.regions.union(d.regions), d.path}
	}
	if n := len(l.marker); markerBoundOn && n > markerBound {
		var top regionSet
		for _, m := range l.marker {
			top = top.union(m.regions)
		}
		l.marker, l.markerTop, l.topRegions = nil, true, top
		return n
	}
	return 0
}

// markerSet reports whether a lock was dropped.
func (l *lockState) markerSet() bool {
	return l.markerTop || len(l.marker) > 0
}

// lostClause words, for a report at pos, the locks l lost track of and the loops that lost them.
// It is empty when every dropped lock is held again.
func (pc *passContext) lostClause(l *lockState, pos token.Pos) string {
	var paths []string
	rs := l.topRegions
	if !l.markerTop {
		rs = nil
		for k, m := range l.marker {
			if _, held := l.lockedMutexes[k]; !held {
				paths = append(paths, m.path.String())
				rs = rs.union(m.regions)
			}
		}
		if len(paths) == 0 {
			return ""
		}
		slices.Sort(paths)
	}
	in := pc.loopsPhrase(rs, pc.pass.Fset.Position(pos).Filename)
	if l.markerTop {
		return "; lost track of other locks in an earlier pass of " + in
	}
	return "; lost track in an earlier pass of " + in + ": " + strings.Join(paths, ", ")
}

// maxClauseLoops is the number of loops a clause names before it counts the rest.
const maxClauseLoops = 3

// loopsPhrase says where the loops of the regions are, by the smallest line of a non-phi instruction
// in their blocks, preferring the header's file: "line N" in file, else "base.go:N".
func (pc *passContext) loopsPhrase(rs regionSet, file string) string {
	type at struct {
		line int
		name string
	}
	var found []at
	for r := range rs {
		body := map[*ssa.BasicBlock]bool{r.block: true}
		if r.loop {
			for _, p := range r.block.Preds {
				if r.block.Dominates(p) {
					maps.Copy(body, loopBody(r.block, p))
				}
			}
		}
		// Prefer the header's file, then the smallest line, then the file name, so ties under line directives do not depend on map order.
		var hdr string
		for _, inst := range r.block.Instrs {
			if inst.Pos().IsValid() {
				hdr = pc.pass.Fset.Position(inst.Pos()).Filename
				break
			}
		}
		rank := func(p token.Position) int {
			if p.Filename == hdr {
				return 0
			}
			return 1
		}
		var best token.Position
		for b := range body {
			for _, inst := range b.Instrs {
				if _, phi := inst.(*ssa.Phi); phi || !inst.Pos().IsValid() {
					continue
				}
				p := pc.pass.Fset.Position(inst.Pos())
				if best.Line == 0 || cmp.Or(cmp.Compare(rank(p), rank(best)), cmp.Compare(p.Line, best.Line), strings.Compare(p.Filename, best.Filename)) < 0 {
					best = p
				}
			}
		}
		if best.Line != 0 {
			name := strconv.Itoa(best.Line)
			if best.Filename != file {
				name = fmt.Sprintf("%s:%d", filepath.Base(best.Filename), best.Line)
			}
			found = append(found, at{best.Line, name})
		}
	}
	slices.SortFunc(found, func(a, b at) int { return cmp.Or(cmp.Compare(a.line, b.line), strings.Compare(a.name, b.name)) })
	found = slices.CompactFunc(found, func(a, b at) bool { return a == b })
	names := make([]string, len(found))
	for i, f := range found {
		names[i] = f.name
	}
	switch {
	case len(names) == 0:
		return "a loop"
	case len(names) == 1 && !strings.Contains(names[0], ":"):
		return "the loop containing line " + names[0]
	case len(names) == 1:
		return "the loop containing " + names[0]
	case len(names) > maxClauseLoops:
		names = append(names[:maxClauseLoops], fmt.Sprintf("and %d more", len(names)-maxClauseLoops))
	}
	return "the loops containing lines " + strings.Join(names, ", ")
}

// answerKind is what a lock state says about one lock.
type answerKind uint8

const (
	ansNotHeld answerKind = iota
	ansHeld
	ansUnknown
)

// lockAnswer is the answer of query; exclusive and assumed are set only when held.
type lockAnswer struct {
	kind               answerKind
	exclusive, assumed bool
}

// query says whether l holds p. It is unknown when a back edge dropped p's lock: the marker names p, or is
// top and p has a value defined in a region that defines a dropped lock's value.
func (pc *passContext) query(l *lockState, p lockPath) lockAnswer {
	key := p.Key()
	if info, ok := l.lockedMutexes[key]; ok {
		return lockAnswer{kind: ansHeld, exclusive: info.exclusive, assumed: info.assumed}
	}
	_, named := l.marker[key]
	if named || l.markerTop && pathHasValue(p, func(b *ssa.BasicBlock) bool {
		r, ok := pc.cfgOf(b.Parent()).region[b]
		_, in := l.topRegions[r]
		return ok && in
	}) {
		return lockAnswer{kind: ansUnknown}
	}
	return lockAnswer{}
}

// silencesRelease reports whether a release of p that is not held goes unreported: query says unknown.
// A deferred release has a wider rule: any value-rooted path counts once something was dropped.
func (pc *passContext) silencesRelease(l *lockState, p lockPath, deferred bool, at token.Pos) bool {
	var silenced bool
	if deferred {
		_, held := l.lockedMutexes[p.Key()]
		silenced = !held && l.markerSet() && pathHasValue(p, func(*ssa.BasicBlock) bool { return true })
	} else {
		silenced = pc.query(l, p).kind == ansUnknown
	}
	if silenced && l.markerTop {
		pc.statTopSilenced(at, p)
	}
	return silenced
}
