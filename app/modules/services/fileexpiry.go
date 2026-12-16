package services

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// Deletion of stored objects (storage_garbage).
const (
	// garbageBatchRows is the most rows that one round takes at a time.
	garbageBatchRows = 100
	// garbageOpTimeout bounds one deletion or abort.
	garbageOpTimeout = 60 * time.Second
	// garbageWarnEvery is how often a row that keeps failing is warned
	// about again.
	garbageWarnEvery = 24 * time.Hour
)

// garbageRetryWaits are the waits, in seconds, after the first, second,
// third and every later failure of a row of storage_garbage.
var garbageRetryWaits = []int64{60, 300, 1800, 3600}

// garbageRetryWait returns the wait after a failure of a row that failed
// attempts times before.
func garbageRetryWait(attempts int64) int64 {
	return garbageRetryWaits[min(attempts, int64(len(garbageRetryWaits)-1))]
}

// garbageWarnings remembers, in memory, when each failing row of
// storage_garbage was last warned about.
type garbageWarnings struct {
	mu   sync.Mutex
	last map[int64]time.Time
}

// due reports whether the failing row id is to be warned about at now, and
// records it.
func (g *garbageWarnings) due(id int64, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if at, ok := g.last[id]; ok && now.Sub(at) < garbageWarnEvery {
		return false
	}
	if g.last == nil {
		g.last = map[int64]time.Time{}
	}
	g.last[id] = now
	return true
}

// forget drops the row id.
func (g *garbageWarnings) forget(id int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.last, id)
}

// filesExpiry is the expiry target of the files, the file request links
// and the uploads: the end of the deletion grace period of the files, the
// removal of expired and exhausted files and of the received files past
// their retention, the end of the deletion grace period of the links, the
// deletion of stored objects, the expiry of open upload sessions, the
// removal of the rows of finished sessions, the retry of completions that
// stopped, and the removal of temporary files of aborted sessions.
type filesExpiry struct {
	s *Files
}

func (e *filesExpiry) name() string { return "files" }

func (e *filesExpiry) next(ctx context.Context, now int64) (int64, bool, error) {
	db := e.s.db
	if e.s.sweepTemp.Load() {
		return now, true, nil
	}
	var best int64
	found := false
	consider := func(at *int64, delay int64, err error) error {
		if err == nil && at != nil && (!found || *at+delay < best) {
			best, found = *at+delay, true
		}
		return err
	}
	at, err := models.OldestDeletedFileAt(ctx, db)
	if err := consider(at, FileDeleteGrace, err); err != nil {
		return 0, false, err
	}
	at, err = models.NextFilePurgeAt(ctx, db)
	if err := consider(at, 0, err); err != nil {
		return 0, false, err
	}
	at, err = models.NextStorageGarbageAt(ctx, db)
	if err := consider(at, 0, err); err != nil {
		return 0, false, err
	}
	at, err = models.NextUploadExpiry(ctx, db)
	if err := consider(at, 0, err); err != nil {
		return 0, false, err
	}
	at, err = models.OldestFinishedUploadAt(ctx, db)
	if err := consider(at, UploadRowRetention, err); err != nil {
		return 0, false, err
	}
	at, err = models.OldestCompletingUploadAt(ctx, db)
	if err := consider(at, UploadRetryDelay, err); err != nil {
		return 0, false, err
	}
	at, err = models.OldestDeletedFileRequestAt(ctx, db)
	if err := consider(at, FileDeleteGrace, err); err != nil {
		return 0, false, err
	}
	if days := e.s.snapshot(ctx).Int(settings.RequestsReceivedRetentionDays); days > 0 {
		at, err = models.OldestReceivedFileAt(ctx, db)
		if err := consider(at, days*86400, err); err != nil {
			return 0, false, err
		}
	}
	return best, found, nil
}

func (e *filesExpiry) run(ctx context.Context, now int64) error {
	s := e.s
	steps := []func(context.Context, int64) error{
		s.removeDeleted, s.purgeFiles, s.retainReceived, s.purgeRequests, s.deleteGarbage, s.expireUploads,
		s.removeFinishedUploads, s.retryCompletions, s.sweepTemps,
	}
	for _, step := range steps {
		if err := step(ctx, now); err != nil {
			return err
		}
	}
	return nil
}

