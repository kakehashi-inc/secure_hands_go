package services

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// openTestDB returns a migrated database in a private data directory, which
// is also returned.
func openTestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := modules.SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	old := modules.MigrationsFS
	modules.MigrationsFS = os.DirFS("../../..")
	db, err := modules.OpenDB("")
	if err != nil {
		t.Fatalf("OpenDB = %v", err)
	}
	t.Cleanup(func() {
		db.Close()
		modules.MigrationsFS = old
		_ = modules.SetDataDir("")
	})
	return db, dir
}

// loadSnapshot returns a function that reads the settings of db each time.
func loadSnapshot(t *testing.T, db *sql.DB) func(context.Context) *settings.Snapshot {
	return func(ctx context.Context) *settings.Snapshot {
		snap, err := settings.Load(ctx, db)
		if err != nil {
			t.Errorf("settings.Load = %v", err)
			return settings.Defaults()
		}
		return snap
	}
}

// addLogRows adds an access_logs row and an audit_logs row at occurredAt,
// with an IP and a user agent.
func addLogRows(t *testing.T, db *sql.DB, occurredAt int64) {
	t.Helper()
	ctx := context.Background()
	ip, ua := "192.0.2.1", "agent"
	if err := models.InsertAccessLog(ctx, db, &models.AccessLog{OccurredAt: occurredAt, Event: models.EventFileDownload,
		IP: &ip, UserAgent: &ua}); err != nil {
		t.Fatal(err)
	}
	if err := models.InsertAuditLog(ctx, db, &models.AuditLog{OccurredAt: occurredAt, ActorType: models.ActorSystem,
		Action: "file.purge", Result: models.ResultSuccess, IP: &ip, UserAgent: &ua}); err != nil {
		t.Fatal(err)
	}
}

// writeLogFile creates the log file logs/<kind>/<name> in dataDir.
func writeLogFile(t *testing.T, dataDir, kind, name string) string {
	t.Helper()
	p := filepath.Join(dataDir, modules.LogsDirName, kind, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// dayName returns the date of t in the OS time zone as in log file names.
func dayName(t time.Time) string {
	y, m, d := t.Local().Date()
	return fmt.Sprintf("%04d-%02d-%02d", y, m, d)
}

func TestLogRetention(t *testing.T) {
	db, dir := openTestDB(t)
	ctx := context.Background()
	start := time.Now()
	now := start.Unix()
	const day = 86400

	addLogRows(t, db, now-400*day) // both rows deleted
	addLogRows(t, db, now-100*day) // IP cleared (90 days), rows kept (365 days)
	addLogRows(t, db, now-10*day)  // untouched
	oldApp := writeLogFile(t, dir, "app", "app-"+dayName(start.AddDate(0, 0, -40))+".log")
	newError := writeLogFile(t, dir, "error", "error-"+dayName(start)+".log")
	files := modules.OpenLogFiles(dir, nil, modules.LogKinds...)
	r := newLogRetention(db, loadSnapshot(t, db), files)

	// Before the first run the deadline is the earliest one: the IP of the
	// 400-day-old rows.
	if at, ok, err := r.next(ctx, now); err != nil || !ok || at != now-400*day+90*day {
		t.Errorf("next before the first run = %d %v %v", at, ok, err)
	}
	if err := r.run(ctx, now); err != nil {
		t.Fatal(err)
	}
	var rows, withIP int64
	for _, table := range []string{"access_logs", "audit_logs"} {
		if err := db.QueryRow(`SELECT count(*), count(ip) FROM `+table).Scan(&rows, &withIP); err != nil {
			t.Fatal(err)
		}
		if rows != 2 || withIP != 1 {
			t.Errorf("%s: %d rows, %d with an IP; want 2 and 1", table, rows, withIP)
		}
		var ua int64
		if err := db.QueryRow(`SELECT count(*) FROM ` + table + ` WHERE ip IS NULL AND user_agent IS NOT NULL`).Scan(&ua); err != nil || ua != 0 {
			t.Errorf("%s: %d rows keep a user agent without an IP (%v)", table, ua, err)
		}
	}
	if _, err := os.Stat(oldApp); !os.IsNotExist(err) {
		t.Errorf("expired app file: %v", err)
	}
	if _, err := os.Stat(newError); err != nil {
		t.Errorf("current error file: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, modules.DBFileName+"-wal")); err != nil || fi.Size() != 0 {
		t.Errorf("WAL after the erasure: %v %v", fi, err)
	}

	// The earliest deadline left is the IP of the 10-day-old rows.
	if at, ok, err := r.next(ctx, now); err != nil || !ok || at != now-10*day+90*day {
		t.Errorf("next after the run = %d %v %v", at, ok, err)
	}
	// A deadline that has already come waits for an hour after the run.
	addLogRows(t, db, now-91*day)
	if at, ok, err := r.next(ctx, now); err != nil || !ok || at != now+3600 {
		t.Errorf("next within the hour = %d %v %v, want %d", at, ok, err, now+3600)
	}
	// A shorter setting lifts that limit.
	if err := models.SetSetting(ctx, db, settings.LogsIPRetentionDays, "30"); err != nil {
		t.Fatal(err)
	}
	if at, ok, err := r.next(ctx, now); err != nil || !ok || at != now-91*day+30*day {
		t.Errorf("next after a shorter setting = %d %v %v", at, ok, err)
	}
	files.Close()
}

func TestLogRetentionEmpty(t *testing.T) {
	db, dir := openTestDB(t)
	files := modules.OpenLogFiles(dir, nil, modules.LogKinds...)
	r := newLogRetention(db, loadSnapshot(t, db), files)
	if at, ok, err := r.next(context.Background(), time.Now().Unix()); err != nil || ok {
		t.Errorf("next without rows and files = %d %v %v", at, ok, err)
	}
}

func TestExpiryStartsWithLogRetention(t *testing.T) {
	db, dir := openTestDB(t)
	start := time.Now()
	writeLogFile(t, dir, "app", "app-"+dayName(start)+".log")
	files := modules.OpenLogFiles(dir, nil, modules.LogKinds...)
	e := NewExpiry(db, loadSnapshot(t, db), files, nil)
	e.rounds = make(chan struct{}, 1)
	e.Start()
	defer e.Stop()
	waitRound(t, e)
	// The app file of today expires 30 days after tomorrow 00:00.
	y, m, d := start.Date()
	want := time.Date(y, m, d+31, 0, 0, 0, 0, time.Local)
	if at, ok := e.NextAt(); !ok || !at.Equal(want) {
		t.Errorf("NextAt = %v %v, want %v", at, ok, want)
	}
}
