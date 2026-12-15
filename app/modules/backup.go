package modules

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"time"

	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Prefixes of the automatic backups.
const (
	// BackupPreMigrate is the prefix of the backups made before pending
	// migrations are applied.
	BackupPreMigrate = "pre-migrate"
	// BackupPreSetup is the prefix of the backups made before setup saves
	// changes to a set-up data directory.
	BackupPreSetup = "pre-setup"
	// BackupPreRotate is the prefix of the backups made before key rotate.
	BackupPreRotate = "pre-rotate"
)

// backupNow, backupSleep and backupFreeBytes are the clock, the wait and the
// free space query used by CreateBackup.
var (
	backupNow       = time.Now
	backupSleep     = time.Sleep
	backupFreeBytes = FreeDiskBytes
)

// CreateBackup copies db with VACUUM INTO to
// <dataDir>/backups/<prefix>-<YYYYMMDD>T<HHMMSS>Z-v<version>.db (UTC), makes
// the file private to the user, syncs it and checks it with PRAGMA
// quick_check, and then removes the backups of prefix beyond the newest
// BackupGenerations. When a file of the name exists it waits one second and
// takes a new time stamp. It first requires free space for the logical size
// of the database plus upload.min_free_bytes. Every failure is an ExitError
// with ExitFileIO, and a partly written backup is removed. It returns the
// path of the backup.
func CreateBackup(ctx context.Context, db *sql.DB, dataDir, prefix string, version int64) (string, error) {
	dir := filepath.Join(dataDir, BackupsDirName)
	if err := security.MkdirPrivate(dir); err != nil {
		return "", NewExitErrorf(ExitFileIO, "failed to create the backup directory %s: %v", dir, err)
	}
	if err := checkBackupSpace(ctx, db, dir); err != nil {
		return "", err
	}
	path, err := newBackupPath(dir, prefix, version)
	if err != nil {
		return "", err
	}
	if err := writeBackup(ctx, db, path); err != nil {
		_ = os.Remove(path)
		return "", NewExitErrorf(ExitFileIO, "failed to create the backup %s: %v", path, err)
	}
	pruneBackups(dir, prefix, BackupGenerations)
	slog.Info("backed up the database to " + path)
	return path, nil
}

// BackupOutsideMinFree is the free space that a backup outside the data
// directory must leave beyond the logical size of the database.
const BackupOutsideMinFree = 64 << 20

// CreateBackupAt copies db with VACUUM INTO to path, a file that must not
// exist yet, makes the file private to the user, syncs it and checks it
// with PRAGMA quick_check. It first requires free space for the logical
// size of the database plus upload.min_free_bytes when path lies in the
// data directory dataDir, plus BackupOutsideMinFree elsewhere. Every
// failure is an ExitError with ExitFileIO, and a partly written backup is
// removed; an existing file is left as it is. It returns the size of the
// backup in bytes.
func CreateBackupAt(ctx context.Context, db *sql.DB, dataDir, path string) (int64, error) {
	var pageCount, pageSize int64
	if err := db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pageCount); err != nil {
		return 0, NewExitErrorf(ExitFileIO, "failed to read the database size: %v", err)
	}
	if err := db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err != nil {
		return 0, NewExitErrorf(ExitFileIO, "failed to read the database size: %v", err)
	}
	size := uint64(pageCount) * uint64(pageSize)
	reserve, reserveName := uint64(BackupOutsideMinFree), "free space reserve"
	if isWithin(path, dataDir) {
		minFree, err := settings.ReadInt(ctx, db, settings.UploadMinFreeBytes)
		if err != nil {
			return 0, NewExitErrorf(ExitFileIO, "failed to read settings: %v", err)
		}
		reserve, reserveName = uint64(minFree), settings.UploadMinFreeBytes
	}
	dir := filepath.Dir(path)
	free, err := backupFreeBytes(dir)
	if err != nil {
		return 0, NewExitErrorf(ExitFileIO, "failed to read the free space of %s: %v", dir, err)
	}
	if free < size+reserve {
		return 0, NewExitErrorf(ExitFileIO,
			"not enough free space for a backup in %s: %d bytes needed (database %d + %s %d), %d available",
			dir, size+reserve, size, reserveName, reserve, free)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return 0, NewExitErrorf(ExitFileIO, "%s already exists; choose another output", path)
	}
	if err != nil {
		return 0, NewExitErrorf(ExitFileIO, "cannot create the backup %s: %v", path, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return 0, NewExitErrorf(ExitFileIO, "cannot create the backup %s: %v", path, err)
	}
	if err := writeBackup(ctx, db, path); err != nil {
		_ = os.Remove(path)
		return 0, NewExitErrorf(ExitFileIO, "failed to create the backup %s: %v", path, err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return 0, NewExitErrorf(ExitFileIO, "cannot read the backup %s: %v", path, err)
	}
	return fi.Size(), nil
}

// NewBackupName returns the name of a backup made at now:
// backup-<YYYYMMDD>T<HHMMSS>Z.db (UTC).
func NewBackupName(now time.Time) string {
	return "backup-" + i18n.FileStampUTC(now) + ".db"
}

// checkBackupSpace returns an ExitError with ExitFileIO when the file system
// of dir has less free space than the logical size of db plus
// upload.min_free_bytes.
func checkBackupSpace(ctx context.Context, db *sql.DB, dir string) error {
	var pageCount, pageSize int64
	if err := db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pageCount); err != nil {
		return NewExitErrorf(ExitFileIO, "failed to read the database size: %v", err)
	}
	if err := db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err != nil {
		return NewExitErrorf(ExitFileIO, "failed to read the database size: %v", err)
	}
	minFree, err := settings.ReadInt(ctx, db, settings.UploadMinFreeBytes)
	if err != nil {
		return NewExitErrorf(ExitFileIO, "failed to read settings: %v", err)
	}
	size := uint64(pageCount) * uint64(pageSize)
	need := size + uint64(minFree)
	free, err := backupFreeBytes(dir)
	if err != nil {
		return NewExitErrorf(ExitFileIO, "failed to read the free space of %s: %v", dir, err)
	}
	if free < need {
		return NewExitErrorf(ExitFileIO,
			"not enough free space for a backup in %s: %d bytes needed (database %d + %s %d), %d available",
			dir, need, size, settings.UploadMinFreeBytes, minFree, free)
	}
	return nil
}

