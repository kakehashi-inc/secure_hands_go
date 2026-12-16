// Package services holds the business rules of the server and the CLI.
package services

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// Limits of the expiry timer.
const (
	// ExpiryMaxWait is the longest time the timer sleeps: after it the
	// deadlines are computed again, which catches up with changes of the
	// wall clock.
	ExpiryMaxWait = time.Hour
	// ExpiryRetryDelay is how long the timer waits after a round that
	// failed (a database error) before it runs again.
	ExpiryRetryDelay = time.Minute
	// ExpiryBatchRows is the most rows that one transaction of the timer
	// changes; larger amounts are handled in further transactions.
	ExpiryBatchRows = 1000
)

// expiryTarget is one kind of deadline that the expiry timer handles.
type expiryTarget interface {
	// name identifies the target in log lines.
	name() string
	// next returns the earliest deadline of the target in UNIX seconds at
	// now; ok is false when it has none.
	next(ctx context.Context, now int64) (at int64, ok bool, err error)
	// run handles every deadline of the target that has come at now.
	run(ctx context.Context, now int64) error
}

// Expiry is the expiry timer: one goroutine and one time.Timer that wake up
// at the earliest deadline of all targets, or after ExpiryMaxWait at the
// latest, handle what has come and compute the next deadline from the
// database. Without any deadline the timer is not set. Deadlines are UNIX
// seconds in UTC compared with time.Now().Unix().
//
// Start runs a first round right away that handles every deadline that
// passed while the server was stopped. Writes that create or advance a
// deadline call Kick after they commit; Recompute computes the next deadline
// again (for changed settings and POST /reload).
type Expiry struct {
	targets []expiryTarget
	now     func() time.Time

	mu        sync.Mutex
	next      int64 // the computed next deadline, valid when hasNext
	hasNext   bool
	kickAt    int64 // the earliest deadline given to Kick since the last wake-up
	kicked    bool
	recompute bool

	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}
	cancel  context.CancelFunc
	ctx     context.Context
	started bool
	stopped bool
	// rounds, when set, receives a value after each round, each computation
	// of the next deadline and each handled kick.
	rounds chan struct{}
}

// NewExpiry returns a stopped expiry timer for the deadlines of the server:
// the log retention of db and logs under the settings returned by
// snapshot, the browser sessions, the API keys, the pending password resets
// and email address changes, and the files and uploads of files when it is
// not nil.
func NewExpiry(db *sql.DB, snapshot func(context.Context) *settings.Snapshot, logs *modules.LogFiles, files *Files) *Expiry {
	targets := []expiryTarget{
		newLogRetention(db, snapshot, logs), newSessionExpiry(db), newAPIKeyExpiry(db), newVerificationExpiry(db),
	}
	if files != nil {
		targets = append(targets, &filesExpiry{s: files})
	}
	return newExpiry(targets...)
}

// newExpiry returns a stopped expiry timer over targets.
func newExpiry(targets ...expiryTarget) *Expiry {
	ctx, cancel := context.WithCancel(context.Background())
	return &Expiry{
		targets: targets,
		now:     time.Now,
		wake:    make(chan struct{}, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		ctx:     ctx,
		cancel:  cancel,
	}
}

// Start starts the goroutine of the timer, which first handles every
// deadline that has passed. Calling it again does nothing.
func (e *Expiry) Start() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started || e.stopped {
		return
	}
	e.started = true
	go e.loop()
}

// Stop stops the timer and waits until a round in progress has ended; the
// round is cancelled through its context. It is safe to call more than once
// and before Start.
func (e *Expiry) Stop() {
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return
	}
	e.stopped = true
	started := e.started
	e.mu.Unlock()
	e.cancel()
	close(e.stop)
	if started {
		<-e.done
	}
}

// Kick tells the timer that a committed write created or advanced a deadline
// at at (UNIX seconds). The timer is set again when at is earlier than its
// next deadline; otherwise nothing changes. It does not block.
func (e *Expiry) Kick(at int64) {
	e.mu.Lock()
	if !e.kicked || at < e.kickAt {
		e.kickAt, e.kicked = at, true
	}
	e.mu.Unlock()
	e.signal()
}

// Recompute makes the timer compute its next deadline from the database
// again. It does not block.
func (e *Expiry) Recompute() {
	e.mu.Lock()
	e.recompute = true
	e.mu.Unlock()
	e.signal()
}

