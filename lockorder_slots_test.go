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

import "testing"

func TestSlotRecords(t *testing.T) {
	at := func(line int) slotPos { return slotPos{File: "a.go", Line: line, Col: 1} }

	r := slotRecords{}
	r.addClass(0, "A", at(1461))
	r.addClass(0, "A", at(999))
	r.markDirect(0, []string{"A", "B"}, at(1461))
	r.markDirect(0, []string{"B", "C"}, at(999))
	r.markDirect(0, []string{"B"}, at(1200))
	f := r.fact()
	p := f.Params[0]
	if got := p.Classes[0].At.Line; got != 999 {
		t.Errorf("class witness line = %d, want the numeric minimum 999", got)
	}
	if p.At.Line != 999 {
		t.Errorf("direct witness line = %d, want 999", p.At.Line)
	}
	if !equalClasses(p.Released, []string{"B"}) {
		t.Errorf("Released = %v, want the intersection [B] with the first site setting it", p.Released)
	}

	build := func(change func(p *slotParam)) *slotFact {
		r := slotRecords{}
		r.markDirect(0, []string{"B"}, at(5))
		r.addClass(0, "A", at(5))
		f := r.fact()
		change(&f.Params[0])
		return f
	}
	base := build(func(*slotParam) {})
	if !base.equal(build(func(*slotParam) {})) {
		t.Errorf("equal records differ")
	}
	for name, change := range map[string]func(p *slotParam){
		"direct At": func(p *slotParam) { p.At.Line++ },
		"class At":  func(p *slotParam) { p.Classes[0].At.Line++ },
		"Released":  func(p *slotParam) { p.Released = []string{"C"} },
		"Direct":    func(p *slotParam) { p.Direct = false },
	} {
		if base.equal(build(change)) {
			t.Errorf("records differing only in %s compare equal", name)
		}
	}
}
