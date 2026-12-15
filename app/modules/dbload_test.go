package modules

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"secure_hands/app/models"
)

// Shape of the database load test.
const (
	dbLoadDuration      = 60 * time.Second
	dbLoadChunkWorkers  = 100
	dbLoadDownloaders   = 100
	dbLoadEventStreams  = 10
	dbLoadLocalWrites   = 50
	dbLoadChunkBytes    = 16 << 10
	dbLoadObjectBytes   = 64 << 10
	dbLoadStreamPeriod  = 500 * time.Millisecond
	dbLoadTimerPeriod   = time.Second
	dbLoadTimerBatch    = 1000
	dbLoadDueSessions   = 1000 // finished upload sessions that fall due per second
	dbLoadDueFiles      = 100  // files whose deletion grace ends per second
	dbLoadBulkFiles     = 1000 // live files that the local writes update
	dbLoadBulkRows      = 100
	dbLoadSessionChunks = 2
)

// loadStats collects the outcome of the database load test.
type loadStats struct {
	mu          sync.Mutex
	beginWaits  map[string][]time.Duration // time to start a write transaction, per source
	holds       map[string][]time.Duration // time from the start to the end of the commit, per source
	stmtTimes   map[string][]time.Duration // time of an autocommit write, per statement
	busy        atomic.Int64
	failures    atomic.Int64
	firstErrors []string
	done        map[string]int64
}

// newLoadStats returns empty statistics.
func newLoadStats() *loadStats {
	return &loadStats{
		beginWaits: map[string][]time.Duration{},
		holds:      map[string][]time.Duration{},
		stmtTimes:  map[string][]time.Duration{},
		done:       map[string]int64{},
	}
}

// fail records err of source as SQLITE_BUSY or as another failure. A
// canceled context at the end of the run is not a failure.
func (s *loadStats) fail(source string, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	if models.IsBusy(err) {
		s.busy.Add(1)
	} else {
		s.failures.Add(1)
	}
	s.mu.Lock()
	if len(s.firstErrors) < 10 {
		s.firstErrors = append(s.firstErrors, source+": "+err.Error())
	}
	s.mu.Unlock()
}

// addStmt records the time d of one autocommit write named name.
func (s *loadStats) addStmt(name string, d time.Duration) {
	s.mu.Lock()
	s.stmtTimes[name] = append(s.stmtTimes[name], d)
	s.mu.Unlock()
}

// count adds n to the operations done under name.
func (s *loadStats) count(name string, n int64) {
	s.mu.Lock()
	s.done[name] += n
	s.mu.Unlock()
}

// loadTx is a write transaction of the load test.
type loadTx struct {
	*sql.Tx
	stats   *loadStats
	source  string
	started time.Time
}

// begin starts a write transaction on db and records how long it waited.
func (s *loadStats) begin(ctx context.Context, db *sql.DB, source string) (*loadTx, error) {
	start := time.Now()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	s.mu.Lock()
	s.beginWaits[source] = append(s.beginWaits[source], started.Sub(start))
	s.mu.Unlock()
	return &loadTx{Tx: tx, stats: s, source: source, started: started}, nil
}

// Commit commits the transaction and records how long it held the write
// lock.
func (tx *loadTx) Commit() error {
	err := tx.Tx.Commit()
	if err == nil {
		tx.stats.mu.Lock()
		tx.stats.holds[tx.source] = append(tx.stats.holds[tx.source], time.Since(tx.started))
		tx.stats.mu.Unlock()
	}
	return err
}

// percentiles formats the 50th and 99th percentiles and the maximum of ds.
func percentiles(ds []time.Duration) string {
	if len(ds) == 0 {
		return "n=0"
	}
	slices.Sort(ds)
	at := func(p float64) time.Duration { return ds[min(len(ds)-1, int(float64(len(ds))*p))] }
	return fmt.Sprintf("n=%d p50=%v p99=%v max=%v", len(ds), at(0.50).Round(time.Microsecond),
		at(0.99).Round(time.Microsecond), ds[len(ds)-1].Round(time.Microsecond))
}

