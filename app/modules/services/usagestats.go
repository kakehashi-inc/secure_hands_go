package services

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"secure_hands/app/models"
)

// UsageSaveDelay is how long the usage statistics stay in memory after
// their first unsaved change before they are written to usage_stats.
const UsageSaveDelay = 60 * time.Second

// usageStats adds up the usage statistics per bucket in memory and writes
// them in one transaction UsageSaveDelay after the first unsaved change. A
// timer exists only while counts wait to be written. After close, each
// change is written at once.
type usageStats struct {
	db *sql.DB
	// afterFunc starts the save timer; time.AfterFunc outside the tests.
	afterFunc func(time.Duration, func()) *time.Timer

	mu      sync.Mutex
	pending map[int64]models.UsageStat
	timer   *time.Timer
	closed  bool
}

// newUsageStats returns the usage statistics of db.
func newUsageStats(db *sql.DB) *usageStats {
	return &usageStats{db: db, afterFunc: time.AfterFunc}
}

// add adds st to the counts of its bucket and starts the save timer when
// no timer runs.
func (u *usageStats) add(st models.UsageStat) {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		u.write(context.Background(), map[int64]models.UsageStat{st.BucketStart: st})
		return
	}
	u.merge(map[int64]models.UsageStat{st.BucketStart: st})
	u.mu.Unlock()
}

// merge adds counts to the pending counts and starts the save timer when
// none runs. The caller holds mu.
func (u *usageStats) merge(counts map[int64]models.UsageStat) {
	if u.pending == nil {
		u.pending = map[int64]models.UsageStat{}
	}
	for bucket, st := range counts {
		p := u.pending[bucket]
		p.BucketStart = bucket
		p.Downloads += st.Downloads
		p.BytesSent += st.BytesSent
		p.Uploads += st.Uploads
		p.BytesReceived += st.BytesReceived
		p.RequestUploads += st.RequestUploads
		u.pending[bucket] = p
	}
	if u.timer == nil && !u.closed {
		u.timer = u.afterFunc(UsageSaveDelay, u.save)
	}
}

// take removes and returns the pending counts and stops the save timer.
func (u *usageStats) take() map[int64]models.UsageStat {
	u.mu.Lock()
	defer u.mu.Unlock()
	pending := u.pending
	u.pending = nil
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	return pending
}

// save writes the pending counts. Counts that cannot be written go back to
// the pending counts and wait for the next timer.
func (u *usageStats) save() {
	pending := u.take()
	if len(pending) == 0 || u.write(context.Background(), pending) {
		return
	}
	u.mu.Lock()
	u.merge(pending)
	u.mu.Unlock()
}

// close writes the pending counts and makes every later change be written
// at once.
func (u *usageStats) close() {
	u.mu.Lock()
	u.closed = true
	u.mu.Unlock()
	if pending := u.take(); len(pending) > 0 {
		u.write(context.Background(), pending)
	}
}

// write adds counts to usage_stats in one transaction and reports whether
// it succeeded; a failure is logged.
func (u *usageStats) write(ctx context.Context, counts map[int64]models.UsageStat) bool {
	err := func() error {
		tx, err := u.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		for _, st := range counts {
			if err := models.AddUsageStat(ctx, tx, st); err != nil {
				return err
			}
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("failed to save usage statistics", "error", err)
		return false
	}
	return true
}

// addStat adds st to the usage statistics of the bucket of now.
func (s *Files) addStat(st models.UsageStat) {
	now := s.now().Unix()
	st.BucketStart = now - now%models.UsageBucketSeconds
	s.usage.add(st)
}

// SaveUsage writes the usage statistics that wait in memory and makes every
// later change be written at once.
func (s *Files) SaveUsage() {
	s.usage.close()
}