// signal wakes the goroutine of the timer without blocking.
func (e *Expiry) signal() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// NextAt returns the computed next deadline, before ExpiryMaxWait is
// applied; ok is false when the timer has no deadline.
func (e *Expiry) NextAt() (at time.Time, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.hasNext {
		return time.Time{}, false
	}
	return time.Unix(e.next, 0).UTC(), true
}

// loop is the goroutine of the timer.
func (e *Expiry) loop() {
	defer close(e.done)
	timer := time.NewTimer(ExpiryMaxWait)
	timer.Stop()
	defer timer.Stop()

	e.round(timer, true)
	for {
		select {
		case <-e.stop:
			return
		case <-timer.C:
			e.round(timer, false)
		case <-e.wake:
			e.woken(timer)
		}
	}
}

// woken handles Kick and Recompute.
func (e *Expiry) woken(timer *time.Timer) {
	e.mu.Lock()
	kickAt, kicked, recompute := e.kickAt, e.kicked, e.recompute
	e.kicked, e.recompute = false, false
	e.mu.Unlock()
	if recompute {
		e.computeNext(timer)
		return
	}
	if !kicked {
		return
	}
	e.mu.Lock()
	earlier := !e.hasNext || kickAt < e.next
	if earlier {
		e.next, e.hasNext = kickAt, true
	}
	e.mu.Unlock()
	if earlier {
		e.arm(timer)
	}
	e.roundDone()
}

// round runs every target whose deadline has come (every target when all is
// true) and then computes the next deadline. A failure stops the round and
// sets the timer to ExpiryRetryDelay.
func (e *Expiry) round(timer *time.Timer, all bool) {
	now := e.now().Unix()
	for _, t := range e.targets {
		if !all {
			at, ok, err := t.next(e.ctx, now)
			if err != nil {
				e.failed(timer, t, now, err)
				return
			}
			if !ok || at > now {
				continue
			}
		}
		if err := t.run(e.ctx, now); err != nil {
			e.failed(timer, t, now, err)
			return
		}
	}
	e.computeNext(timer)
}

// computeNext sets the next deadline to the earliest deadline of the targets
// and sets the timer for it. A failure sets the timer to ExpiryRetryDelay.
func (e *Expiry) computeNext(timer *time.Timer) {
	now := e.now().Unix()
	var next int64
	hasNext := false
	for _, t := range e.targets {
		at, ok, err := t.next(e.ctx, now)
		if err != nil {
			e.failed(timer, t, now, err)
			return
		}
		if ok && (!hasNext || at < next) {
			next, hasNext = at, true
		}
	}
	e.mu.Lock()
	e.next, e.hasNext = next, hasNext
	e.mu.Unlock()
	e.arm(timer)
	e.roundDone()
}

// failed logs the failure of target and runs the timer again after
// ExpiryRetryDelay. Nothing is logged when the timer is stopping.
func (e *Expiry) failed(timer *time.Timer, t expiryTarget, now int64, err error) {
	if e.ctx.Err() != nil {
		return
	}
	slog.Warn("expiry processing failed; retrying in 1 minute", "target", t.name(), "error", err)
	e.mu.Lock()
	e.next, e.hasNext = now+int64(ExpiryRetryDelay/time.Second), true
	e.mu.Unlock()
	e.arm(timer)
	e.roundDone()
}

// arm sets timer for the next deadline, or stops it when there is none.
func (e *Expiry) arm(timer *time.Timer) {
	e.mu.Lock()
	next, hasNext := e.next, e.hasNext
	e.mu.Unlock()
	if !hasNext {
		timer.Stop()
		return
	}
	timer.Reset(expiryWait(next, e.now().Unix()))
}

// expiryWait returns how long the timer sleeps for the deadline next at now
// (both UNIX seconds): the seconds until it, at least 0 and at most
// ExpiryMaxWait.
func expiryWait(next, now int64) time.Duration {
	wait := time.Duration(next-now) * time.Second
	return min(max(wait, 0), ExpiryMaxWait)
}

// roundDone reports the end of a round to the tests that wait for it.
func (e *Expiry) roundDone() {
	if e.rounds != nil {
		select {
		case e.rounds <- struct{}{}:
		case <-e.stop:
		}
	}
}

// inBatches runs fn in its own write transaction until it returns fewer than
// ExpiryBatchRows rows, and returns the total.
func inBatches(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) (int64, error)) (int64, error) {
	var total int64
	for {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return total, err
		}
		n, err := fn(tx)
		if err != nil {
			_ = tx.Rollback()
			return total, err
		}
		if err := tx.Commit(); err != nil {
			return total, err
		}
		total += n
		if n < ExpiryBatchRows {
			return total, nil
		}
	}
}
