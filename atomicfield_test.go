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
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// atomicRowText is the row an unannotated field gets, with T.f filled in.
func atomicRowText(field string) string {
	return "unexpected call to atomic function on field " + field + ", which has no annotation: mark it '+checkatomic' if every access is atomic, otherwise '+checklocksignore'"
}

// atomicFieldFixture is the module the grouping is pinned on; @TEXT@ is the row text of FB.n.
var atomicFieldFixture = map[string]string{
	"go.mod": "module fx\n\ngo 1.22\n",
	"a/a.go": `package a

import (
	"sync"
	"sync/atomic"
)

type Three struct{ n int64 }

type G[X ~int64] struct{ c X }

func gen1(g *G[M1]) { atomic.AddInt64((*int64)(&g.c), 1) }
func gen2(g *G[M2]) { atomic.AddInt64((*int64)(&g.c), 1) }

type P struct{ v int64 }
type Q struct{ v int64 }

func pv(p *P) { atomic.AddInt64(&p.v, 1) }

type Guard struct {
	mu sync.Mutex
	// +checklocks:mu
	g int
}

func (x *Guard) bad() { x.g = 1 }

func qv(q *Q) { atomic.AddInt64(&q.v, 1) }

type IgnFirst struct{ n int64 }

func ig(x *IgnFirst) {
	atomic.AddInt64(&x.n, 1) // +checklocksignore
	atomic.AddInt64(&x.n, 2)
}

type AllIgn struct{ n int64 }

func ai(x *AllIgn) {
	atomic.AddInt64(&x.n, 1) // +checklocksignore
	atomic.AddInt64(&x.n, 2) // +checklocksignore
}

type FB struct{ n int64 }

func fb(x *FB) {
	atomic.AddInt64(&x.n, 1)
	atomic.AddInt64(&x.n, 2) // +checklocksfail=@TEXT@
	atomic.AddInt64(&x.n, 3) // +checklocksfail=@TEXT@
}

type Two struct{ n int64 }

func two(x *Two) {
	atomic.AddInt64(&x.n, 1)
	atomic.AddInt64(&x.n, 2)
}

type Force struct{ n int64 }

func fo(x *Force) {
	atomic.AddInt64(&x.n, 1) // +checklocksforce
	atomic.AddInt64(&x.n, 2)
}

type Guarded struct {
	mu sync.Mutex
	// +checklocks:mu
	g int64
}

func gd(x *Guarded) {
	x.mu.Lock()
	defer x.mu.Unlock()
	atomic.AddInt64(&x.g, 1)
	atomic.AddInt64(&x.g, 2)
}

type Mixed struct {
	mu sync.Mutex
	// +checkatomic
	// +checklocks:mu
	n int64
}

func mx(x *Mixed) {
	atomic.AddInt64(&x.n, 1)
	atomic.AddInt64(&x.n, 2)
}

type Req struct {
	// +checkatomic
	n int64
}

func rq(x *Req) { x.n = 1 }

type R struct{ f int64 }
type U R
type S struct{ f int64 }
type AL = S

func ur(u *U)  { atomic.AddInt64(&u.f, 1) }
func al(s *AL) { atomic.AddInt64(&s.f, 1) }

func an(p *struct{ f int64 }) { atomic.AddInt64(&p.f, 1) }

type X struct{ F int64 }

type M1 int64
type M2 int64

type CV struct{ v int64 }
type CM struct {
	p *int64
	d int64
}
type CW struct{ v int64 }
type CGV struct {
	mu sync.Mutex
	// +checklocks:mu
	g int64
}

var (
	cmu sync.Mutex
	mp  map[int]CV
	mm  map[int]CM
	wm  map[int]CW
	gm  map[int]CGV
)

func getCV() CV { return CV{} }

type VA1 struct{ n int64 }
type VA2 struct{ n int64 }
type VA3 struct{ n int64 }
type VA7 struct{ n int64 }
type VA8 struct{ n int64 }

func v1(a *VA1) {
	atomic.AddInt64(&a.n, mp[0].v) // +checklocksfail=unexpected call to atomic function
}

func v2(a *VA2) {
	atomic.AddInt64(&a.n, mp[0].v)
}

func v3(a *VA3) {
	atomic.AddInt64(&a.n, 1)
	atomic.AddInt64(&a.n, mp[0].v)
}

func v4(p *int64) {
	atomic.AddInt64(p, getCV().v)
}

func v5(b, c bool) {
	if b {
		cmu.Lock()
	}
	atomic.AddInt64(mm[0].p, mm[0].d) // +checklocksfail
	if c {
		cmu.Unlock()
	}
}

func v6(p *int64, ch chan CV) {
	atomic.AddInt64(p, (<-ch).v)
}

func v7(a *VA7) {
	v := wm[0].v
	atomic.AddInt64(&a.n, v)
}

func v8(a *VA8) {
	atomic.AddInt64(&a.n, 1)
	atomic.AddInt64(&a.n, gm[0].g)
}
`,
	"a/z.go": `package a

import "sync/atomic"

func z1(t *Three) { atomic.AddInt64(&t.n, 1) }
func z2(t *Three) { atomic.AddInt64(&t.n, 2) }
`,
	"a/a_test.go": `package a

import "sync/atomic"

func t3(t *Three) { atomic.AddInt64(&t.n, 3) }

type OnlyT struct{ n int64 }

func ot(x *OnlyT) { atomic.AddInt64(&x.n, 1) }
`,
	"a/x_test.go": `package a_test

import (
	"sync/atomic"

	"fx/a"
)

func e1(x *a.X) { atomic.AddInt64(&x.F, 1) }
func e2(x *a.X) { atomic.AddInt64(&x.F, 2) }
`,
	"b/b.go": `package b

import (
	"sync/atomic"

	"fx/a"
)

type X struct{ F int64 }

func f1(x *a.X) { atomic.AddInt64(&x.F, 1) }
func f2(x *X)   { atomic.AddInt64(&x.F, 1) }
`,
}

