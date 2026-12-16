package cli

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// create asks for or takes the values of a new installation, its storage
// and its administrator, checks an S3 storage, then creates it: the data
// directory (dirExists tells whether it exists), the lock, the database,
// secret.key and, in one transaction, the settings, the key identifier and
// canary, the time the setup completed, the S3 storage as the upload target
// and the administrator. When a step fails, everything this run created is
// removed.
func (s *setupRun) create(ctx context.Context, dirExists bool) error {
	defaults := settings.Defaults()
	values, err := s.resolve(defaults, true)
	if err != nil {
		return err
	}
	plan, err := settings.Prepare(defaults, s.changes(defaults, values), nil)
	if err != nil {
		return s.settingsError(err)
	}
	s.warnCertificate(values, false)
	admin, err := s.resolveAdmin(ctx, nil, values, s.passwordMinLength(defaults), true)
	if err != nil {
		return err
	}
	target, err := s.prepareNewStorage(ctx)
	if err != nil {
		return err
	}

	// Interrupting the creation would leave a partial installation; signals
	// are held until it has completed or been cleaned up.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	n := &newInstallation{dir: s.dir}
	created, err := n.build(ctx, s, plan, target, admin, dirExists)
	if err != nil {
		n.cleanup()
		return err
	}
	defer func() { _ = modules.Unlock() }()
	defer n.db.Close()
	return s.report(ctx, n.db, "created", nil, "", created)
}

// newInstallation tracks what one run of setup creates, so that a failed
// run removes all of it and nothing else.
type newInstallation struct {
	dir string
	db  *sql.DB
	// firstCreatedDir is the topmost directory that this run created on the
	// way to the data directory; empty when the data directory existed.
	firstCreatedDir string
	// lockCreated, dbCreated and keyCreated tell which files this run
	// created; existingDirs are the subdirectories that existed before.
	lockCreated, dbCreated, keyCreated bool
	existingDirs                       map[string]bool
	locked                             bool
}

// cleanupDirs are the subdirectories of the data directory that a failed
// new installation removes when it created them.
var cleanupDirs = []string{"blobs", "tmp", modules.BackupsDirName}

// build creates the installation in the order: data directory, lock,
// database (OpenDB applies the migrations under the lock), secret.key, and
// one transaction with the settings of plan, the key identifier and canary,
// the completion time, the storage target (nil for the local storage) and
// admin (nil for none), and returns the administrator created.
func (n *newInstallation) build(ctx context.Context, s *setupRun, plan *settings.Plan, target *services.StorageTarget, admin *services.SetupAdmin, dirExists bool) (*setupAdminResult, error) {
	if !dirExists {
		first, err := firstMissingDir(n.dir)
		if err != nil {
			return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot access the data directory: %v", err)
		}
		if _, err := modules.EnsureDataDir(); err != nil {
			return nil, err
		}
		n.firstCreatedDir = first
	}
	n.existingDirs = map[string]bool{}
	for _, d := range cleanupDirs {
		exists, err := pathExists(filepath.Join(n.dir, d))
		if err != nil {
			return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot access the data directory: %v", err)
		}
		n.existingDirs[d] = exists
	}
	lockPath := filepath.Join(n.dir, modules.LockFileName)
	lockExists, err := pathExists(lockPath)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot access the lock file: %v", err)
	}
	if err := lock(); err != nil {
		return nil, err
	}
	n.locked = true
	n.lockCreated = !lockExists

	// Another setup may have created the installation before the lock was
	// taken.
	dbExists, keyExists, err := s.installationFiles()
	if err != nil {
		return nil, err
	}
	if dbExists || keyExists {
		return nil, modules.NewExitError(modules.ExitConfig, setupRaceMessage)
	}

	n.dbCreated = true
	db, err := modules.OpenDB(s.dbPath())
	if err != nil {
		return nil, err
	}
	n.db = db

	keyring, err := encryption.Generate(s.now)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitGeneral, "failed to generate the keys: %v", err)
	}
	n.keyCreated = true
	if err := keyring.Save(n.dir); err != nil {
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "failed to write secret.key: %v", err)
	}
	canary, err := keyring.NewCanary()
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitGeneral, "failed to create the key canary: %v", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to save the setup: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := plan.Write(ctx, tx); err != nil {
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to save the settings: %v", err)
	}
	if err := models.SetKeyring(ctx, tx, keyring.IDHex(), canary); err != nil {
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to save the key identifier: %v", err)
	}
	if err := models.SetSetupCompleted(ctx, tx, s.now.Unix()); err != nil {
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to save the setup: %v", err)
	}
	if target != nil {
		change, err := services.PlanStorage(ctx, tx, keyring, *target)
		if err != nil {
			return nil, planError(err)
		}
		if _, err := services.SetupStorage(ctx, tx, keyring, &change, s.now, false); err != nil {
			return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to save the storage: %v", err)
		}
	}
	var created *setupAdminResult
	if admin != nil {
		if created, err = s.createAdmin(ctx, tx, admin); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to save the setup: %v", err)
	}
	return created, nil
}