// TestDatabaseLoad runs, in one process for dbLoadDuration, the database
// work of a busy server: 100 parallel chunk uploads, 100 parallel downloads
// of a file without a download limit (with the counting UPDATE and the
// access log row), 10 event streams checking their session and access, the
// expiry timer working through a backlog in 1,000-row transactions, and 50
// writes of the command line in local mode through a second *sql.DB. It
// fails on any SQLITE_BUSY and on any other database error, and logs the
// wait to start a write transaction. Runs only with
// SECURE_HANDS_DB_LOAD_TEST=1.
func TestDatabaseLoad(t *testing.T) {
	if os.Getenv("SECURE_HANDS_DB_LOAD_TEST") != "1" {
		t.Skip("set SECURE_HANDS_DB_LOAD_TEST=1 to run the database load test")
	}
	dir := useDataDir(t)
	useMigrations(t, repoMigrations)
	db, err := OpenDB("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	local, err := OpenDB("")
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()

	objects := filepath.Join(dir, "objects")
	if err := os.Mkdir(objects, 0o700); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Unix() + 2
	seed := seedLoad(t, db, objects, t0)
	for time.Now().Unix() < t0 {
		time.Sleep(10 * time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(context.Background(), dbLoadDuration)
	defer cancel()
	stats := newLoadStats()
	var wg sync.WaitGroup
	for i := range dbLoadChunkWorkers {
		wg.Go(func() { loadChunks(ctx, db, stats, objects, seed.uploads[i]) })
	}
	for range dbLoadDownloaders {
		wg.Go(func() { loadDownloads(ctx, db, stats, objects, seed.shareToken) })
	}
	for i := range dbLoadEventStreams {
		wg.Go(func() { loadEventStream(ctx, db, stats, seed.sessions[i]) })
	}
	wg.Go(func() { loadTimer(ctx, db, stats) })
	wg.Go(func() { loadLocalWrites(ctx, local, stats, seed.bulkFiles) })
	var walMax int64
	wg.Go(func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if fi, err := os.Stat(filepath.Join(dir, DBFileName+"-wal")); err == nil {
					walMax = max(walMax, fi.Size())
				}
			}
		}
	})
	wg.Wait()

	var backlog int64
	if err := db.QueryRow(`SELECT count(*) FROM upload_sessions WHERE finished_at <= ?`,
		time.Now().Unix()-86400-2).Scan(&backlog); err != nil {
		t.Fatal(err)
	}
	t.Logf("database load for %v", dbLoadDuration)
	for _, source := range []string{"chunk", "timer", "local"} {
		t.Logf("  begin wait %-8s %s", source, percentiles(stats.beginWaits[source]))
		t.Logf("  held       %-8s %s", source, percentiles(stats.holds[source]))
	}
	for _, name := range []string{"download.count", "download.log"} {
		t.Logf("  autocommit %-14s %s", name, percentiles(stats.stmtTimes[name]))
	}
	names := make([]string, 0, len(stats.done))
	for name := range stats.done {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		t.Logf("  done %-24s %d", name, stats.done[name])
	}
	t.Logf("  timer backlog at the end %d, largest WAL %d bytes", backlog, walMax)
	t.Logf("  SQLITE_BUSY %d, other errors %d", stats.busy.Load(), stats.failures.Load())
	for _, e := range stats.firstErrors {
		t.Logf("  error: %s", e)
	}
	if stats.busy.Load() != 0 || stats.failures.Load() != 0 {
		t.Errorf("SQLITE_BUSY %d, other errors %d, want none", stats.busy.Load(), stats.failures.Load())
	}
	if stats.done["local.write"] != dbLoadLocalWrites {
		t.Errorf("local writes = %d, want %d", stats.done["local.write"], dbLoadLocalWrites)
	}
}

// loadSeed holds what the workers of the load test use.
type loadSeed struct {
	uploads    []models.UploadSession
	sessions   []models.Session
	shareToken string
	bulkFiles  []int64
}

// loadToken returns a 26-character link token derived from prefix and n.
func loadToken(prefix byte, n int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	b := []byte{prefix}
	for len(b) < 26 {
		b = append(b, alphabet[n%32])
		n /= 32
	}
	return string(b)
}

