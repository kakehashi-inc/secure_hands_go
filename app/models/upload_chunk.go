package models

import "context"

// UploadChunk is one row of upload_chunks: a received chunk of an upload
// session.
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

// ListUploadChunks returns the chunks of the session ordered by index.
func ListUploadChunks(ctx context.Context, q Querier, uploadSessionID int64) ([]UploadChunk, error) {
	return queryRows(ctx, q, func(r rowScanner) (UploadChunk, error) {
		var c UploadChunk
		err := r.Scan(&c.UploadSessionID, &c.ChunkIndex, &c.ReceivedSize, &c.ReceivedSHA256,
			&c.StoredSHA256, &c.ETag, &c.ReceivedAt)
		return c, err
	}, `SELECT upload_session_id, chunk_index, received_size, received_sha256, stored_sha256, etag,
	           received_at
	      FROM upload_chunks WHERE upload_session_id = ? ORDER BY chunk_index`, uploadSessionID)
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
