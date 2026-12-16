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

// SetBlobDataKey stores the server-side encryption of the blob with id: its
// SHC1 header and its data key wrapped with the key generation kekID.
func SetBlobDataKey(ctx context.Context, q Querier, id int64, header []byte, kekID int64, wrapped []byte) error {
	_, err := q.ExecContext(ctx,
		`UPDATE blobs SET server_header = ?, kek_id = ?, wrapped_dek = ? WHERE id = ?`, header, kekID, wrapped, id)
	return err
}

// RewrapBlobDataKey replaces the wrapped data key of the blob with id by
// wrapped, of the key generation kekID.
func RewrapBlobDataKey(ctx context.Context, q Querier, id, kekID int64, wrapped []byte) error {
	_, err := q.ExecContext(ctx, `UPDATE blobs SET kek_id = ?, wrapped_dek = ? WHERE id = ?`, kekID, wrapped, id)
	return err
}

// ListBlobDataKeysNotOf returns, in id order, up to limit wrapped data keys
// of blobs whose key generation is not gen.
func ListBlobDataKeysNotOf(ctx context.Context, q Querier, gen int64, limit int) ([]SealedValue, error) {
	return queryRows(ctx, q, scanSealedValue,
		`SELECT id, wrapped_dek FROM blobs WHERE kek_id IS NOT NULL AND kek_id <> ? ORDER BY id LIMIT ?`, gen, limit)
}

// NextPlainBlob returns the blob of the storage backend with the lowest id
// above afterID that has no server-side encryption, or sql.ErrNoRows.
func NextPlainBlob(ctx context.Context, q Querier, backendID, afterID int64) (Blob, error) {
	return scanBlob(q.QueryRowContext(ctx,
		`SELECT `+blobColumns+` FROM blobs WHERE server_header IS NULL AND storage_backend_id = ? AND id > ?
		 ORDER BY id LIMIT 1`, backendID, afterID))
}

// CountPlainBlobs returns the number and the total content size of the
// blobs of the storage backend that have no server-side encryption.
func CountPlainBlobs(ctx context.Context, q Querier, backendID int64) (n, bytes int64, err error) {
	err = q.QueryRowContext(ctx,
		`SELECT COUNT(*), coalesce(sum(content_size), 0) FROM blobs
		 WHERE server_header IS NULL AND storage_backend_id = ?`, backendID).Scan(&n, &bytes)
	return n, bytes, err
}

// BlobUsage is the number of blobs of a storage backend and the total of
// their stored sizes.
type BlobUsage struct {
	Count int64
	Bytes int64
}

// ListBlobUsageByBackend returns the usage of every storage backend that
// has blobs, by the id of the backend.
func ListBlobUsageByBackend(ctx context.Context, q Querier) (map[int64]BlobUsage, error) {
	type row struct {
		id int64
		u  BlobUsage
	}
	rows, err := queryRows(ctx, q, func(r rowScanner) (row, error) {
		var x row
		err := r.Scan(&x.id, &x.u.Count, &x.u.Bytes)
		return x, err
	}, `SELECT storage_backend_id, COUNT(*), coalesce(sum(stored_size), 0) FROM blobs GROUP BY storage_backend_id`)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]BlobUsage, len(rows))
	for _, x := range rows {
		out[x.id] = x.u
	}
	return out, nil
}

// EncryptedBlob is the stored object of a blob encrypted on the server: its
// key, SHC1 header, wrapped data key and the size and digest of the object.
type EncryptedBlob struct {
	ObjectKey        string
	ServerHeader     []byte
	KEKID            int64
	WrappedDEK       []byte
	StoredSize       int64
	StoredDigest     string
	DigestChunkBytes int64
}

