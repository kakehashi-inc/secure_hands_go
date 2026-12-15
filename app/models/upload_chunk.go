package models

import "context"

// UploadChunk is one row of upload_chunks: a received chunk of an upload
// session. For a session with an S3 multipart upload, a row without ETag is
// a reserved chunk: its content (ReceivedSHA256) is fixed, and its part is
// not known to be sent.
type UploadChunk struct {
	UploadSessionID int64
	ChunkIndex      int64
	ReceivedSize    int64
	ReceivedSHA256  string
	StoredSHA256    string
	ETag            *string // the part ETag of an S3 multipart upload
	ReceivedAt      int64
}

// PutUploadChunk stores c, replacing an earlier row of the same chunk.
func PutUploadChunk(ctx context.Context, q Querier, c UploadChunk) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO upload_chunks (upload_session_id, chunk_index, received_size, received_sha256,
		     stored_sha256, etag, received_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (upload_session_id, chunk_index) DO UPDATE SET
		     received_size = excluded.received_size, received_sha256 = excluded.received_sha256,
		     stored_sha256 = excluded.stored_sha256, etag = excluded.etag,
		     received_at = excluded.received_at`,
		c.UploadSessionID, c.ChunkIndex, c.ReceivedSize, c.ReceivedSHA256, c.StoredSHA256, c.ETag, c.ReceivedAt)
	return err
}

// ListUploadChunks returns the received chunks of the session ordered by
// index, leaving out the reserved chunks of a session with an S3 multipart
// upload.
func ListUploadChunks(ctx context.Context, q Querier, uploadSessionID int64) ([]UploadChunk, error) {
	return queryRows(ctx, q, func(r rowScanner) (UploadChunk, error) {
		var c UploadChunk
		err := r.Scan(&c.UploadSessionID, &c.ChunkIndex, &c.ReceivedSize, &c.ReceivedSHA256,
			&c.StoredSHA256, &c.ETag, &c.ReceivedAt)
		return c, err
	}, `SELECT upload_session_id, chunk_index, received_size, received_sha256, stored_sha256, etag,
	           received_at
	      FROM upload_chunks
	     WHERE upload_session_id = ?1
	       AND (etag IS NOT NULL OR (SELECT s3_upload_id FROM upload_sessions WHERE id = ?1) IS NULL)
	     ORDER BY chunk_index`, uploadSessionID)
}

// ReserveUploadChunk stores c, whose ETag is nil, unless a row of the same
// chunk exists, and returns the row of the chunk that is stored.
func ReserveUploadChunk(ctx context.Context, q Querier, c UploadChunk) (UploadChunk, error) {
	if _, err := q.ExecContext(ctx,
		`INSERT INTO upload_chunks (upload_session_id, chunk_index, received_size, received_sha256,
		     stored_sha256, etag, received_at)
		 VALUES (?, ?, ?, ?, ?, NULL, ?)
		 ON CONFLICT (upload_session_id, chunk_index) DO NOTHING`,
		c.UploadSessionID, c.ChunkIndex, c.ReceivedSize, c.ReceivedSHA256, c.StoredSHA256, c.ReceivedAt); err != nil {
		return UploadChunk{}, err
	}
	return GetUploadChunk(ctx, q, c.UploadSessionID, c.ChunkIndex)
}

// GetUploadChunk returns the chunk index of the session, or sql.ErrNoRows.
func GetUploadChunk(ctx context.Context, q Querier, uploadSessionID, index int64) (UploadChunk, error) {
	var c UploadChunk
	err := q.QueryRowContext(ctx,
		`SELECT upload_session_id, chunk_index, received_size, received_sha256, stored_sha256, etag, received_at
		   FROM upload_chunks WHERE upload_session_id = ? AND chunk_index = ?`, uploadSessionID, index).
		Scan(&c.UploadSessionID, &c.ChunkIndex, &c.ReceivedSize, &c.ReceivedSHA256, &c.StoredSHA256, &c.ETag,
			&c.ReceivedAt)
	return c, err
}