// newBackupPath returns a path in dir for a new backup of prefix and version
// that no file uses yet.
func newBackupPath(dir, prefix string, version int64) (string, error) {
	for range BackupNameRetries {
		name := fmt.Sprintf("%s-%s-v%d.db", prefix, i18n.FileStampUTC(backupNow()), version)
		path := filepath.Join(dir, name)
		_, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", NewExitErrorf(ExitFileIO, "cannot access %s: %v", path, err)
		}
		backupSleep(time.Second)
	}
	return "", NewExitErrorf(ExitFileIO, "cannot find a free name for a backup in %s", dir)
}

// writeBackup writes the copy of db to path, restricts it to the user,
// syncs the file and its directory, and checks the copy.
func writeBackup(ctx context.Context, db *sql.DB, path string) error {
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	if err := f.Close(); err != nil {
		return err
	}
	if syncErr != nil {
		return syncErr
	}
	if err := security.SyncDir(filepath.Dir(path)); err != nil {
		return err
	}
	return quickCheck(ctx, path)
}

// quickCheck opens the database at path without changing it and returns an
// error unless PRAGMA quick_check reports "ok".
func quickCheck(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", path+"?_query_only=1")
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `PRAGMA quick_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var results []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return err
		}
		results = append(results, s)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(results) != 1 || results[0] != "ok" {
		return fmt.Errorf("quick_check reported %q", results)
	}
	return nil
}

// backupFile is one automatic backup found in the backup directory.
type backupFile struct {
	name    string
	stamp   string
	version int64
}

// pruneBackups removes the backups of prefix in dir beyond the newest keep.
// Only regular files whose names follow the backup naming rule of prefix
// count; anything else is left alone. A file that cannot be removed is
// reported with a warning.
func pruneBackups(dir, prefix string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		slog.Warn("failed to list the backups", "error", err)
		return
	}
	pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-([0-9]{8}T[0-9]{6}Z)-v([0-9]+)\.db$`)
	var found []backupFile
	for _, e := range entries {
		m := pattern.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		fi, err := os.Lstat(filepath.Join(dir, e.Name()))
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		version, err := strconv.ParseInt(m[2], 10, 64)
		if err != nil {
			continue
		}
		found = append(found, backupFile{name: e.Name(), stamp: m[1], version: version})
	}
	// Newest first: by time stamp, then by version.
	slices.SortFunc(found, func(a, b backupFile) int {
		if c := cmp.Compare(b.stamp, a.stamp); c != 0 {
			return c
		}
		return cmp.Compare(b.version, a.version)
	})
	for _, old := range found[min(keep, len(found)):] {
		path := filepath.Join(dir, old.name)
		if err := os.Remove(path); err != nil {
			slog.Warn("failed to remove an old backup", "path", path, "error", err)
		}
	}
}
