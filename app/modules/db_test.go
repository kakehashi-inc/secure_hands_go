package modules

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pressly/goose/v3"
)

// testMigrations is a migration set of two versions. The first one has the
// settings table that a backup reads.
var testMigrations = fstest.MapFS{
	"app/migrations/0001_a.sql": {Data: []byte("-- +goose Up\nCREATE TABLE a (x INTEGER);\n" +
		"CREATE TABLE settings (key TEXT NOT NULL PRIMARY KEY, value TEXT NOT NULL);\n" +
		"-- +goose Down\nDROP TABLE settings;\nDROP TABLE a;\n")},
	"app/migrations/0002_b.sql": {Data: []byte("-- +goose Up\nCREATE TABLE b (x INTEGER);\n-- +goose Down\nDROP TABLE b;\n")},
}

// useDataDir selects a new private data directory for the test.
func useDataDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetDataDir("") })
	return dir
}

// useMigrations sets MigrationsFS for the test.
func useMigrations(t *testing.T, fsys fs.FS) {
	t.Helper()
	old := MigrationsFS
	MigrationsFS = fsys
	t.Cleanup(func() { MigrationsFS = old })
}

// useFreeBytes makes the backup space check see free bytes.
func useFreeBytes(t *testing.T, free uint64) {
	t.Helper()
	old := backupFreeBytes
	backupFreeBytes = func(string) (uint64, error) { return free, nil }
	t.Cleanup(func() { backupFreeBytes = old })
}

// repoMigrations is the migration set of the repository.
var repoMigrations = os.DirFS(filepath.Join("..", ".."))

