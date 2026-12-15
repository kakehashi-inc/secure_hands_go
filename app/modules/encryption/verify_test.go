package encryption

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
)

// openTestDB returns a migrated database in a new private data directory.
func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := modules.SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	old := modules.MigrationsFS
	modules.MigrationsFS = os.DirFS("../../..")
	db, err := modules.OpenDB("")
	if err != nil {
		t.Fatalf("OpenDB = %v", err)
	}
	t.Cleanup(func() {
		db.Close()
		modules.MigrationsFS = old
		_ = modules.SetDataDir("")
	})
	return db
}

// sealedHead returns an encrypted value of generation num whose content is
// zero.
func sealedHead(num byte) []byte {
	b := make([]byte, SealedOverhead)
	b[3] = num
	return b
}

func TestVerifyDatabase(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	k := newTestKeyring(t)
	verify := func() error { return VerifyDatabase(ctx, db, k) }

	if err := verify(); modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != modules.NotSetUpMessage {
		t.Errorf("not set up: %v", err)
	}
	canary, err := k.NewCanary()
	if err != nil {
		t.Fatal(err)
	}
	if err := models.SetKeyring(ctx, db, k.IDHex(), canary); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSetupCompleted(ctx, db, 1); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err != nil {
		t.Fatalf("matching keyring: %v", err)
	}

	// Another keyring with the same identifier cannot decrypt the canary.
	other := newTestKeyring(t)
	other.state().id = bytes.Clone(k.state().id)
	if err := VerifyDatabase(ctx, db, other); modules.ExitCodeOf(err) != modules.ExitConfig ||
		err.Error() != mismatchMessage {
		t.Errorf("same id, other key: %v", err)
	}
	// Another identifier does not belong either.
	if err := VerifyDatabase(ctx, db, newTestKeyring(t)); err == nil || err.Error() != mismatchMessage {
		t.Errorf("other id: %v", err)
	}

	// Generations referred to by a blob, an encrypted setting and an API key
	// must be in the keyring; the missing ones are listed in ascending order.
	if _, err := db.ExecContext(ctx,
		`INSERT INTO blobs (storage_backend_id, object_key, content_size, stored_size, stored_digest,
		     digest_chunk_bytes, server_header, kek_id, wrapped_dek, created_at)
		 VALUES (1, ?, 0, 0, ?, 1, ?, 5, ?, 1)`,
		strings.Repeat("a", 32), strings.Repeat("0", 64), make([]byte, 64), sealedHead(5)); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSetting(ctx, db, "smtp.password", EncodeText(sealedHead(3))); err != nil {
		t.Fatal(err)
	}
	err = verify()
	if modules.ExitCodeOf(err) != modules.ExitConfig || err == nil ||
		err.Error() != "secret.key lacks key generations used by the database: 3, 5; restore the matching secret.key from your backup" {
		t.Errorf("missing generations: %v", err)
	}
	if err := models.DeleteSetting(ctx, db, "smtp.password"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM blobs`); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err != nil {
		t.Errorf("after removing the references: %v", err)
	}
}

func TestSync(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	dir, err := modules.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	setCanary := func(k *Keyring) {
		t.Helper()
		canary, err := k.NewCanary()
		if err != nil {
			t.Fatal(err)
		}
		if err := models.SetKeyCanary(ctx, db, canary); err != nil {
			t.Fatal(err)
		}
	}
	unattached := func(k *Keyring) *Keyring {
		t.Helper()
		data, err := k.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		p, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	// A database without a canary has nothing to follow.
	first := newTestKeyring(t)
	if err := first.Sync(ctx, db); err != nil {
		t.Errorf("no canary: %v", err)
	}
	if err := first.Save(dir); err != nil {
		t.Fatal(err)
	}
	if err := models.SetKeyring(ctx, db, first.IDHex(), nil); err != nil {
		t.Fatal(err)
	}
	setCanary(first)
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := loaded.Sync(ctx, db); err != nil || loaded.Current() != 1 {
		t.Errorf("same generation: current %d, %v", loaded.Current(), err)
	}

	// secret.key holds generation 2 and the canary is still of generation
	// 1: both a keyring read before and one read after write.
	second, err := loaded.WithNewGeneration(now)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Save(dir); err != nil {
		t.Fatal(err)
	}
	mid, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := mid.Sync(ctx, db); err != nil || mid.Current() != 2 {
		t.Errorf("canary behind secret.key: current %d, %v", mid.Current(), err)
	}
	if err := loaded.Sync(ctx, db); err != nil || loaded.Current() != 1 {
		t.Errorf("keyring read before: current %d, %v", loaded.Current(), err)
	}

	// The canary of generation 2 makes the keyring read before follow.
	setCanary(second)
	if err := loaded.Sync(ctx, db); err != nil || loaded.Current() != 2 {
		t.Errorf("after the canary: current %d, %v", loaded.Current(), err)
	}
	// A keyring that cannot read secret.key again stays behind.
	if err := unattached(first).Sync(ctx, db); err == nil ||
		err.Error() != "the database uses key generation 2, but the current generation of secret.key is 1" {
		t.Errorf("newer canary: %v", err)
	}
	// An older canary needs its generation in the keyring.
	third, err := second.WithNewGeneration(now)
	if err != nil {
		t.Fatal(err)
	}
	if err := unattached(third.WithOnlyCurrent()).Sync(ctx, db); err == nil ||
		err.Error() != "the database uses key generation 2, which secret.key lacks" {
		t.Errorf("missing generation: %v", err)
	}

	// secret.key read again must pass the permission check of Load.
	if runtime.GOOS == "windows" {
		return
	}
	if err := third.Save(dir); err != nil {
		t.Fatal(err)
	}
	setCanary(third)
	if err := os.Chmod(KeyPath(dir), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mid.Sync(ctx, db); err == nil || !strings.Contains(err.Error(), "insecure permissions") || mid.Current() != 2 {
		t.Errorf("loose secret.key: current %d, %v", mid.Current(), err)
	}
}
