package encryption

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"secure_hands/app/models"
)

func TestWrapDataKey(t *testing.T) {
	k := newTestKeyring(t)
	dek, err := NewDataKey()
	if err != nil {
		t.Fatal(err)
	}
	wrapped, gen, err := k.WrapDataKey(DataKeyTableBlobs, 7, dek)
	if err != nil || gen != int64(k.Current()) || len(wrapped) != SealedOverhead+DataKeySize {
		t.Fatalf("WrapDataKey = %d bytes, generation %d, %v", len(wrapped), gen, err)
	}
	got, err := k.UnwrapDataKey(DataKeyTableBlobs, 7, wrapped)
	if err != nil || !bytes.Equal(got, dek) {
		t.Fatalf("UnwrapDataKey = %x, %v", got, err)
	}
	// The AAD binds the key to its table and row.
	for _, c := range []struct {
		table string
		id    int64
	}{{DataKeyTableBlobs, 8}, {DataKeyTableUploadSessions, 7}} {
		if _, err := k.UnwrapDataKey(c.table, c.id, wrapped); !errors.Is(err, ErrDataKey) {
			t.Errorf("%s/%d: %v", c.table, c.id, err)
		}
	}
	if _, _, err := k.WrapDataKey(DataKeyTableBlobs, 7, dek[:31]); !errors.Is(err, ErrDataKey) {
		t.Errorf("short key: %v", err)
	}
	// A wrapped value that opens to something else is not a data key.
	short, err := k.Seal(PurposeKEK, DataKeyAAD(DataKeyTableBlobs, 9), []byte("short"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.UnwrapDataKey(DataKeyTableBlobs, 9, short); !errors.Is(err, ErrDataKey) {
		t.Errorf("value of 5 bytes: %v", err)
	}
}

// TestRotationHelpers checks a new generation, sealing again and dropping
// the old generations.
func TestRotationHelpers(t *testing.T) {
	k := newTestKeyring(t)
	old, err := k.Seal(PurposeSettings, SettingAAD("smtp.password"), []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	next, err := k.WithNewGeneration(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if next.Current() != k.Current()+1 || len(next.Generations()) != 2 || !bytes.Equal(next.ID(), k.ID()) {
		t.Fatalf("WithNewGeneration: current %d generations %v", next.Current(), next.Generations())
	}
	sealed, changed, err := next.Reseal(PurposeSettings, SettingAAD("smtp.password"), old)
	if err != nil || !changed {
		t.Fatalf("Reseal = %v, %v", changed, err)
	}
	if gen, _ := SealedGeneration(sealed); gen != next.Current() {
		t.Errorf("resealed generation %d", gen)
	}
	if again, changed, err := next.Reseal(PurposeSettings, SettingAAD("smtp.password"), sealed); err != nil || changed ||
		!bytes.Equal(again, sealed) {
		t.Errorf("Reseal of a current value = %v, %v", changed, err)
	}
	only := next.WithOnlyCurrent()
	if len(only.Generations()) != 1 || only.Current() != next.Current() {
		t.Errorf("WithOnlyCurrent: %v", only.Generations())
	}
	if plain, err := only.Open(PurposeSettings, SettingAAD("smtp.password"), sealed); err != nil || string(plain) != "secret" {
		t.Errorf("Open after dropping the old generation = %q, %v", plain, err)
	}
	var unknown *UnknownGenerationError
	if _, err := only.Open(PurposeSettings, SettingAAD("smtp.password"), old); !errors.As(err, &unknown) {
		t.Errorf("Open of the old generation = %v", err)
	}
}

// TestKeyringFollowsFile checks that a keyring read from a data directory
// takes a newer secret.key when the database or a value needs it.
func TestKeyringFollowsFile(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	base := newTestKeyring(t)
	if err := base.Save(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t)
	canary, err := base.NewCanary()
	if err != nil {
		t.Fatal(err)
	}
	if err := models.SetKeyring(ctx, db, base.IDHex(), canary); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Sync(ctx, db); err != nil {
		t.Fatalf("Sync with the same generation: %v", err)
	}
	next, err := base.WithNewGeneration(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Save(dir); err != nil {
		t.Fatal(err)
	}
	// A value of the new generation is opened after reading the file again.
	sealed, err := next.Seal(PurposeAPIKey, []byte("aad"), []byte("v"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := loaded.Open(PurposeAPIKey, []byte("aad"), sealed); err != nil || string(plain) != "v" {
		t.Fatalf("Open of a newer generation = %q, %v", plain, err)
	}
	if loaded.Current() != next.Current() {
		t.Errorf("current after the reload: %d", loaded.Current())
	}
	// Sync follows the canary of the database.
	reread, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Save(dir); err != nil {
		t.Fatal(err)
	}
	third, err := next.WithNewGeneration(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := third.Save(dir); err != nil {
		t.Fatal(err)
	}
	canary, err = third.NewCanary()
	if err != nil {
		t.Fatal(err)
	}
	if err := models.SetKeyring(ctx, db, third.IDHex(), canary); err != nil {
		t.Fatal(err)
	}
	if err := reread.Sync(ctx, db); err != nil || reread.Current() != third.Current() {
		t.Errorf("Sync = %v, current %d, want %d", err, reread.Current(), third.Current())
	}
	// A keyring that was not read from a file cannot follow.
	if err := base.Sync(ctx, db); err == nil {
		t.Error("Sync of a keyring without a file succeeded")
	}
}