// seedLoad adds the users, sessions, upload sessions and files of the load
// test, and the backlog that falls due for the expiry timer from t0 on.
func seedLoad(t *testing.T, db *sql.DB, objects string, t0 int64) loadSeed {
	t.Helper()
	ctx := context.Background()
	var seed loadSeed
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", strings.Join(strings.Fields(query), " "), err)
		}
	}
	var users []int64
	for i := range dbLoadEventStreams {
		u := models.User{
			Email: fmt.Sprintf("user%d@example.test", i), DisplayName: "User", Role: models.RoleUser,
			PasswordHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA", Language: "en", Timezone: "UTC",
			CreatedAt: t0, UpdatedAt: t0,
		}
		if err := models.InsertUser(ctx, db, &u); err != nil {
			t.Fatal(err)
		}
		users = append(users, u.ID)
		s := models.Session{
			UserID: u.ID, TokenHash: fmt.Sprintf("%064x", i+1), State: models.SessionActive,
			CSRFSecret: make([]byte, 32), CreatedAt: t0, RotatedAt: t0, LastSeenAt: t0,
			IdleExpiresAt: t0 + 86400, AbsoluteExpiresAt: t0 + 86400,
		}
		if err := models.InsertSession(ctx, db, &s); err != nil {
			t.Fatal(err)
		}
		seed.sessions = append(seed.sessions, s)
	}
	g := models.Group{Name: "load", NameFold: "load", CreatedAt: t0, UpdatedAt: t0}
	if err := models.InsertGroup(ctx, db, &g); err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if err := models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: g.ID, UserID: u, AddedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}

	// The file that every download reads.
	object := make([]byte, dbLoadObjectBytes)
	b := models.Blob{
		StorageBackendID: models.LocalStorageBackendID, ObjectKey: fmt.Sprintf("%032x", 1),
		ContentSize: dbLoadObjectBytes, StoredSize: dbLoadObjectBytes, StoredDigest: fmt.Sprintf("%064x", 1),
		DigestChunkBytes: 65536, CreatedAt: t0,
	}
	if err := models.InsertBlob(ctx, db, &b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(objects, b.ObjectKey), object, 0o600); err != nil {
		t.Fatal(err)
	}
	seed.shareToken = loadToken('d', 1)
	f := models.File{
		ShareToken: &seed.shareToken, OwnerUserID: &users[0], UploadedByUserID: &users[0], BlobID: b.ID,
		Name: "load.bin", NameFold: "load.bin", ContentType: "application/octet-stream",
		TypeCategory: models.TypeOther, SizeBytes: dbLoadObjectBytes, CreatedAt: t0, UpdatedAt: t0,
	}
	if err := models.InsertFile(ctx, db, &f); err != nil {
		t.Fatal(err)
	}

	// The open upload sessions of the chunk workers.
	for i := range dbLoadChunkWorkers {
		u := models.UploadSession{
			PublicID: loadToken('u', i), WriteTokenHash: fmt.Sprintf("%064x", i+1), Kind: models.UploadKindUser,
			UserID: &users[i%len(users)], StorageBackendID: models.LocalStorageBackendID,
			ObjectKey: fmt.Sprintf("%032x", 1000000+i), Name: "upload.bin",
			DeclaredContentType: "application/octet-stream", DeclaredSize: dbLoadChunkBytes << 20,
			ChunkBytes: dbLoadChunkBytes, ChunkCount: 1 << 20, Status: models.UploadOpen,
			CreatedAt: t0, LastActivityAt: t0, ExpiresAt: t0 + 3600,
		}
		if err := models.InsertUploadSession(ctx, db, &u); err != nil {
			t.Fatal(err)
		}
		seed.uploads = append(seed.uploads, u)
	}

	// The backlog of the expiry timer: finished upload sessions whose rows
	// fall due (finished_at + 24 hours) and deleted files whose grace period
	// (deleted_at + 30 seconds) ends, spread over the run, each file on its
	// own blob so that its deletion also queues the object.
	seconds := int(dbLoadDuration / time.Second)
	exec(`
		WITH RECURSIVE s(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM s WHERE i + 1 < ?)
		INSERT INTO upload_sessions (public_id, write_token_hash, kind, user_id, storage_backend_id,
		                             object_key, name, declared_content_type, declared_size, chunk_bytes,
		                             chunk_count, status, created_at, last_activity_at, expires_at,
		                             finished_at)
		SELECT 'f' || replace(replace(replace(replace(printf('%025d', i), '0', 'a'), '1', 'b'), '8', 'c'), '9', 'd'),
		       printf('%064x', i), 'user', ?, 1, printf('%032x', 2000000 + i), 'done.bin', 'text/plain', 10,
		       10, 1, 'completed', ?, ?, ?, ? - 86400 + i / ?
		  FROM s`, seconds*dbLoadDueSessions, users[0], t0-90000, t0-90000, t0-86400, t0, dbLoadDueSessions)
	exec(`
		INSERT INTO upload_chunks (upload_session_id, chunk_index, received_size, received_sha256,
		                           stored_sha256, received_at)
		SELECT s.id, c.value, 10, printf('%064x', s.id), printf('%064x', s.id), s.created_at
		  FROM upload_sessions AS s, json_each(?) AS c
		 WHERE s.status = 'completed'`, chunkIndexes(dbLoadSessionChunks))
	exec(`
		WITH RECURSIVE s(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM s WHERE i + 1 < ?)
		INSERT INTO blobs (storage_backend_id, object_key, content_size, stored_size, stored_digest,
		                   digest_chunk_bytes, created_at)
		SELECT 1, printf('%032x', 3000000 + i), 10, 10, printf('%064x', i), 65536, ? FROM s`,
		seconds*dbLoadDueFiles+dbLoadBulkFiles, t0)
	exec(`
		INSERT INTO files (share_token, owner_user_id, uploaded_by_user_id, blob_id, name, name_fold,
		                   content_type, type_category, size_bytes, created_at, updated_at, deleted_at,
		                   deleted_by_user_id)
		SELECT 'g' || replace(replace(replace(replace(printf('%025d', b.id), '0', 'a'), '1', 'b'), '8', 'c'), '9', 'd'),
		       ?, ?, b.id, 'file.txt', 'file.txt', 'text/plain', 'document', 10, ?, ?,
		       CASE WHEN b.rowid - first.id < ? THEN ? - 30 + (b.rowid - first.id) / ? END,
		       CASE WHEN b.rowid - first.id < ? THEN ? END
		  FROM blobs AS b, (SELECT min(id) AS id FROM blobs WHERE object_key >= printf('%032x', 3000000)) AS first
		 WHERE b.id >= first.id`,
		users[0], users[0], t0-90000, t0-90000, seconds*dbLoadDueFiles, t0, dbLoadDueFiles,
		seconds*dbLoadDueFiles, users[0])
	rows, err := db.QueryContext(ctx, `SELECT id FROM files WHERE deleted_at IS NULL AND id <> ? ORDER BY id`, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		seed.bulkFiles = append(seed.bulkFiles, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seed.bulkFiles) != dbLoadBulkFiles {
		t.Fatalf("bulk files = %d, want %d", len(seed.bulkFiles), dbLoadBulkFiles)
	}
	exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return seed
}