// SetBlobEncrypted makes e the stored object of the blob with id, provided
// that the blob still has no server-side encryption and its object key is
// oldKey, and reports whether it did. The old object is queued for deletion
// by the schema trigger.
func SetBlobEncrypted(ctx context.Context, q Querier, id int64, oldKey string, e EncryptedBlob) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE blobs SET object_key = ?, server_header = ?, kek_id = ?, wrapped_dek = ?, stored_size = ?,
		     stored_digest = ?, digest_chunk_bytes = ?
		 WHERE id = ? AND object_key = ? AND server_header IS NULL`,
		e.ObjectKey, e.ServerHeader, e.KEKID, e.WrappedDEK, e.StoredSize, e.StoredDigest, e.DigestChunkBytes,
		id, oldKey)
	return n == 1, err
}

// ListBlobsByIDs returns the blobs with ids, in no particular order.
func ListBlobsByIDs(ctx context.Context, q Querier, ids []int64) ([]Blob, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryRows(ctx, q, scanBlob,
		`SELECT `+blobColumns+` FROM blobs WHERE id IN (SELECT value FROM json_each(?))`, int64sJSON(ids))
}

// ListBlobsAfter returns, in id order, up to limit blobs whose id is above
// afterID.
func ListBlobsAfter(ctx context.Context, q Querier, afterID int64, limit int) ([]Blob, error) {
	return queryRows(ctx, q, scanBlob,
		`SELECT `+blobColumns+` FROM blobs WHERE id > ? ORDER BY id LIMIT ?`, afterID, limit)
}

// BlobKeyExists reports whether a blob of any storage backend has the
// object key. The condition on storage_backend_id lets the lookup use the
// unique index of (storage_backend_id, object_key) once per backend.
func BlobKeyExists(ctx context.Context, q Querier, key string) (bool, error) {
	var found bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM blobs
		                 WHERE storage_backend_id IN (SELECT id FROM storage_backends) AND object_key = ?)`,
		key).Scan(&found)
	return found, err
}

// CountBlobsOfKEK returns the number of blobs whose data key is wrapped
// with the key generation gen.
func CountBlobsOfKEK(ctx context.Context, q Querier, gen int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM blobs WHERE kek_id = ?`, gen).Scan(&n)
	return n, err
}

// BlobRefMismatch is a blob whose ref_count differs from the number of the
// files rows that point to it.
type BlobRefMismatch struct {
	ID       int64
	RefCount int64
	Files    int64
}

// ListBlobRefMismatches returns, in id order, the blobs whose ref_count
// differs from the number of the files rows that point to them.
func ListBlobRefMismatches(ctx context.Context, q Querier) ([]BlobRefMismatch, error) {
	return queryRows(ctx, q, func(r rowScanner) (BlobRefMismatch, error) {
		var m BlobRefMismatch
		err := r.Scan(&m.ID, &m.RefCount, &m.Files)
		return m, err
	}, `SELECT b.id, b.ref_count, COUNT(f.id) FROM blobs b LEFT JOIN files f ON f.blob_id = b.id
	     GROUP BY b.id HAVING b.ref_count <> COUNT(f.id) ORDER BY b.id`)
}

// NextBlobToMove returns the blob with the lowest id above afterID that is
// stored on the storage backend from, or, when from is 0, on any backend
// other than to; sql.ErrNoRows when there is none.
func NextBlobToMove(ctx context.Context, q Querier, to, from, afterID int64) (Blob, error) {
	return scanBlob(q.QueryRowContext(ctx,
		`SELECT `+blobColumns+` FROM blobs
		 WHERE storage_backend_id <> ? AND (? = 0 OR storage_backend_id = ?) AND id > ?
		 ORDER BY id LIMIT 1`, to, from, from, afterID))
}

// CountBlobsToMove returns the number and the total stored size of the
// blobs that NextBlobToMove goes through.
func CountBlobsToMove(ctx context.Context, q Querier, to, from int64) (n, bytes int64, err error) {
	err = q.QueryRowContext(ctx,
		`SELECT COUNT(*), coalesce(sum(stored_size), 0) FROM blobs
		 WHERE storage_backend_id <> ? AND (? = 0 OR storage_backend_id = ?)`, to, from, from).Scan(&n, &bytes)
	return n, bytes, err
}

// MoveBlob makes the object newKey of the storage backend to the stored
// object of the blob with id, provided that it is still the object oldKey
// of the backend from, and reports whether it did. The old object is queued
// for deletion by the schema trigger.
func MoveBlob(ctx context.Context, q Querier, id, from int64, oldKey string, to int64, newKey string) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE blobs SET storage_backend_id = ?, object_key = ?
		 WHERE id = ? AND storage_backend_id = ? AND object_key = ?`, to, newKey, id, from, oldKey)
	return n == 1, err
}

// CountAllPlainBlobs returns the number of blobs of every storage backend
// that have no server-side encryption.
func CountAllPlainBlobs(ctx context.Context, q Querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM blobs WHERE server_header IS NULL`).Scan(&n)
	return n, err
}