func TestOpenDBMigrations(t *testing.T) {
	dir := useDataDir(t)
	useFreeBytes(t, 1<<50)
	first := fstest.MapFS{"app/migrations/0001_a.sql": testMigrations["app/migrations/0001_a.sql"]}
	useMigrations(t, first)
	db, err := OpenDB("")
	if err != nil {
		t.Fatalf("OpenDB on a new database = %v", err)
	}
	if v, err := SchemaVersion(db); err != nil || v != 1 {
		t.Errorf("SchemaVersion = %d, %v", v, err)
	}
	db.Close()
	if Held() {
		t.Error("the lock is still held after the migrations")
	}

	// A pending migration is not applied while another process holds the
	// lock.
	useMigrations(t, testMigrations)
	other, err := os.OpenFile(filepath.Join(dir, LockFileName), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := tryLockFile(other); err != nil {
		t.Fatal(err)
	}
	_, err = OpenDB("")
	if ExitCodeOf(err) != ExitConfig || err.Error() != lockBusyMessage {
		t.Errorf("OpenDB with a pending migration while locked = %v", err)
	}
	if err := unlockFile(other); err != nil {
		t.Fatal(err)
	}

	// The lock this process holds is used as it is.
	if err := Lock(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenDB("")
	if err != nil {
		t.Fatalf("OpenDB with the lock held = %v", err)
	}
	if v, _ := SchemaVersion(db); v != 2 {
		t.Errorf("SchemaVersion after the pending migration = %d", v)
	}
	db.Close()
	if !Held() {
		t.Error("OpenDB released the lock taken before it")
	}
	if err := Unlock(); err != nil {
		t.Fatal(err)
	}

	// An up-to-date database opens while another process holds the lock.
	if err := tryLockFile(other); err != nil {
		t.Fatal(err)
	}
	db, err = OpenDB("")
	if err != nil {
		t.Errorf("OpenDB on an up-to-date database while locked = %v", err)
	} else {
		db.Close()
	}
	if err := unlockFile(other); err != nil {
		t.Fatal(err)
	}

	// A schema newer than the executable is rejected.
	useMigrations(t, first)
	_, err = OpenDB("")
	if ExitCodeOf(err) != ExitConfig || err.Error() != newerDatabaseMessage {
		t.Errorf("OpenDB on a newer database = %v", err)
	}
}

func TestOpenDBRejectsDSNCharacters(t *testing.T) {
	t.Cleanup(func() { _ = SetDataDir("") })
	for _, name := range []string{"a?b", "a#b"} {
		_, err := OpenDB(filepath.Join(t.TempDir(), name, DBFileName))
		if ExitCodeOf(err) != ExitArgument {
			t.Errorf("OpenDB in %q = %v, want exit code %d", name, err, ExitArgument)
		}
		if err := SetDataDir(filepath.Join(t.TempDir(), name)); err != nil {
			t.Fatal(err)
		}
		if _, err := DataDir(); ExitCodeOf(err) != ExitArgument {
			t.Errorf("DataDir in %q = %v, want exit code %d", name, err, ExitArgument)
		}
	}
}

func TestOpenDBConnectionSettings(t *testing.T) {
	useDataDir(t)
	useMigrations(t, repoMigrations)
	db, err := OpenDB("")
	if err != nil {
		t.Fatalf("OpenDB = %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	for pragma, want := range map[string]string{
		"foreign_keys": "1", "journal_mode": "wal", "synchronous": "1", "secure_delete": "1", "busy_timeout": "5000",
	} {
		var got string
		if err := db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("PRAGMA %s = %q, %v, want %q", pragma, got, err, want)
		}
	}

	// Every transaction takes the write lock when it begins.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	path, err := ResolveDBPath()
	if err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec(`BEGIN IMMEDIATE`); err == nil {
		t.Error("a second writer began while a transaction was open")
		_, _ = other.Exec(`ROLLBACK`)
	}
}

func TestRepositorySchemaUpAndDown(t *testing.T) {
	useDataDir(t)
	useMigrations(t, repoMigrations)
	db, err := OpenDB("")
	if err != nil {
		t.Fatalf("OpenDB = %v", err)
	}
	defer db.Close()
	objects := func() map[string]int {
		rows, err := db.Query(`SELECT type, count(*) FROM sqlite_master
		                       WHERE name NOT IN ('goose_db_version', 'sqlite_sequence')
		                         AND name NOT LIKE 'sqlite_autoindex_%' GROUP BY type`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]int{}
		for rows.Next() {
			var kind string
			var n int
			if err := rows.Scan(&kind, &n); err != nil {
				t.Fatal(err)
			}
			got[kind] = n
		}
		return got
	}
	up := objects()
	if up["table"] < 30 || up["index"] < 50 || up["trigger"] < 40 {
		t.Errorf("schema objects after up = %v", up)
	}
	ctx := context.Background()
	if err := goose.DownToContext(ctx, db, migrationsDir, 0); err != nil {
		t.Fatalf("down = %v", err)
	}
	if left := objects(); len(left) != 0 {
		t.Errorf("schema objects after down = %v", left)
	}
	if err := goose.UpContext(ctx, db, migrationsDir); err != nil {
		t.Fatalf("up again = %v", err)
	}
	if again := objects(); len(again) != len(up) || again["table"] != up["table"] ||
		again["index"] != up["index"] || again["trigger"] != up["trigger"] {
		t.Errorf("schema objects after up again = %v, want %v", again, up)
	}
}

// laterSyntax matches SQL that SQLite 3.34.0 does not parse or that the
// migrations leave out.
var laterSyntax = regexp.MustCompile(`(?i)\bSTRICT\b|\bGENERATED\s+ALWAYS\b|\)\s*(STORED|VIRTUAL)\b|` +
	`\bunixepoch\b|->|\bjson\w*\s*\(|\bIS\s+(NOT\s+)?DISTINCT\s+FROM\b|\bRETURNING\b|` +
	`\b(RIGHT|FULL)\s+(OUTER\s+)?JOIN\b|\bDROP\s+COLUMN\b|\bMATERIALIZED\b|` +
	`\b(acos|asin|atan2?|ceil(ing)?|cosh?|degrees|exp|floor|ln|log(2|10)?|mod|pi|pow(er)?|radians|` +
	`sinh?|sqrt|tanh?|trunc|concat(_ws)?|format|octet_length|unhex|timediff|string_agg)\s*\(`)

// sqlCode returns src without comments and with the contents of string
// literals removed.
func sqlCode(src string) string {
	var b strings.Builder
	inString := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case inString:
			if c == '\'' {
				inString = false
				b.WriteByte(c)
			}
		case c == '\'':
			inString = true
			b.WriteByte(c)
		case c == '-' && i+1 < len(src) && src[i+1] == '-':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			b.WriteByte('\n')
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func TestMigrationsUseOldSyntaxOnly(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "migrations", "*.sql"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("migrations = %v, %v", paths, err)
	}
	for _, path := range paths {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(sqlCode(string(src)), "\n") {
			if m := laterSyntax.FindString(line); m != "" {
				t.Errorf("%s:%d uses %q: %s", filepath.Base(path), i+1, m, strings.TrimSpace(line))
			}
		}
	}
	if got := sqlCode("SELECT 'a--b' -- x -> y\nFROM t"); got != "SELECT '' \nFROM t" {
		t.Errorf("sqlCode = %q", got)
	}
	if !laterSyntax.MatchString("CREATE TABLE t (x INTEGER) STRICT;") || laterSyntax.MatchString("CAST(x AS INTEGER)") {
		t.Error("laterSyntax does not tell the syntax apart")
	}
}

func TestPreMigrateBackup(t *testing.T) {
	dir := useDataDir(t)
	backups := filepath.Join(dir, BackupsDirName)
	useFreeBytes(t, 1<<50)
	useMigrations(t, fstest.MapFS{"app/migrations/0001_a.sql": testMigrations["app/migrations/0001_a.sql"]})
	db, err := OpenDB("")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := os.Stat(backups); !os.IsNotExist(err) {
		t.Errorf("a new database was backed up: %v", err)
	}

	// Too little space: nothing is applied.
	useMigrations(t, testMigrations)
	useFreeBytes(t, defaultMinFree)
	_, err = OpenDB("")
	if ExitCodeOf(err) != ExitFileIO || !strings.Contains(err.Error(), "not enough free space for a backup") {
		t.Errorf("OpenDB without space for a backup = %v", err)
	}
	if entries, _ := os.ReadDir(backups); len(entries) != 0 {
		t.Errorf("backups after the space check failed = %v", entries)
	}

	useFreeBytes(t, 1<<50)
	db, err = OpenDB("")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := SchemaVersion(db); v != 2 {
		t.Errorf("SchemaVersion = %d", v)
	}
	db.Close()
	entries, err := os.ReadDir(backups)
	if err != nil || len(entries) != 1 {
		t.Fatalf("backups = %v, %v", entries, err)
	}
	name := entries[0].Name()
	if !regexp.MustCompile(`^pre-migrate-[0-9]{8}T[0-9]{6}Z-v1\.db$`).MatchString(name) {
		t.Errorf("backup name = %q", name)
	}
	path := filepath.Join(backups, name)
	if fi, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Errorf("backup file = %v, %v", fi, err)
	}
	copyDB, err := sql.Open("sqlite", path+"?_query_only=1")
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	if v, err := goose.GetDBVersion(copyDB); err != nil || v != 1 {
		t.Errorf("version in the backup = %d, %v", v, err)
	}

	// An up-to-date database is not backed up again.
	db, err = OpenDB("")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if entries, _ := os.ReadDir(backups); len(entries) != 1 {
		t.Errorf("backups after opening an up-to-date database = %d", len(entries))
	}
}

// useClock makes CreateBackup see a clock that starts at start and moves
// only when it waits.
func useClock(t *testing.T, start time.Time) *[]time.Duration {
	t.Helper()
	now := start
	var waits []time.Duration
	oldNow, oldSleep := backupNow, backupSleep
	backupNow = func() time.Time { return now }
	backupSleep = func(d time.Duration) {
		waits = append(waits, d)
		now = now.Add(d)
	}
	t.Cleanup(func() { backupNow, backupSleep = oldNow, oldSleep })
	return &waits
}
