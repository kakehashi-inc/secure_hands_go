package cli

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// Notes of maintenance backup.
var backupNotes = []string{
	"The backup holds the database only. Keep secret.key in another place than the database backups: " +
		"a database cannot be used without its key file.",
	"Copy the files of the blobs directory of the data directory after this backup, file by file; " +
		"protect the files of an S3 storage with the versioning or the replication of the bucket.",
	"After restoring a backup, run \"" + modules.AppName + " maintenance verify\" before starting the server.",
}

// MaintenanceCmd groups the checks and the backup of the data directory.
type MaintenanceCmd struct {
	Verify MaintenanceVerifyCmd `cmd:"" help:"Check the database, secret.key and the storages against each other (local mode only)"`
	Backup MaintenanceBackupCmd `cmd:"" help:"Back up the database while the server may keep running (local mode only)"`
}

// MaintenanceVerifyCmd checks the data directory.
type MaintenanceVerifyCmd struct {
	localCommand
	Fix     bool `help:"Remove the stored objects and temporary files that nothing refers to, abort the leftover S3 multipart uploads and store the folded file names again"`
	Content bool `help:"Read every stored object and compare it with its digest"`
}

// Run runs the checks of services.Maintenance.Verify and prints the table
// CHECK / STATUS / COUNT / DETAILS; -q prints the checks that are not ok.
// A check with the status error is ExitConfig.
func (c *MaintenanceVerifyCmd) Run(env *Env) error {
	b, err := openVerifyBackend(env)
	if err != nil {
		return err
	}
	files, err := b.fileOps()
	if err != nil {
		return err
	}
	ctx, stop := interruptContext()
	defer stop()
	report, err := services.NewMaintenance(files, b.keyring).Verify(ctx,
		services.VerifyOptions{Fix: c.Fix, Content: c.Content})
	if ctx.Err() != nil {
		return modules.NewExitError(modules.ExitExec, "maintenance verify interrupted")
	}
	if err != nil {
		return err
	}
	rows := [][]string{{"CHECK", "STATUS", "COUNT", "DETAILS"}}
	for _, check := range report.Checks {
		rows = append(rows, []string{check.Check, check.Status, strconv.FormatInt(check.Count, 10), verifyDetails(check)})
		if check.Status != services.VerifyOK {
			env.Quiet(check.Check + " " + check.Status)
		}
		if check.Fixed > 0 {
			b.changed = true
		}
	}
	env.Table(rows)
	if err := env.JSON(report); err != nil {
		return err
	}
	if report.Errors > 0 {
		return modules.NewExitErrorf(modules.ExitConfig, "maintenance verify found errors in %d checks", report.Errors)
	}
	return nil
}

// verifyDetails returns the details of a check on one line, with the number
// of the problems repaired first.
func verifyDetails(c services.VerifyCheck) string {
	parts := c.Details
	if c.Fixed > 0 {
		parts = append([]string{fmt.Sprintf("fixed %d", c.Fixed)}, parts...)
	}
	return valueOrDash(strings.Join(parts, "; "))
}