// chunkIndexes returns the JSON array [0, 1, ..., n-1].
func chunkIndexes(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprint(i)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// loadChunks stores chunks of the upload session u until ctx ends: it reads
// the session, writes the chunk to the session's file, then records the
// chunk and the activity in one write transaction.
func loadChunks(ctx context.Context, db *sql.DB, stats *loadStats, objects string, u models.UploadSession) {
	file, err := os.OpenFile(filepath.Join(objects, u.ObjectKey), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		stats.fail("chunk", err)
		return
	}
	defer file.Close()
	data := make([]byte, dbLoadChunkBytes)
	for index := int64(0); ctx.Err() == nil; index++ {
		s, err := models.GetUploadSessionByPublicID(ctx, db, u.PublicID)
		if err != nil {
			stats.fail("chunk", err)
			continue
		}
		if _, err := file.WriteAt(data, (index%64)*dbLoadChunkBytes); err != nil {
			stats.fail("chunk", err)
			continue
		}
		if err := storeChunk(ctx, db, stats, s, index%s.ChunkCount); err != nil {
			stats.fail("chunk", err)
			continue
		}
		stats.count("chunk.put", 1)
	}
}

// storeChunk records chunk index of s and the session's activity.
func storeChunk(ctx context.Context, db *sql.DB, stats *loadStats, s models.UploadSession, index int64) error {
	tx, err := stats.begin(ctx, db, "chunk")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM upload_sessions WHERE id = ?`, s.ID).Scan(&status); err != nil {
		return err
	}
	if status != models.UploadOpen {
		return fmt.Errorf("upload session %d is %s", s.ID, status)
	}
	sum := fmt.Sprintf("%064x", index)
	if err := models.PutUploadChunk(ctx, tx, models.UploadChunk{
		UploadSessionID: s.ID, ChunkIndex: index, ReceivedSize: s.ChunkBytes, ReceivedSHA256: sum,
		StoredSHA256: sum, ReceivedAt: now,
	}); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE upload_sessions SET last_activity_at = ?, expires_at = min(created_at + 86400, ?)
		  WHERE id = ? AND status = 'open'`, now, now+3600, s.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// loadDownloads downloads the file with token until ctx ends: it reads the
// file and its blob, counts the download with one autocommit UPDATE, reads
// the object, and records the completed download in access_logs.
func loadDownloads(ctx context.Context, db *sql.DB, stats *loadStats, objects, token string) {
	for ctx.Err() == nil {
		f, err := models.GetFileByShareToken(ctx, db, token)
		if err != nil {
			stats.fail("download", err)
			continue
		}
		b, err := models.GetBlob(ctx, db, f.BlobID)
		if err != nil {
			stats.fail("download", err)
			continue
		}
		now := time.Now().Unix()
		start := time.Now()
		_, err = db.ExecContext(ctx,
			`UPDATE files SET download_count = download_count + 1, last_downloaded_at = ?,
			        downloads_remaining = downloads_remaining - 1
			  WHERE id = ? AND deleted_at IS NULL AND (downloads_remaining IS NULL OR downloads_remaining > 0)`,
			now, f.ID)
		if err != nil {
			stats.fail("download", err)
			continue
		}
		stats.addStmt("download.count", time.Since(start))
		if _, err := os.ReadFile(filepath.Join(objects, b.ObjectKey)); err != nil {
			stats.fail("download", err)
			continue
		}
		start = time.Now()
		if err := models.InsertAccessLog(ctx, db, &models.AccessLog{
			OccurredAt: now, Event: models.EventFileDownload, FileID: &f.ID, FileName: &f.Name,
		}); err != nil {
			stats.fail("download", err)
			continue
		}
		stats.addStmt("download.log", time.Since(start))
		stats.count("download", 1)
	}
}

// loadEventStream checks the session s and reads the access of its user every
// dbLoadStreamPeriod until ctx ends, as an event stream does when it checks
// its session and before it hands out a notification.
func loadEventStream(ctx context.Context, db *sql.DB, stats *loadStats, s models.Session) {
	tick := time.NewTicker(dbLoadStreamPeriod)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if _, err := models.GetSession(ctx, db, s.ID); err != nil {
			stats.fail("stream", err)
			continue
		}
		if _, err := models.GetUser(ctx, db, s.UserID); err != nil {
			stats.fail("stream", err)
			continue
		}
		if _, err := models.ListUserEffectivePermissions(ctx, db, s.UserID); err != nil {
			stats.fail("stream", err)
			continue
		}
		if _, err := models.ListUserGroupIDs(ctx, db, s.UserID); err != nil {
			stats.fail("stream", err)
			continue
		}
		stats.count("stream.check", 1)
	}
}

// loadTimer wakes every dbLoadTimerPeriod until ctx ends, reads the next
// deadlines through their indexes and processes what is due in
// transactions of at most dbLoadTimerBatch rows: the end of the deletion
// grace of files, the rows of finished upload sessions, and the queued
// objects.
func loadTimer(ctx context.Context, db *sql.DB, stats *loadStats) {
	tick := time.NewTicker(dbLoadTimerPeriod)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		for _, q := range []string{
			`SELECT min(deleted_at) FROM files WHERE deleted_at IS NOT NULL`,
			`SELECT min(finished_at) FROM upload_sessions WHERE finished_at IS NOT NULL`,
			`SELECT min(expires_at) FROM upload_sessions WHERE status = 'open'`,
			`SELECT min(not_before) FROM storage_garbage`,
		} {
			var next sql.NullInt64
			if err := db.QueryRowContext(ctx, q).Scan(&next); err != nil {
				stats.fail("timer", err)
			}
		}
		now := time.Now().Unix()
		for _, step := range []struct {
			name, ids, del string
			arg            int64
		}{
			{"timer.files", `SELECT id FROM files WHERE deleted_at IS NOT NULL AND deleted_at <= ? ORDER BY deleted_at LIMIT ?`,
				`DELETE FROM files WHERE id IN (SELECT value FROM json_each(?))`, now - 30},
			{"timer.uploads", `SELECT id FROM upload_sessions WHERE finished_at IS NOT NULL AND finished_at <= ? ORDER BY finished_at LIMIT ?`,
				`DELETE FROM upload_sessions WHERE id IN (SELECT value FROM json_each(?))`, now - 86400},
			{"timer.garbage", `SELECT id FROM storage_garbage WHERE not_before <= ? ORDER BY not_before LIMIT ?`,
				`DELETE FROM storage_garbage WHERE id IN (SELECT value FROM json_each(?))`, now},
		} {
			for ctx.Err() == nil {
				n, err := timerBatch(ctx, db, stats, step.ids, step.del, step.arg)
				if err != nil {
					stats.fail("timer", err)
					break
				}
				stats.count(step.name, n)
				if n < dbLoadTimerBatch {
					break
				}
			}
		}
	}
}

