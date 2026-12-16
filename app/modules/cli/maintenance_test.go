package cli

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/storage"
)

// runLocal parses args as a command line of the maintenance, key, storage,
// file and apikey commands and runs it in the local mode, returning the
// standard output and the error as the CLI reports it.
func runLocal(t *testing.T, mode modules.OutputMode, args ...string) (string, error) {
	t.Helper()
	var root struct {
		Maintenance MaintenanceCmd `cmd:""`
		Key         KeyCmd         `cmd:""`
		Storage     StorageCmd     `cmd:""`
		File        FileCmd        `cmd:""`
		APIKey      APIKeyCmd      `cmd:"" name:"apikey"`
	}
	p, err := kong.New(&root, kong.Exit(func(int) { t.Fatalf("kong exited on %q", args) }))
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := p.Parse(args)
	if err != nil {
		return "", modules.NewExitErrorf(modules.ExitArgument, "%v", err)
	}
	env, out, _ := newEnv(mode)
	env.Terminal = false
	if err := CheckCommand(ctx.Selected().Target.Addr().Interface(), env.Conn); err != nil {
		return "", err
	}
	err = ctx.Run(env)
	env.Close()
	return out.String(), client.ExitErrorOf(err)
}

// mustLocal runs args with runLocal and fails the test on an error.
func mustLocal(t *testing.T, mode modules.OutputMode, args ...string) string {
	t.Helper()
	out, err := runLocal(t, mode, args...)
	if err != nil {
		t.Fatalf("%q: %v", args, err)
	}
	return out
}

// setupLocal sets up a data directory with the local storage and returns
// it.
func setupLocal(t *testing.T, args ...string) string {
	t.Helper()
	dir, _ := setupTest(t)
	env, _, errb := newEnv(modules.OutputQuiet)
	base := []string{"--public-url", "https://files.example.org", "--exposure", "direct"}
	if len(args) == 0 {
		args = []string{"--no-admin"}
	}
	if err := runSetup(t, env, append(base, args...)...); err != nil {
		t.Fatalf("setup = %v; stderr %q", err, errb)
	}
	return dir
}

// uploadShared uploads a new file with content as a shared file and
// returns its ID.
func uploadShared(t *testing.T, name, content string, args ...string) int64 {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	out := mustLocal(t, modules.OutputJSON, append([]string{"file", "upload", path, "--shared", "--expires-in", "1d",
		"--downloads", "5"}, args...)...)
	var files []struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &files); err != nil || len(files) != 1 {
		t.Fatalf("file upload printed %q: %v", out, err)
	}
	return files[0].ID
}

// objectFile returns the path of the object of the file id in the local
// storage of dir.
func objectFile(t *testing.T, dir string, db *sql.DB, id int64) string {
	t.Helper()
	var key string
	if err := db.QueryRow(`SELECT b.object_key FROM files f JOIN blobs b ON b.id = f.blob_id WHERE f.id = ?`, id).Scan(&key); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, storage.BlobsDir, filepath.FromSlash(storage.ObjectPath(key)))
}

