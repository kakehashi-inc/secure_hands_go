package cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io/fs"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/alecthomas/kong"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// setupTest points the data directory at a path that does not exist yet,
// uses the migrations of the repository, fixes the OS language and time zone
// and returns the data directory and the captured logs.
func setupTest(t *testing.T) (string, *bytes.Buffer) {
	t.Helper()
	oldFS := modules.MigrationsFS
	modules.MigrationsFS = os.DirFS("../../..")
	t.Cleanup(func() { modules.MigrationsFS = oldFS })
	dir := filepath.Join(t.TempDir(), "data")
	if err := modules.SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = modules.SetDataDir("") })
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("TZ", "Europe/Paris")
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(modules.NewLogHandler(&logs, &logs, modules.OutputText)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return dir, &logs
}

// runSetup parses args as the arguments of setup and runs it with env.
func runSetup(t *testing.T, env *Env, args ...string) error {
	t.Helper()
	var c struct {
		Setup SetupCmd `cmd:""`
	}
	p, err := kong.New(&c, kong.Vars{"default_port": "8080"}, kong.Exit(func(int) { t.Fatal("kong exited") }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse(append([]string{"setup"}, args...)); err != nil {
		return modules.NewExitErrorf(modules.ExitArgument, "%v", err)
	}
	return c.Setup.Run(env)
}

// terminalEnv returns an Env on a terminal that reads the answers from input.
func terminalEnv(input string) (*Env, *bytes.Buffer, *bytes.Buffer) {
	env, out, errb := newEnv(modules.OutputText)
	env.Stdin = strings.NewReader(input)
	env.Terminal = true
	return env, out, errb
}

// openSnapshot reads the settings of the database in dir.
func openSnapshot(t *testing.T, dir string) (*settings.Snapshot, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, modules.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	snap, err := settings.Read(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return snap, db
}

// checkSettings fails the test for every key of want whose value differs.
func checkSettings(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	snap, _ := openSnapshot(t, dir)
	for k, v := range want {
		if got := snap.String(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

// mustNotExist fails the test when path exists.
func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s exists (%v)", path, err)
	}
}

// writeCertificate writes a self-signed certificate for host that is valid
// until notAfter, and its key, to dir, and returns their paths.
func writeCertificate(t *testing.T, dir, host string, notAfter time.Time) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := filepath.Join(dir, host+".crt"), filepath.Join(dir, host+".key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestSetupCreate(t *testing.T) {
	dir, logs := setupTest(t)
	env, out, errb := newEnv(modules.OutputText)
	err := runSetup(t, env, "--public-url", "HTTPS://Files.Example.ORG:443/", "--exposure", "direct",
		"--no-admin", "--port", "18080", "--site-name", "Shared files", "--set", "logs.retention_days=90")
	if err != nil {
		t.Fatalf("setup = %v; stderr %q", err, errb)
	}
	for _, want := range []string{
		"Setup completed in " + dir,
		"Storage: local (" + filepath.Join(dir, "blobs") + ")",
		"Back up secret.key now",
		"- Start the server: secure_hands --data-dir " + dir + " service start",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	for key, value := range map[string]string{
		settings.ServerPublicURL:   "https://files.example.org",
		settings.ServerTLSCertFile: "(none)",
		settings.LogsRetentionDays: "90",
	} {
		if !slices.ContainsFunc(strings.Split(out.String(), "\n"), func(line string) bool {
			return slices.Equal(strings.Fields(line), []string{key, value})
		}) {
			t.Errorf("stdout lacks the row %s %s:\n%s", key, value, out)
		}
	}
	if strings.Contains(logs.String(), " WARN "+settings.NotHTTPSWarning) {
		t.Errorf("HTTPS public URL warned: %q", logs)
	}

	fi, err := os.Stat(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("secret.key mode %v", fi.Mode().Perm())
	}
	checkSettings(t, dir, map[string]string{
		settings.ServerPublicURL:      "https://files.example.org",
		settings.ServerListenAddress:  "0.0.0.0",
		settings.ServerPort:           "18080",
		settings.ServerTrustedProxies: "",
		settings.SiteName:             "Shared files",
		settings.SiteDefaultLanguage:  "en",
		settings.SiteDefaultTimezone:  "Europe/Paris",
		settings.LogsRetentionDays:    "90",
	})
	_, db := openSnapshot(t, dir)
	ctx := context.Background()
	state, err := models.GetSystemState(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if state.SetupCompletedAt == nil || *state.SetupCompletedAt == 0 {
		t.Error("the completion time is not saved")
	}
	k, err := encryption.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := encryption.VerifyDatabase(ctx, db, k); err != nil {
		t.Errorf("secret.key does not match the database: %v", err)
	}
}

func TestSetupCreateQuietAndJSON(t *testing.T) {
	setupTest(t)
	env, out, _ := newEnv(modules.OutputQuiet)
	if err := runSetup(t, env, "--public-url", "http://localhost:18080", "--exposure", "proxy", "--no-admin"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "http://localhost:18080\n" {
		t.Errorf("-q printed %q", out)
	}

	dir, _ := setupTest(t)
	env, out, _ = newEnv(modules.OutputJSON)
	if err := runSetup(t, env, "--public-url", "https://files.example.org", "--exposure", "proxy", "--no-admin"); err != nil {
		t.Fatal(err)
	}
	var got setupOutput
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("--json printed %q: %v", out, err)
	}
	if got.Result != "created" || got.DataDir != dir || got.Storage != "local" ||
		got.Settings[settings.ServerListenAddress] != "127.0.0.1" ||
		got.Settings[settings.ServerTrustedProxies] != "127.0.0.1/32,::1/128" || len(got.NextSteps) != 2 ||
		got.Admin != nil || !strings.Contains(got.NextSteps[1], "user create <email> --role admin --generate-password") {
		t.Errorf("--json = %+v", got)
	}
}

func TestSetupArgumentErrors(t *testing.T) {
	base := []string{"--public-url", "https://files.example.org", "--no-admin"}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "missing required arguments: --public-url, --exposure, --admin-email with --admin-password-file (or --no-admin)"},
		{[]string{"--exposure", "direct"}, "missing required arguments: --public-url, --admin-email with --admin-password-file (or --no-admin)"},
		{append(slices.Clone(base), "--exposure", "both"), `invalid --exposure "both"`},
		{append(slices.Clone(base), "--exposure", "direct", "--admin-email", "a@example.org"), "--no-admin cannot be used with --admin-email"},
		{[]string{"--admin-email", "a@example.org"}, "--admin-email and --admin-password-file must be given together"},
		{[]string{"--admin-language", "en"}, "--admin-language require --admin-email and --admin-password-file"},
		{[]string{"--admin-email", "a@example.org", "--admin-password-file", "pw"}, "missing required arguments: --public-url, --exposure"},
		{[]string{"--admin-password-file", "-", "--s3-secret-file", "-"}, stdinOnceMessage},
		{[]string{"--storage", "nfs"}, `invalid --storage "nfs"`},
		{[]string{"--s3-bucket", "b"}, "--s3-bucket require --storage s3"},
		{[]string{"--storage", "s3", "--s3-bucket", "b"}, "missing required arguments: --s3-region"},
		{[]string{"--skip-check"}, "--skip-check require --storage s3"},
		{[]string{"--storage", "s3", "--s3-region", "r", "--s3-bucket", "B!"}, "invalid --s3-bucket:"},
		{[]string{"--storage", "s3", "--s3-region", "r", "--s3-bucket", "b", "--s3-endpoint", "http://s3.example.org"}, "invalid --s3-endpoint:"},
		{append(slices.Clone(base), "--exposure", "direct", "--set", "smtp.password=x"), "secret settings cannot be given with --set: smtp.password"},
		{append(slices.Clone(base), "--exposure", "direct", "--set", "nothing"), `invalid --set "nothing": expected KEY=VALUE`},
		{append(slices.Clone(base), "--exposure", "direct", "--set", "no.such=1"), "invalid --set no.such:"},
		{append(slices.Clone(base), "--exposure", "direct", "--port", "1", "--set", "server.port=2"), "--set server.port cannot be used with --port"},
		{append(slices.Clone(base), "--exposure", "direct", "--set", "site.name=a", "--set", "site.name=b"), "--set site.name is given more than once"},
		{append(slices.Clone(base), "--exposure", "direct", "--port", "0"), "invalid --port:"},
		{[]string{"--public-url", "ftp://files.example.org", "--exposure", "direct", "--no-admin"}, "invalid --public-url:"},
		{append(slices.Clone(base), "--exposure", "proxy", "--tls-cert", "c.pem"), "--tls-cert cannot be used with the proxy exposure"},
		{append(slices.Clone(base), "--exposure", "direct", "--trusted-proxy", "10.0.0.1"), "--trusted-proxy cannot be used with the direct exposure"},
		{append(slices.Clone(base), "--exposure", "proxy", "--set", "server.trusted_proxies="), "--set server.trusted_proxies must name at least one address"},
		{append(slices.Clone(base), "--exposure", "direct", "--set", "logs.ip_retention_days=400"), "invalid settings: --set logs.ip_retention_days:"},
		{[]string{"--public-url", "http://files.example.org", "--exposure", "direct", "--no-admin", "--e2e", "required"}, "HTTPS"},
		{append(slices.Clone(base), "--exposure", "direct", "--tls-cert", "missing.pem", "--tls-key", "missing.key"), "invalid settings: --tls-cert:"},
	} {
		dir, _ := setupTest(t)
		env, out, _ := newEnv(modules.OutputText)
		err := runSetup(t, env, tc.args...)
		if err == nil || modules.ExitCodeOf(err) != modules.ExitArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("setup %q = %v, want exit 2 with %q", tc.args, err, tc.want)
		}
		if out.Len() != 0 {
			t.Errorf("setup %q printed %q", tc.args, out)
		}
		mustNotExist(t, dir)
	}
}

func TestSetupExistingFiles(t *testing.T) {
	args := []string{"--public-url", "https://files.example.org", "--exposure", "direct", "--no-admin"}

	// secret.key without a database.
	dir, _ := setupTest(t)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	k, err := encryption.Generate(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Save(dir); err != nil {
		t.Fatal(err)
	}
	env, _, _ := newEnv(modules.OutputText)
	if err := runSetup(t, env, args...); modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != keyWithoutDBMessage {
		t.Errorf("setup with secret.key only = %v", err)
	}
	mustNotExist(t, filepath.Join(dir, modules.LockFileName))
	mustNotExist(t, filepath.Join(dir, modules.DBFileName))

	// A database whose setup did not complete: an empty file, and one with
	// the schema only.
	for _, withSchema := range []bool{false, true} {
		dir, _ := setupTest(t)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if withSchema {
			db, err := modules.OpenDB("")
			if err != nil {
				t.Fatal(err)
			}
			db.Close()
		} else if err := os.WriteFile(filepath.Join(dir, modules.DBFileName), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		env, _, _ := newEnv(modules.OutputText)
		if err := runSetup(t, env, args...); modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != incompleteSetupMessage {
			t.Errorf("setup over an incomplete database (schema %v) = %v", withSchema, err)
		}
		mustNotExist(t, filepath.Join(dir, "secret.key"))
	}

	// A data directory that others can access.
	dir, _ = setupTest(t)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runSetup(t, env, args...); modules.ExitCodeOf(err) != modules.ExitConfig {
		t.Errorf("setup in a data directory with mode 0755 = %v", err)
	}
	mustNotExist(t, filepath.Join(dir, modules.DBFileName))
}

func TestSetupRerun(t *testing.T) {
	dir, logs := setupTest(t)
	certs := t.TempDir()
	cert, key := writeCertificate(t, certs, "files.example.org", time.Now().Add(365*24*time.Hour))
	env, _, _ := newEnv(modules.OutputText)
	if err := runSetup(t, env, "--public-url", "https://files.example.org", "--exposure", "direct", "--no-admin",
		"--tls-cert", cert, "--tls-key", key); err != nil {
		t.Fatal(err)
	}
	keyBefore, err := os.ReadFile(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	backups := func() int {
		entries, _ := os.ReadDir(filepath.Join(dir, modules.BackupsDirName))
		return len(entries)
	}

	// No arguments: the current values are kept and nothing is saved.
	env, out, _ := newEnv(modules.OutputText)
	if err := runSetup(t, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No changes; nothing was saved.") || backups() != 0 {
		t.Errorf("setup without changes printed %q, %d backups", out, backups())
	}

	// A change of the port is saved after a backup.
	env, out, _ = newEnv(modules.OutputJSON)
	if err := runSetup(t, env, "--port", "18081"); err != nil {
		t.Fatal(err)
	}
	var got setupOutput
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Result != "updated" || len(got.Changes) != 1 || got.Changes[0].Key != settings.ServerPort ||
		*got.Changes[0].Before != "8080" || *got.Changes[0].After != "18081" || got.BackupFile == "" || backups() != 1 {
		t.Errorf("--port 18081 = %+v, %d backups", got, backups())
	}

	// A change of the public URL needs -y without a terminal.
	logs.Reset()
	env, _, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env, "--public-url", "http://other.example.org"); modules.ExitCodeOf(err) != modules.ExitArgument ||
		err.Error() != confirmationMessage {
		t.Errorf("URL change without -y = %v", err)
	}
	for _, want := range []string{urlChangeWarning, urlOriginWarning, urlHSTSWarning, settings.NotHTTPSWarning,
		"the TLS certificate does not cover the host of the public URL"} {
		if !strings.Contains(logs.String(), " WARN "+want) {
			t.Errorf("no warning %q in %q", want, logs)
		}
	}
	checkSettings(t, dir, map[string]string{settings.ServerPublicURL: "https://files.example.org"})

	// On a terminal the change is confirmed with a question.
	env, _, _ = terminalEnv("n\n")
	if err := runSetup(t, env, "--public-url", "https://new.example.org"); modules.ExitCodeOf(err) != modules.ExitArgument ||
		err.Error() != setupCancelledMessage {
		t.Errorf("URL change answered n = %v", err)
	}
	env, out, _ = terminalEnv("y\n")
	if err := runSetup(t, env, "--public-url", "https://new.example.org"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "server.public_url: https://files.example.org -> https://new.example.org") ||
		!strings.Contains(out.String(), "Save the new public URL? [y/N]: ") {
		t.Errorf("URL change answered y printed %q", out)
	}

	// A change to proxy takes the defaults of the exposure and clears TLS.
	env, _, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env, "--exposure", "proxy"); err != nil {
		t.Fatal(err)
	}
	checkSettings(t, dir, map[string]string{
		settings.ServerPublicURL:      "https://new.example.org",
		settings.ServerListenAddress:  "127.0.0.1",
		settings.ServerPort:           "18081",
		settings.ServerTLSCertFile:    "",
		settings.ServerTLSKeyFile:     "",
		settings.ServerTrustedProxies: "127.0.0.1/32,::1/128",
	})

	// Back to direct: no trusted proxy, and the listen address of direct.
	env, _, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env, "--exposure", "direct", "--set", "site.login_notice=Welcome"); err != nil {
		t.Fatal(err)
	}
	checkSettings(t, dir, map[string]string{
		settings.ServerListenAddress:  "0.0.0.0",
		settings.ServerTrustedProxies: "",
		settings.SiteLoginNotice:      "Welcome",
	})

	keyAfter, err := os.ReadFile(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(keyBefore, keyAfter) {
		t.Error("setup changed secret.key")
	}

	// Without secret.key, setup stops before a pending migration is applied
	// and before the database is backed up for it.
	if err := os.Remove(filepath.Join(dir, "secret.key")); err != nil {
		t.Fatal(err)
	}
	initSQL, err := os.ReadFile("../../migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	modules.MigrationsFS = fstest.MapFS{
		"app/migrations/0001_init.sql":    {Data: initSQL},
		"app/migrations/0002_pending.sql": {Data: []byte("-- +goose Up\nCREATE TABLE pending_test (id INTEGER);\n-- +goose Down\nDROP TABLE pending_test;\n")},
	}
	before := backups()
	env, _, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env, "--port", "18082"); modules.ExitCodeOf(err) != modules.ExitConfig ||
		!strings.Contains(err.Error(), "secret.key is missing") {
		t.Errorf("setup without secret.key = %v", err)
	}
	if backups() != before {
		t.Errorf("setup without secret.key made a backup")
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, modules.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int64
	if err := db.QueryRow(`SELECT max(version_id) FROM goose_db_version`).Scan(&version); err != nil || version != 1 {
		t.Errorf("schema version after setup without secret.key = %d, %v", version, err)
	}
}

func TestSetupCertificateWarnings(t *testing.T) {
	_, logs := setupTest(t)
	cert, key := writeCertificate(t, t.TempDir(), "files.example.org", time.Now().Add(10*24*time.Hour))
	env, _, _ := newEnv(modules.OutputText)
	if err := runSetup(t, env, "--public-url", "https://files.example.org", "--exposure", "direct", "--no-admin",
		"--tls-cert", cert, "--tls-key", key); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), " WARN the TLS certificate expires within 30 days") {
		t.Errorf("no expiry warning in %q", logs)
	}
	if strings.Contains(logs.String(), "does not cover") {
		t.Errorf("a matching host warned: %q", logs)
	}
	if strings.Contains(logs.String(), settings.TLSKeyOpenWarning) {
		t.Errorf("a key file of mode 0600 warned: %q", logs)
	}

	// A key file that other users can read is warned about.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(key, 0o644); err != nil {
			t.Fatal(err)
		}
		logs.Reset()
		env, _, _ = newEnv(modules.OutputText)
		if err := runSetup(t, env); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(logs.String(), " WARN "+settings.TLSKeyOpenWarning+" path="+key+"\n") {
			t.Errorf("no warning about the key file in %q", logs)
		}
	}

	// The saved pair stops loading: a re-run without TLS arguments warns.
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	env, _, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), " WARN the saved TLS certificate cannot be used") {
		t.Errorf("no warning about the saved certificate in %q", logs)
	}
}