// cleanup removes what the failed run created: the database and its WAL
// and shared memory files, secret.key, the subdirectories it created, the
// lock file after releasing the lock, and the data directory with the
// parents it created. A file that cannot be removed is reported with a
// warning.
func (n *newInstallation) cleanup() {
	remove := func(path string) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("failed to remove a file of the failed setup", "path", path, "error", err)
		}
	}
	if n.db != nil {
		_ = n.db.Close()
	}
	if n.keyCreated {
		remove(encryption.KeyPath(n.dir))
		remove(encryption.KeyPath(n.dir) + ".tmp")
	}
	if n.dbCreated {
		db := filepath.Join(n.dir, modules.DBFileName)
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			remove(db + suffix)
		}
	}
	for _, d := range cleanupDirs {
		if exists, known := n.existingDirs[d]; known && !exists {
			path := filepath.Join(n.dir, d)
			if err := os.RemoveAll(path); err != nil {
				slog.Warn("failed to remove a file of the failed setup", "path", path, "error", err)
			}
		}
	}
	if n.locked {
		_ = modules.Unlock()
		if n.lockCreated {
			remove(filepath.Join(n.dir, modules.LockFileName))
		}
	}
	if n.firstCreatedDir == "" {
		return
	}
	for d := n.dir; ; d = filepath.Dir(d) {
		remove(d)
		if d == n.firstCreatedDir || filepath.Dir(d) == d {
			return
		}
	}
}

// firstMissingDir returns the topmost directory on the way to dir that does
// not exist (dir itself when only it is missing).
func firstMissingDir(dir string) (string, error) {
	first := dir
	for d := filepath.Dir(dir); d != filepath.Dir(d); d = filepath.Dir(d) {
		exists, err := pathExists(d)
		if err != nil {
			return "", err
		}
		if exists {
			break
		}
		first = d
	}
	return first, nil
}