// writeAged writes content to path, creating its directory, and dates it
// age ago.
func writeAged(t *testing.T, path, content string, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// verifyReport runs maintenance verify with args and --json and returns
// the report and the error.
func verifyReport(t *testing.T, args ...string) (services.VerifyReport, error) {
	t.Helper()
	out, err := runLocal(t, modules.OutputJSON, append([]string{"maintenance", "verify"}, args...)...)
	var report services.VerifyReport
	if jerr := json.Unmarshal([]byte(out), &report); jerr != nil {
		t.Fatalf("maintenance verify %q printed %q: %v (%v)", args, out, jerr, err)
	}
	return report, err
}

// checkOf returns the check name of report.
func checkOf(t *testing.T, report services.VerifyReport, name string) services.VerifyCheck {
	t.Helper()
	i := slices.IndexFunc(report.Checks, func(c services.VerifyCheck) bool { return c.Check == name })
	if i < 0 {
		t.Fatalf("no check %s in %+v", name, report)
	}
	return report.Checks[i]
}

func TestMaintenanceVerify(t *testing.T) {
	dir := setupLocal(t)
	ids := []int64{uploadShared(t, "a.txt", "first file\n"), uploadShared(t, "b.txt", "second file\n"),
		uploadShared(t, "c.txt", "third file\n", "--no-server-encryption")}
	_, db := openSnapshot(t, dir)

	report, err := verifyReport(t)
	if err != nil || report.Errors != 0 || len(report.Checks) != 14 {
		t.Fatalf("maintenance verify of a sound directory = %+v, %v", report, err)
	}
	for _, c := range report.Checks {
		if c.Status != services.VerifyOK {
			t.Errorf("check %s = %+v", c.Check, c)
		}
	}
	if out := mustLocal(t, modules.OutputQuiet, "maintenance", "verify"); out != "" {
		t.Errorf("maintenance verify -q of a sound directory printed %q", out)
	}
	if out := mustLocal(t, modules.OutputText, "maintenance", "verify"); !strings.HasPrefix(out, "CHECK") ||
		!strings.Contains(out, "schema_version") {
		t.Errorf("maintenance verify printed %q", out)
	}

	// Objects and temporary files that nothing refers to, a wrong folded
	// name, a missing object and a changed one.
	orphanKey, err := storage.NewObjectKey()
	if err != nil {
		t.Fatal(err)
	}
	freshKey, err := storage.NewObjectKey()
	if err != nil {
		t.Fatal(err)
	}
	blobs := filepath.Join(dir, storage.BlobsDir)
	orphan := filepath.Join(blobs, filepath.FromSlash(storage.ObjectPath(orphanKey)))
	fresh := filepath.Join(blobs, filepath.FromSlash(storage.ObjectPath(freshKey)))
	stray := filepath.Join(blobs, "notes.txt")
	writeAged(t, orphan, "left over", 48*time.Hour)
	writeAged(t, fresh, "being written", time.Minute)
	writeAged(t, stray, "not an object", 48*time.Hour)
	uploads := filepath.Join(dir, filepath.FromSlash(storage.UploadsDir))
	writeAged(t, filepath.Join(uploads, "old-session"), "stale", 2*time.Hour)
	writeAged(t, filepath.Join(uploads, "new-session"), "recent", time.Minute)
	writeAged(t, filepath.Join(dir, "tmp", "import-1", "x"), "import", time.Minute)
	if _, err := db.Exec(`UPDATE files SET name_fold = 'wrong' WHERE id = ?`, ids[0]); err != nil {
		t.Fatal(err)
	}
	missing := objectFile(t, dir, db, ids[1])
	if err := os.Rename(missing, missing+".away"); err != nil {
		t.Fatal(err)
	}
	changed := objectFile(t, dir, db, ids[2])
	original, err := os.ReadFile(changed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changed, []byte(strings.ToUpper(string(original))), 0o600); err != nil {
		t.Fatal(err)
	}

	quiet, err := runLocal(t, modules.OutputQuiet, "maintenance", "verify")
	if modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != "maintenance verify found errors in 1 checks" {
		t.Errorf("maintenance verify with a missing object = %v", err)
	}
	if want := "objects error\norphan_objects warn\nstale_uploads warn\nname_fold warn\n"; quiet != want {
		t.Errorf("maintenance verify -q = %q, want %q", quiet, want)
	}
	report, _ = verifyReport(t, "--content")
	if c := checkOf(t, report, services.CheckObjects); c.Count != 2 || !strings.Contains(strings.Join(c.Details, "\n"), "does not match") {
		t.Errorf("objects with --content = %+v", c)
	}
	if c := checkOf(t, report, services.CheckOrphanObjects); c.Count != 1 || !strings.Contains(c.Details[0], orphanKey) {
		t.Errorf("orphan_objects = %+v", c)
	}
	if c := checkOf(t, report, services.CheckStaleUploads); c.Count != 2 {
		t.Errorf("stale_uploads = %+v", c)
	}

	// --fix repairs what it may and leaves the rest.
	report, err = verifyReport(t, "--fix")
	if modules.ExitCodeOf(err) != modules.ExitConfig {
		t.Errorf("maintenance verify --fix with a missing object = %v", err)
	}
	for name, fixed := range map[string]int64{services.CheckOrphanObjects: 1, services.CheckStaleUploads: 2, services.CheckNameFold: 1} {
		if c := checkOf(t, report, name); c.Fixed != fixed || c.Status != services.VerifyOK {
			t.Errorf("%s with --fix = %+v", name, c)
		}
	}
	mustNotExist(t, orphan)
	mustNotExist(t, filepath.Join(uploads, "old-session"))
	mustNotExist(t, filepath.Join(dir, "tmp", "import-1"))
	for _, path := range []string{fresh, stray, filepath.Join(uploads, "new-session")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("--fix removed %s: %v", path, err)
		}
	}
	var fold string
	if err := db.QueryRow(`SELECT name_fold FROM files WHERE id = ?`, ids[0]).Scan(&fold); err != nil || fold != "a.txt" {
		t.Errorf("name_fold after --fix = %q, %v", fold, err)
	}
	if out, _ := runLocal(t, modules.OutputText, "maintenance", "verify", "--fix"); !strings.Contains(out, "the object is missing") {
		t.Errorf("maintenance verify --fix printed %q", out)
	}

	// Reference counts are reported, never repaired.
	if _, err := db.Exec(`UPDATE blobs SET ref_count = ref_count + 1 WHERE id = (SELECT blob_id FROM files WHERE id = ?)`, ids[0]); err != nil {
		t.Fatal(err)
	}
	report, _ = verifyReport(t, "--fix")
	if c := checkOf(t, report, services.CheckRefCounts); c.Status != services.VerifyError || c.Fixed != 0 {
		t.Errorf("ref_counts = %+v", c)
	}
	if _, err := db.Exec(`UPDATE blobs SET ref_count = ref_count - 1 WHERE id = (SELECT blob_id FROM files WHERE id = ?)`, ids[0]); err != nil {
		t.Fatal(err)
	}

	// The restored objects pass, also with --content.
	if err := os.Rename(missing+".away", missing); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changed, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := mustLocal(t, modules.OutputQuiet, "maintenance", "verify", "--content"); out != "" {
		t.Errorf("maintenance verify --content after the repair printed %q", out)
	}
}

