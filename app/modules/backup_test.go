package modules

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/settings"
)

func TestCreateBackupKeepsGenerations(t *testing.T) {
	dir := useDataDir(t)
	useMigrations(t, repoMigrations)
	useFreeBytes(t, 1<<50)
	db, err := OpenDB("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := models.SetSetting(ctx, db, "site.name", "Files"); err != nil {
		t.Fatal(err)
	}
	waits := useClock(t, time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC))
	var paths []string
	for range 4 {
		path, err := CreateBackup(ctx, db, dir, BackupPreMigrate, 1)
		if err != nil {
			t.Fatalf("CreateBackup = %v", err)
		}
		paths = append(paths, path)
	}
	// Every backup after the first found its name taken and waited.
	if len(*waits) != 3 {
		t.Errorf("waits = %v", *waits)
	}
	if filepath.Base(paths[0]) != "pre-migrate-20261215T010203Z-v1.db" ||
		filepath.Base(paths[3]) != "pre-migrate-20261215T010206Z-v1.db" {
		t.Errorf("backup names = %v", paths)
	}
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Errorf("the oldest of four backups is kept: %v", err)
	}
	for _, path := range paths[1:] {
		if err := quickCheck(ctx, path); err != nil {
			t.Errorf("quickCheck(%s) = %v", path, err)
		}
	}
}

func TestNewBackupPathGivesUp(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)
	for i := range BackupNameRetries {
		name := "pre-migrate-20261215T01020" + strconv.Itoa(3+i) + "Z-v1.db"
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	waits := useClock(t, start)
	_, err := newBackupPath(dir, BackupPreMigrate, 1)
	if ExitCodeOf(err) != ExitFileIO || len(*waits) != BackupNameRetries {
		t.Errorf("newBackupPath with every name taken = %v after %d waits", err, len(*waits))
	}
}

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	files := []string{
		"pre-migrate-20260101T000000Z-v1.db",
		"pre-migrate-20260101T000000Z-v2.db",
		"pre-migrate-20260102T000000Z-v1.db",
		"pre-migrate-20260103T000000Z-v1.db",
		"pre-migrate-old.db",
		"pre-migrate-20260101T000000Z-v1.db-wal",
		"pre-other-20250101T000000Z-v1.db",
		"backup-20250101.db",
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "pre-migrate-20270101T000000Z-v1.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	pruneBackups(dir, BackupPreMigrate, BackupGenerations)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{
		"backup-20250101.db",
		"pre-migrate-20260101T000000Z-v1.db-wal",
		"pre-migrate-20260101T000000Z-v2.db",
		"pre-migrate-20260102T000000Z-v1.db",
		"pre-migrate-20260103T000000Z-v1.db",
		"pre-migrate-20270101T000000Z-v1.db",
		"pre-migrate-old.db",
		"pre-other-20250101T000000Z-v1.db",
	}
	if !slices.Equal(got, want) {
		t.Errorf("after pruning = %v, want %v", got, want)
	}
}

func TestUploadMinFreeBytes(t *testing.T) {
	useDataDir(t)
	useMigrations(t, repoMigrations)
	db, err := OpenDB("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if got, err := settings.ReadInt(ctx, db, settings.UploadMinFreeBytes); err != nil || got != defaultMinFree {
		t.Errorf("without a saved value = %d, %v", got, err)
	}
	for saved, want := range map[string]int64{
		"0":             0,
		"5368709120":    5368709120,
		"abc":           defaultMinFree,
		"-1":            defaultMinFree,
		"1099511627777": defaultMinFree,
	} {
		if err := models.SetSetting(ctx, db, settings.UploadMinFreeBytes, saved); err != nil {
			t.Fatal(err)
		}
		if got, err := settings.ReadInt(ctx, db, settings.UploadMinFreeBytes); err != nil || got != want {
			t.Errorf("saved %q = %d, %v, want %d", saved, got, err, want)
		}
	}
}

// defaultMinFree is the default of upload.min_free_bytes.
const defaultMinFree = 1 << 30
