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

// A local bool flag that guards a deferred unlock is followed at each return.

package test

import (
	"errors"
	"runtime"
	"sync"
	"time"
)

type bfT1Store struct {
	mu    sync.Mutex
	tombs []int // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
	dirty int   // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
}

func (fs *bfT1Store) recoverState() error { return nil }
func (fs *bfT1Store) enforce() error      { return nil }
func (fs *bfT1Store) cleanup()            {}

func bfT1Open(fs *bfT1Store) (int, error) {
	fs.mu.Lock()
	unlocked := false
	defer func(fs *bfT1Store) {
		if !unlocked {
			fs.mu.Unlock()
		}
	}(fs)
	if err := fs.recoverState(); err != nil {
		return 0, err
	}
	defer func() {
		if fs != nil {
			go fs.cleanup()
		}
	}()
	for range fs.tombs {
		if err := fs.enforce(); err != nil {
			return 0, err
		}
	}
	if err := fs.enforce(); err != nil {
		return 0, err
	}
	first := fs.dirty
	fs.mu.Unlock()
	unlocked = true
	if first > 0 {
		return first, nil
	}
	return 0, nil
}

type bfT2Mirror struct{ sip bool }

type bfT2Stream struct {
	mu      sync.Mutex
	writeMu sync.RWMutex
	mirror  *bfT2Mirror // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
}

func (mset *bfT2Stream) unsubscribe() {}

func (mset *bfT2Stream) setup(respCh chan int, retryCh chan bool) {
	go func() {
		var retry bool
		defer func() {
			mset.mu.Lock()
			if mset.mirror != nil && retry {
				mset.mirror.sip = false
			}
			mset.mu.Unlock()
		}()
		mset.mu.Lock()
		if mset.mirror == nil {
			mset.unsubscribe()
			mset.mu.Unlock()
			return
		}
		mset.mu.Unlock() // +lockgapfail=released here and taken again

		var writeHeld bool
		defer func() {
			if writeHeld {
				mset.writeMu.RUnlock()
			}
		}()
	SELECT:
		select {
		case ccr := <-respCh:
			mset.writeMu.RLock()
			writeHeld = true
			mset.mu.Lock()
			if mset.mirror == nil {
				mset.mu.Unlock()
				return
			}
			if ccr < 0 {
				if <-retryCh {
					mset.mu.Unlock()
					mset.writeMu.RUnlock()
					writeHeld = false
					goto SELECT
				}
				retry = true
				mset.mu.Unlock()
				return
			}
			mset.mu.Unlock()
		case <-retryCh:
			retry = true
			return
		}
	}()
}

type bfT3Event struct{ id int }

func (e *bfT3Event) Matches(o *bfT3Event) bool { return e.id == o.id }

type bfT3Queue struct {
	sync.Mutex
	q []*bfT3Event
	c chan *bfT3Event
}

func (q *bfT3Queue) search(e *bfT3Event) *bfT3Event {
	for _, qe := range q.q {
		if qe.Matches(e) {
			return qe
		}
	}
	return nil
}

func (q *bfT3Queue) Wait(w *bfT3Event, deadline <-chan time.Time) (*bfT3Event, error) {
	var unlocked bool
	q.Lock()
	defer func() {
		if !unlocked {
			q.Unlock()
		}
	}()
	if e := q.search(w); e != nil {
		return e, nil
	}
	if q.c != nil {
		return nil, errors.New("busy")
	}
	q.c = make(chan *bfT3Event, 16)
	defer func() {
		c := q.c
		q.c = nil
		close(c)
	}()
	q.Unlock()
	unlocked = true
	for {
		select {
		case e := <-q.c:
			if e.Matches(w) {
				return e, nil
			}
		case <-deadline:
			return nil, errors.New("timed out")
		}
	}
}

type bfT4Backend struct{}

type bfT4Server struct {
	bemu sync.Mutex
	be   *bfT4Backend // +checklocksfail=may require checklocks annotation for bemu, used with lock held 100% of the time
	n    int
}

