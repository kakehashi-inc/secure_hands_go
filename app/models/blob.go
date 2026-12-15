package models

import "context"

// Blob is one row of blobs: one stored object. RefCount is the number of
// files rows that point to it and is maintained by the files triggers; a
// blob is removed, and its object queued in storage_garbage, when it drops
// to 0.
type Blob struct {
	ID               int64
	StorageBackendID int64
	ObjectKey        string // 32 lowercase hex characters
	ContentSize      int64
	StoredSize       int64
	StoredDigest     string
	DigestChunkBytes int64
	ServerHeader     []byte
	KEKID            *int64
	WrappedDEK       []byte
	E2EHeader        []byte
	RefCount         int64
	CreatedAt        int64
}

const blobColumns = `id, storage_backend_id, object_key, content_size, stored_size, stored_digest,
	digest_chunk_bytes, server_header, kek_id, wrapped_dek, e2e_header, ref_count, created_at`

func scanBlob(r rowScanner) (Blob, error) {
	var b Blob
	err := r.Scan(&b.ID, &b.StorageBackendID, &b.ObjectKey, &b.ContentSize, &b.StoredSize,
		&b.StoredDigest, &b.DigestChunkBytes, &b.ServerHeader, &b.KEKID, &b.WrappedDEK,
		&b.E2EHeader, &b.RefCount, &b.CreatedAt)
	return b, err
}

// InsertBlob adds b with no reference and sets b.ID and b.RefCount.
func InsertBlob(ctx context.Context, q Querier, b *Blob) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO blobs (storage_backend_id, object_key, content_size, stored_size, stored_digest,
		     digest_chunk_bytes, server_header, kek_id, wrapped_dek, e2e_header, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.StorageBackendID, b.ObjectKey, b.ContentSize, b.StoredSize, b.StoredDigest,
		b.DigestChunkBytes, b.ServerHeader, b.KEKID, b.WrappedDEK, b.E2EHeader, b.CreatedAt)
	if err != nil {
		return err
	}
	b.ID, b.RefCount = id, 0
	return nil
}

// GetBlob returns the blob with id, or sql.ErrNoRows.
func GetBlob(ctx context.Context, q Querier, id int64) (Blob, error) {
	return scanBlob(q.QueryRowContext(ctx, `SELECT `+blobColumns+` FROM blobs WHERE id = ?`, id))
}

// DeleteBlob removes the blob with id and queues its object for deletion. A
// blob that files still point to cannot be removed.
func DeleteBlob(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM blobs WHERE id = ?`, id)
	return err
}

// ListBlobKEKIDs returns the distinct kek_id values of the blobs that have
// one.
func ListBlobKEKIDs(ctx context.Context, q Querier) ([]int64, error) {
	return queryRows(ctx, q, scanInt64, `SELECT DISTINCT kek_id FROM blobs WHERE kek_id IS NOT NULL`)
}

// ListBlobsByIDs returns the blobs with ids, in no particular order.
func ListBlobsByIDs(ctx context.Context, q Querier, ids []int64) ([]Blob, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryRows(ctx, q, scanBlob,
		`SELECT `+blobColumns+` FROM blobs WHERE id IN (SELECT value FROM json_each(?))`, int64sJSON(ids))
}