// openVerifyBackend returns the backend of the run for maintenance verify:
// like OpenLocalBackend, but a secret.key that does not belong to the
// database does not stop it, as the check of secret.key reports it.
func openVerifyBackend(env *Env) (*LocalBackend, error) {
	if env.openBackend != nil || env.backend != nil {
		return env.localBackend()
	}
	ctx := context.Background()
	if err := modules.CheckLocalDataDir(); err != nil {
		return nil, err
	}
	dir, err := modules.DataDir()
	if err != nil {
		return nil, err
	}
	dbPath, err := modules.ResolveDBPath()
	if err != nil {
		return nil, err
	}
	completed, err := modules.ReadSetupCompleted(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	if !completed {
		return nil, modules.NewExitError(modules.ExitConfig, modules.NotSetUpMessage)
	}
	keyring, err := encryption.Load(dir)
	if err != nil {
		return nil, err
	}
	db, err := modules.OpenDB(dbPath)
	if err != nil {
		return nil, err
	}
	snap, err := settings.Load(ctx, db)
	if err != nil {
		db.Close()
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to read settings: %v", err)
	}
	logs := modules.OpenLogFiles(dir, slog.Default().Handler(), modules.LogAudit)
	b, err := NewLocalBackend(dir, db, keyring, snap, logs)
	if err != nil {
		logs.Close()
		db.Close()
		return nil, err
	}
	b.notify = notifyServer
	env.backend = b
	return b, nil
}

// MaintenanceBackupCmd backs up the database.
type MaintenanceBackupCmd struct {
	localCommand
	Output *string `short:"o" placeholder:"PATH" help:"File to create, or a directory to create it in (default: the backups directory of the data directory)"`
}

// backupResult is the result of maintenance backup.
type backupResult struct {
	Path          string   `json:"path"`
	Bytes         int64    `json:"bytes"`
	SHA256        string   `json:"sha256"`
	SchemaVersion int64    `json:"schema_version"`
	Notes         []string `json:"notes"`
}

// Run copies the database with VACUUM INTO to a new file
// (modules.CreateBackupAt), without the data directory lock, and prints
// its path, size, SHA-256 and database version with the notes on what the
// backup does not hold. -q prints the path.
func (c *MaintenanceBackupCmd) Run(env *Env) error {
	ctx := context.Background()
	if err := modules.CheckLocalDataDir(); err != nil {
		return err
	}
	dir, err := modules.DataDir()
	if err != nil {
		return err
	}
	dbPath, err := modules.ResolveDBPath()
	if err != nil {
		return err
	}
	completed, err := modules.ReadSetupCompleted(ctx, dbPath)
	if err != nil {
		return err
	}
	if !completed {
		return modules.NewExitError(modules.ExitConfig, modules.NotSetUpMessage)
	}
	db, err := modules.OpenDB(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	var out backupResult
	if out.Bytes, out.Path, err = c.write(ctx, db, dir); err != nil {
		return err
	}
	if out.SHA256, err = fileSHA256(out.Path); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot read the backup %s: %v", out.Path, err)
	}
	if out.SchemaVersion, err = modules.SchemaVersion(db); err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to read the schema version: %v", err)
	}
	out.Notes = backupNotes
	env.Text("Backed up the database to %s.", out.Path)
	env.Pairs([][2]string{{"Size", strconv.FormatInt(out.Bytes, 10) + " bytes"}, {"SHA-256", out.SHA256},
		{"Database version", strconv.FormatInt(out.SchemaVersion, 10)}})
	for _, note := range backupNotes {
		env.Text("%s", note)
	}
	env.Quiet(out.Path)
	return env.JSON(out)
}

// write creates the backup of db at --output, or with a new name in the
// directory that --output names (by default the backups directory of the
// data directory dir), and returns its size and path. A new name is taken
// again one second later while a file has it.
func (c *MaintenanceBackupCmd) write(ctx context.Context, db *sql.DB, dir string) (int64, string, error) {
	target := filepath.Join(dir, modules.BackupsDirName)
	named := false
	if c.Output != nil {
		abs, err := filepath.Abs(*c.Output)
		if err != nil {
			return 0, "", argumentErrorf("invalid --output %q: %v", *c.Output, err)
		}
		target = abs
		fi, err := os.Stat(abs)
		named = errors.Is(err, fs.ErrNotExist) || (err == nil && !fi.IsDir())
	} else if err := security.MkdirPrivate(target); err != nil {
		return 0, "", modules.NewExitErrorf(modules.ExitFileIO, "failed to create the backup directory %s: %v", target, err)
	}
	if named {
		n, err := modules.CreateBackupAt(ctx, db, dir, target)
		return n, target, err
	}
	for range modules.BackupNameRetries {
		path := filepath.Join(target, modules.NewBackupName(time.Now()))
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			n, err := modules.CreateBackupAt(ctx, db, dir, path)
			return n, path, err
		}
		time.Sleep(time.Second)
	}
	return 0, "", modules.NewExitErrorf(modules.ExitFileIO, "cannot find a free name for a backup in %s", target)
}

// fileSHA256 returns the SHA-256 of the file at path in lower-case
// hexadecimal.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
