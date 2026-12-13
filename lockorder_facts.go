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
	"slices"
	"sort"
	"strings"
)

// classFact is attached to a named type whose lock participates in the order. It is the
// only channel by which a class declaration reaches another package.
type classFact struct {
	// Class is the declared class name.
	Class string

	// Field is the name of the lock field the class applies to. It is empty when the type
	// carries a single lock, which is the common case.
	Field string
}

func (*classFact) AFact() {}

func (f *classFact) String() string {
	if f.Field == "" {
		return "lockclass:" + f.Class
	}
	return "lockclass:" + f.Class + " on " + f.Field
}

// orderFact carries the declared order out of the package that owns the taxonomy. The
// whole relation travels as one fact so that a dependent package sees a consistent
// taxonomy rather than a partially imported one.
type orderFact struct {
	Edges        []orderEdge
	Hierarchical []string
	Withheld     []string
}

func (*orderFact) AFact() {}

func (f *orderFact) String() string {
	parts := make([]string, 0, len(f.Edges))
	for _, e := range f.Edges {
		parts = append(parts, e.Before+"<"+e.After)
	}
	sort.Strings(parts)
	s := "lockorder:" + strings.Join(parts, ",")
	if len(f.Hierarchical) > 0 {
		s += " hierarchical:" + strings.Join(f.Hierarchical, ",")
	}
	if len(f.Withheld) > 0 {
		s += " withheld:" + strings.Join(f.Withheld, ",")
	}
	return s
}

// classPair is one realized "held then acquired" observation.
type classPair struct {
	Held     string
	Acquired string
}

// acquisition is one class a function may acquire, with what it had released by then.
type acquisition struct {
	// Class is the class acquired.
	Class string

	// ReleasedBefore is the set of classes the function had released, out of the locks its
	// caller held, before it acquires Class. A call site subtracts these from its own held
	// set: a callee that drops its caller's lock before taking another one is not nesting,
	// though it looks like it from the outside. That is the unlock-relock gap idiom, and
	// without this it is reported as an inversion at every call site of the gap.
	//
	// Only locks belonging to the function's own receiver are recorded, which is the shape
	// the idiom takes. A release of any other object's lock is not modelled and the summary
	// stays silent about it, so a call site keeps holding it. Sorted, like Acquires.
	ReleasedBefore []string
}

// summaryFact is the per function summary. It is what makes the analysis modular: a call
// site consults the summary of the callee rather than walking into it, so a package can be
// analyzed with only the facts of its dependencies.
type summaryFact struct {
	// Acquires is the set of classes the function may acquire, directly or through any
	// statically dispatched callee, each with what it had released by then. Sorted by
	// class, so the fact encoding is stable.
	Acquires []acquisition

	// Pairs is the set of class pairs the function itself realizes, kept for reporting and
	// for the corpus expectations.
	Pairs []classPair

	// Blocking reports whether the function may reach a blocking sink. The ordering
	// analyzer does not act on it: it is here so the blocking analyzer rides on the same
	// summary, computed by the same walk, rather than on a second one of its own.
	Blocking bool

	// BlockingReleased is what the function had released when it waits, in the sense of
	// acquisition.ReleasedBefore and intersected over every sink it may reach. It is only
	// meaningful when Blocking is set.
	BlockingReleased []string

	// BlockingNamed reports that at least one of the sinks the function may reach is a
	// NAMED one: a call on the built-in list, or a function declared with +blocking.
	//
	// A named wait is a statement about the callee that holds wherever it is called from,
	// so it crosses a package boundary. A wait inferred from a bare channel operation does
	// not: the standard library is full of channel receives that no caller can see or
	// avoid, and carrying those out of the package they occur in makes every function that
	// formats a string blocking.
	BlockingNamed bool

	// Witnesses are the paths to the function's waits, one per set of classes released on the
	// way, for a call site to choose by what it holds. Derived after the summaries settle, so
	// they take no part in merge, addBlocking or equal.
	Witnesses []witnessPath

	// ParamCalls are the methods the function calls on a value of one of its type
	// parameters, for a call site to resolve against its type arguments. Sorted by
	// Index, Method, OnReceiver and Released.
	ParamCalls []paramCall
}

// paramCall is a method call on a value whose type is a type parameter of the function.
type paramCall struct {
	// Index is the position of the type parameter in the function's own list.
	Index  int
	Method string

	// OnReceiver is whether the value called on is the function's receiver or reached from it through fields.
	OnReceiver bool

	// Released is what the function had released at the call, in the sense of
	// acquisition.ReleasedBefore.
	Released []string

	// At is the position of the call, rendered as a witness hop renders it.
	At string
}

