package encryption

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	other.id = bytes.Clone(k.id)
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