func bfT4Open() (*bfT4Backend, error) { return &bfT4Backend{}, nil }
func bfT4LogPanic(err error)          { panic(err) }

func (s *bfT4Server) applySnapshot(notifyc chan struct{}) {
	<-notifyc
	bemuUnlocked := false
	s.bemu.Lock()
	defer func() {
		if !bemuUnlocked {
			s.bemu.Unlock()
		}
	}()
	newbe, err := bfT4Open()
	if err != nil {
		bfT4LogPanic(err)
	}
	if s.n > 0 {
		s.n++
	}
	s.be = newbe
	s.bemu.Unlock()
	bemuUnlocked = true
	go func() {
		s.n = 0
	}()
}

type bfA01T struct{ mu sync.Mutex }

func bfA01Step() error { return nil }

func bfA01SetBefore(t *bfA01T) error { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock()
		}
	}()
	unlocked = true
	if err := bfA01Step(); err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	t.mu.Unlock()
	return nil
}

type bfA02T struct{ mu sync.Mutex }

func bfA02OnePath(t *bfA02T, c bool) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
		}
	}()
	if c {
		t.mu.Unlock()
		unlocked = true
	} else {
		t.mu.Unlock()
	}
}

type bfA07T struct{ mu sync.Mutex }

func bfA07Step() error { return nil }

func bfA07LoopAlloc(ts []*bfA07T) {
	for _, t := range ts {
		t.mu.Lock()
		unlocked := false
		defer func() {
			if !unlocked {
				t.mu.Unlock() // +checklocksfail=&(*(&({param:ts}[{*ssa.BinOp:bfA07LoopAlloc:t2}])).mu) already unlocked or locked differently (locks: no locks held)
			}
		}()
		t.mu.Unlock()
		unlocked = true
	}
}

func bfA07LoopToggle(t *bfA07T, n int) error { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	unlocked := true
	defer func() {
		if !unlocked {
			t.mu.Unlock()
		}
	}()
	for i := 0; i < n; i++ {
		t.mu.Lock()
		if i == 3 {
			return bfA07Step() // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
		}
		unlocked = false
		if err := bfA07Step(); err != nil {
			return err
		}
		t.mu.Unlock()
		unlocked = true
	}
	return nil
}

type bfA08T struct{ mu sync.Mutex }

func bfA08PanicBetween(t *bfA08T, bad bool) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
		}
	}()
	t.mu.Unlock()
	if bad {
		panic("bad")
	}
	unlocked = true
}

func bfA08RecoverBetween(t *bfA08T, bad bool) {
	defer func() { _ = recover() }()
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
		}
	}()
	t.mu.Unlock()
	if bad {
		panic("bad")
	}
	unlocked = true
}

type bfA09T struct{ mu sync.Mutex }

func bfA09HeldOK(t *bfA09T, c bool) {
	held := false
	defer func() {
		if held {
			t.mu.Unlock()
		}
	}()
	if c {
		t.mu.Lock()
		held = true
	}
}

func bfA09WrongPolarity(t *bfA09T) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if unlocked {
			t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
		}
	}()
	t.mu.Unlock()
	unlocked = true
}

func bfA09WrongPolarityLeak(t *bfA09T) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if unlocked {
			t.mu.Unlock()
		}
	}()
	return // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
}

type bfB01T struct{ mu sync.Mutex }

func bfB01Step() error { return nil }

func bfB01LeakBeforeDefer(t *bfB01T) error { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
	t.mu.Lock()
	if err := bfB01Step(); err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)
	}
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock()
		}
	}()
	t.mu.Unlock()
	unlocked = true
	return nil
}

func bfB01DoubleUnlock(t *bfB01T) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock()
		}
	}()
	t.mu.Unlock()
	t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
	unlocked = true
}

type bfA03T struct{ mu sync.Mutex }

func bfA03Done() bool { return true }