// removeDeleted removes the files whose deletion grace period ended at now.
func (s *Files) removeDeleted(ctx context.Context, now int64) error {
	for {
		var n int
		err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
			ids, err := models.ListDeletedFileIDs(ctx, tx, now-FileDeleteGrace, ExpiryBatchRows)
			if err != nil {
				return err
			}
			n = len(ids)
			files, err := models.ListFilesByIDs(ctx, tx, ids)
			if err != nil {
				return err
			}
			for i := range files {
				ev, err := receivedFileEvent(ctx, tx, &files[i])
				if err != nil {
					return err
				}
				if err := models.DeleteFile(ctx, tx, files[i].ID); err != nil {
					return err
				}
				audit.notify(ev)
			}
			return nil
		})
		if err != nil || n < ExpiryBatchRows {
			return err
		}
	}
}

// retainReceived removes, while requests.received_retention_days is above
// 0, the received files in any state that were received that many days
// before now or earlier, and audits each removal (file.purge, reason
// retention).
func (s *Files) retainReceived(ctx context.Context, now int64) error {
	days := s.snapshot(ctx).Int(settings.RequestsReceivedRetentionDays)
	if days <= 0 {
		return nil
	}
	cutoff := now - days*86400 + 1
	for {
		var n int
		err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
			files, err := models.ListReceivedFilesBefore(ctx, tx, cutoff, ExpiryBatchRows)
			if err != nil {
				return err
			}
			n = len(files)
			for i := range files {
				f := &files[i]
				ev, err := receivedFileEvent(ctx, tx, f)
				if err != nil {
					return err
				}
				if err := models.DeleteFile(ctx, tx, f.ID); err != nil {
					return err
				}
				if err := audit.add(ctx, tx, nil, AuditEvent{Action: ActionFilePurge, TargetType: TargetFile, TargetID: f.ID,
					Details: map[string]any{"reason": "retention"}}); err != nil {
					return err
				}
				audit.notify(ev)
			}
			return nil
		})
		if err != nil || n < ExpiryBatchRows {
			return err
		}
	}
}

// purgeRequests removes the links whose deletion grace period ended at
// now (purgeRequest).
func (s *Files) purgeRequests(ctx context.Context, now int64) error {
	for {
		links, err := models.ListDeletedFileRequests(ctx, s.db, now-FileDeleteGrace, ExpiryBatchRows)
		if err != nil {
			return err
		}
		for i := range links {
			if err := s.purgeRequest(ctx, links[i].ID); err != nil {
				return err
			}
		}
		if len(links) < ExpiryBatchRows {
			return nil
		}
	}
}

// purgeRequest removes the deleted link with id: the files that are still
// on it, ExpiryBatchRows at a time with file.changed for each, and then, in
// one transaction, the rows of its sessions (open ones are aborted first)
// and the link with its members and keys, audited as request.purge. A link
// restored in the meantime is kept.
func (s *Files) purgeRequest(ctx context.Context, id int64) error {
	for {
		var n int
		err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
			files, err := models.ListRequestFiles(ctx, tx, id, ExpiryBatchRows)
			if err != nil {
				return err
			}
			r, err := models.GetFileRequest(ctx, tx, id)
			if err != nil || r.DeletedAt == nil {
				return err
			}
			n = len(files)
			for i := range files {
				ev := fileEvent(&files[i])
				if err := receivedAudience(ctx, tx, &ev, &r); err != nil {
					return err
				}
				if err := models.DeleteFile(ctx, tx, files[i].ID); err != nil {
					return err
				}
				audit.notify(ev)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if n < ExpiryBatchRows {
			break
		}
	}
	var aborted int64
	err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		r, err := models.GetFileRequest(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil || r.DeletedAt == nil {
			return err
		}
		ev, err := requestEvent(ctx, tx, &r)
		if err != nil {
			return err
		}
		if aborted, err = models.AbortRequestUploadSessions(ctx, tx, []int64{id}, CodeUploadRevoked, s.now().Unix()); err != nil {
			return err
		}
		if err := models.DeleteFinishedRequestUploads(ctx, tx, id); err != nil {
			return err
		}
		if err := models.DeleteFileRequest(ctx, tx, id); err != nil {
			return err
		}
		if err := audit.add(ctx, tx, nil, AuditEvent{Action: ActionRequestPurge, TargetType: TargetFileRequest,
			TargetID: id}); err != nil {
			return err
		}
		audit.notify(ev)
		return nil
	})
	if err == nil && aborted > 0 {
		s.RequestSweep()
	}
	return err
}

