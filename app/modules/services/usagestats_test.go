package services

import (
	"context"
	"testing"
	"time"

	"secure_hands/app/models"
)

// TestUsageStatsDelayedSave checks that the counts wait in memory behind a
// single timer of UsageSaveDelay, are written in one go when it fires, and
// are written at once after close.
func TestUsageStatsDelayedSave(t *testing.T) {
	db, _ := openTestDB(t)
	u := newUsageStats(db)
	var fire []func()
	var delays []time.Duration
	u.afterFunc = func(d time.Duration, f func()) *time.Timer {
		delays = append(delays, d)
		fire = append(fire, f)
		return time.NewTimer(time.Hour)
	}
	list := func() []models.UsageStat {
		t.Helper()
		out, err := models.ListUsageStats(context.Background(), db, 0, 1<<40)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	u.add(models.UsageStat{BucketStart: 900, Downloads: 1, BytesSent: 10})
	u.add(models.UsageStat{BucketStart: 900, BytesSent: 5})
	u.add(models.UsageStat{BucketStart: 1800, Uploads: 1, BytesReceived: 7})
	if len(fire) != 1 || delays[0] != UsageSaveDelay {
		t.Fatalf("timers = %d with delays %v, want one of %v", len(fire), delays, UsageSaveDelay)
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("written before the timer: %+v", got)
	}
	fire[0]()
	got := list()
	want := []models.UsageStat{
		{BucketStart: 900, Downloads: 1, BytesSent: 15},
		{BucketStart: 1800, Uploads: 1, BytesReceived: 7},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("after the timer = %+v, want %+v", got, want)
	}

	// The timer that fired is gone: the next change starts a new one.
	u.add(models.UsageStat{BucketStart: 900, Downloads: 1})
	if len(fire) != 2 {
		t.Fatalf("timers = %d, want 2", len(fire))
	}
	u.close()
	if got := list(); got[0].Downloads != 2 {
		t.Fatalf("after close = %+v, want 2 downloads in bucket 900", got)
	}
	u.add(models.UsageStat{BucketStart: 900, Downloads: 1})
	if len(fire) != 2 {
		t.Errorf("a timer started after close")
	}
	if got := list(); got[0].Downloads != 3 {
		t.Errorf("a change after close = %+v, want 3 downloads in bucket 900", got)
	}
}

// TestUsageStatsKeepsFailedCounts checks that counts that cannot be written
// wait for the next timer.
func TestUsageStatsKeepsFailedCounts(t *testing.T) {
	db, _ := openTestDB(t)
	u := newUsageStats(db)
	var fire []func()
	u.afterFunc = func(_ time.Duration, f func()) *time.Timer {
		fire = append(fire, f)
		return time.NewTimer(time.Hour)
	}
	// A negative count violates the CHECK of usage_stats.
	u.add(models.UsageStat{BucketStart: 900, Downloads: -1})
	fire[0]()
	if len(fire) != 2 {
		t.Fatalf("timers = %d, want a new timer after the failure", len(fire))
	}
	u.mu.Lock()
	pending := u.pending[900]
	u.mu.Unlock()
	if pending.Downloads != -1 {
		t.Errorf("pending = %+v, want the failed counts", pending)
	}
}
