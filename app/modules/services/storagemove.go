package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"

	"secure_hands/app/models"
	"secure_hands/app/modules/storage"
)

// Moving the stored objects between storages.
const (
	// ActionStorageMove is the audit action of a run that moved blobs;
	// details blobs, bytes, failed, from (the storages moved from) and to.
	ActionStorageMove = "storage.move"
	// moveTempPrefix starts the name of the temporary file of a blob being
	// moved below tmp/uploads.
	moveTempPrefix = "move-"
)

// errSourceUnavailable fails the blobs of a storage that could not be
// opened; the failure to open it is logged once.
var errSourceUnavailable = errors.New("the storage of the object could not be opened")

// StorageMoveResult is what Files.MoveStorage did, or would do for a dry
// run: the storage moved to, the storages moved from, the blobs moved,
// their total stored size, and the blobs that failed (logged, left where
// they were).
type StorageMoveResult struct {
	To     int64   `json:"to"`
	From   []int64 `json:"from"`
	Blobs  int64   `json:"blobs"`
	Bytes  int64   `json:"bytes"`
	Failed int64   `json:"failed"`
}

// MoveStorage moves, one at a time, the stored objects of the blobs of the
// storage from (0 for every storage other than to) to the storage to (0 for
// the storage of new uploads). For each blob, the stored object is copied
// to a temporary file while it is checked against the stored size and
// digest of the blob, the copy is written to to under a new random key, and
// the object written is read back and checked the same way; then one
// transaction points the blob at the new object, provided that the blob
// still points at the object it was copied from. The old object is queued
// for deletion by the schema trigger, after the delay that lets the
// downloads in progress end. The bytes are moved as they are stored: the
// encryption layers of the blob do not change. It runs while the server
// runs; the blobs are chosen again on every run, so a run that stops
// continues on the next one. A blob that fails, and every blob of a storage
// that cannot be opened, is logged, counted and left where it was, and the
// run goes on; a destination that cannot be opened fails the run. An
// unknown storage, or from equal to to, is validation_failed
// on to or from. A blob whose temporary copy would leave the data directory
// too little free space (checkTempSpace) stops the run with a
// *TempSpaceError, before anything of that blob is written. A dry run only
// counts. A run that moved blobs is audited (storage.move), also when it
// stops. progress, when set, receives the blobs done so far and the total.
// Admins only.
func (s *Files) MoveStorage(ctx context.Context, actor *Actor, to, from int64, dryRun bool, progress func(done, total int64)) (StorageMoveResult, error) {
	if err := RequireAdmin(actor); err != nil {
		return StorageMoveResult{}, err
	}
	target, err := s.moveTarget(ctx, to)
	if err != nil {
		return StorageMoveResult{}, err
	}
	out := StorageMoveResult{To: target.ID, From: []int64{}}
	if from == target.ID {
		return out, Invalid(Field("from", RuleNotAllowed))
	}
	if from != 0 {
		_, err := models.GetStorageBackend(ctx, s.db, from)
		if errors.Is(err, sql.ErrNoRows) {
			return out, Invalid(Field("from", RuleNotAllowed))
		}
		if err != nil {
			return out, err
		}
	}
	total, size, err := models.CountBlobsToMove(ctx, s.db, target.ID, from)
	if err != nil {
		return out, err
	}
	if dryRun {
		out.Blobs, out.Bytes = total, size
		return out, nil
	}
	if total == 0 {
		return out, nil
	}
	dst, err := s.backends.Get(ctx, target.ID)
	if err != nil {
		return out, fmt.Errorf("failed to open the storage %d: %w", target.ID, err)
	}
	sources := map[int64]storage.Backend{}
	var after int64
	for {
		blob, err := models.NextBlobToMove(ctx, s.db, target.ID, from, after)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return out, s.finishMove(ctx, actor, &out, err)
		}
		after = blob.ID
		src, opened := sources[blob.StorageBackendID]
		if !opened {
			if src, err = s.backends.Get(ctx, blob.StorageBackendID); err != nil {
				slog.Error("failed to open a storage to move its objects", "backend", blob.StorageBackendID, "error", err)
				src = nil
			}
			sources[blob.StorageBackendID] = src
		}
		done := false
		if src == nil {
			err = errSourceUnavailable
		} else {
			done, err = s.moveBlob(ctx, src, dst, target.ID, &blob)
		}
		switch {
		case errors.Is(err, errSourceUnavailable):
			out.Failed++
		case isTempSpaceError(err):
			return out, s.finishMove(ctx, actor, &out, err)
		case err != nil:
			if ctx.Err() != nil {
				return out, s.finishMove(ctx, actor, &out, ctx.Err())
			}
			slog.Error("failed to move a stored object", "blob", blob.ID, "from", blob.StorageBackendID,
				"to", target.ID, "error", err)
			out.Failed++
		case done:
			out.Blobs++
			out.Bytes += blob.StoredSize
			if !slices.Contains(out.From, blob.StorageBackendID) {
				out.From = append(out.From, blob.StorageBackendID)
			}
		}
		if progress != nil {
			progress(out.Blobs+out.Failed, total)
		}
	}
	return out, s.finishMove(ctx, actor, &out, nil)
}