// update changes the settings and the storage of the set-up installation
// and adds an administrator when asked: under the lock it checks that the
// setup completed (without applying migrations), loads secret.key, opens the
// database (applying pending migrations), checks that secret.key belongs to
// it, asks for or takes the new values, the storage and the administrator,
// checks an S3 storage, shows the changes, makes a pre-setup backup and
// saves the changes (storage.set audited) and the administrator in one
// transaction. A missing or wrong key file stops it before the database is
// migrated. Without changes nothing is backed up or saved.
func (s *setupRun) update(ctx context.Context) error {
	if err := lock(); err != nil {
		return err
	}
	defer func() { _ = modules.Unlock() }()
	completed, err := modules.ReadSetupCompleted(ctx, s.dbPath())
	if err != nil {
		return err
	}
	if !completed {
		return modules.NewExitError(modules.ExitConfig, incompleteSetupMessage)
	}
	keyring, err := encryption.Load(s.dir)
	if err != nil {
		return err
	}
	db, err := modules.OpenDB(s.dbPath())
	if err != nil {
		return err
	}
	defer db.Close()
	if err := encryption.VerifyDatabase(ctx, db, keyring); err != nil {
		return err
	}
	base, err := settings.Load(ctx, db)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to read settings: %v", err)
	}
	base.LogProblems(false)
	s.db, s.keyring = db, keyring

	values, err := s.resolve(base, false)
	if err != nil {
		return err
	}
	plan, err := settings.Prepare(base, s.changes(base, values), keyring)
	if err != nil {
		return s.settingsError(err)
	}
	s.warnCertificate(values, !changesCertificate(plan))
	admin, err := s.resolveAdmin(ctx, db, values, s.passwordMinLength(base), s.asked)
	if err != nil {
		return err
	}
	storageChange, err := s.planStorage(ctx, db, keyring)
	if err != nil {
		return err
	}
	if !plan.Changed() && admin == nil && storageChange == nil {
		s.env.Text("No changes; nothing was saved.")
		return s.report(ctx, db, "unchanged", nil, "", nil)
	}
	diffs := plan.Diffs()
	if storageChange != nil {
		current, err := models.GetUploadTargetStorageBackend(ctx, db)
		if err != nil {
			return modules.NewExitErrorf(modules.ExitConfig, "failed to read the storage: %v", err)
		}
		diffs = append(diffs, settings.Diff{Key: storageChangeKey, Before: storageLabel(s.dir, &current),
			After: s.storageChangeLabel(storageChange)})
	}
	if len(diffs) > 0 {
		s.showChanges(diffs)
	}
	if err := s.confirmPublicURL(diffs); err != nil {
		return err
	}
	version, err := modules.SchemaVersion(db)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to read the schema version: %v", err)
	}
	backup, err := modules.CreateBackup(ctx, db, s.dir, modules.BackupPreSetup, version)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to save the settings: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := plan.Write(ctx, tx); err != nil {
		if errors.Is(err, settings.ErrConcurrentChange) {
			return modules.NewExitError(modules.ExitConfig, err.Error())
		}
		return modules.NewExitErrorf(modules.ExitConfig, "failed to save the settings: %v", err)
	}
	if storageChange != nil {
		if _, err := services.SetupStorage(ctx, tx, keyring, storageChange, s.now, true); err != nil {
			var se *services.Error
			if errors.As(err, &se) && se.Code == services.CodeStateConflict {
				return modules.NewExitError(modules.ExitConfig, storageRaceMessage)
			}
			return modules.NewExitErrorf(modules.ExitConfig, "failed to save the storage: %v", err)
		}
	}
	var created *setupAdminResult
	if admin != nil {
		if created, err = s.createAdmin(ctx, tx, admin); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to save the settings: %v", err)
	}
	return s.report(ctx, db, "updated", diffs, backup, created)
}

// changesCertificate reports whether the plan changes a TLS file path.
func changesCertificate(plan *settings.Plan) bool {
	return slices.ContainsFunc(plan.Diffs(), func(d settings.Diff) bool {
		return d.Key == settings.ServerTLSCertFile || d.Key == settings.ServerTLSKeyFile
	})
}

// showChanges prints the changes before they are saved, "current -> new".
func (s *setupRun) showChanges(diffs []settings.Diff) {
	s.env.Text("Changes:")
	for _, d := range diffs {
		if d.Redacted {
			s.env.Text("  %s: (changed)", d.Key)
			continue
		}
		s.env.Text("  %s: %s -> %s", d.Key, displayValue(d.Before), displayValue(d.After))
	}
}

// displayValue returns v, or "(none)" for the empty value.
func displayValue(v string) string {
	if v == "" {
		return "(none)"
	}
	return v
}

// warnPublicURLChange warns about the effects of a change of the public
// URL from before to after: on the links, on the sessions when the scheme
// or the host changes, and on HSTS from HTTPS to HTTP.
func warnPublicURLChange(before, after string) {
	slog.Warn(urlChangeWarning, "from", before, "to", after)
	oldURL, err1 := url.Parse(before)
	newURL, err2 := url.Parse(after)
	if err1 == nil && err2 == nil {
		if oldURL.Scheme != newURL.Scheme || oldURL.Hostname() != newURL.Hostname() {
			slog.Warn(urlOriginWarning)
		}
		if oldURL.Scheme == "https" && newURL.Scheme == "http" {
			slog.Warn(urlHSTSWarning)
		}
	}
}

// confirmPublicURL warns about the effects of a change of the public URL
// among diffs and asks for confirmation unless -y is given. Without a
// terminal the change needs -y.
func (s *setupRun) confirmPublicURL(diffs []settings.Diff) error {
	i := slices.IndexFunc(diffs, func(d settings.Diff) bool { return d.Key == settings.ServerPublicURL })
	if i < 0 || diffs[i].Before == "" {
		return nil
	}
	warnPublicURLChange(diffs[i].Before, diffs[i].After)
	if s.cmd.Yes {
		return nil
	}
	if s.prompter == nil {
		return argumentErrorf("%s", confirmationMessage)
	}
	ok, err := s.prompter.Confirm("Save the new public URL?", false)
	if err != nil || !ok {
		return argumentErrorf("%s", setupCancelledMessage)
	}
	return nil
}
