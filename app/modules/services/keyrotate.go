package services

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
)

// Key rotation.
const (
	// KeyRotateBatch is the number of rows sealed again per transaction.
	KeyRotateBatch = 500
	// ActionKeyRotate is the audit action of a finished key rotation;
	// details from (the removed generations) and to (the current one).
	ActionKeyRotate = "key.rotate"
	// keyRotatePasses bounds the passes over the values when a check still
	// finds values of another generation.
	keyRotatePasses = 3
	// Tables and columns of the encrypted values outside the data keys.
	usersTable           = "users"
	storageBackendsTable = "storage_backends"
	storageSecretColumn  = "secret_enc"
)

// KeyRotationCounts counts the values sealed again with the current
// generation, per kind.
type KeyRotationCounts struct {
	Blobs           int64 `json:"blobs"`
	UploadSessions  int64 `json:"upload_sessions"`
	APIKeys         int64 `json:"api_keys"`
	UserSecrets     int64 `json:"user_secrets"`
	Settings        int64 `json:"settings"`
	StorageBackends int64 `json:"storage_backends"`
}

// KeyRotation is what Keys.Rotate did.
type KeyRotation struct {
	// Backup is the path of the backup of the database made before the new
	// generation was added; "" for a rotation that continued an unfinished
	// one, which makes no backup.
	Backup string `json:"backup,omitempty"`
	// Resumed reports a rotation that continued an unfinished one, without
	// a new generation.
	Resumed bool `json:"resumed"`
	// Removed lists the generations removed from secret.key, and Current
	// is the generation that remains.
	Removed   []uint32          `json:"removed_generations"`
	Current   uint32            `json:"current_generation"`
	Rewrapped KeyRotationCounts `json:"rewrapped"`
}

// Keys rotates the keys of secret.key.
type Keys struct {
	db    *sql.DB
	audit *Audit
	users *Users
	// Progress, when set, receives the counts so far after every
	// committed transaction.
	Progress func(KeyRotationCounts)
	// afterBatch, when set, runs after every committed transaction; an
	// error stops the rotation there.
	afterBatch func() error
}

// NewKeys returns the key rotation of the database of users.
func NewKeys(users *Users) *Keys {
	return &Keys{db: users.db, audit: users.audit, users: users}
}

// Rotate rotates secret.key of the data directory dataDir, whose keyring is
// keyring, on the database of s. The caller holds the data directory lock
// (so the server is stopped), opened the database with its migrations
// applied and checked keyring against it (encryption.VerifyDatabase). The
// steps are:
//
//  1. When keyring holds one generation, back up the database (the
//     pre-rotate backup; a failure is an ExitError with ExitFileIO and
//     changes nothing), then add a new random generation as current and
//     write secret.key. A keyring of more than one generation is a
//     rotation that stopped earlier: it continues without a backup, since
//     the database then holds values of both generations and only the
//     backup of the first run goes with the secret.key before it.
//  2. Re-create the key canary with the current generation, then seal
//     again with it, KeyRotateBatch rows per transaction, every value of
//     another generation: the wrapped data keys of blobs and upload
//     sessions (with kek_id; the data keys and the stored objects do not
//     change), the encrypted full keys of api_keys with their MAC computed
//     again, the TOTP secrets of users, the secret settings and the
//     secrets of storage_backends. A MAC whose key_enc is NULL (a revoked or
//     expired key) stays as it is.
//  3. Check every row for values of another generation (passing over the
//     values again when some remain), record key.rotate in the same
//     transaction, then write secret.key with the current generation only.
//
// A rotation that stops at any step continues on the next call: from step 2
// once secret.key holds the new generation.
func (s *Keys) Rotate(ctx context.Context, dataDir string, keyring *encryption.Keyring) (KeyRotation, error) {
	var out KeyRotation
	kr := keyring
	if len(keyring.Generations()) > 1 {
		out.Resumed = true
	} else {
		version, err := modules.SchemaVersion(s.db)
		if err != nil {
			return out, fmt.Errorf("failed to read the schema version: %w", err)
		}
		if out.Backup, err = modules.CreateBackup(ctx, s.db, dataDir, modules.BackupPreRotate, version); err != nil {
			return out, err
		}
		if kr, err = keyring.WithNewGeneration(s.users.now()); err != nil {
			return out, err
		}
		if err := kr.Save(dataDir); err != nil {
			return out, fmt.Errorf("failed to write secret.key: %w", err)
		}
	}
	out.Current = kr.Current()
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
		canary, err := kr.NewCanary()
		if err != nil {
			return err
		}
		return models.SetKeyCanary(ctx, tx, canary)
	})
	if err != nil {
		return out, err
	}
	for pass := 1; ; pass++ {
		if err := s.rewrapAll(ctx, kr, &out.Rewrapped); err != nil {
			return out, err
		}
		done, err := s.finish(ctx, dataDir, kr, &out)
		if err != nil || done {
			return out, err
		}
		if pass == keyRotatePasses {
			return out, errors.New("values of another key generation remain after sealing them again; run key rotate again")
		}
	}
}

