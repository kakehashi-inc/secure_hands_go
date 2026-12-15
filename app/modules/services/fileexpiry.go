package services

import (
	"context"
	"database/sql"
	"log/slog"
	"slices"
	"time"

	"secure_hands/app/models"
)

// Retry of the deletion of stored objects: the wait after a failure
// doubles from garbageRetryBase up to garbageRetryMax.
const (
	garbageRetryBase = 60
	garbageRetryMax  = 86400
)

// filesExpiry is the expiry target of the files and the uploads: the end
// of the deletion grace period, the removal of expired and exhausted files,
// the deletion of stored objects, the expiry of open upload sessions, the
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
	return best, found, nil
}

func (e *filesExpiry) run(ctx context.Context, now int64) error {
	s := e.s
	steps := []func(context.Context, int64) error{
		s.removeDeleted, s.purgeFiles, s.deleteGarbage, s.expireUploads, s.removeFinishedUploads,
		s.retryCompletions, s.sweepTemps,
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
				if err := models.DeleteFile(ctx, tx, files[i].ID); err != nil {
					return err
				}
				audit.notify(fileEvent(&files[i]))
			}
			return nil
		})
		if err != nil || n < ExpiryBatchRows {
			return err
		}
	}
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
// has come; a failure is retried later with a doubling wait.
func (s *Files) deleteGarbage(ctx context.Context, now int64) error {
	for {
		rows, err := models.ListDueStorageGarbage(ctx, s.db, now, ExpiryBatchRows)
		if err != nil {
			return err
		}
		for _, g := range rows {
			derr := s.store.Delete(ctx, g.ObjectKey)
			err := inTx(ctx, s.db, func(tx *sql.Tx) error {
				if derr == nil {
					return models.DeleteStorageGarbage(ctx, tx, g.ID)
				}
				wait := min(int64(garbageRetryBase)<<min(g.Attempts, 20), garbageRetryMax)
				return models.RecordStorageGarbageFailure(ctx, tx, g.ID, derr.Error(), now, now+wait)
			})
			if derr != nil {
				slog.Warn("failed to delete a stored object", "garbage_id", g.ID, "error", derr)
			}
			if err != nil {
				return err
			}
		}
		if len(rows) < ExpiryBatchRows {
			return nil
		}
	}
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
		for _, id := range ended {
			s.removeTemp(id)
		}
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
// open or completing session.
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
		if !slices.Contains(active, name) {
			s.removeTemp(name)
		}
	}
	return nil
}

// Startup prepares the storage when the server starts, before the expiry
// timer: it completes again every completing session, then removes the
// temporary files without an open or completing session and the
// temporary directories of imports.
func (s *Files) Startup(ctx context.Context) error {
	if err := s.retryCompleting(ctx, s.now().Unix()); err != nil {
		return err
	}
	if err := s.removeOrphanTemps(ctx); err != nil {
		return err
	}
	return s.store.RemoveImports()
}