// witnessPath is one path from a function to a wait it reaches, hop by hop.
type witnessPath struct {
	// Released is what the function had released by the time it reaches the wait, in the
	// sense of acquisition.ReleasedBefore, and the key the paths are kept by.
	Released []string

	// Named says the wait the path ends at is one this analysis can name, which is the only
	// kind a caller out of scope can be shown.
	Named bool

	Hops []string
}

func (*summaryFact) AFact() {}

// hierFact lists the acquisitions of a hierarchical class a function makes on an instance
// reached from one of its parameters, for the direction check at a call site. It is
// exported only when non-empty.
type hierFact struct {
	// Acquires is sorted and unique.
	Acquires []hierAcquire
}

// hierAcquire is one such acquisition.
type hierAcquire struct {
	Class string

	// Param is the position of the parameter, the receiver counting as 0 when there is one.
	Param int

	// Above says the instance locked is reached from the parameter through the parent
	// edge, rather than being the parameter itself.
	Above bool
}

// AFact implements analysis.Fact.AFact.
func (*hierFact) AFact() {}

// canonHierAcquires returns the acquisitions sorted and without duplicates, in a slice of
// its own.
func canonHierAcquires(in []hierAcquire) []hierAcquire {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b hierAcquire) int {
		if c := cmp.Or(cmp.Compare(a.Class, b.Class), cmp.Compare(a.Param, b.Param)); c != 0 {
			return c
		}
		switch {
		case a.Above == b.Above:
			return 0
		case b.Above:
			return -1
		}
		return 1
	})
	return slices.Compact(out)
}

func (f *summaryFact) String() string {
	acquires := make([]string, 0, len(f.Acquires))
	for _, a := range f.Acquires {
		if len(a.ReleasedBefore) > 0 {
			acquires = append(acquires, a.Class+"(releases:"+strings.Join(a.ReleasedBefore, "+")+")")
			continue
		}
		acquires = append(acquires, a.Class)
	}
	s := "acquires:" + strings.Join(acquires, ",")
	if len(f.Pairs) > 0 {
		parts := make([]string, 0, len(f.Pairs))
		for _, p := range f.Pairs {
			parts = append(parts, p.Held+">"+p.Acquired)
		}
		sort.Strings(parts)
		s += " pairs:" + strings.Join(parts, ",")
	}
	if f.Blocking {
		s += " blocking"
		if f.BlockingNamed {
			s += "(named)"
		}
		if len(f.BlockingReleased) > 0 {
			s += "(releases:" + strings.Join(f.BlockingReleased, "+") + ")"
		}
	}
	return s
}

// addAcquire adds a class to the summary, keeping the slice sorted and unique.
//
// A class already in the summary keeps the INTERSECTION of the two released sets. The
// summary describes every path through the function at once, so a class may only be
// treated as released at a call site if it was released on every path that acquires it;
// keeping the union would silence the path that still holds it.
func (f *summaryFact) addAcquire(class string, releasedBefore []string) bool {
	if class == "" {
		return false
	}
	i := sort.Search(len(f.Acquires), func(i int) bool { return f.Acquires[i].Class >= class })
	if i < len(f.Acquires) && f.Acquires[i].Class == class {
		kept := intersectClasses(f.Acquires[i].ReleasedBefore, releasedBefore)
		if equalClasses(kept, f.Acquires[i].ReleasedBefore) {
			return false
		}
		f.Acquires[i].ReleasedBefore = kept
		return true
	}
	f.Acquires = append(f.Acquires, acquisition{})
	copy(f.Acquires[i+1:], f.Acquires[i:])
	f.Acquires[i] = acquisition{Class: class, ReleasedBefore: append([]string(nil), releasedBefore...)}
	return true
}

// addPair records a realized pair, keeping the slice unique.
func (f *summaryFact) addPair(held, acquired string) bool {
	for _, p := range f.Pairs {
		if p.Held == held && p.Acquired == acquired {
			return false
		}
	}
	f.Pairs = append(f.Pairs, classPair{Held: held, Acquired: acquired})
	return true
}

// merge folds another summary into this one and reports whether anything changed, which is
// what drives the in package fixpoint.
func (f *summaryFact) merge(other *summaryFact) bool {
	changed := false
	for _, a := range other.Acquires {
		if f.addAcquire(a.Class, a.ReleasedBefore) {
			changed = true
		}
	}
	for _, p := range other.Pairs {
		if f.addPair(p.Held, p.Acquired) {
			changed = true
		}
	}
	if other.Blocking && f.addBlocking(other.BlockingReleased, other.BlockingNamed) {
		changed = true
	}
	return changed
}

