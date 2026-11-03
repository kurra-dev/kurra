package eventclock

import (
	"container/heap"
	"sync"
	"time"
)

// Fake is a simulated clock for tests. Time stands still until Run, RunUntil,
// Advance or Step moves it, and they move it only once every goroutine the
// clock counts is blocked: then the clock jumps to the earliest pending event
// and fires it. Events due at the same instant fire one at a time, in the
// order they were scheduled, each once the goroutines the one before woke
// have blocked again.
//
// A goroutine is counted from Go, or from Add(1), until it returns from Go's
// function or calls Add(-1). An AfterFunc's function runs counted. A NewTimer
// timer that fires counts one goroutine, the one that will receive its time,
// until that time is received or a Stop or Reset discards it, so receive it
// only on a counted goroutine, and stop a timer before blocking on anything
// else. AfterFunc has no such caveat and is the one to prefer.
type Fake struct {
	mu      sync.Mutex
	settled *sync.Cond // broadcast when running reaches zero
	now     time.Time
	events  eventHeap
	seq     uint64
	running int
}

var (
	_ Clock   = (*Fake)(nil)
	_ Counter = (*Fake)(nil)
)

// NewFake returns a Fake whose time is start.
func NewFake(start time.Time) *Fake {
	f := &Fake{now: start}
	f.settled = sync.NewCond(&f.mu)
	return f
}

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *Fake) Since(t time.Time) time.Duration { return f.Now().Sub(t) }

func (f *Fake) NewTimer(d time.Duration) Timer {
	return f.schedule(d, nil, make(chan time.Time, 1))
}

func (f *Fake) AfterFunc(d time.Duration, fn func()) Timer {
	return f.schedule(d, fn, nil)
}

// Add changes the count of running goroutines by delta. A count below zero
// is a bug in the test and panics.
func (f *Fake) Add(delta int) {
	f.mu.Lock()
	f.running += delta
	n := f.running
	if n == 0 {
		f.settled.Broadcast()
	}
	f.mu.Unlock()
	if n < 0 {
		panic("eventclock: more goroutines blocked than were counted")
	}
}

// Go runs fn on a new goroutine, counted until fn returns.
func (f *Fake) Go(fn func()) {
	f.Add(1)
	go func() {
		defer f.Add(-1)
		fn()
	}()
}

// Sleep blocks the calling goroutine, which must be counted, for d of the
// clock's time.
func (f *Fake) Sleep(d time.Duration) {
	t := f.NewTimer(d)
	f.Add(-1)
	<-t.C()
}

// Run fires events until none is pending, and returns once every counted
// goroutine is blocked.
func (f *Fake) Run() { f.run(time.Time{}, false) }

// RunUntil fires every event due by t, then leaves the clock at t (or where
// it was, if that is later), and returns once every counted goroutine is
// blocked.
func (f *Fake) RunUntil(t time.Time) { f.run(t, true) }

// Advance is RunUntil d from now.
func (f *Fake) Advance(d time.Duration) { f.RunUntil(f.Now().Add(d)) }

// Step waits for every counted goroutine to block, then fires the earliest
// pending event, if there is one, and reports whether there was.
func (f *Fake) Step() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settleLocked()
	if len(f.events) == 0 {
		return false
	}
	f.fireLocked()
	return true
}

// Settle returns once every counted goroutine is blocked.
func (f *Fake) Settle() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settleLocked()
}

func (f *Fake) run(limit time.Time, bounded bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for {
		f.settleLocked()
		if len(f.events) == 0 || bounded && f.events[0].at.After(limit) {
			break
		}
		f.fireLocked()
	}
	if bounded && limit.After(f.now) {
		f.now = limit
	}
}

func (f *Fake) settleLocked() {
	for f.running > 0 {
		f.settled.Wait()
	}
}

// fireLocked moves the clock to the earliest event and fires it, counting the
// goroutine it wakes.
func (f *Fake) fireLocked() {
	t := heap.Pop(&f.events).(*fakeTimer)
	if t.at.After(f.now) {
		f.now = t.at
	}
	f.running++
	if t.fn != nil {
		go func() {
			defer f.Add(-1)
			t.fn()
		}()
		return
	}
	// The channel is empty: a time left unreceived is discarded by the Stop or
	// Reset that schedules the timer again.
	t.c <- f.now
}

func (f *Fake) schedule(d time.Duration, fn func(), c chan time.Time) *fakeTimer {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTimer{f: f, fn: fn, c: c, index: -1}
	f.pushLocked(t, d)
	return t
}

func (f *Fake) pushLocked(t *fakeTimer, d time.Duration) {
	f.seq++
	t.at, t.seq = f.now.Add(max(d, 0)), f.seq
	heap.Push(&f.events, t)
}

type fakeTimer struct {
	f     *Fake
	at    time.Time
	seq   uint64
	index int // in f.events; -1 when not pending
	fn    func()
	c     chan time.Time
}

func (t *fakeTimer) C() <-chan time.Time { return t.c }

func (t *fakeTimer) Stop() bool {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	return t.cancelLocked()
}

func (t *fakeTimer) Reset(d time.Duration) bool {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	pending := t.cancelLocked()
	t.f.pushLocked(t, d)
	return pending
}

// cancelLocked takes t off the schedule, or discards the time it sent and
// nobody received along with the goroutine counted to receive it, and
// reports whether t was pending.
func (t *fakeTimer) cancelLocked() bool {
	if t.index >= 0 {
		heap.Remove(&t.f.events, t.index)
		return true
	}
	if t.c != nil {
		select {
		case <-t.c:
			t.f.running--
			if t.f.running == 0 {
				t.f.settled.Broadcast()
			}
		default:
		}
	}
	return false
}

// eventHeap orders pending timers by when they are due, then by when they
// were scheduled.
type eventHeap []*fakeTimer

func (h eventHeap) Len() int { return len(h) }

func (h eventHeap) Less(i, j int) bool {
	if !h[i].at.Equal(h[j].at) {
		return h[i].at.Before(h[j].at)
	}
	return h[i].seq < h[j].seq
}

func (h eventHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}

func (h *eventHeap) Push(x any) {
	t := x.(*fakeTimer)
	t.index = len(*h)
	*h = append(*h, t)
}

func (h *eventHeap) Pop() any {
	old := *h
	t := old[len(old)-1]
	old[len(old)-1] = nil
	t.index = -1
	*h = old[:len(old)-1]
	return t
}
