package modules

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // pure-Go SQLite driver, registered as "sqlite"
)

// migrationsDir is the directory of the goose migrations inside MigrationsFS.
const migrationsDir = "app/migrations"

// dsnParams are the connection parameters of every connection: a 5 second
// busy timeout, WAL, foreign keys, NORMAL synchronous writes, zeroed deleted
// content, and BEGIN IMMEDIATE for every transaction.
const dsnParams = "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)" +
	"&_pragma=synchronous(NORMAL)&_pragma=secure_delete(1)&_txlock=immediate"

// newerDatabaseMessage is the error shown when the database schema is newer
// than the migrations of this executable.
const newerDatabaseMessage = "database was created by a newer version"

// ResolveDBPath returns the path to the database (<data>/DBFileName).
func ResolveDBPath() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, DBFileName), nil
}

// OpenDB opens the SQLite database and applies the pending migrations. If
// dbPath is empty the default path is used. A path containing "?" or "#" is
// an ExitError with ExitArgument. Other failures are ExitErrors: a schema
// newer than this executable and a lock held by another process are
// ExitConfig, a backup that cannot be made ExitFileIO, other failures
// ExitConfig with "failed to open database".
func OpenDB(dbPath string) (*sql.DB, error) {
	if dbPath == "" {
		var err error
		dbPath, err = ResolveDBPath()
		if err != nil {
			return nil, err
		}
	}
	if err := checkDSNPath(dbPath); err != nil {
		return nil, err
	}
	if err := security.MkdirPrivate(filepath.Dir(dbPath)); err != nil {
		return nil, NewExitErrorf(ExitFileIO, "failed to create data directory %s: %v; use --data-dir", filepath.Dir(dbPath), err)
	}

	db, err := sql.Open("sqlite", dbPath+dsnParams)
	if err != nil {
		return nil, NewExitErrorf(ExitConfig, "failed to open database: %v", err)
	}
	if err := runMigrations(context.Background(), db, filepath.Dir(dbPath)); err != nil {
		db.Close()
		var exitErr *ExitError
		if errors.As(err, &exitErr) {
			return nil, err
		}
		return nil, NewExitErrorf(ExitConfig, "failed to open database: %v", err)
	}
	return db, nil
}

// ReadSetupCompleted reports whether the database at dbPath records a
// completed setup (system_state.setup_completed_at is set), without applying
// migrations. A database without the system_state table, whose creation
// stopped before the schema was applied, has not completed setup. A path
// containing "?" or "#" is an ExitError with ExitArgument, and a file that
// cannot be read as a database an ExitError with ExitConfig.
func ReadSetupCompleted(ctx context.Context, dbPath string) (bool, error) {
	if err := checkDSNPath(dbPath); err != nil {
		return false, err
	}
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return false, NewExitErrorf(ExitConfig, "failed to open database: %v", err)
	}
	defer db.Close()
	var tables int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'system_state'`).Scan(&tables); err != nil {
		return false, NewExitErrorf(ExitConfig, "failed to open database: %v", err)
	}
	if tables == 0 {
		return false, nil
	}
	at, err := models.GetSetupCompletedAt(ctx, db)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, NewExitErrorf(ExitConfig, "failed to read the system state: %v", err)
	}
	return at != nil, nil
}

// checkDSNPath returns an ExitError with ExitArgument when path contains a
// character that ends the file name part of the connection string.
func checkDSNPath(path string) error {
	if strings.ContainsAny(path, "?#") {
		return NewExitErrorf(ExitArgument, `the data directory path must not contain "?" or "#": %s; use another --data-dir`, path)
	}
	return nil
}

// OptimizeDB runs PRAGMA optimize on db and reports a failure with a warning.
func OptimizeDB(db *sql.DB) {
	if _, err := db.Exec(`PRAGMA optimize`); err != nil {
		slog.Warn("failed to optimize the database", "error", err)
	}
}

// migrateLogger writes goose's output to logger: Printf as Info lines (except
// the "no migrations to run" chatter, which is dropped) and Fatalf as an Error
// line followed by exit status 1.
type migrateLogger struct {
	logger *slog.Logger
}

func (l *migrateLogger) Fatalf(format string, v ...any) {
	l.logger.Error(strings.TrimSuffix(fmt.Sprintf(format, v...), "\n"))
	os.Exit(ExitGeneral)
}

func (l *migrateLogger) Printf(format string, v ...any) {
	if strings.Contains(format, "no migrations to run") {
		return
	}
	l.logger.Info(strings.TrimSuffix(fmt.Sprintf(format, v...), "\n"))
}

// SchemaVersion returns the version of the last migration applied to db.
func SchemaVersion(db *sql.DB) (int64, error) {
	if err := goose.SetDialect("sqlite3"); err != nil {
		return 0, err
	}
	return goose.GetDBVersion(db)
}

// runMigrations applies the migrations of MigrationsFS that db lacks. A
// schema newer than the latest migration is an ExitError with ExitConfig.
// Pending migrations are applied under the data directory lock: the lock
// this process already holds, or one taken without waiting and released
// after the migrations; when another process holds it, nothing is applied
// and the result is an ExitError with ExitConfig. Before a database that
// already has a schema is migrated, a pre-migrate backup is made in
// dataDir; when it cannot be made, nothing is applied.
func runMigrations(ctx context.Context, db *sql.DB, dataDir string) error {
	if MigrationsFS == nil {
		return fmt.Errorf("migrations filesystem not initialized")
	}
	goose.SetBaseFS(MigrationsFS)
	goose.SetLogger(&migrateLogger{logger: slog.Default()})
	if err := goose.SetDialect("sqlite3"); err != nil {
		return err
	}
	migrations, err := goose.CollectMigrations(migrationsDir, 0, goose.MaxVersion)
	if err != nil {
		return err
	}
	last, err := migrations.Last()
	if err != nil {
		return err
	}
	current, err := goose.GetDBVersion(db)
	if err != nil {
		return err
	}
	switch {
	case current > last.Version:
		return NewExitError(ExitConfig, newerDatabaseMessage)
	case current == last.Version:
		return nil
	}
	if !Held() {
		if err := Lock(); err != nil {
			return err
		}
		defer func() { _ = Unlock() }()
		// Another process may have migrated the database before the lock
		// was taken.
		if current, err = goose.GetDBVersion(db); err != nil {
			return err
		}
		switch {
		case current > last.Version:
			return NewExitError(ExitConfig, newerDatabaseMessage)
		case current == last.Version:
			return nil
		}
	}
	if current > 0 {
		if _, err := CreateBackup(ctx, db, dataDir, BackupPreMigrate, current); err != nil {
			return err
		}
	}
	return goose.UpContext(ctx, db, migrationsDir)
}
