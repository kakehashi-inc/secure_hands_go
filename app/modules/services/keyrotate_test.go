package services

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/settings"
)

// savedKeyring writes a new secret.key to the data directory of f, records
// it in the database as setup does, and returns it as read from the file.
func savedKeyring(t *testing.T, f *filesFixture) *encryption.Keyring {
	t.Helper()
	ctx := context.Background()
	k, err := encryption.Generate(f.clock.t)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Save(f.dir); err != nil {
		t.Fatal(err)
	}
	canary, err := k.NewCanary()
	if err != nil {
		t.Fatal(err)
	}
	if err := models.SetKeyring(ctx, f.db, k.IDHex(), canary); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSetupCompleted(ctx, f.db, f.clock.t.Unix()); err != nil {
		t.Fatal(err)
	}
	loaded, err := encryption.Load(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

// sealedValues holds one encrypted value of every kind that key rotate
// seals again.
type sealedValues struct {
	user          models.User
	upload        string
	storageID     int64
	fileID        int64
	content       []byte
	apiKey, other APIKeyCreated
}

// fillSealedValues stores, with keyring, an encrypted file, an open
// encrypted upload, an API key, a TOTP secret, an encrypted setting and a
// storage backend secret.
func fillSealedValues(t *testing.T, f *filesFixture, keyring *encryption.Keyring, keys *APIKeys) sealedValues {
	t.Helper()
	ctx := context.Background()
	var v sealedValues
	v.user = f.addUser(t, "user@example.test", models.RoleUser)
	actor := f.session(t, v.user)
	v.content = randomContent(t, 70000)
	v.fileID = f.uploadChunked(t, actor, v.content, true, nil).ID
	created, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("open.bin"), Size: Value[int64](10),
		ServerEncryption: Value(true), FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}})
	if err != nil {
		t.Fatal(err)
	}
	v.upload = created.ID
	if v.apiKey, err = keys.Create(ctx, LocalActor(), APIKeyCreate{Name: Value("before"),
		Scopes: Value([]string{models.ScopeMeRead}), UserID: v.user.ID}); err != nil {
		t.Fatal(err)
	}
	totp, err := keyring.Seal(encryption.PurposeTOTP, encryption.ColumnAAD("users", models.UserTOTPSecretColumn, v.user.ID), []byte("totp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := models.RewrapUserEncrypted(ctx, f.db, models.UserTOTPSecretColumn, v.user.ID, totp); err != nil {
		t.Fatal(err)
	}
	text, err := keyring.SealSetting(settings.SMTPPassword, []byte("smtp"))
	if err != nil {
		t.Fatal(err)
	}
	f.setSetting(t, settings.SMTPPassword, text)
	res, err := f.db.Exec(`INSERT INTO storage_backends (kind, name, location, created_at) VALUES ('s3', 'remote', '{"bucket":"b"}', 0)`)
	if err != nil {
		t.Fatal(err)
	}
	if v.storageID, err = res.LastInsertId(); err != nil {
		t.Fatal(err)
	}
	secret, err := keyring.Seal(encryption.PurposeSettings, encryption.ColumnAAD("storage_backends", "secret_enc", v.storageID), []byte("s3"))
	if err != nil {
		t.Fatal(err)
	}
	if err := models.RewrapStorageBackendSecret(ctx, f.db, v.storageID, secret); err != nil {
		t.Fatal(err)
	}
	return v
}

