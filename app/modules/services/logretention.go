package services

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// LogRetentionInterval is the shortest time between two runs of the log
// retention: rows and files reach their deadlines continuously, and a file
// that could not be deleted is tried again only after it.
const LogRetentionInterval = time.Hour

// secondsPerDay converts the retention days into seconds.
const secondsPerDay = 86400

// logFileDaysKeys are the settings that give how many days each kind of log
// file is kept.
var logFileDaysKeys = map[modules.LogKind]string{
	modules.LogApp:    settings.LogsAppFileDays,
	modules.LogError:  settings.LogsErrorFileDays,
	modules.LogAuth:   settings.LogsAuthFileDays,
	modules.LogAccess: settings.LogsAccessFileDays,
	modules.LogAudit:  settings.LogsAuditFileDays,
}

// retentionDays are the retention settings of one run.
type retentionDays struct {
	ip    int64 // logs.ip_retention_days
	rows  int64 // logs.retention_days
	files map[modules.LogKind]int64
}

// fileDays returns the days kind is kept.
func (d retentionDays) fileDays(kind modules.LogKind) int {
	return int(d.files[kind])
}

// shorterThan reports whether any of the days of d is shorter than in prev.
func (d retentionDays) shorterThan(prev retentionDays) bool {
	if d.ip < prev.ip || d.rows < prev.rows {
		return true
	}
	for k, v := range d.files {
		if v < prev.files[k] {
			return true
		}
	}
	return false
}

// logTable holds the retention functions of one log table.
type logTable struct {
	oldest   func(context.Context, models.Querier) (*int64, error)
	oldestIP func(context.Context, models.Querier) (*int64, error)
	clearIPs func(context.Context, models.Querier, int64, int) (int64, error)
	delete   func(context.Context, models.Querier, int64, int) (int64, error)
}

// logTables are the log tables of the database.
var logTables = []logTable{
	{models.OldestAccessLogAt, models.OldestAccessLogIPAt, models.ClearAccessLogIPs, models.DeleteAccessLogs},
	{models.OldestAuditLogAt, models.OldestAuditLogIPAt, models.ClearAuditLogIPs, models.DeleteAuditLogs},
}

// logRetention is the expiry target of the log retention:
//   - the ip and user_agent of the access_logs and audit_logs rows become
//     NULL logs.ip_retention_days after occurred_at,
//   - those rows are deleted logs.retention_days after occurred_at,
//   - the log files are deleted logs.<kind>_file_days days after 00:00 of
//     the day after the day of the file (modules.LogFileExpiry).
//
// It runs at most once per LogRetentionInterval: its deadline is the later of
// the earliest of those times and the last run plus the interval. A setting
// that became shorter since the last run lifts that limit once.
type logRetention struct {
	db       *sql.DB
	snapshot func(context.Context) *settings.Snapshot
	files    *modules.LogFiles
	// sleep waits before the second attempt to truncate the WAL.
	sleep func(context.Context, time.Duration)

	lastRun  int64 // UNIX seconds of the last run; 0 before the first
	lastDays retentionDays
}

// newLogRetention returns the log retention of db and files under the
// settings returned by snapshot.
func newLogRetention(db *sql.DB, snapshot func(context.Context) *settings.Snapshot, files *modules.LogFiles) *logRetention {
	return &logRetention{db: db, snapshot: snapshot, files: files, sleep: sleepCtx}
}

// name identifies the target in log lines.
func (r *logRetention) name() string { return "log_retention" }

// days reads the retention settings from the current snapshot.
func (r *logRetention) days(ctx context.Context) retentionDays {
	snap := r.snapshot(ctx)
	d := retentionDays{
		ip:    snap.Int(settings.LogsIPRetentionDays),
		rows:  snap.Int(settings.LogsRetentionDays),
		files: make(map[modules.LogKind]int64, len(logFileDaysKeys)),
	}
	for k, key := range logFileDaysKeys {
		d.files[k] = snap.Int(key)
	}
	return d
}

// next returns the deadline of the log retention.
func (r *logRetention) next(ctx context.Context, _ int64) (int64, bool, error) {
	days := r.days(ctx)
	var at int64
	ok := false
	take := func(t int64) {
		if !ok || t < at {
			at, ok = t, true
		}
	}
	for _, table := range logTables {
		if t, err := table.oldestIP(ctx, r.db); err != nil {
			return 0, false, err
		} else if t != nil {
			take(*t + days.ip*secondsPerDay)
		}
		if t, err := table.oldest(ctx, r.db); err != nil {
			return 0, false, err
		} else if t != nil {
			take(*t + days.rows*secondsPerDay)
		}
	}
	if t, found := r.files.NextExpiry(days.fileDays); found {
		take(t.Unix())
	}
	if ok && r.lastRun != 0 && !days.shorterThan(r.lastDays) {
		at = max(at, r.lastRun+int64(LogRetentionInterval/time.Second))
	}
	return at, ok, nil
}

// run clears the IPs and deletes the rows and files whose time has come at
// now, then truncates the WAL when IPs or rows were removed.
func (r *logRetention) run(ctx context.Context, now int64) error {
	days := r.days(ctx)
	erased := false
	for _, table := range logTables {
		n, err := r.apply(ctx, table.oldestIP, table.clearIPs, now-days.ip*secondsPerDay)
		if err != nil {
			return err
		}
		erased = erased || n > 0
		n, err = r.apply(ctx, table.oldest, table.delete, now-days.rows*secondsPerDay)
		if err != nil {
			return err
		}
		erased = erased || n > 0
	}
	if erased {
		truncateWAL(ctx, r.db, r.sleep)
	}
	r.files.DeleteExpired(time.Unix(now, 0), days.fileDays)
	r.lastRun, r.lastDays = now, days
	return nil
}

// apply runs change in batches on the rows at or before cutoff when the
// oldest such row is at or before it, and returns how many rows changed.
func (r *logRetention) apply(ctx context.Context, oldest func(context.Context, models.Querier) (*int64, error),
	change func(context.Context, models.Querier, int64, int) (int64, error), cutoff int64) (int64, error) {
	t, err := oldest(ctx, r.db)
	if err != nil || t == nil || *t > cutoff {
		return 0, err
	}
	return inBatches(ctx, r.db, func(tx *sql.Tx) (int64, error) {
		return change(ctx, tx, cutoff, ExpiryBatchRows)
	})
}

// truncateWAL writes the WAL back into the database and truncates it, so that
// erased values do not stay in the WAL file. When readers keep the
// checkpoint from completing, it tries once more after a second and then
// leaves the truncation to the next erasure with an INFO line.
func truncateWAL(ctx context.Context, db *sql.DB, sleep func(context.Context, time.Duration)) {
	for attempt := 1; ; attempt++ {
		var busy, logFrames, checkpointed int
		err := db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				slog.Warn("failed to truncate the WAL after erasing log data", "error", err)
			}
			return
		case busy == 0:
			return
		case attempt == 2:
			slog.Info("the WAL is in use and was not truncated after erasing log data; the next erasure truncates it")
			return
		}
		sleep(ctx, time.Second)
	}
}

// sleepCtx waits for d or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
