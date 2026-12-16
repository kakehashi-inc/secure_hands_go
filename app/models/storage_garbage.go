package models

import "context"

// Reasons of storage_garbage.reason.
const (
	GarbageUnreferenced     = "unreferenced"
	GarbageRewritten        = "rewritten"
	GarbageIncompleteUpload = "incomplete_upload"
)

// StorageGarbage is one row of storage_garbage: an object to delete from a
// storage backend, or a multipart upload to abort, retried until it
// succeeds.
type StorageGarbage struct {
	ID               int64
	StorageBackendID int64
	ObjectKey        string
	Reason           string
	S3UploadID       *string // set only for incomplete_upload
	EnqueuedAt       int64
	NotBefore        int64
	Attempts         int64
	FirstFailedAt    *int64
	LastError        *string
}

func scanStorageGarbage(r rowScanner) (StorageGarbage, error) {
	var g StorageGarbage
	err := r.Scan(&g.ID, &g.StorageBackendID, &g.ObjectKey, &g.Reason, &g.S3UploadID,
		&g.EnqueuedAt, &g.NotBefore, &g.Attempts, &g.FirstFailedAt, &g.LastError)
	return g, err
}

// InsertStorageGarbage adds g and sets g.ID.
func InsertStorageGarbage(ctx context.Context, q Querier, g *StorageGarbage) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO storage_garbage (storage_backend_id, object_key, reason, s3_upload_id,
		     enqueued_at, not_before, attempts, first_failed_at, last_error)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.StorageBackendID, g.ObjectKey, g.Reason, g.S3UploadID, g.EnqueuedAt, g.NotBefore,
		g.Attempts, g.FirstFailedAt, g.LastError)
	if err != nil {
		return err
	}
	g.ID = id
	return nil
}

// ListDueStorageGarbage returns at most limit rows whose not_before is at or
// before now, the earliest first.
func ListDueStorageGarbage(ctx context.Context, q Querier, now int64, limit int) ([]StorageGarbage, error) {
	return queryRows(ctx, q, scanStorageGarbage,
		`SELECT id, storage_backend_id, object_key, reason, s3_upload_id, enqueued_at, not_before,
		        attempts, first_failed_at, last_error
		   FROM storage_garbage WHERE not_before <= ? ORDER BY not_before, id LIMIT ?`, now, limit)
}

// NextStorageGarbageAt returns the earliest not_before of the rows, or nil
// when there are none.
func NextStorageGarbageAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q, `SELECT not_before FROM storage_garbage ORDER BY not_before LIMIT 1`)
}

// RecordStorageGarbageFailure counts one more failed attempt of the row with
// id: it stores lastError, sets first_failed_at on the first failure and
// moves not_before to notBefore.
func RecordStorageGarbageFailure(ctx context.Context, q Querier, id int64, lastError string, now, notBefore int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE storage_garbage
		    SET attempts = attempts + 1, last_error = ?, first_failed_at = coalesce(first_failed_at, ?),
		        not_before = ?
		  WHERE id = ?`, lastError, now, notBefore, id)
	return err
}

// DeleteStorageGarbage removes the row with id.
func DeleteStorageGarbage(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM storage_garbage WHERE id = ?`, id)
	return err
}

// StorageGarbageKeyExists reports whether the object key is queued for any
// storage backend. The condition on storage_backend_id lets the lookup use
// the unique index of (storage_backend_id, object_key) once per backend.
func StorageGarbageKeyExists(ctx context.Context, q Querier, key string) (bool, error) {
	var found bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM storage_garbage
		                 WHERE storage_backend_id IN (SELECT id FROM storage_backends) AND object_key = ?)`,
		key).Scan(&found)
	return found, err
}

// CountStorageGarbageOfBackend returns the number of rows of the storage
// backend.
func CountStorageGarbageOfBackend(ctx context.Context, q Querier, backendID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM storage_garbage WHERE storage_backend_id = ?`, backendID).Scan(&n)
	return n, err
}

// ListRetriedStorageGarbage returns, in id order, the rows that failed at
// least attempts times.
func ListRetriedStorageGarbage(ctx context.Context, q Querier, attempts int64) ([]StorageGarbage, error) {
	return queryRows(ctx, q, scanStorageGarbage,
		`SELECT id, storage_backend_id, object_key, reason, s3_upload_id, enqueued_at, not_before,
		        attempts, first_failed_at, last_error
		   FROM storage_garbage WHERE attempts >= ? ORDER BY id`, attempts)
}

// CountStorageGarbage returns the number of the queued deletions and of
// those that failed at least failing times.
func CountStorageGarbage(ctx context.Context, q Querier, failing int64) (total, failed int64, err error) {
	err = q.QueryRowContext(ctx,
		`SELECT count(*), coalesce(sum(attempts >= ?), 0) FROM storage_garbage`, failing).Scan(&total, &failed)
	return total, failed, err
}