func bfA03NonConst(t *bfA03T) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
		}
	}()
	t.mu.Unlock()
	unlocked = bfA03Done()
}

type bfA04T struct{ mu sync.Mutex }

func bfA04GoWrites(t *bfA04T) {
	t.mu.Lock()
	unlocked := false
	defer func() { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
		if !unlocked {
			t.mu.Unlock()
		}
	}()
	go func() {
		unlocked = true
	}()
} // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)

func bfA04GoReads(t *bfA04T) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
		}
	}()
	go func() {
		_ = unlocked
	}()
	t.mu.Unlock()
	unlocked = true
}

type bfA05T struct{ mu sync.Mutex }

func bfA05Set(p *bool) { *p = true }

func bfA05AddrTaken(t *bfA05T) {
	t.mu.Lock()
	unlocked := false
	defer func() { // +checklocksfail=incompatible return states (first: &({param:t}.mu) exclusively, second: no locks held)
		if !unlocked {
			t.mu.Unlock()
		}
	}()
	bfA05Set(&unlocked)
} // +checklocksfail=return with unexpected locks held (locks: &({param:t}.mu) exclusively)

type bfA12T struct{ mu sync.Mutex }

func bfA12Nested(t *bfA12T) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		func() {
			if !unlocked {
				t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
			}
		}()
	}()
	t.mu.Unlock()
	unlocked = true
}

type bfA13T struct{ mu sync.Mutex }

func bfA13DirectWrite(t *bfA13T) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock() // +checklocksfail=&({param:t}.mu) already unlocked or locked differently (locks: no locks held)
		}
	}()
	release := func() {
		t.mu.Unlock()
		unlocked = true
	}
	release()
}

type bfA16T struct{ mu sync.Mutex }

func bfA16Work() {}

// Limit: a panic in a called function is not modelled, so the second unlock is not reported (docs/limits.md, Conditional locking).
func bfA16PanicArm(t *bfA16T) {
	panicked := true
	defer func() {
		if panicked {
			t.mu.Unlock()
		}
	}()
	t.mu.Lock()
	t.mu.Unlock()
	bfA16Work()
	panicked = false
}

type bfQ2T struct {
	mu sync.Mutex
	n  int // +checklocksfail=may require checklocks annotation for mu, used with lock held 100% of the time
}

func bfQ2Check(t *bfQ2T) error { return nil }
func bfQ2Notify()              {}

// Limit: a panic in a called function is not modelled, so the second unlock is not reported (docs/limits.md, Conditional locking).
func bfQ2Release(t *bfQ2T) error {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock()
		}
	}()
	if err := bfQ2Check(t); err != nil {
		return err
	}
	t.n++
	t.mu.Unlock()
	bfQ2Notify()
	unlocked = true
	return nil
}

type bfQ3T struct{ mu sync.Mutex }

func bfQ3Cleanup(int) {}

func bfQ3LoopFlags(t *bfQ3T, xs []int) {
	f1, f2, f3, f4, f5, f6, f7 := false, false, false, false, false, false, false
	defer func() {
		if !f1 {
			bfQ3Cleanup(1)
		}
	}()
	defer func() {
		if !f2 {
			bfQ3Cleanup(2)
		}
	}()
	defer func() {
		if !f3 {
			bfQ3Cleanup(3)
		}
	}()
	defer func() {
		if !f4 {
			bfQ3Cleanup(4)
		}
	}()
	defer func() {
		if !f5 {
			bfQ3Cleanup(5)
		}
	}()
	defer func() {
		if !f6 {
			bfQ3Cleanup(6)
		}
	}()
	defer func() {
		if !f7 {
			bfQ3Cleanup(7)
		}
	}()
	for _, x := range xs {
		t.mu.Lock()
		switch x {
		case 1:
			f1 = true
		case 2:
			f2 = true
		case 3:
			f3 = true
		case 4:
			f4 = true
		case 5:
			f5 = true
		case 6:
			f6 = true
		case 7:
			f7 = true
		}
		t.mu.Unlock()
	}
}