// purgeFiles removes the files that expired or ran out of downloads, once
// FilePurgeDelay has passed, and audits each removal (file.purge, with the
// reason).
func (s *Files) purgeFiles(ctx context.Context, now int64) error {
	for {
		var n int
		err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
			files, err := models.ListFilePurgeCandidates(ctx, tx, now, ExpiryBatchRows)
			if err != nil {
				return err
			}
			n = len(files)
			for i := range files {
				f := &files[i]
				reason := "exhausted"
				if models.FileExpired(f, now) {
					reason = "expired"
				}
				if err := models.DeleteFile(ctx, tx, f.ID); err != nil {
					return err
				}
				if err := audit.add(ctx, tx, nil, AuditEvent{Action: ActionFilePurge, TargetType: TargetFile, TargetID: f.ID,
					Details: map[string]any{"reason": reason}}); err != nil {
					return err
				}
				audit.notify(fileEvent(f))
			}
			return nil
		})
		if err != nil || n < ExpiryBatchRows {
			return err
		}
	}
}

// deleteGarbage deletes the stored objects queued for deletion whose time
// has come, garbageBatchRows rows at a time, and aborts the S3 multipart
// uploads queued as incomplete_upload (deleting their key afterwards). A
// row that succeeds is removed; a failure counts an attempt, records the
// error and waits garbageRetryWait. Once a backend fails in a round, its
// other due rows of the round are counted as failed without being tried,
// so that an unreachable service does not hold the timer.
func (s *Files) deleteGarbage(ctx context.Context, now int64) error {
	for {
		rows, err := models.ListDueStorageGarbage(ctx, s.db, now, garbageBatchRows)
		if err != nil {
			return err
		}
		down := map[int64]error{}
		for i := range rows {
			g := &rows[i]
			derr, tried := down[g.StorageBackendID], false
			if derr == nil {
				derr, tried = s.removeGarbage(ctx, g), true
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if derr != nil {
					down[g.StorageBackendID] = derr
				}
			}
			err := inTx(ctx, s.db, func(tx *sql.Tx) error {
				if derr == nil {
					return models.DeleteStorageGarbage(ctx, tx, g.ID)
				}
				return models.RecordStorageGarbageFailure(ctx, tx, g.ID, truncateError(derr), now,
					now+garbageRetryWait(g.Attempts))
			})
			if err != nil {
				return err
			}
			s.logGarbage(g, derr, tried)
		}
		if len(rows) < garbageBatchRows {
			return nil
		}
	}
}

// removeGarbage deletes the object of the row g, or for incomplete_upload
// aborts the multipart upload and then deletes the key.
func (s *Files) removeGarbage(ctx context.Context, g *models.StorageGarbage) error {
	ctx, cancel := context.WithTimeout(ctx, garbageOpTimeout)
	defer cancel()
	backend, err := s.backends.Get(ctx, g.StorageBackendID)
	if err != nil {
		return err
	}
	if g.Reason == models.GarbageIncompleteUpload && g.S3UploadID != nil {
		remote, ok := backend.(*storage.S3)
		if !ok {
			return errNotS3
		}
		if err := remote.AbortMultipart(ctx, g.ObjectKey, *g.S3UploadID); err != nil {
			return err
		}
	}
	return backend.Delete(ctx, g.ObjectKey)
}

// logGarbage logs the outcome of the row g: the first failure of a row,
// and again every garbageWarnEvery while it keeps failing, at WARN; a
// success after failures at INFO. A failure that was not tried (its
// backend failed before in the round) is not logged.
func (s *Files) logGarbage(g *models.StorageGarbage, derr error, tried bool) {
	if derr == nil {
		s.garbage.forget(g.ID)
		if g.Attempts > 0 {
			slog.Info("deleted stored object after retries", "garbage", g.ID, "attempts", g.Attempts+1)
		}
		return
	}
	if tried && s.garbage.due(g.ID, s.now()) {
		slog.Warn("failed to delete stored object; will retry", "garbage", g.ID, "backend", g.StorageBackendID,
			"key", g.ObjectKey, "error", derr)
	}
}

// truncateError returns the message of err cut to the 500 characters that
// storage_garbage.last_error holds.
func truncateError(err error) string {
	msg := []rune(err.Error())
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return string(msg)
}