// addBlocking records that the function may reach a blocking sink, keeping the
// INTERSECTION of what had been released at each of them, for the reason addAcquire keeps
// it: a sink reachable with the caller's lock still held is not excused by another sink
// that is reached after releasing it.
//
// named says the sink is one this analysis can name, which travels further than one it only
// inferred; a function that reaches both is named, since one of the waits it reaches is.
func (f *summaryFact) addBlocking(releasedBefore []string, named bool) bool {
	changed := false
	if named && !f.BlockingNamed {
		f.BlockingNamed = true
		changed = true
	}
	if !f.Blocking {
		f.Blocking = true
		f.BlockingReleased = append([]string(nil), releasedBefore...)
		return true
	}
	kept := intersectClasses(f.BlockingReleased, releasedBefore)
	if equalClasses(kept, f.BlockingReleased) {
		return changed
	}
	f.BlockingReleased = kept
	return true
}

// addParamCall records a call on a type parameter, keeping the slice sorted and unique by
// index, method, receiver bit and released set. The first position seen stays.
func (f *summaryFact) addParamCall(index int, method string, onReceiver bool, released []string, at string) bool {
	rec := paramCall{Index: index, Method: method, OnReceiver: onReceiver, Released: slices.Clone(released), At: at}
	i, found := slices.BinarySearchFunc(f.ParamCalls, rec, func(a, b paramCall) int {
		byReceiver := 0
		if a.OnReceiver != b.OnReceiver {
			byReceiver = 1
			if b.OnReceiver {
				byReceiver = -1
			}
		}
		return cmp.Or(cmp.Compare(a.Index, b.Index), cmp.Compare(a.Method, b.Method), byReceiver, slices.Compare(a.Released, b.Released))
	})
	if found {
		return false
	}
	f.ParamCalls = slices.Insert(f.ParamCalls, i, rec)
	return true
}

// equal reports whether two summaries hold the same content.
//
// The fixpoint needs this rather than a size comparison: the released sets shrink as more
// paths are seen while the class sets grow, so a round can change a summary without
// changing how much is in it.
func (f *summaryFact) equal(other *summaryFact) bool {
	if len(f.Acquires) != len(other.Acquires) || len(f.Pairs) != len(other.Pairs) || f.Blocking != other.Blocking {
		return false
	}
	if f.BlockingNamed != other.BlockingNamed {
		return false
	}
	if !slices.EqualFunc(f.ParamCalls, other.ParamCalls, func(a, b paramCall) bool {
		return a.Index == b.Index && a.Method == b.Method && a.OnReceiver == b.OnReceiver && a.At == b.At && equalClasses(a.Released, b.Released)
	}) {
		return false
	}
	if !equalClasses(f.BlockingReleased, other.BlockingReleased) {
		return false
	}
	for i, a := range f.Acquires {
		if a.Class != other.Acquires[i].Class || !equalClasses(a.ReleasedBefore, other.Acquires[i].ReleasedBefore) {
			return false
		}
	}
	for _, p := range f.Pairs {
		found := false
		for _, q := range other.Pairs {
			if p == q {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// intersectClasses returns the classes present in both sorted sets.
func intersectClasses(a, b []string) []string {
	var out []string
	for _, c := range a {
		i := sort.SearchStrings(b, c)
		if i < len(b) && b[i] == c {
			out = append(out, c)
		}
	}
	return out
}

// unionClasses returns a sorted set holding the classes of both sets.
func unionClasses(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	out := append(append([]string(nil), a...), b...)
	sort.Strings(out)
	return slices.Compact(out)
}

// subtractClasses returns the classes of a that are not in the sorted set b.
func subtractClasses(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	out := make([]string, 0, len(a))
	for _, c := range a {
		i := sort.SearchStrings(b, c)
		if i < len(b) && b[i] == c {
			continue
		}
		out = append(out, c)
	}
	return out
}

// equalClasses reports whether two sorted sets hold the same classes.
func equalClasses(a, b []string) bool {
	return slices.Equal(a, b)
}

// funcFact records the function level annotations of the analyses built on this summary.
// They travel in one fact because they hang off the same object and are read by the same
// walk; which of them applies is decided by the analyzer that is reporting.
type funcFact struct {
	// Ignore suppresses ordering reports inside the function and at its call sites.
	Ignore bool

	// Blocking declares the function to be a blocking sink.
	Blocking bool

	// BlockingIgnore suppresses blocking reports inside the function, and its waits count
	// for no caller at any depth, except a wait declared with Blocking.
	BlockingIgnore bool
}

func (*funcFact) AFact() {}

func (f *funcFact) String() string {
	var parts []string
	if f.Ignore {
		parts = append(parts, "lockorderignore")
	}
	if f.Blocking {
		parts = append(parts, "blocking")
	}
	if f.BlockingIgnore {
		parts = append(parts, "lockblockingignore")
	}
	return strings.Join(parts, ",")
}

// String is used by the tests to compare a computed summary against an expectation.
func (p classPair) String() string { return fmt.Sprintf("%s>%s", p.Held, p.Acquired) }