func TestMaintenanceVerifySecretKey(t *testing.T) {
	dir := setupLocal(t)
	other := setupLocal(t)
	key, err := os.ReadFile(filepath.Join(other, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if err := modules.SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret.key"), key, 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := verifyReport(t)
	if modules.ExitCodeOf(err) != modules.ExitConfig {
		t.Errorf("maintenance verify with another secret.key = %v", err)
	}
	if c := checkOf(t, report, services.CheckSecretKey); c.Status != services.VerifyError {
		t.Errorf("secret_key = %+v", c)
	}
}

func TestMaintenanceVerifyS3(t *testing.T) {
	dir := setupLocal(t)
	endpoint := fakeS3Server(t)
	mustLocal(t, modules.OutputQuiet, append([]string{"storage", "set"}, s3Args(t, endpoint, "pfx")...)...)
	uploadShared(t, "s.txt", "stored in S3\n")
	if out := mustLocal(t, modules.OutputQuiet, "maintenance", "verify", "--content"); out != "" {
		t.Errorf("maintenance verify of an S3 storage printed %q", out)
	}
	_, db := openSnapshot(t, dir)
	var key string
	if err := db.QueryRow(`SELECT object_key FROM blobs`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete,
		endpoint+"/bkt/pfx/"+storage.ObjectPath(key), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE of the S3 object = %d", resp.StatusCode)
	}
	report, err := verifyReport(t)
	if modules.ExitCodeOf(err) != modules.ExitConfig {
		t.Errorf("maintenance verify without the S3 object = %v", err)
	}
	if c := checkOf(t, report, services.CheckObjects); c.Count != 1 || !strings.Contains(c.Details[0], "the object is missing") {
		t.Errorf("objects of S3 = %+v", c)
	}
}

func TestMaintenanceBackup(t *testing.T) {
	dir := setupLocal(t)
	uploadShared(t, "a.txt", "backed up\n")
	stamp := regexp.MustCompile(`^backup-\d{8}T\d{6}Z\.db$`)

	path := strings.TrimSpace(mustLocal(t, modules.OutputQuiet, "maintenance", "backup"))
	if filepath.Dir(path) != filepath.Join(dir, modules.BackupsDirName) || !stamp.MatchString(filepath.Base(path)) {
		t.Errorf("maintenance backup -q = %q", path)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("backup mode %v", fi.Mode().Perm())
	}
	backup, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	var files int
	if err := backup.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&files); err != nil || files != 1 {
		t.Errorf("files in the backup = %d, %v", files, err)
	}
	backup.Close()

	// --output names a directory or a new file; an existing file is kept.
	outDir := t.TempDir()
	var result backupResult
	if err := json.Unmarshal([]byte(mustLocal(t, modules.OutputJSON, "maintenance", "backup", "-o", outDir)), &result); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if filepath.Dir(result.Path) != outDir || !stamp.MatchString(filepath.Base(result.Path)) ||
		result.Bytes != int64(len(raw)) || result.SHA256 != hex.EncodeToString(sum[:]) || result.SchemaVersion < 1 ||
		len(result.Notes) != 3 {
		t.Errorf("maintenance backup -o DIR --json = %+v", result)
	}
	named := filepath.Join(outDir, "copy.db")
	out := mustLocal(t, modules.OutputText, "maintenance", "backup", "--output", named)
	for _, want := range []string{"Backed up the database to " + named + ".", "SHA-256", "Keep secret.key in another place",
		"maintenance verify\" before starting the server"} {
		if !strings.Contains(out, want) {
			t.Errorf("maintenance backup printed no %q:\n%s", want, out)
		}
	}
	before, err := os.ReadFile(named)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runLocal(t, modules.OutputText, "maintenance", "backup", "-o", named); modules.ExitCodeOf(err) != modules.ExitFileIO {
		t.Errorf("maintenance backup to an existing file = %v", err)
	}
	if after, err := os.ReadFile(named); err != nil || string(after) != string(before) {
		t.Errorf("the existing file changed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, modules.BackupsDirName))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !stamp.MatchString(e.Name()) {
			t.Errorf("backups holds %s", e.Name())
		}
	}
}

func TestMaintenanceNotSetUp(t *testing.T) {
	dir, _ := setupTest(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"maintenance", "verify"}, {"maintenance", "backup"}, {"key", "rotate"}} {
		if _, err := runLocal(t, modules.OutputText, args...); modules.ExitCodeOf(err) != modules.ExitConfig {
			t.Errorf("%q without setup = %v", args, err)
		}
	}
}

func TestLocalOnlyCommands(t *testing.T) {
	for _, cmd := range []any{&MaintenanceVerifyCmd{}, &MaintenanceBackupCmd{}, &KeyRotateCmd{},
		&StorageEncryptExistingCmd{}, &StorageDeleteCmd{}, &StorageMoveCmd{}, &CompatLinksCmd{}} {
		if err := CheckCommand(cmd, ConnFlags{Remote: true}); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("%T in the remote mode = %v", cmd, err)
		}
	}
	for _, cmd := range []any{&StorageStatusCmd{}, &StorageTestCmd{}, &StorageSetCmd{}, &StorageUpdateCmd{},
		&CompatStatusCmd{}, &CompatEnableCmd{}, &CompatDisableCmd{}} {
		if err := CheckCommand(cmd, ConnFlags{Remote: true}); err != nil {
			t.Errorf("%T in the remote mode = %v", cmd, err)
		}
	}
}
