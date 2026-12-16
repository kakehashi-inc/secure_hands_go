package workers

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/cli"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

const testToken = control.TokenPrefix + "test-token"

// testIndexHTML is the index.html of the test SPA build.
const testIndexHTML = `<!doctype html>
<html lang="ja" dir="ltr">
<head>
<meta charset="UTF-8" />
<title>SecureHands</title>
<link rel="icon" href="/favicon.ico" sizes="any" />
<link rel="apple-touch-icon" href='./icons/apple-touch-icon.png' />
<link rel="preconnect" href="//cdn.example.org" />
<script type="module" crossorigin src="./assets/index-abc.js"></script>
<link rel="stylesheet" crossorigin href="/assets/index-abc.css">
</head>
<body>
<div id="root"></div>
<div id="unsupported" hidden></div>
<noscript></noscript>
</body>
</html>
`

// testJS is a compressible script of the test SPA build.
var testJS = strings.Repeat("console.log('secure');\n", 200)

// testFrontend is an in-memory frontend build (frontend/dist).
var testFrontend = fstest.MapFS{
	"frontend/dist/index.html":                 {Data: []byte(testIndexHTML)},
	"frontend/dist/assets/index-abc.css":       {Data: []byte("body{}")},
	"frontend/dist/assets/index-abc.js":        {Data: []byte(testJS)},
	"frontend/dist/icons/apple-touch-icon.png": {Data: []byte("png")},
	"frontend/dist/favicon.ico":                {Data: []byte("ico")},
	"frontend/dist/_sw/download.js":            {Data: []byte("self.x=1;")},
	"frontend/dist/boot/theme.js":              {Data: []byte("var x=1;")},
	"frontend/dist/fonts/material-icons.woff2": {Data: []byte("woff2")},
}

// testAPI holds an API description.
var testAPI = fstest.MapFS{
	modules.OpenAPIFile: {Data: []byte(`{"openapi":"3.1.0","info":{"title":"test","version":"1"},"paths":{}}` + "\n")},
}

// testLegal holds two of the three license texts.
var testLegal = fstest.MapFS{
	"LICENSE": {Data: []byte("Apache License")},
	"NOTICE":  {Data: []byte("SecureHands")},
}