type bfFallbackT struct{ mu, nu sync.Mutex }

func bfFallbackStep() error { return nil }

// Where following the flags makes the function give up, it is walked as before, so these rows are false.
func bfFallback(t *bfFallbackT, xs []int) error { // +checklocksfail=incompatible return states (first: &({param:t}.nu) exclusively, second: no locks held)
	t.nu.Lock()
	unlocked := false
	defer func() { // +checklocksfail=incompatible return states (first: &({param:t}.nu) exclusively, second: no locks held)
		if !unlocked {
			t.nu.Unlock() // +checklocksfail=&({param:t}.nu) already unlocked or locked differently (locks: no locks held)
		}
	}()
	f1, f2, f3, f4, f5, f6, f7 := false, false, false, false, false, false, false
	defer func() {
		if !f1 {
			t.mu.Lock()
			t.mu.Unlock()
		}
	}()
	defer func() {
		if !f2 {
			t.mu.Lock()
			t.mu.Unlock()
		}
	}()
	defer func() {
		if !f3 {
			t.mu.Lock()
			t.mu.Unlock()
		}
	}()
	defer func() {
		if !f4 {
			t.mu.Lock()
			t.mu.Unlock()
		}
	}()
	defer func() {
		if !f5 {
			t.mu.Lock()
			t.mu.Unlock()
		}
	}()
	defer func() {
		if !f6 {
			t.mu.Lock()
			t.mu.Unlock()
		}
	}()
	defer func() {
		if !f7 {
			t.mu.Lock()
			t.mu.Unlock()
		}
	}()
	if err := bfFallbackStep(); err != nil {
		return err // +checklocksfail=return with unexpected locks held (locks: &({param:t}.nu) exclusively)
	}
	t.nu.Unlock()
	unlocked = true
	for _, x := range xs {
		switch x {
		case 1:
			f1 = true
		case 2:
			f2 = true
		case 3:
			f3 = true
		case 4:
			f4 = true
		case 5:
			f5 = true
		case 6:
			f6 = true
		case 7:
			f7 = true
		}
	}
	return nil
}

type bfFallbackInlineT struct{ mu sync.Mutex }

func bfFallbackInline(t *bfFallbackInlineT, xs []int) {
	func() {
		f1, f2, f3, f4, f5, f6, f7 := false, false, false, false, false, false, false
		defer func() {
			if !f1 {
				t.mu.Lock()
				t.mu.Unlock()
			}
		}()
		defer func() {
			if !f2 {
				t.mu.Lock()
				t.mu.Unlock()
			}
		}()
		defer func() {
			if !f3 {
				t.mu.Lock()
				t.mu.Unlock()
			}
		}()
		defer func() {
			if !f4 {
				t.mu.Lock()
				t.mu.Unlock()
			}
		}()
		defer func() {
			if !f5 {
				t.mu.Lock()
				t.mu.Unlock()
			}
		}()
		defer func() {
			if !f6 {
				t.mu.Lock()
				t.mu.Unlock()
			}
		}()
		defer func() {
			if !f7 {
				t.mu.Lock()
				t.mu.Unlock()
			}
		}()
		for _, x := range xs {
			switch x {
			case 1:
				f1 = true
			case 2:
				f2 = true
			case 3:
				f3 = true
			case 4:
				f4 = true
			case 5:
				f5 = true
			case 6:
				f6 = true
			case 7:
				f7 = true
			}
		}
	}()
}

type bfGoexitT struct{ mu sync.Mutex }

// Limit: a called function that exits the goroutine is not modelled, so the second unlock is not reported (docs/limits.md, Conditional locking).
func bfGoexit(t *bfGoexitT, bad bool) {
	t.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			t.mu.Unlock()
		}
	}()
	t.mu.Unlock()
	if bad {
		runtime.Goexit()
	}
	unlocked = true
}
