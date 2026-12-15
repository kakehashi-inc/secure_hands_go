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

// GetStorageBackendByLocation returns the backend of kind at the stored
// location, or sql.ErrNoRows.
func GetStorageBackendByLocation(ctx context.Context, q Querier, kind, location string) (StorageBackend, error) {
	return scanStorageBackend(q.QueryRowContext(ctx,
		`SELECT `+storageBackendColumns+` FROM storage_backends WHERE kind = ? AND location = ?`, kind, location))
}

// StorageBackendNameExists reports whether a backend is named name.
func StorageBackendNameExists(ctx context.Context, q Querier, name string) (bool, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM storage_backends WHERE name = ?`, name).Scan(&n)
	return n > 0, err
}

// NextStorageBackendID returns the id that the next inserted backend gets
// (the AUTOINCREMENT sequence, which never reuses an id).
func NextStorageBackendID(ctx context.Context, q Querier) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx,
		`SELECT max(coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'storage_backends'), 0),
		            coalesce((SELECT max(id) FROM storage_backends), 0)) + 1`).Scan(&id)
	return id, err
}

// UpdateStorageBackendConfig replaces the options and the encrypted secret
// of the backend with id and sets updated_at to at.
func UpdateStorageBackendConfig(ctx context.Context, q Querier, id int64, options string, secret []byte, at int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE storage_backends SET options = ?, secret_enc = ?, updated_at = ? WHERE id = ?`, options, secret, at, id)
	return err
}

// SetUploadTargetStorageBackend makes the backend with id the one that
// receives new uploads, and sets updated_at of the rows that change to at.
func SetUploadTargetStorageBackend(ctx context.Context, q Querier, id, at int64) error {
	if _, err := q.ExecContext(ctx,
		`UPDATE storage_backends SET is_upload_target = 0, updated_at = ? WHERE is_upload_target = 1 AND id <> ?`,
		at, id); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx,
		`UPDATE storage_backends SET is_upload_target = 1, updated_at = ? WHERE id = ? AND is_upload_target = 0`, at, id)
	return err
}

// DeleteStorageBackend removes the backend with id. The local backend and
// the upload target cannot be removed.
func DeleteStorageBackend(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM storage_backends WHERE id = ?`, id)
	return err
}

// RewrapStorageBackendSecret replaces the encrypted secret of the storage
// backend with id.
func RewrapStorageBackendSecret(ctx context.Context, q Querier, id int64, secret []byte) error {
	_, err := q.ExecContext(ctx, `UPDATE storage_backends SET secret_enc = ? WHERE id = ?`, secret, id)
	return err
}

// ListStorageBackendSecretsNotOf returns, in id order, up to limit encrypted
// secrets whose first 4 bytes (the key generation) are not head.
func ListStorageBackendSecretsNotOf(ctx context.Context, q Querier, head []byte, limit int) ([]SealedValue, error) {
	return queryRows(ctx, q, scanSealedValue,
		`SELECT id, secret_enc FROM storage_backends WHERE secret_enc IS NOT NULL AND substr(secret_enc, 1, 4) <> ?
		 ORDER BY id LIMIT ?`, head, limit)
}

// ListStorageBackendEncryptedHeads returns the distinct first n bytes of the
// non-NULL secret_enc values.
func ListStorageBackendEncryptedHeads(ctx context.Context, q Querier, n int) ([][]byte, error) {
	return queryRows(ctx, q, scanBytes,
		`SELECT DISTINCT substr(secret_enc, 1, ?) FROM storage_backends WHERE secret_enc IS NOT NULL`, n)
}