// expireUploads ends the open sessions whose expiry came at now and
// removes their temporary files.
func (s *Files) expireUploads(ctx context.Context, now int64) error {
	for {
		var ended []string
		err := inTx(ctx, s.db, func(tx *sql.Tx) error {
			list, err := models.ListExpiredUploads(ctx, tx, now, ExpiryBatchRows)
			if err != nil {
				return err
			}
			for _, u := range list {
				ok, err := models.FinishUploadSession(ctx, tx, u.ID, models.UploadExpired, nil, now)
				if err != nil {
					return err
				}
				if ok {
					ended = append(ended, u.PublicID)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		s.removeTemps(ended)
		if len(ended) < ExpiryBatchRows {
			return nil
		}
	}
}

// removeFinishedUploads removes the rows of the sessions that finished
// UploadRowRetention seconds before now; their chunks go with them.
func (s *Files) removeFinishedUploads(ctx context.Context, now int64) error {
	_, err := inBatches(ctx, s.db, func(tx *sql.Tx) (int64, error) {
		list, err := models.ListFinishedUploads(ctx, tx, now-UploadRowRetention, ExpiryBatchRows)
		if err != nil {
			return 0, err
		}
		for _, u := range list {
			if err := models.DeleteUploadSession(ctx, tx, u.ID); err != nil {
				return 0, err
			}
		}
		return int64(len(list)), nil
	})
	return err
}

// retryCompletions completes again the sessions that have been completing
// since UploadRetryDelay seconds before now.
func (s *Files) retryCompletions(ctx context.Context, now int64) error {
	return s.retryCompleting(ctx, now-UploadRetryDelay)
}

// retryCompleting completes again the sessions completing since cutoff or
// earlier: from the transaction when the object is in place, from the start
// otherwise. A failure leaves the session failed (internal_error).
func (s *Files) retryCompleting(ctx context.Context, cutoff int64) error {
	list, err := models.ListCompletingUploads(ctx, s.db, cutoff, ExpiryBatchRows)
	if err != nil {
		return err
	}
	for _, u := range list {
		chunks, err := models.ListUploadChunks(ctx, s.db, u.ID)
		if err != nil {
			return err
		}
		work, cancel := context.WithTimeout(ctx, UploadCompleteTimeout)
		_, err = s.finishUpload(work, nil, u.ID, chunks, true)
		cancel()
		if err != nil {
			slog.Warn("failed to complete an upload again", "upload_id", u.ID, "error", err)
		}
	}
	return nil
}

// RequestSweep asks the expiry timer to remove the temporary files of the
// sessions that are no longer open or completing.
func (s *Files) RequestSweep() {
	s.sweepTemp.Store(true)
	s.kick(time.Now().Unix())
}

// sweepTemps removes, when asked, the temporary files without an open or
// completing session.
func (s *Files) sweepTemps(ctx context.Context, _ int64) error {
	if !s.sweepTemp.Swap(false) {
		return nil
	}
	return s.removeOrphanTemps(ctx)
}

// removeOrphanTemps removes the temporary files of uploads that have no
// open or completing session. It leaves the temporary files of storage move
// and storage encrypt-existing that are in use (maintenanceTempInUse).
func (s *Files) removeOrphanTemps(ctx context.Context) error {
	active, err := models.ListActiveUploadPublicIDs(ctx, s.db)
	if err != nil {
		return err
	}
	names, err := s.store.ListUploads()
	if err != nil {
		return err
	}
	for _, name := range names {
		if !slices.Contains(active, tempSession(name)) && !s.maintenanceTempInUse(name) {
			s.removeFile(name)
		}
	}
	return nil
}

// maintenanceTempInUse reports whether name is a temporary file of a storage
// move or an encryption of the existing blobs (move- and encrypt-) that was
// written within VerifyTempMinAge. These commands run in a process of their
// own while the server runs, and write their files without a session; a
// file left unwritten for longer belongs to a run that ended.
func (s *Files) maintenanceTempInUse(name string) bool {
	if !strings.HasPrefix(name, moveTempPrefix) && !strings.HasPrefix(name, encryptTempPrefix) {
		return false
	}
	fi, err := s.store.StatUpload(name)
	return err == nil && fi.ModTime().After(time.Now().Add(-VerifyTempMinAge))
}

// Startup prepares the storage when the server starts, before the expiry
// timer: it opens the S3 storages (warning about the ones that cannot be
// opened or are reached over plain HTTP), completes again every completing
// session, then removes the temporary files without an open or completing
// session (removeOrphanTemps) and the temporary directories of imports.
func (s *Files) Startup(ctx context.Context) error {
	if err := s.backends.Prepare(ctx); err != nil {
		return err
	}
	if err := s.retryCompleting(ctx, s.now().Unix()); err != nil {
		return err
	}
	if err := s.removeOrphanTemps(ctx); err != nil {
		return err
	}
	return s.store.RemoveImports()
}