// checkSealedValues checks that every value of v opens with keyring, whose
// only generation is the one of every value.
func checkSealedValues(t *testing.T, f *filesFixture, keyring *encryption.Keyring, v sealedValues) {
	t.Helper()
	ctx := context.Background()
	cur := keyring.Current()
	if err := encryption.VerifyDatabase(ctx, f.db, keyring); err != nil {
		t.Fatalf("VerifyDatabase: %v", err)
	}
	user, err := models.GetUser(ctx, f.db, v.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := keyring.Open(encryption.PurposeTOTP, encryption.ColumnAAD("users", models.UserTOTPSecretColumn, user.ID),
		user.TOTPSecretEnc); err != nil || string(plain) != "totp" {
		t.Errorf("TOTP secret: %q, %v", plain, err)
	}
	text, _, err := models.GetSetting(ctx, f.db, settings.SMTPPassword)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := keyring.OpenSetting(settings.SMTPPassword, text); err != nil || string(plain) != "smtp" {
		t.Errorf("setting: %q, %v", plain, err)
	}
	sb, err := models.GetStorageBackend(ctx, f.db, v.storageID)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := keyring.Open(encryption.PurposeSettings, encryption.ColumnAAD("storage_backends", "secret_enc", sb.ID),
		sb.SecretEnc); err != nil || string(plain) != "s3" {
		t.Errorf("storage secret: %q, %v", plain, err)
	}
	sess, err := models.GetUploadSessionByPublicID(ctx, f.db, v.upload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keyring.UnwrapDataKey(encryption.DataKeyTableUploadSessions, sess.ID, sess.WrappedDEK); err != nil ||
		*sess.KEKID != int64(cur) {
		t.Errorf("upload session data key: generation %d, %v", *sess.KEKID, err)
	}
	f.files.keyring = keyring
	actor := f.session(t, v.user)
	if got, err := f.readContent(t, actor, v.fileID, ""); err != nil || !bytes.Equal(got, v.content) {
		t.Errorf("file content: %v", err)
	}
	keys := NewAPIKeys(f.users, keyring)
	for _, k := range []APIKeyCreated{v.apiKey, v.other} {
		row, err := models.GetAPIKey(ctx, f.db, k.ID)
		if err != nil {
			t.Fatal(err)
		}
		if gen, _ := encryption.SealedGeneration(row.KeyEnc); gen != cur {
			t.Errorf("api key %d: key_enc of generation %d", k.ID, gen)
		}
		if mac, _ := apiKeyMAC(keyring, cur, k.Key); mac != row.KeyMAC {
			t.Errorf("api key %d: key_mac is not of generation %d", k.ID, cur)
		}
		if _, _, err := keys.Authenticate(ctx, k.Key); err != nil {
			t.Errorf("api key %d: Authenticate = %v", k.ID, err)
		}
	}
}

// TestKeyRotate stops a rotation after its first batch (the blobs), creates
// an API key in the meantime with a keyring read before the rotation, and
// lets a second run finish the rotation. The upload session sealed again is
// the open one; the completed one of the file keeps no data key.
func TestKeyRotate(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	keyring := savedKeyring(t, f)
	f.files.keyring = keyring
	keys := NewAPIKeys(f.users, keyring)
	v := fillSealedValues(t, f, keyring, keys)

	rot := NewKeys(f.users)
	stop := errors.New("stopped")
	rot.afterBatch = func() error { return stop }
	if _, err := rot.Rotate(ctx, f.dir, keyring); !errors.Is(err, stop) {
		t.Fatalf("interrupted rotation = %v", err)
	}
	mid, err := encryption.Load(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mid.Generations(), []uint32{1, 2}) || mid.Current() != 2 {
		t.Fatalf("secret.key after the interruption: %v current %d", mid.Generations(), mid.Current())
	}
	if err := encryption.VerifyDatabase(ctx, f.db, mid); err != nil {
		t.Fatalf("VerifyDatabase in the middle: %v", err)
	}
	// keys still holds the keyring read before the rotation; the new key is
	// written with the new generation all the same.
	if v.other, err = keys.Create(ctx, LocalActor(), APIKeyCreate{Name: Value("during"),
		Scopes: Value([]string{models.ScopeMeRead}), UserID: v.user.ID}); err != nil {
		t.Fatal(err)
	}
	row, err := models.GetAPIKey(ctx, f.db, v.other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gen, _ := encryption.SealedGeneration(row.KeyEnc); gen != 2 {
		t.Errorf("key created during the rotation: generation %d", gen)
	}

	rot.afterBatch = nil
	var progress int
	rot.Progress = func(KeyRotationCounts) { progress++ }
	res, err := rot.Rotate(ctx, f.dir, mid)
	if err != nil {
		t.Fatalf("resumed rotation: %v", err)
	}
	if !res.Resumed || res.Backup != "" || res.Current != 2 || !slices.Equal(res.Removed, []uint32{1}) || progress == 0 ||
		res.Rewrapped.Blobs != 0 || res.Rewrapped.UploadSessions != 1 || res.Rewrapped.APIKeys != 1 || res.Rewrapped.UserSecrets != 1 ||
		res.Rewrapped.Settings != 1 || res.Rewrapped.StorageBackends != 1 {
		t.Errorf("result %+v", res)
	}
	final, err := encryption.Load(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(final.Generations(), []uint32{2}) {
		t.Fatalf("secret.key after the rotation: %v", final.Generations())
	}
	checkSealedValues(t, f, final, v)
	var rotations []models.AuditLog
	for _, row := range f.auditRows(t) {
		if row.Action == ActionKeyRotate {
			rotations = append(rotations, row)
		}
	}
	if len(rotations) != 1 || !strings.Contains(rotations[0].Details, `"from":[1]`) ||
		!strings.Contains(rotations[0].Details, `"to":2`) || rotations[0].ActorType != models.ActorCLILocal {
		t.Errorf("audit %+v", rotations)
	}
	// Only the first run backs up the database.
	backups, err := filepath.Glob(filepath.Join(f.dir, "backups", "pre-rotate-*.db"))
	if err != nil || len(backups) != 1 {
		t.Errorf("pre-rotate backups %v, %v", backups, err)
	}

	// The next rotation adds a new generation again.
	res, err = rot.Rotate(ctx, f.dir, final)
	if err != nil || res.Resumed || res.Current != 3 || !slices.Equal(res.Removed, []uint32{2}) || res.Rewrapped.Blobs != 1 {
		t.Fatalf("second rotation %+v, %v", res, err)
	}
	third, err := encryption.Load(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	checkSealedValues(t, f, third, v)
}

// TestKeyRotateStoppedBeforeCanary leaves the state of a rotation that wrote
// secret.key with its new generation and stopped before it re-created the
// key canary: the server starts, writes encrypted values with the new
// generation, and the next run finishes the rotation without a backup.
func TestKeyRotateStoppedBeforeCanary(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	keyring := savedKeyring(t, f)
	f.files.keyring = keyring
	v := fillSealedValues(t, f, keyring, NewAPIKeys(f.users, keyring))
	next, err := keyring.WithNewGeneration(f.clock.t)
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Save(f.dir); err != nil {
		t.Fatal(err)
	}
	mid, err := encryption.Load(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := encryption.VerifyDatabase(ctx, f.db, mid); err != nil {
		t.Fatalf("VerifyDatabase: %v", err)
	}

	// A process that read the new secret.key writes with generation 2, and
	// one that read the old one keeps writing with generation 1.
	if v.other, err = NewAPIKeys(f.users, mid).Create(ctx, LocalActor(), APIKeyCreate{Name: Value("during"),
		Scopes: Value([]string{models.ScopeMeRead}), UserID: v.user.ID}); err != nil {
		t.Fatalf("API key with the new secret.key: %v", err)
	}
	old, err := NewAPIKeys(f.users, keyring).Create(ctx, LocalActor(), APIKeyCreate{Name: Value("old"),
		Scopes: Value([]string{models.ScopeMeRead}), UserID: v.user.ID})
	if err != nil {
		t.Fatalf("API key with the old secret.key: %v", err)
	}
	for id, want := range map[int64]uint32{v.other.ID: 2, old.ID: 1} {
		row, err := models.GetAPIKey(ctx, f.db, id)
		if err != nil {
			t.Fatal(err)
		}
		if gen, _ := encryption.SealedGeneration(row.KeyEnc); gen != want {
			t.Errorf("api key %d: generation %d, want %d", id, gen, want)
		}
	}
	f.files.keyring = mid
	content := randomContent(t, 1000)
	file := f.uploadChunked(t, f.session(t, v.user), content, true, nil)

	res, err := NewKeys(f.users).Rotate(ctx, f.dir, mid)
	if err != nil {
		t.Fatalf("resumed rotation: %v", err)
	}
	if !res.Resumed || res.Backup != "" || res.Current != 2 || res.Rewrapped.Blobs != 1 || res.Rewrapped.APIKeys != 2 {
		t.Errorf("result %+v", res)
	}
	backups, err := filepath.Glob(filepath.Join(f.dir, "backups", "pre-rotate-*.db"))
	if err != nil || len(backups) != 0 {
		t.Errorf("pre-rotate backups %v, %v", backups, err)
	}
	final, err := encryption.Load(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(final.Generations(), []uint32{2}) {
		t.Fatalf("secret.key after the rotation: %v", final.Generations())
	}
	checkSealedValues(t, f, final, v)
	if got, err := f.readContent(t, f.session(t, v.user), file.ID, ""); err != nil || !bytes.Equal(got, content) {
		t.Errorf("file written during the rotation: %v", err)
	}
}

// TestKeyRotateSkipsPlainSettings stores a setting that is not secret but
// has the form of an encrypted value of an unknown generation: the database
// check and key rotate leave it as it is.
func TestKeyRotateSkipsPlainSettings(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	keyring := savedKeyring(t, f)
	sealed := make([]byte, encryption.SealedOverhead+4)
	sealed[3] = 9
	text := encryption.EncodeText(sealed)
	f.setSetting(t, settings.SiteName, text)
	if err := encryption.VerifyDatabase(ctx, f.db, keyring); err != nil {
		t.Fatalf("VerifyDatabase: %v", err)
	}
	res, err := NewKeys(f.users).Rotate(ctx, f.dir, keyring)
	if err != nil || res.Current != 2 || res.Rewrapped.Settings != 0 {
		t.Fatalf("rotation %+v, %v", res, err)
	}
	if got, _, err := models.GetSetting(ctx, f.db, settings.SiteName); err != nil || got != text {
		t.Errorf("site name after the rotation: %q, %v", got, err)
	}
}