// rewrapStep seals again up to KeyRotateBatch values of one kind in tx and
// returns how many it sealed.
type rewrapStep func(ctx context.Context, tx *sql.Tx, kr *encryption.Keyring) (int, error)

// rewrapAll runs every rewrapStep until it finds nothing left, one
// transaction per batch, adding the counts to counts.
func (s *Keys) rewrapAll(ctx context.Context, kr *encryption.Keyring, counts *KeyRotationCounts) error {
	steps := []struct {
		count *int64
		step  rewrapStep
	}{
		{&counts.Blobs, rewrapDataKeys(encryption.DataKeyTableBlobs)},
		{&counts.UploadSessions, rewrapDataKeys(encryption.DataKeyTableUploadSessions)},
		{&counts.APIKeys, rewrapAPIKeys},
		{&counts.UserSecrets, rewrapUserSecrets(models.UserTOTPSecretColumn)},
		{&counts.UserSecrets, rewrapUserSecrets(models.UserTOTPPendingSecretColumn)},
		{&counts.Settings, rewrapSettings},
		{&counts.StorageBackends, rewrapStorageSecrets},
	}
	for _, st := range steps {
		for {
			var n int
			err := inTx(ctx, s.db, func(tx *sql.Tx) error {
				var err error
				n, err = st.step(ctx, tx, kr)
				return err
			})
			if err != nil {
				return err
			}
			if n == 0 {
				break
			}
			*st.count += int64(n)
			if s.Progress != nil {
				s.Progress(*counts)
			}
			if s.afterBatch != nil {
				if err := s.afterBatch(); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// generationHead returns the first 4 bytes of the encrypted values of the
// generation gen.
func generationHead(gen uint32) []byte {
	return binary.BigEndian.AppendUint32(nil, gen)
}

// rewrapDataKeys returns the rewrapStep of the wrapped data keys of table
// (blobs or upload_sessions).
func rewrapDataKeys(table string) rewrapStep {
	list, set := models.ListBlobDataKeysNotOf, models.RewrapBlobDataKey
	if table == encryption.DataKeyTableUploadSessions {
		list, set = models.ListUploadSessionDataKeysNotOf, models.RewrapUploadSessionDataKey
	}
	return func(ctx context.Context, tx *sql.Tx, kr *encryption.Keyring) (int, error) {
		cur := int64(kr.Current())
		rows, err := list(ctx, tx, cur, KeyRotateBatch)
		if err != nil {
			return 0, err
		}
		for _, r := range rows {
			wrapped, _, err := kr.Reseal(encryption.PurposeKEK, encryption.DataKeyAAD(table, r.ID), r.Value)
			if err != nil {
				return 0, fmt.Errorf("%s %d: wrapped data key: %w", table, r.ID, err)
			}
			if err := set(ctx, tx, r.ID, cur, wrapped); err != nil {
				return 0, err
			}
		}
		return len(rows), nil
	}
}

// rewrapAPIKeys seals again the encrypted full keys of api_keys and
// computes their MAC with the current generation.
func rewrapAPIKeys(ctx context.Context, tx *sql.Tx, kr *encryption.Keyring) (int, error) {
	rows, err := models.ListAPIKeyEncryptedNotOf(ctx, tx, generationHead(kr.Current()), KeyRotateBatch)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		aad := encryption.ColumnAAD(apiKeyTable, apiKeyEncColumn, r.ID)
		key, err := kr.Open(encryption.PurposeAPIKey, aad, r.Value)
		if err != nil {
			return 0, fmt.Errorf("api key %d: %w", r.ID, err)
		}
		enc, err := kr.Seal(encryption.PurposeAPIKey, aad, key)
		if err != nil {
			return 0, err
		}
		mac, err := apiKeyMAC(kr, kr.Current(), string(key))
		if err != nil {
			return 0, err
		}
		if err := models.RewrapAPIKey(ctx, tx, r.ID, enc, mac); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// rewrapUserSecrets returns the rewrapStep of the encrypted column of users.
func rewrapUserSecrets(column string) rewrapStep {
	return func(ctx context.Context, tx *sql.Tx, kr *encryption.Keyring) (int, error) {
		rows, err := models.ListUserEncryptedNotOf(ctx, tx, column, generationHead(kr.Current()), KeyRotateBatch)
		if err != nil {
			return 0, err
		}
		for _, r := range rows {
			value, _, err := kr.Reseal(encryption.PurposeTOTP, encryption.ColumnAAD(usersTable, column, r.ID), r.Value)
			if err != nil {
				return 0, fmt.Errorf("user %d: %s: %w", r.ID, column, err)
			}
			if err := models.RewrapUserEncrypted(ctx, tx, column, r.ID, value); err != nil {
				return 0, err
			}
		}
		return len(rows), nil
	}
}

// rewrapStorageSecrets seals again the secrets of storage_backends.
func rewrapStorageSecrets(ctx context.Context, tx *sql.Tx, kr *encryption.Keyring) (int, error) {
	rows, err := models.ListStorageBackendSecretsNotOf(ctx, tx, generationHead(kr.Current()), KeyRotateBatch)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		aad := encryption.ColumnAAD(storageBackendsTable, storageSecretColumn, r.ID)
		value, _, err := kr.Reseal(encryption.PurposeSettings, aad, r.Value)
		if err != nil {
			return 0, fmt.Errorf("storage backend %d: %w", r.ID, err)
		}
		if err := models.RewrapStorageBackendSecret(ctx, tx, r.ID, value); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// rewrapSettings seals again the values of the secret settings (all of them
// in one transaction; there are few).
func rewrapSettings(ctx context.Context, tx *sql.Tx, kr *encryption.Keyring) (int, error) {
	rows, err := models.ListSettings(ctx, tx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if !encryption.IsSecretSetting(r.Key) {
			continue
		}
		sealed, err := encryption.DecodeText(r.Value)
		if err != nil {
			continue
		}
		value, changed, err := kr.Reseal(encryption.PurposeSettings, encryption.SettingAAD(r.Key), sealed)
		if err != nil {
			return 0, fmt.Errorf("setting %s: %w", r.Key, err)
		}
		if !changed {
			continue
		}
		if err := models.SetSetting(ctx, tx, r.Key, encryption.EncodeText(value)); err != nil {
			return 0, err
		}
		n++
	}
	return n, nil
}

// finish checks, in one transaction, that no value of another generation
// than the current one of kr remains, including the key canary, and then
// records key.rotate; once that committed, it writes secret.key of dataDir
// with the current generation only. It reports false, changing nothing,
// when values remain.
func (s *Keys) finish(ctx context.Context, dataDir string, kr *encryption.Keyring, out *KeyRotation) (bool, error) {
	cur := kr.Current()
	out.Removed = slices.DeleteFunc(kr.Generations(), func(g uint32) bool { return g == cur })
	done := false
	err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		left, err := oldValuesLeft(ctx, tx, cur)
		if err != nil || left {
			return err
		}
		done = true
		return audit.add(ctx, tx, LocalActor(), AuditEvent{Action: ActionKeyRotate,
			Details: map[string]any{"from": out.Removed, "to": cur}})
	})
	if err != nil || !done {
		return false, err
	}
	if err := kr.WithOnlyCurrent().Save(dataDir); err != nil {
		return false, fmt.Errorf("failed to write secret.key: %w", err)
	}
	return true, nil
}

// oldValuesLeft reports whether a value of another generation than cur
// remains in the database (of the settings, in the secret ones).
func oldValuesLeft(ctx context.Context, q models.Querier, cur uint32) (bool, error) {
	head := generationHead(cur)
	state, err := models.GetSystemState(ctx, q)
	if err != nil {
		return false, err
	}
	if gen, err := encryption.SealedGeneration(state.KeyCanary); err != nil || gen != cur {
		return true, err
	}
	checks := []func() ([]models.SealedValue, error){
		func() ([]models.SealedValue, error) { return models.ListBlobDataKeysNotOf(ctx, q, int64(cur), 1) },
		func() ([]models.SealedValue, error) {
			return models.ListUploadSessionDataKeysNotOf(ctx, q, int64(cur), 1)
		},
		func() ([]models.SealedValue, error) { return models.ListAPIKeyEncryptedNotOf(ctx, q, head, 1) },
		func() ([]models.SealedValue, error) {
			return models.ListUserEncryptedNotOf(ctx, q, models.UserTOTPSecretColumn, head, 1)
		},
		func() ([]models.SealedValue, error) {
			return models.ListUserEncryptedNotOf(ctx, q, models.UserTOTPPendingSecretColumn, head, 1)
		},
		func() ([]models.SealedValue, error) { return models.ListStorageBackendSecretsNotOf(ctx, q, head, 1) },
	}
	for _, check := range checks {
		rows, err := check()
		if err != nil || len(rows) > 0 {
			return true, err
		}
	}
	rows, err := models.ListSettings(ctx, q)
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if !encryption.IsSecretSetting(r.Key) {
			continue
		}
		if sealed, err := encryption.DecodeText(r.Value); err == nil {
			if gen, _ := encryption.SealedGeneration(sealed); gen != cur {
				return true, nil
			}
		}
	}
	return false, nil
}