// timerBatch deletes, in one write transaction, the rows that the ids query
// returns for arg (at most dbLoadTimerBatch) with the del statement, and
// returns how many it deleted.
func timerBatch(ctx context.Context, db *sql.DB, stats *loadStats, ids, del string, arg int64) (int64, error) {
	tx, err := stats.begin(ctx, db, "timer")
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, ids, arg, dbLoadTimerBatch)
	if err != nil {
		return 0, err
	}
	var list []string
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, fmt.Sprint(id))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}
	if _, err := tx.ExecContext(ctx, del, "["+strings.Join(list, ",")+"]"); err != nil {
		return 0, err
	}
	return int64(len(list)), tx.Commit()
}

// loadLocalWrites makes dbLoadLocalWrites writes through db, the second
// *sql.DB that stands for the command line in local mode, spread over the
// run: an upload (blob, file and audit row) alternating with an update of
// dbLoadBulkRows files.
func loadLocalWrites(ctx context.Context, db *sql.DB, stats *loadStats, bulkFiles []int64) {
	start := time.Now()
	period := dbLoadDuration / (dbLoadLocalWrites + 10)
	for i := range dbLoadLocalWrites {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(start.Add(time.Duration(i+1) * period))):
		}
		var err error
		if i%2 == 0 {
			err = localUpload(ctx, db, stats, i)
		} else {
			ids := bulkFiles[(i*dbLoadBulkRows)%len(bulkFiles):][:dbLoadBulkRows]
			err = localBulkUpdate(ctx, db, stats, ids)
		}
		if err != nil {
			stats.fail("local", err)
			continue
		}
		stats.count("local.write", 1)
	}
}

