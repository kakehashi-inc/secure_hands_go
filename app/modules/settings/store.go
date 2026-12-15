package settings

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"

	"secure_hands/app/models"
)

// Store keeps the current snapshot of a running server. No goroutine or
// timer runs: Snapshot reads settings_revision at most once per
// RevisionCheckInterval, when it is called, and loads a new snapshot only
// when the revision changed. Reload (POST /reload) and Save replace the
// snapshot at once.
type Store struct {
	db      *sql.DB
	current atomic.Pointer[Snapshot]
	// checked is the time (UnixNano) of the last revision check.
	checked atomic.Int64
	// mu serializes the loads and swaps of the snapshot and the saves.
	mu sync.Mutex
	// onChange is called when a newer revision becomes current.
	onChange atomic.Pointer[func()]
}

// OnChange makes fn be called, with the store locked, each time a snapshot
// of a newer revision becomes current; fn must not call the store.
func (s *Store) OnChange(fn func()) {
	s.onChange.Store(&fn)
}

// NewStore returns a store for db that starts with snap.
func NewStore(db *sql.DB, snap *Snapshot) *Store {
	s := &Store{db: db}
	s.current.Store(snap)
	s.checked.Store(now().UnixNano())
	return s
}

// Snapshot returns the current snapshot. When RevisionCheckInterval has
// passed since the last check, one caller reads settings_revision and loads
// a new snapshot if it changed; the other callers meanwhile get the current
// snapshot without waiting. A failed check keeps the current snapshot and
// logs a WARN.
func (s *Store) Snapshot(ctx context.Context) *Snapshot {
	cur := s.current.Load()
	last := s.checked.Load()
	t := now().UnixNano()
	if t-last < int64(RevisionCheckInterval) || !s.checked.CompareAndSwap(last, t) {
		return cur
	}
	rev, err := models.GetSettingsRevision(ctx, s.db)
	if err != nil {
		slog.Warn("failed to check the settings revision", "error", err)
		return cur
	}
	if rev == cur.Revision() {
		return cur
	}
	if err := s.Reload(ctx); err != nil {
		slog.Warn("failed to reload the settings", "error", err)
	}
	return s.current.Load()
}

// Reload loads a new snapshot now and makes it current, logging a WARN for
// each unknown key and invalid value in it.
func (s *Store) Reload(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, err := Load(ctx, s.db)
	if err != nil {
		return err
	}
	s.swap(snap)
	snap.LogProblems(false)
	return nil
}

// swap makes snap current unless the current snapshot is newer, and calls
// the OnChange function when its revision is newer. s.mu must be held.
func (s *Store) swap(snap *Snapshot) {
	before := s.current.Load().Revision()
	if snap.Revision() >= before {
		s.current.Store(snap)
	}
	s.checked.Store(now().UnixNano())
	if fn := s.onChange.Load(); fn != nil && snap.Revision() > before {
		(*fn)()
	}
}

// Save validates and stores changes in one transaction (see Prepare and
// Plan.Write) against a snapshot read in the same call, makes the result
// current and returns the plan. Nothing is saved when any change is
// rejected.
func (s *Store) Save(ctx context.Context, changes []Change, sealer Sealer) (*Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base, err := Load(ctx, s.db)
	if err != nil {
		return nil, err
	}
	plan, err := Prepare(base, changes, sealer)
	if err != nil {
		return nil, err
	}
	if plan.Changed() {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		if _, err := plan.Write(ctx, tx); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	snap, err := Load(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("saved, but failed to read the settings again: %w", err)
	}
	s.swap(snap)
	return plan, nil
}

// ReadInt returns the value of the int or bytes setting key read directly
// from q, without a snapshot. A stored value that fails its checks is
// logged as a WARN and the default is returned.
func ReadInt(ctx context.Context, q models.Querier, key string) (int64, error) {
	d := mustLookup(key)
	if d.Kind != KindInt && d.Kind != KindBytes {
		panic("settings: " + key + " is not a number")
	}
	def, _ := strconv.ParseInt(d.Default, 10, 64)
	stored, found, err := models.GetSetting(ctx, q, key)
	if err != nil || !found {
		return def, err
	}
	v, err := parseValue(d, stored)
	if err != nil {
		slog.Warn(Problem{Key: key, Value: stored, Reason: err.Error(), redact: d.Redact}.Message())
		return def, nil
	}
	return v.num, nil
}