// atomicFieldFlags leaves only checklocks on, so every row is one of its.
var atomicFieldFlags = []string{"-lockstringer=false", "-lockorder=false", "-lockblocking=false", "-lockgap=false", "-checklocks.inferred=false"}

// atomicFieldRows returns the fixture's rows in printed order, with the module directory stripped.
func atomicFieldRows(t *testing.T, standalone bool, extra ...string) []string {
	t.Helper()
	if vettool == "" {
		t.Skip("go is not on PATH")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range atomicFieldFixture {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(body, "@TEXT@", atomicRowText("FB.n"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	args := append(append([]string{}, atomicFieldFlags...), extra...)
	cmd := exec.Command(vettool, append(args, "./...")...)
	if !standalone {
		cmd = exec.Command("go", append(append([]string{"vet", "-vettool=" + vettool}, args...), "./...")...)
	}
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("want the analysis to report, got %v\n%s", err, out)
	}
	var rows []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if !strings.HasPrefix(line, "#") {
			rows = append(rows, strings.TrimPrefix(line, dir+"/"))
		}
	}
	return rows
}

// atomicRow is the row an unannotated field gets at pos.
func atomicRow(pos, field string) string { return pos + ": " + atomicRowText(field) }

const atomicOld = ": unexpected call to atomic function"

// atomicFieldUnits is the fixture's expected rows, in the order vet prints each unit.
func atomicFieldUnits() map[string][]string {
	row := atomicRow
	const old = atomicOld
	return map[string][]string{
		"a": {
			row("a/a.go:12:38", "G.c"),
			row("a/a.go:18:32", "P.v"),
			"a/a.go:26:27: invalid field access, mu (&({param:x}.mu)) must be locked when accessing g (locks: no locks held)",
			row("a/a.go:28:32", "Q.v"),
			row("a/a.go:34:17", "IgnFirst.n"),
			row("a/a.go:47:17", "FB.n"),
			row("a/a.go:55:17", "Two.n"),
			row("a/a.go:63:17", "Force.n"),
			"a/a.go:75:17" + old,
			"a/a.go:76:17" + old,
			"a/a.go:87:17: unexpected call to atomic write function, is a lock missing?",
			"a/a.go:88:17: unexpected call to atomic write function, is a lock missing?",
			"a/a.go:96:21: illegal use of atomic-only field by *ssa.Store instruction",
			"a/a.go:96:21: non-atomic write of field n, writes must still be atomic with locks held (locks: no locks held)",
			row("a/a.go:103:33", "R.f"),
			row("a/a.go:104:33", "S.f"),
			row("a/a.go:106:48", "f"),
			row("a/a.go:146:17", "VA2.n"),
			row("a/a.go:150:17", "VA3.n"),
			"a/a.go:151:17" + old,
			"a/a.go:155:17" + old,
			"a/a.go:158:6: incompatible return states (first: no locks held, second: {global:cmu} exclusively)",
			"a/a.go:164:13: {global:cmu} already unlocked or locked differently (locks: no locks held)",
			"a/a.go:166:1: return with unexpected locks held (locks: {global:cmu} exclusively)",
			"a/a.go:169:17" + old,
			row("a/a.go:174:17", "VA7.n"),
			row("a/a.go:178:17", "VA8.n"),
			"a/a.go:179:17" + old,
			"a/a.go:179:30: invalid field access, mu (&(*({global:gm})[{*ssa.Const:v8:k1}].mu)) must be locked when accessing g (locks: no locks held)",
			row("a/a_test.go:9:36", "OnlyT.n"),
			row("a/z.go:5:36", "Three.n"),
		},
		"b":      {row("b/b.go:11:34", "X.F"), row("b/b.go:12:34", "X.F")},
		"a_test": {row("a/x_test.go:9:34", "X.F")},
	}
}

var atomicFieldUnitOf = map[string]string{"a/a.go": "a", "a/a_test.go": "a", "a/z.go": "a", "a/x_test.go": "a_test", "b/b.go": "b"}

func TestAtomicFieldRowsVet(t *testing.T) {
	got := map[string][]string{}
	for _, r := range atomicFieldRows(t, false) {
		unit, ok := atomicFieldUnitOf[r[:strings.Index(r, ":")]]
		if !ok {
			t.Fatalf("row in an unknown file: %s", r)
		}
		got[unit] = append(got[unit], r)
	}
	for unit, want := range atomicFieldUnits() {
		if !slices.Equal(got[unit], want) {
			t.Errorf("unit %s rows:\n%s\nwant:\n%s", unit, strings.Join(got[unit], "\n"), strings.Join(want, "\n"))
		}
	}
}

// Standalone prints the plain package, then b, then the rows only a test file gives.
func TestAtomicFieldRowsStandalone(t *testing.T) {
	want := []string{
		atomicRow("a/a.go:12:38", "G.c"),
		atomicRow("a/a.go:18:32", "P.v"),
		"a/a.go:26:27: invalid field access, mu (&({param:x}.mu)) must be locked when accessing g (locks: no locks held)",
		atomicRow("a/a.go:28:32", "Q.v"),
		atomicRow("a/a.go:34:17", "IgnFirst.n"),
		atomicRow("a/a.go:47:17", "FB.n"),
		atomicRow("a/a.go:55:17", "Two.n"),
		atomicRow("a/a.go:63:17", "Force.n"),
		"a/a.go:75:17" + atomicOld,
		"a/a.go:76:17" + atomicOld,
		"a/a.go:87:17: unexpected call to atomic write function, is a lock missing?",
		"a/a.go:88:17: unexpected call to atomic write function, is a lock missing?",
		"a/a.go:96:21: illegal use of atomic-only field by *ssa.Store instruction",
		"a/a.go:96:21: non-atomic write of field n, writes must still be atomic with locks held (locks: no locks held)",
		atomicRow("a/a.go:103:33", "R.f"),
		atomicRow("a/a.go:104:33", "S.f"),
		atomicRow("a/a.go:106:48", "f"),
		atomicRow("a/a.go:146:17", "VA2.n"),
		atomicRow("a/a.go:150:17", "VA3.n"),
		"a/a.go:151:17" + atomicOld,
		"a/a.go:155:17" + atomicOld,
		"a/a.go:158:6: incompatible return states (first: no locks held, second: {global:cmu} exclusively)",
		"a/a.go:164:13: {global:cmu} already unlocked or locked differently (locks: no locks held)",
		"a/a.go:166:1: return with unexpected locks held (locks: {global:cmu} exclusively)",
		"a/a.go:169:17" + atomicOld,
		atomicRow("a/a.go:174:17", "VA7.n"),
		atomicRow("a/a.go:178:17", "VA8.n"),
		"a/a.go:179:17" + atomicOld,
		"a/a.go:179:30: invalid field access, mu (&(*({global:gm})[{*ssa.Const:v8:k1}].mu)) must be locked when accessing g (locks: no locks held)",
		atomicRow("a/z.go:5:36", "Three.n"),
		atomicRow("b/b.go:11:34", "X.F"),
		atomicRow("b/b.go:12:34", "X.F"),
		atomicRow("a/a_test.go:9:36", "OnlyT.n"),
		atomicRow("a/x_test.go:9:34", "X.F"),
	}
	got := atomicFieldRows(t, true)
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAtomicFieldOff(t *testing.T) {
	rows := atomicFieldRows(t, false, "-checklocks.atomic=false")
	if !slices.ContainsFunc(rows, func(r string) bool { return strings.HasPrefix(r, "a/a.go:26:27: invalid field access") }) {
		t.Errorf("want the lock row to remain:\n%s", strings.Join(rows, "\n"))
	}
	for _, r := range rows {
		if strings.Contains(r, ": unexpected call to atomic function") {
			t.Errorf("atomic row with the check off: %s", r)
		}
	}
}