// localUpload adds a blob, a shared file on it and an audit row in one write
// transaction.
func localUpload(ctx context.Context, db *sql.DB, stats *loadStats, n int) error {
	tx, err := stats.begin(ctx, db, "local")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	b := models.Blob{
		StorageBackendID: models.LocalStorageBackendID, ObjectKey: fmt.Sprintf("%032x", 4000000+n),
		ContentSize: 10, StoredSize: 10, StoredDigest: fmt.Sprintf("%064x", n), DigestChunkBytes: 65536,
		CreatedAt: now,
	}
	if err := models.InsertBlob(ctx, tx, &b); err != nil {
		return err
	}
	token := loadToken('l', n)
	f := models.File{
		ShareToken: &token, BlobID: b.ID, Name: "local.txt", NameFold: "local.txt", ContentType: "text/plain",
		TypeCategory: models.TypeDocument, SizeBytes: 10, CreatedAt: now, UpdatedAt: now,
	}
	if err := models.InsertFile(ctx, tx, &f); err != nil {
		return err
	}
	if err := models.InsertAuditLog(ctx, tx, &models.AuditLog{
		OccurredAt: now, ActorType: models.ActorCLILocal, Action: "file.upload", TargetType: new("file"),
		TargetID: &f.ID, Result: models.ResultSuccess,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

// localBulkUpdate sets a new expiry on the files ids in one write
// transaction.
func localBulkUpdate(ctx context.Context, db *sql.DB, stats *loadStats, ids []int64) error {
	tx, err := stats.begin(ctx, db, "local")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = fmt.Sprint(id)
	}
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx,
		`UPDATE files SET expires_at = ?, updated_at = ?, row_version = row_version + 1
		  WHERE id IN (SELECT value FROM json_each(?)) AND deleted_at IS NULL`,
		now+86400, now, "["+strings.Join(list, ",")+"]"); err != nil {
		return err
	}
	return tx.Commit()
}
