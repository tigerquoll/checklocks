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

package fresh

import "sync"

type mvObj struct {
	mu sync.Mutex
	// +checklocks:mu
	n int
}

var mvPublished = &mvObj{}

var mvSink func(*mvObj)

type mvTaker struct{ k int }

// +checklocksfresh:p
func (t *mvTaker) take(p *mvObj) { p.n = 1 }

// +checklocksfresh:b
func (t *mvTaker) take2(a, b *mvObj) { b.n = 1; _ = a }

type mvFn func(mvFn)

// +checklocksfresh:fn
func (t *mvTaker) takeSelf(fn mvFn) { _ = fn }

type mvGen[T any] struct{ v T }

// +checklocksfresh:p
func (g *mvGen[T]) take(p *mvObj) { p.n = 1 }

func mvLocalFresh(t *mvTaker) {
	f := t.take
	f(&mvObj{})
}

func mvLocalPublished(t *mvTaker) {
	f := t.take
	f(mvPublished) // +checklocksfail=requires an unpublished object
}

func mvGoFresh(t *mvTaker) {
	f := t.take
	go f(&mvObj{})
}

func mvGoPublished(t *mvTaker) {
	f := t.take
	go f(mvPublished) // +checklocksfail=requires an unpublished object
}

func mvGoThenPublish(t *mvTaker) {
	p := &mvObj{}
	f := t.take
	go f(p) // +checklocksfail=requires an unpublished object
	mvPublished = p
}

func mvDeferFresh(t *mvTaker) {
	f := t.take
	defer f(&mvObj{})
}

func mvDeferPublishedAfter(t *mvTaker) {
	p := &mvObj{}
	f := t.take
	defer f(p) // +checklocksfail=requires an unpublished object
	mvPublished = p
}

func mvPublishedAfterCall(t *mvTaker) {
	p := &mvObj{}
	f := t.take
	f(p)
	mvPublished = p
}

func mvTwice(t *mvTaker) {
	f := t.take
	f(&mvObj{})
	f(mvPublished) // +checklocksfail=requires an unpublished object
}

func mvSwapped(t *mvTaker) {
	f := t.take2
	f(mvPublished, &mvObj{})
	f(&mvObj{}, mvPublished) // +checklocksfail=take2 requires an unpublished object for parameter 2
}

func mvGeneric(g *mvGen[int]) {
	f := g.take
	f(&mvObj{})
	f(mvPublished) // +checklocksfail=requires an unpublished object
}

func mvApply(fn func(*mvObj)) { fn(mvPublished) }

func mvPassed(t *mvTaker) {
	mvApply(t.take) // +checklocksfail=called where its arguments cannot be seen
}

func mvStored(t *mvTaker) {
	f := t.take // +checklocksfail=called where its arguments cannot be seen
	f(&mvObj{})
	mvSink = f
}

func mvSelfArg(t *mvTaker) {
	f := t.takeSelf // +checklocksfail=called where its arguments cannot be seen
	f(f)            // +checklocksfail=requires an unpublished object
}

func mvForced(t *mvTaker) {
	f := t.take
	f(mvPublished) // +checklocksforce
}

func mvStoredForced(t *mvTaker) {
	mvSink = t.take // +checklocksforce
}

// +checklocksignore
func mvIgnored(t *mvTaker) {
	mvSink = t.take
}

// +checklocksignore
func mvCallerIgnored(t *mvTaker) {
	f := t.take
	f(mvPublished)
}

// +checklocksfresh:o
func (o *mvObj) self(k int) { o.n = k }

// The receiver a method value binds is captured, which this analysis counts as publishing
// it; a direct call (&mvObj{}).self(1) is silent. A Limit.
func mvReceiverFresh() {
	f := (&mvObj{}).self
	f(1) // +checklocksfail=self requires an unpublished object for parameter 0
}