// newTestDataDir creates a private data directory with a migrated and set-up
// database (public URL, keyring identifier, key canary and setup time) and
// its secret.key, selects it as the data directory and returns its path and
// the open database.
func newTestDataDir(t *testing.T) (string, *sql.DB) {
	t.Helper()
	modules.MigrationsFS = os.DirFS("../..")
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := modules.SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = modules.SetDataDir("") })
	db, err := modules.OpenDB("")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	k, err := encryption.Generate(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Save(dir); err != nil {
		t.Fatal(err)
	}
	canary, err := k.NewCanary()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, err := range []error{
		models.SetKeyring(ctx, db, k.IDHex(), canary),
		models.SetSetupCompleted(ctx, db, time.Now().Unix()),
		models.SetSetting(ctx, db, settings.ServerPublicURL, "https://files.example.org"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return dir, db
}

// newTestCore builds a core over a test data directory whose web interface
// is the test frontend at publicURL.
func newTestCore(t *testing.T, publicURL string) *core {
	t.Helper()
	dir, db := newTestDataDir(t)
	snap, err := settings.Load(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	c := &core{
		db:            db,
		startTime:     time.Now(),
		dataDir:       dir,
		listen:        "127.0.0.1:8080",
		schemaVersion: 1,
		controlToken:  testToken,
		settings:      settings.NewStore(db, snap),
		startSettings: map[string]string{},
		stopping:      make(chan struct{}),
	}
	if err := c.initWeb(testFrontend, testLegal, testAPI, publicURL); err != nil {
		t.Fatal(err)
	}
	keyring, err := encryption.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.initAuth(keyring, snap, nil); err != nil {
		t.Fatal(err)
	}
	return c
}

// controlRequest sends one request to the control handler with the test
// token unless auth is set.
func controlRequest(h http.Handler, method, path, body, ctype, auth string) *httptest.ResponseRecorder {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if auth == "" {
		auth = "Bearer " + testToken
	}
	req.Header.Set("Authorization", auth)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestControlHandler(t *testing.T) {
	c := newTestCore(t, "https://files.example.org")
	h := c.controlHandler()

	// Every request needs the control token.
	for _, auth := range []string{"none", "Bearer wrong", "Bearer " + testToken + "x", testToken} {
		a := auth
		if auth == "none" {
			a = "Basic x"
		}
		rec := controlRequest(h, http.MethodGet, control.PathStatus, "", "", a)
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"unauthorized"`) {
			t.Errorf("auth %q: status %d, body %q", auth, rec.Code, rec.Body.String())
		}
	}

	// Only the four routes exist; other methods and paths are a JSON 404.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodPost, control.PathStatus},
		{http.MethodGet, control.PathReload},
		{http.MethodGet, control.PathShutdown},
		{http.MethodHead, control.PathStatus},
		{http.MethodGet, "/healthz"},
	} {
		rec := controlRequest(h, tc.method, tc.path, "", "", "")
		if rec.Code != http.StatusNotFound || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s %s: status %d, Content-Type %q", tc.method, tc.path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}

	// The public URL is the one saved at start, not a later saved value.
	c.startSettings[settings.ServerPublicURL] = "https://files.example.org"
	if err := models.SetSetting(context.Background(), c.db, settings.ServerPublicURL, "https://other.example.org"); err != nil {
		t.Fatal(err)
	}
	rec := controlRequest(h, http.MethodGet, control.PathStatus, "", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status: status %d", rec.Code)
	}
	for _, want := range []string{
		`"status":"running"`, `"listen":"127.0.0.1:8080"`, `"schema_version":1`, `"next_timer_at":null`,
		`"public_url":"https://files.example.org"`,
		`"log_files":{"app":{"dropped":0,"last_failure_at":null}`, `"mail":{"configured":false`,
		`"data_dir":"` + c.dataDir + `"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET /status: body %q does not contain %s", rec.Body.String(), want)
		}
	}

	// Reload reports the saved server.* settings that changed since start.
	c.startSettings = map[string]string{}
	if err := models.DeleteSetting(context.Background(), c.db, settings.ServerPublicURL); err != nil {
		t.Fatal(err)
	}
	rec = controlRequest(h, http.MethodPost, control.PathReload, "", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"restart_required":[]`) {
		t.Errorf("POST /reload: status %d, body %q", rec.Code, rec.Body.String())
	}
	if err := models.SetSetting(context.Background(), c.db, settings.ServerPort, "9090"); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSetting(context.Background(), c.db, "site.name", "x"); err != nil {
		t.Fatal(err)
	}
	rec = controlRequest(h, http.MethodPost, control.PathReload, "", "", "")
	if !strings.Contains(rec.Body.String(), `"restart_required":["server.port"]`) {
		t.Errorf("POST /reload after a change: body %q", rec.Body.String())
	}

	// Unblock validates its body.
	for _, tc := range []struct {
		body, ctype string
		want        int
	}{
		{`{"kind":"ip","value":"192.0.2.1"}`, "application/json", http.StatusOK},
		{`{"kind":"ip","value":"2001:db8::1"}`, "application/json; charset=utf-8", http.StatusOK},
		{`{"kind":"email","value":"a@example.com"}`, "application/json", http.StatusOK},
		{`{"kind":"ip","value":"192.0.2.1"}`, "text/plain", http.StatusBadRequest},
		{`{"kind":"ip","value":"not-an-ip"}`, "application/json", http.StatusBadRequest},
		{`{"kind":"email","value":"no-at-sign"}`, "application/json", http.StatusBadRequest},
		{`{"kind":"user","value":"a@example.com"}`, "application/json", http.StatusBadRequest},
		{`{"kind":"ip","value":""}`, "application/json", http.StatusBadRequest},
		{`{"kind":"ip","value":"192.0.2.1","x":1}`, "application/json", http.StatusBadRequest},
		{`{"kind":"ip","value":"192.0.2.1"}{}`, "application/json", http.StatusBadRequest},
		{`not json`, "application/json", http.StatusBadRequest},
	} {
		rec := controlRequest(h, http.MethodPost, control.PathUnblock, tc.body, tc.ctype, "")
		if rec.Code != tc.want {
			t.Errorf("POST /unblock %s (%s): status %d, want %d, body %q", tc.body, tc.ctype, rec.Code, tc.want, rec.Body.String())
		}
		if tc.want == http.StatusOK && !strings.Contains(rec.Body.String(), `"cleared":0`) {
			t.Errorf("POST /unblock %s: body %q", tc.body, rec.Body.String())
		}
	}

	rec = controlRequest(h, http.MethodPost, control.PathShutdown, "", "", "")
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"status":"stopping"`) {
		t.Errorf("POST /shutdown: status %d, body %q", rec.Code, rec.Body.String())
	}
	select {
	case <-c.stopping:
	default:
		t.Error("POST /shutdown did not request the stop")
	}
	// A second request is accepted as well.
	if rec := controlRequest(h, http.MethodPost, control.PathShutdown, "", "", ""); rec.Code != http.StatusAccepted {
		t.Errorf("second POST /shutdown: status %d", rec.Code)
	}
}

func TestResolveListen(t *testing.T) {
	host, port := resolveListen(settings.Defaults(), modules.ServerOptions{})
	if host != settings.DefaultListenAddress || port != settings.DefaultPort {
		t.Errorf("defaults: %s %d", host, port)
	}
	saved := settings.FromRows(1, []models.Setting{
		{Key: settings.ServerListenAddress, Value: "0.0.0.0"},
		{Key: settings.ServerPort, Value: "9000"},
	})
	if host, port := resolveListen(saved, modules.ServerOptions{}); host != "0.0.0.0" || port != 9000 {
		t.Errorf("saved: %s %d", host, port)
	}
	if host, port := resolveListen(saved, modules.ServerOptions{Listen: "::1", Port: 9100}); host != "::1" || port != 9100 {
		t.Errorf("flags: %s %d", host, port)
	}
}

func TestLoadStartSettings(t *testing.T) {
	_, db := newTestDataDir(t)
	ctx := context.Background()
	if snap, err := loadStartSettings(db); err != nil || snap.String(settings.ServerPublicURL) != "https://files.example.org" {
		t.Fatalf("set up: %v", err)
	}
	for _, tc := range []struct{ key, value, want string }{
		{settings.ServerPort, "70000", `invalid saved setting server.port="70000": must be from 1 to 65535`},
		{settings.ServerListenAddress, "example.com", `invalid saved setting server.listen_address="example.com": not an IPv4 or IPv6 address`},
	} {
		if err := models.SetSetting(ctx, db, tc.key, tc.value); err != nil {
			t.Fatal(err)
		}
		_, err := loadStartSettings(db)
		if modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != tc.want {
			t.Errorf("%s=%s: %v", tc.key, tc.value, err)
		}
		if err := models.DeleteSetting(ctx, db, tc.key); err != nil {
			t.Fatal(err)
		}
	}
	if err := models.DeleteSetting(ctx, db, settings.ServerPublicURL); err != nil {
		t.Fatal(err)
	}
	if _, err := loadStartSettings(db); modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != modules.NotSetUpMessage {
		t.Errorf("no public URL: %v", err)
	}
}

func TestListenMessage(t *testing.T) {
	for _, tc := range []struct {
		host string
		want string
	}{
		{"0.0.0.0", "listening on 0.0.0.0:8080 (all IPv4 and IPv6 addresses)"},
		{"::", "listening on [::]:8080 (all IPv4 and IPv6 addresses)"},
		{"127.0.0.1", "listening on 127.0.0.1:8080"},
		{"::1", "listening on [::1]:8080"},
	} {
		if got := listenMessage(tc.host, 8080); got != tc.want {
			t.Errorf("listenMessage(%q) = %q, want %q", tc.host, got, tc.want)
		}
	}
}

func TestChangedKeys(t *testing.T) {
	got := changedKeys(
		map[string]string{"server.a": "1", "server.b": "2", "server.c": "3"},
		map[string]string{"server.a": "1", "server.b": "9", "server.d": "4"},
	)
	if strings.Join(got, ",") != "server.b,server.c,server.d" {
		t.Errorf("changedKeys = %v", got)
	}
}

// freePort returns a TCP port on 127.0.0.1 that was free a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestStartServer(t *testing.T) {
	logs := captureLogs(t)
	dir, db := newTestDataDir(t)
	db.Close()
	modules.FrontendFS = testFrontend
	port := freePort(t)

	done := make(chan error, 1)
	go func() { done <- startServer(modules.ServerOptions{Listen: "127.0.0.1", Port: port}) }()

	k, err := encryption.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	token, err := control.Token(k)
	if err != nil {
		t.Fatal(err)
	}
	sock := control.SocketPath(dir)
	client := control.NewClient(sock, token, 5*time.Second)
	ctx := context.Background()

	var st *control.Status
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err = client.Status(ctx)
		if err == nil {
			break
		}
		select {
		case serr := <-done:
			t.Fatalf("server stopped early: %v", serr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("status: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st.Listen != "127.0.0.1:"+strconv.Itoa(port) || st.PID != os.Getpid() || st.DataDir != dir {
		t.Errorf("status: %+v", st)
	}
	if fi, err := os.Stat(sock); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("control socket: %v %v", fi, err)
	}

	// The start writes the app file of today, and the first round of the
	// expiry timer sets the deadline of that file (30 days after tomorrow).
	y, m, d := time.Now().Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	appLog := fmt.Sprintf("app-%04d-%02d-%02d.log", y, m, d)
	listening := "INFO listening on 127.0.0.1:" + strconv.Itoa(port) + "\n"
	b, err := os.ReadFile(filepath.Join(dir, modules.LogsDirName, "app", appLog))
	if err != nil || !strings.Contains(string(b), listening) {
		t.Errorf("app log file: %q %v", b, err)
	}
	// The warning about root comes after the log files are open.
	if security.RunningAsRoot() && !strings.Contains(string(b), " WARN running as root is not recommended\n") {
		t.Errorf("app log file lacks the warning about root: %q", b)
	}
	if !strings.Contains(logs.String(), listening) {
		t.Errorf("standard output %q", logs.String())
	}
	if !strings.Contains(logs.String(), " WARN "+modules.NoAdminWarning+"\n") {
		t.Errorf("no warning about the missing administrator in %q", logs.String())
	}
	wantTimer := modules.LogFileExpiry(today, 30)
	for deadline := time.Now().Add(5 * time.Second); st.NextTimerAt == nil && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		if st, err = client.Status(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if st.NextTimerAt == nil || !st.NextTimerAt.Time().Equal(wantTimer) {
		t.Errorf("next_timer_at = %v, want %v", st.NextTimerAt, wantTimer)
	}

	base := "http://127.0.0.1:" + strconv.Itoa(port)
	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /healthz: %d", resp.StatusCode)
	}
	resp, err = http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || resp.ProtoMajor != 1 ||
		!strings.Contains(string(page), `<meta name="sh-site-name" content="SecureHands">`) {
		t.Errorf("GET /: %d %s %v %q", resp.StatusCode, resp.Proto, err, page)
	}

	if !modules.Held() {
		t.Error("the running server does not hold the data directory lock")
	}

	// A wrong token is rejected.
	bad := control.NewClient(sock, control.TokenPrefix+"wrong", 5*time.Second)
	var se *control.StatusError
	if _, err := bad.Status(ctx); !errors.As(err, &se) || se.StatusCode != http.StatusUnauthorized {
		t.Errorf("status with a wrong token: %v", err)
	}

	if res, err := client.Reload(ctx); err != nil || len(res.RestartRequired) != 0 || !slices.Contains(res.Reloaded, "timer") {
		t.Errorf("reload: %+v %v", res, err)
	}

	// A failed login leaves a record of the IP and of the login ID, which
	// "service unblock-ip" and "user unlock" clear in the running server.
	resp, err = http.Post(base+"/api/v1/auth/login", "application/json",
		strings.NewReader(`{"email":"nobody@example.org","password":"wrong password"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("failed login: %d", resp.StatusCode)
	}
	for _, tc := range []struct {
		cmd  interface{ Run(*cli.Env) error }
		want string
	}{
		{&cli.ServiceUnblockIPCmd{Address: "127.0.0.1"}, "Cleared 1 records of failed logins and password reset requests from 127.0.0.1.\n"},
		{&cli.ServiceUnblockIPCmd{Address: "127.0.0.1"}, "Cleared 0 records of failed logins and password reset requests from 127.0.0.1.\n"},
		{&cli.UserUnlockCmd{Email: "Nobody@Example.org"}, "Cleared 1 records of failed logins and password reset requests of nobody@example.org.\n"},
	} {
		var out, errb bytes.Buffer
		if err := tc.cmd.Run(cli.NewEnv(modules.OutputText, &out, &errb)); err != nil || out.String() != tc.want {
			t.Errorf("%T: %q %v, want %q", tc.cmd, out.String(), err, tc.want)
		}
	}

	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("startServer returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server did not stop")
	}
	if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("control socket left behind: %v", err)
	}
	if modules.Held() {
		t.Error("the lock is still held after the stop")
	}
	if locked, err := modules.LockedByAnother(); err != nil || locked {
		t.Errorf("lock after stop: %v %v", locked, err)
	}
	if _, err := client.Status(ctx); !errors.Is(err, control.ErrUnreachable) {
		t.Errorf("status after stop: %v", err)
	}
	var out, errb bytes.Buffer
	if err := (&cli.ServiceUnblockIPCmd{Address: "127.0.0.1"}).Run(cli.NewEnv(modules.OutputQuiet, &out, &errb)); err != nil || out.String() != "not running\n" {
		t.Errorf("unblock-ip after stop: %q %v", out.String(), err)
	}
}

// errorLogOfToday returns the content of the error file of today in dir.
func errorLogOfToday(t *testing.T, dir string) string {
	t.Helper()
	name := "error-" + time.Now().Format("2006-01-02") + ".log"
	b, err := os.ReadFile(filepath.Join(dir, modules.LogsDirName, "error", name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

// withPendingMigration returns the migrations of the repository followed by
// one more migration that the test databases lack.
func withPendingMigration(t *testing.T) fstest.MapFS {
	t.Helper()
	initSQL, err := os.ReadFile("../migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{
		"app/migrations/0001_init.sql": {Data: initSQL},
		"app/migrations/0002_pending.sql": {Data: []byte("-- +goose Up\nCREATE TABLE pending_test (id INTEGER);\n" +
			"-- +goose Down\nDROP TABLE pending_test;\n")},
	}
}

// schemaVersionOf returns the last migration applied to the database of dir.
func schemaVersionOf(t *testing.T, dir string) int64 {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, modules.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int64
	if err := db.QueryRow(`SELECT max(version_id) FROM goose_db_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestStartServerChecks(t *testing.T) {
	captureLogs(t)
	modules.MigrationsFS = os.DirFS("../..")

	// A data directory that was never set up is rejected without creating it.
	missing := filepath.Join(t.TempDir(), "missing")
	if err := modules.SetDataDir(missing); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = modules.SetDataDir("") })
	err := startServer(modules.ServerOptions{})
	if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.Contains(err.Error(), "not set up") {
		t.Errorf("not set up: %v", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the data directory was created: %v", err)
	}

	dir, db := newTestDataDir(t)
	db.Close()
	if runtime.GOOS != "windows" {
		// Loose permissions on the data directory stop the start.
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		err = startServer(modules.ServerOptions{})
		if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.Contains(err.Error(), "insecure permissions") {
			t.Errorf("loose data directory: %v", err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// A missing secret.key stops the start and is not recreated.
	original, err := os.ReadFile(encryption.KeyPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(encryption.KeyPath(dir)); err != nil {
		t.Fatal(err)
	}
	err = startServer(modules.ServerOptions{})
	if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.Contains(err.Error(), "secret.key is missing") {
		t.Errorf("missing secret.key: %v", err)
	}
	if _, err := os.Stat(encryption.KeyPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("secret.key was created: %v", err)
	}
	if modules.Held() {
		t.Error("the lock is still held after a failed start")
	}
	// The error that ends the start is in the error file as well.
	if logged := errorLogOfToday(t, dir); !strings.Contains(logged, " ERROR "+err.Error()+"\n") {
		t.Errorf("error file %q lacks %q", logged, err.Error())
	}

	// A missing secret.key stops the start before pending migrations are
	// applied and before the database is backed up for them.
	modules.MigrationsFS = withPendingMigration(t)
	err = startServer(modules.ServerOptions{})
	modules.MigrationsFS = os.DirFS("../..")
	if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.Contains(err.Error(), "secret.key is missing") {
		t.Errorf("missing secret.key with a pending migration: %v", err)
	}
	if v := schemaVersionOf(t, dir); v != 1 {
		t.Errorf("schema version %d after a start without secret.key, want 1", v)
	}
	if _, err := os.Stat(filepath.Join(dir, modules.BackupsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a backup was made before secret.key was checked: %v", err)
	}

	// A secret.key that does not belong to the database stops the start.
	k, err := encryption.Generate(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Save(dir); err != nil {
		t.Fatal(err)
	}
	err = startServer(modules.ServerOptions{})
	if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.Contains(err.Error(), "does not belong to this database") {
		t.Errorf("foreign secret.key: %v", err)
	}

	if err := os.WriteFile(encryption.KeyPath(dir), original, 0o600); err != nil {
		t.Fatal(err)
	}

	// A port in use stops the start after the log files are open; the reason
	// is in the error file.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	err = startServer(modules.ServerOptions{Listen: "127.0.0.1", Port: busy.Addr().(*net.TCPAddr).Port})
	if modules.ExitCodeOf(err) != modules.ExitExec || !strings.Contains(err.Error(), "failed to listen on") {
		t.Errorf("port in use: %v", err)
	}
	if logged := errorLogOfToday(t, dir); err == nil || !strings.Contains(logged, " ERROR "+err.Error()+"\n") {
		t.Errorf("error file %q lacks the listen failure", logged)
	}

	// A file that is not a socket at the control socket path stops the start.
	if err := os.WriteFile(control.SocketPath(dir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err = startServer(modules.ServerOptions{Port: freePort(t)})
	if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.Contains(err.Error(), "not a socket") {
		t.Errorf("regular file at the socket path: %v", err)
	}
	if _, err := os.Stat(control.SocketPath(dir)); err != nil {
		t.Errorf("the regular file was removed: %v", err)
	}
}
