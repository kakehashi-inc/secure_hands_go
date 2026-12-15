package models

import "context"

// Kinds of storage_backends.kind.
const (
	StorageKindLocal = "local"
	StorageKindS3    = "s3"
)

// LocalStorageBackendID is the id of the local storage backend, created with
// the schema.
const LocalStorageBackendID = 1

// StorageBackend is one row of storage_backends: a place where object data is
// stored. Kind, Name and Location never change.
type StorageBackend struct {
	ID             int64
	Kind           string
	Name           string
	Location       string // normalized JSON; "{}" for the local backend
	Options        string // JSON
	SecretEnc      []byte
	IsUploadTarget bool
	CreatedAt      int64
	UpdatedAt      *int64
}

const storageBackendColumns = `id, kind, name, location, options, secret_enc, is_upload_target,
	created_at, updated_at`

func scanStorageBackend(r rowScanner) (StorageBackend, error) {
	var b StorageBackend
	err := r.Scan(&b.ID, &b.Kind, &b.Name, &b.Location, &b.Options, &b.SecretEnc,
		&b.IsUploadTarget, &b.CreatedAt, &b.UpdatedAt)
	return b, err
}

// InsertStorageBackend adds b and sets b.ID.
func InsertStorageBackend(ctx context.Context, q Querier, b *StorageBackend) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO storage_backends (kind, name, location, options, secret_enc, is_upload_target,
		     created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		b.Kind, b.Name, b.Location, b.Options, b.SecretEnc, b.IsUploadTarget, b.CreatedAt, b.UpdatedAt)
	if err != nil {
		return err
	}
	b.ID = id
	return nil
}

// GetStorageBackend returns the backend with id, or sql.ErrNoRows.
func GetStorageBackend(ctx context.Context, q Querier, id int64) (StorageBackend, error) {
	return scanStorageBackend(q.QueryRowContext(ctx,
		`SELECT `+storageBackendColumns+` FROM storage_backends WHERE id = ?`, id))
}

// GetUploadTargetStorageBackend returns the backend that receives new
// uploads, or sql.ErrNoRows.
func GetUploadTargetStorageBackend(ctx context.Context, q Querier) (StorageBackend, error) {
	return scanStorageBackend(q.QueryRowContext(ctx,
		`SELECT `+storageBackendColumns+` FROM storage_backends WHERE is_upload_target = 1`))
}

// ListStorageBackends returns every backend ordered by id.
func ListStorageBackends(ctx context.Context, q Querier) ([]StorageBackend, error) {
	return queryRows(ctx, q, scanStorageBackend,
		`SELECT `+storageBackendColumns+` FROM storage_backends ORDER BY id`)
}

// DeleteStorageBackend removes the backend with id. The local backend and
// the upload target cannot be removed.
func DeleteStorageBackend(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM storage_backends WHERE id = ?`, id)
	return err
}

// ListStorageBackendEncryptedHeads returns the distinct first n bytes of the
// non-NULL secret_enc values.
func ListStorageBackendEncryptedHeads(ctx context.Context, q Querier, n int) ([][]byte, error) {
	return queryRows(ctx, q, scanBytes,
		`SELECT DISTINCT substr(secret_enc, 1, ?) FROM storage_backends WHERE secret_enc IS NOT NULL`, n)
}