func TestSetupDialog(t *testing.T) {
	dir, logs := setupTest(t)
	answers := strings.Join([]string{
		"ftp://files.example.org",  // rejected
		"http://files.example.org", // public URL
		"sideways",                 // rejected
		"direct",                   // exposure
		"",                         // listen address: default
		"18090",                    // port
		"",                         // no TLS certificate
		"Shared files",             // site name
		"",                         // language: from the OS
		"",                         // time zone: from the OS
		"",                         // storage: local
		"required",                 // server-side encryption
		"",                         // create the first administrator: yes
		"not an address",           // rejected
		"Admin@Example.org",        // administrator login ID
		"",                         // display name: the local part
		"xx",                       // rejected language
		"en",                       // language
		"",                         // time zone: the site default
	}, "\n") + "\n"
	env, out, errb := terminalEnv(answers)
	secrets := []string{"short", "a long enough password", "another long password", "a long enough password", "a long enough password"}
	env.ReadSecret = func(prompt string) (string, error) {
		out.WriteString(prompt)
		answer := secrets[0]
		secrets = secrets[1:]
		return answer, nil
	}
	if err := runSetup(t, env); err != nil {
		t.Fatalf("setup = %v; stderr %q", err, errb)
	}
	for _, want := range []string{
		"Public URL (for example https://files.example.org): ",
		"Listen address [0.0.0.0]: ",
		"Port [8080]: ",
		"Default language of new users (ja, en, ",
		"fr) [en]: ",
		"[Europe/Paris]: ",
		"Storage of new uploads (local, s3) [local]: ",
		e2eUnchangedMessage,
		"Create the first administrator? [Y/n]: ",
		"Administrator login ID (email address): ",
		"Administrator display name [admin]: ",
		"Administrator password (again): ",
		"Administrator time zone [Europe/Paris]: ",
		"Setup completed in",
		"Administrator: admin@example.org (ID 1)",
		"Sign in at http://files.example.org/login as admin@example.org.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out.String(), "End-to-end encryption policy") {
		t.Error("the E2E policy was asked for an HTTP public URL")
	}
	// The URL, the exposure, the address, the language and the two
	// passwords that do not pass or do not match.
	if n := strings.Count(errb.String(), "Error: "); n != 6 {
		t.Errorf("stderr reports %d invalid answers: %q", n, errb)
	}
	if !strings.Contains(logs.String(), " WARN "+settings.NotHTTPSWarning) {
		t.Errorf("no HTTP warning in %q", logs)
	}
	checkSettings(t, dir, map[string]string{
		settings.ServerPublicURL:        "http://files.example.org",
		settings.ServerPort:             "18090",
		settings.SiteName:               "Shared files",
		settings.SiteDefaultLanguage:    "en",
		settings.SiteDefaultTimezone:    "Europe/Paris",
		settings.EncryptionServerPolicy: "required",
		settings.EncryptionE2EPolicy:    "optional_off",
	})

	_, db := openSnapshot(t, dir)
	admin, err := models.GetActiveUserByEmail(context.Background(), db, "admin@example.org")
	if err != nil || admin.Role != models.RoleAdmin || admin.DisplayName != "admin" || admin.Language != "en" ||
		admin.Timezone != "Europe/Paris" || admin.MustChangePassword {
		t.Errorf("administrator = %+v, %v", admin, err)
	}
	if ok, _, err := security.UserPasswords.Verify(context.Background(), "a long enough password", admin.PasswordHash); !ok || err != nil {
		t.Errorf("the password of the administrator does not verify: %v", err)
	}

	// A re-run with no arguments asks every item with the current value,
	// and whether to add an administrator, by default not.
	env, out, _ = terminalEnv(strings.Repeat("\n", 12))
	if err := runSetup(t, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Public URL (for example https://files.example.org) [http://files.example.org]: ") ||
		!strings.Contains(out.String(), "Exposure: direct (the server faces the network) or proxy (behind a reverse proxy) [direct]: ") ||
		!strings.Contains(out.String(), "Add an administrator? [y/N]: ") ||
		!strings.Contains(out.String(), "No changes; nothing was saved.") {
		t.Errorf("re-run printed %q", out)
	}
}

func TestSetupDialogInputEnds(t *testing.T) {
	dir, _ := setupTest(t)
	env, _, _ := terminalEnv("https://files.example.org\n")
	if err := runSetup(t, env); modules.ExitCodeOf(err) != modules.ExitArgument || err.Error() != setupCancelledMessage {
		t.Errorf("setup with the input ending = %v", err)
	}
	mustNotExist(t, dir)

	// --json does not ask.
	env, _, _ = terminalEnv("")
	env.Mode = modules.OutputJSON
	if err := runSetup(t, env); modules.ExitCodeOf(err) != modules.ExitArgument ||
		!strings.Contains(err.Error(), "missing required arguments") {
		t.Errorf("setup --json on a terminal = %v", err)
	}
}

func TestSetupCleanup(t *testing.T) {
	// The migrations create no settings table, so saving fails after the
	// database and secret.key are created.
	broken := fstest.MapFS{
		"app/migrations/00001_broken.sql": {Data: []byte("-- +goose Up\nCREATE TABLE broken (x INTEGER);\n" +
			"-- +goose Down\nDROP TABLE broken;\n")},
	}
	args := []string{"--public-url", "https://files.example.org", "--exposure", "direct", "--no-admin"}

	// The data directory and its parents are created by the run.
	setupTest(t)
	root := t.TempDir()
	if err := modules.SetDataDir(filepath.Join(root, "a", "b", "data")); err != nil {
		t.Fatal(err)
	}
	modules.MigrationsFS = broken
	env, _, _ := newEnv(modules.OutputText)
	if err := runSetup(t, env, args...); modules.ExitCodeOf(err) != modules.ExitConfig {
		t.Errorf("setup with broken migrations = %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("the failed setup left %v", entries)
	}

	// An existing data directory keeps its other files.
	dir, _ := setupTest(t)
	modules.MigrationsFS = broken
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runSetup(t, env, args...); modules.ExitCodeOf(err) != modules.ExitConfig {
		t.Errorf("setup with broken migrations = %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Errorf("the failed setup left %v", entries)
	}
}
