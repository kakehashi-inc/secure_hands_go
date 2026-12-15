package services

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"secure_hands/app/modules"
)

func TestExpiryWait(t *testing.T) {
	for _, tc := range []struct {
		next, now int64
		want      time.Duration
	}{
		{100, 100, 0},
		{90, 100, 0},
		{130, 100, 30 * time.Second},
		{100 + 3600, 100, time.Hour},
		{100 + 86400, 100, ExpiryMaxWait},
	} {
		if got := expiryWait(tc.next, tc.now); got != tc.want {
			t.Errorf("expiryWait(%d, %d) = %v, want %v", tc.next, tc.now, got, tc.want)
		}
	}
}

// fakeTarget is an expiry target whose deadline the test sets.
type fakeTarget struct {
	mu      sync.Mutex
	at      int64
	has     bool
	nextErr error
	runs    []int64 // the now of every run
}

func (f *fakeTarget) name() string { return "fake" }

func (f *fakeTarget) next(context.Context, int64) (int64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.at, f.has, f.nextErr
}

func (f *fakeTarget) run(_ context.Context, now int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, now)
	if f.has && f.at <= now {
		f.has = false
	}
	return nil
}

func (f *fakeTarget) set(at int64, has bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.at, f.has, f.nextErr = at, has, err
}

func (f *fakeTarget) runCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.runs)
}

// waitRound waits until the timer reports the end of a round.
func waitRound(t *testing.T, e *Expiry) {
	t.Helper()
	select {
	case <-e.rounds:
	case <-time.After(5 * time.Second):
		t.Fatal("the timer did not finish a round")
	}
}

// captureWarnings sends the log lines of the test to a buffer.
func captureWarnings(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(modules.NewLogHandler(buf, buf, modules.OutputText)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

// lockedBuffer is a bytes.Buffer safe for concurrent writers.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestExpiryTimer(t *testing.T) {
	logs := captureWarnings(t)
	now := time.Now().Unix()
	a, b := &fakeTarget{}, &fakeTarget{}
	a.set(now+7200, true, nil)
	b.set(now+600, true, nil)
	e := newExpiry(a, b)
	e.rounds = make(chan struct{}, 1)

	// The first round runs every target and computes the earliest deadline.
	e.Start()
	waitRound(t, e)
	if a.runCount() != 1 || b.runCount() != 1 {
		t.Errorf("first round: %d and %d runs, want 1 and 1", a.runCount(), b.runCount())
	}
	if at, ok := e.NextAt(); !ok || at.Unix() != now+600 || at.Location() != time.UTC {
		t.Errorf("NextAt = %v %v, want %d", at, ok, now+600)
	}

	// A later kick changes nothing; an earlier one moves the deadline.
	e.Kick(now + 900)
	waitRound(t, e)
	if at, _ := e.NextAt(); at.Unix() != now+600 {
		t.Errorf("NextAt after a later kick = %v", at)
	}
	e.Kick(now + 300)
	waitRound(t, e)
	if at, _ := e.NextAt(); at.Unix() != now+300 {
		t.Errorf("NextAt after an earlier kick = %v", at)
	}

	// A deadline that has come runs only its target, and the timer then
	// has no deadline left once both are done.
	b.set(now, true, nil)
	a.set(0, false, nil)
	e.Kick(now)
	waitRound(t, e) // the kick
	waitRound(t, e) // the round of the timer
	if a.runCount() != 1 || b.runCount() != 2 {
		t.Errorf("round of a due target: %d and %d runs, want 1 and 2", a.runCount(), b.runCount())
	}
	if at, ok := e.NextAt(); ok {
		t.Errorf("NextAt without deadlines = %v", at)
	}

	// Recompute reads the targets again.
	a.set(now+5000, true, nil)
	e.Recompute()
	waitRound(t, e)
	if at, ok := e.NextAt(); !ok || at.Unix() != now+5000 {
		t.Errorf("NextAt after Recompute = %v %v", at, ok)
	}

	// A failure is logged and retried after a minute.
	a.set(0, false, errors.New("database is locked"))
	e.Recompute()
	waitRound(t, e)
	if at, ok := e.NextAt(); !ok || at.Unix() < now+60 || at.Unix() > time.Now().Unix()+60 {
		t.Errorf("NextAt after a failure = %v %v", at, ok)
	}
	if !strings.Contains(logs.String(), `WARN expiry processing failed; retrying in 1 minute target=fake error="database is locked"`) {
		t.Errorf("logs %q", logs.String())
	}

	e.Stop()
	e.Stop()
	e.Start() // a stopped timer does not start again
	e.Kick(now)
	select {
	case <-e.rounds:
		t.Error("a stopped timer ran a round")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestExpiryStopBeforeStart(t *testing.T) {
	e := newExpiry(&fakeTarget{})
	done := make(chan struct{})
	go func() {
		e.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop before Start blocked")
	}
}
