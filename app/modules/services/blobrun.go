package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"secure_hands/app/models"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// TempSpaceError stops a storage move or an encryption of the existing blobs
// before the temporary file of the next blob is written to tmp/uploads,
// when that file would leave the data directory less free space than the
// bytes kept free: upload.min_free_bytes and the bytes that the open
// sessions of the local storage still expect.
type TempSpaceError struct {
	// Need is the size of the temporary file, Free the free bytes of the
	// data directory and Kept the bytes kept free.
	Need, Free, Kept int64
}

func (e *TempSpaceError) Error() string {
	return fmt.Sprintf("not enough free space in the data directory for the next file: %d bytes needed, %d free, "+
		"%d kept free (%s and the open uploads)", e.Need, e.Free, e.Kept, settings.UploadMinFreeBytes)
}

// isTempSpaceError reports whether err is a *TempSpaceError.
func isTempSpaceError(err error) bool {
	_, ok := errors.AsType[*TempSpaceError](err)
	return ok
}

// checkTempSpace returns a *TempSpaceError when a temporary file of size
// bytes would leave the data directory less free space than
// upload.min_free_bytes and the bytes that the open sessions of the local
// storage still expect.
func (s *Files) checkTempSpace(ctx context.Context, size int64) error {
	free, err := s.store.Free()
	if err != nil {
		return err
	}
	pending, err := models.SumPendingUploadBytes(ctx, s.db)
	if err != nil {
		return err
	}
	kept := pending + s.snapshot(ctx).Int(settings.UploadMinFreeBytes)
	if free-kept < size {
		return &TempSpaceError{Need: size, Free: free, Kept: kept}
	}
	return nil
}

// removeUnusedObject removes the object key that was written to backend (the
// storage row backendID) for the blob id, unless the blob now points at it,
// and reports whether it does. The blob is read again even when ctx has
// ended. When it cannot be read, the object is kept; maintenance verify
// reports the objects that no blob uses.
func (s *Files) removeUnusedObject(ctx context.Context, backend storage.Backend, backendID, id int64, key string) bool {
	work := context.WithoutCancel(ctx)
	blob, err := models.GetBlob(work, s.db, id)
	switch {
	case err == nil && blob.StorageBackendID == backendID && blob.ObjectKey == key:
		return true
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		slog.Warn("failed to read a blob; its unused new object is kept", "blob", id, "key", key, "error", err)
		return false
	}
	if err := backend.Delete(work, key); err != nil {
		slog.Warn("failed to remove an unused new object", "blob", id, "key", key, "error", err)
	}
	return false
}

// finishBlobRun audits a run of action that changed blobs blobs, with
// details, also when it stops with cause, and returns cause, or the failure
// to audit.
func (s *Files) finishBlobRun(ctx context.Context, actor *Actor, action string, blobs int64, details map[string]any, cause error) error {
	if blobs == 0 {
		return cause
	}
	err := s.audit.Record(context.WithoutCancel(ctx), s.db, actor, AuditEvent{Action: action, Details: details})
	s.recompute()
	if cause != nil {
		return cause
	}
	return err
}