// moveTarget returns the storage row id, or the storage of new uploads for
// 0; an unknown id is validation_failed on to.
func (s *Files) moveTarget(ctx context.Context, id int64) (models.StorageBackend, error) {
	if id == 0 {
		return models.GetUploadTargetStorageBackend(ctx, s.db)
	}
	row, err := models.GetStorageBackend(ctx, s.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return row, Invalid(Field("to", RuleNotAllowed))
	}
	return row, err
}

// finishMove audits the run of out when it moved blobs, also when it stops
// with cause, and returns cause, or the failure to audit.
func (s *Files) finishMove(ctx context.Context, actor *Actor, out *StorageMoveResult, cause error) error {
	return s.finishBlobRun(ctx, actor, ActionStorageMove, out.Blobs,
		map[string]any{"blobs": out.Blobs, "bytes": out.Bytes, "failed": out.Failed, "from": out.From, "to": out.To}, cause)
}

// moveBlob copies the object of blob from src to a new object of dst (the
// storage row dstID), checks the copy and records it, reporting false when
// the blob changed meanwhile. Before the copy it checks the free space for
// the temporary file (checkTempSpace). The update that points the blob at
// the new object runs to its end even when ctx ends, since the database
// driver may report a statement that took effect as failed once its context
// is done. The new object is removed unless the blob points at it.
func (s *Files) moveBlob(ctx context.Context, src, dst storage.Backend, dstID int64, blob *models.Blob) (bool, error) {
	if err := s.checkTempSpace(ctx, blob.StoredSize); err != nil {
		return false, err
	}
	key, err := storage.NewObjectKey()
	if err != nil {
		return false, err
	}
	temp := moveTempPrefix + key
	if err := s.copyToTemp(ctx, src, blob, temp); err != nil {
		s.removeFile(temp)
		return false, err
	}
	if err := s.placeTemp(ctx, dst, dstID, temp, key); err != nil {
		s.removeFile(temp)
		return false, err
	}
	done := false
	err = checkStoredObject(ctx, dst, key, blob)
	if err == nil {
		done, err = models.MoveBlob(context.WithoutCancel(ctx), s.db, blob.ID, blob.StorageBackendID, blob.ObjectKey, dstID, key)
	}
	if (err != nil || !done) && s.removeUnusedObject(ctx, dst, dstID, blob.ID, key) {
		return true, nil
	}
	return done, err
}

// copyToTemp writes the object of blob on src to the temporary file temp of
// tmp/uploads, checking it against the stored size and digest of blob.
func (s *Files) copyToTemp(ctx context.Context, src storage.Backend, blob *models.Blob, temp string) error {
	obj, err := src.Open(ctx, blob.ObjectKey)
	if err != nil {
		return err
	}
	defer obj.Close()
	if obj.Size() != blob.StoredSize {
		return fmt.Errorf("the object has %d bytes, the blob %d", obj.Size(), blob.StoredSize)
	}
	if err := s.store.CreateUpload(temp); err != nil {
		return err
	}
	sum := &pieceHasher{size: blob.DigestChunkBytes}
	n, err := s.store.WriteUpload(temp, 0, io.TeeReader(io.LimitReader(obj, blob.StoredSize+1), sum))
	if err != nil {
		return err
	}
	return checkCopy(n, sum, blob)
}

// checkStoredObject reads the object key of backend and checks it against
// the stored size and digest of blob.
func checkStoredObject(ctx context.Context, backend storage.Backend, key string, blob *models.Blob) error {
	obj, err := backend.Open(ctx, key)
	if err != nil {
		return err
	}
	defer obj.Close()
	if obj.Size() != blob.StoredSize {
		return fmt.Errorf("the written object has %d bytes, the blob %d", obj.Size(), blob.StoredSize)
	}
	sum := &pieceHasher{size: blob.DigestChunkBytes}
	n, err := io.Copy(sum, io.LimitReader(obj, blob.StoredSize+1))
	if err != nil {
		return err
	}
	return checkCopy(n, sum, blob)
}

// checkCopy checks that n bytes, hashed by sum, are the stored size and
// digest of blob.
func checkCopy(n int64, sum *pieceHasher, blob *models.Blob) error {
	if n != blob.StoredSize {
		return fmt.Errorf("read %d bytes of an object of %d", n, blob.StoredSize)
	}
	digest, err := sum.digest()
	if err != nil {
		return err
	}
	if digest != blob.StoredDigest {
		return errors.New("the object does not match the digest of the blob")
	}
	return nil
}
