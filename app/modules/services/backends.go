package services

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/storage"
)

// errNotS3 is the answer for a storage backend that is not an S3 backend
// where one is needed.
var errNotS3 = errors.New("the storage backend is not an S3 backend")

// Backends opens the storage backends of the rows of storage_backends: the
// local storage of the data directory, and one S3 client per S3 row, made
// on its first use and made again when the location, options or secret of
// the row change.
type Backends struct {
	db      *sql.DB
	local   *storage.Local
	keyring *encryption.Keyring

	mu sync.Mutex
	s3 map[int64]*s3Client
}

// s3Client is the S3 client of one row, with the settings it was made from.
type s3Client struct {
	version string
	s       *storage.S3
}

// newBackends returns the backends of the rows of db, with the local
// storage local and the S3 secrets opened with keyring (nil: S3 backends
// with a secret cannot be opened).
func newBackends(db *sql.DB, local *storage.Local, keyring *encryption.Keyring) *Backends {
	return &Backends{db: db, local: local, keyring: keyring, s3: map[int64]*s3Client{}}
}

// Local returns the local storage.
func (b *Backends) Local() *storage.Local {
	return b.local
}

// Get returns the backend of the row id: the local storage or an S3
// backend.
func (b *Backends) Get(ctx context.Context, id int64) (storage.Backend, error) {
	if id == models.LocalStorageBackendID {
		return b.local, nil
	}
	return b.S3(ctx, id)
}

// S3 returns the S3 backend of the row id; a row of another kind is an
// error.
func (b *Backends) S3(ctx context.Context, id int64) (*storage.S3, error) {
	row, err := models.GetStorageBackend(ctx, b.db, id)
	if err != nil {
		return nil, err
	}
	return b.s3Of(ctx, &row)
}

// s3Of returns the S3 backend of row, made again when its settings
// changed since it was made.
func (b *Backends) s3Of(ctx context.Context, row *models.StorageBackend) (*storage.S3, error) {
	if row.Kind != models.StorageKindS3 {
		return nil, errNotS3
	}
	version := row.Location + "\x00" + row.Options + "\x00" + hex.EncodeToString(row.SecretEnc)
	b.mu.Lock()
	c := b.s3[row.ID]
	b.mu.Unlock()
	if c != nil && c.version == version {
		return c.s, nil
	}
	cfg, err := S3ConfigOf(row, b.keyring)
	if err != nil {
		return nil, err
	}
	s, err := storage.NewS3(ctx, cfg)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	if old := b.s3[row.ID]; old != nil {
		old.s.Close()
	}
	b.s3[row.ID] = &s3Client{version: version, s: s}
	b.mu.Unlock()
	return s, nil
}

// S3ConfigOf returns the configuration of the S3 row, with its secret
// opened with keyring.
func S3ConfigOf(row *models.StorageBackend, keyring *encryption.Keyring) (storage.S3Config, error) {
	var cfg storage.S3Config
	var err error
	if cfg.Location, err = storage.ParseLocation(row.Location); err != nil {
		return cfg, fmt.Errorf("storage backend %d: invalid location: %w", row.ID, err)
	}
	if cfg.Options, err = storage.ParseOptions(row.Options); err != nil {
		return cfg, fmt.Errorf("storage backend %d: invalid options: %w", row.ID, err)
	}
	if row.SecretEnc != nil {
		if keyring == nil {
			return cfg, errors.New("the S3 secret needs secret.key")
		}
		secret, err := keyring.Open(encryption.PurposeSettings,
			encryption.ColumnAAD(storageBackendsTable, storageSecretColumn, row.ID), row.SecretEnc)
		if err != nil {
			return cfg, fmt.Errorf("storage backend %d: cannot open the secret: %w", row.ID, err)
		}
		cfg.Secret = string(secret)
	}
	return cfg, nil
}

// Prepare opens every S3 backend when the server starts: it warns about
// each one with an http endpoint, and about each one that cannot be opened
// (its CA file or secret cannot be read), which is tried again on its next
// use.
func (b *Backends) Prepare(ctx context.Context) error {
	rows, err := models.ListStorageBackends(ctx, b.db)
	if err != nil {
		return err
	}
	for i := range rows {
		row := &rows[i]
		if row.Kind != models.StorageKindS3 {
			continue
		}
		if loc, err := storage.ParseLocation(row.Location); err == nil && loc.AllowHTTP {
			slog.Warn("the S3 storage is reached over plain HTTP; its traffic is not encrypted",
				"backend", row.ID, "endpoint", loc.Endpoint)
		}
		if _, err := b.s3Of(ctx, row); err != nil {
			slog.Warn("the S3 storage cannot be opened", "backend", row.ID, "error", err)
		}
	}
	return nil
}

// Close closes the idle connections of the S3 backends.
func (b *Backends) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.s3 {
		c.s.Close()
	}
}
