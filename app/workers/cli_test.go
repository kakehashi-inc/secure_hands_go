package workers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alecthomas/kong"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/cli"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// cliCall is one request of a command that is not auxiliary: the operation
// ("METHOD /path" of Documents/openapi.json) and the command.
type cliCall struct{ op, command string }

// recordingTransport serves the requests of the client with the web handler
// of the fixture and records the operation of each request that is not
// auxiliary under the running command, and the commands of the remote mode
// that succeeded. intercept, when set, may answer a request in place of the
// handler (after it is recorded).
type recordingTransport struct {
	h         http.Handler
	mux       *http.ServeMux
	mu        sync.Mutex
	command   string
	calls     map[cliCall]bool
	succeeded map[string]bool
	intercept func(*http.Request) *http.Response
}

func newRecordingTransport(f *apiFixture) *recordingTransport {
	mux := http.NewServeMux()
	for _, rt := range f.c.routes() {
		if strings.Contains(rt.pattern, " /api/v1/") {
			mux.Handle(rt.pattern, http.NotFoundHandler())
		}
	}
	return &recordingTransport{h: f.h, mux: mux, calls: map[cliCall]bool{}, succeeded: map[string]bool{}}
}

func (rt *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, pattern := rt.mux.Handler(req); pattern != "" && !client.IsAuxiliary(req.Context()) {
		method, path, _ := strings.Cut(pattern, " ")
		rt.mu.Lock()
		rt.calls[cliCall{op: method + " " + strings.TrimPrefix(path, client.APIPath), command: rt.command}] = true
		rt.mu.Unlock()
	}
	rt.mu.Lock()
	intercept := rt.intercept
	rt.mu.Unlock()
	if intercept != nil {
		if resp := intercept(req); resp != nil {
			return resp, nil
		}
	}
	r := req.Clone(req.Context())
	r.RemoteAddr = "192.0.2.20:4000"
	r.RequestURI = req.URL.RequestURI()
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, r)
	return rec.Result(), nil
}

// cliRunner runs command lines of the CLI in one mode; the public
// operations send their requests through public, and readSecret, when set,
// answers the questions without echo.
type cliRunner struct {
	t          *testing.T
	remote     bool
	open       func(env *cli.Env) cli.Backend
	rt         *recordingTransport
	public     http.RoundTripper
	readSecret func(prompt string) (string, error)
}

// run runs args in mode and returns the standard output and the error.
func (r *cliRunner) run(mode modules.OutputMode, args ...string) (string, error) {
	r.t.Helper()
	var root cli.Commands
	p, err := kong.New(&root, kong.Vars(cli.HelpVars), kong.Exit(func(int) { r.t.Fatalf("kong exited on %q", args) }))
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, err := p.Parse(args)
	if err != nil {
		r.t.Fatalf("%q: %v", args, err)
	}
	var out, errb bytes.Buffer
	env := cli.NewEnv(mode, &out, &errb)
	env.Conn = cli.ConnFlags{Remote: r.remote}
	env.Terminal = false
	env.PublicTransport = r.public
	env.ReadSecret = r.readSecret
	env.WithBackend(r.open(env))
	if err := cli.CheckCommand(ctx.Selected().Target.Addr().Interface(), env.Conn); err != nil {
		return "", err
	}
	if r.rt != nil {
		var names []string
		for n := ctx.Selected(); n != nil && n.Type != kong.ApplicationNode; n = n.Parent {
			names = append([]string{n.Name}, names...)
		}
		r.rt.mu.Lock()
		r.rt.command = strings.Join(names, " ")
		r.rt.mu.Unlock()
	}
	err = client.ExitErrorOf(ctx.Run(env))
	if err == nil && r.remote && r.rt != nil {
		r.rt.mu.Lock()
		r.rt.succeeded[r.rt.command] = true
		r.rt.mu.Unlock()
	}
	return out.String(), err
}

// must runs args and fails the test on an error.
func (r *cliRunner) must(mode modules.OutputMode, args ...string) string {
	r.t.Helper()
	out, err := r.run(mode, args...)
	if err != nil {
		r.t.Fatalf("%q: %v", args, err)
	}
	return out
}

// mustJSON runs args with --json and decodes the output into v.
func (r *cliRunner) mustJSON(v any, args ...string) {
	r.t.Helper()
	out := r.must(modules.OutputJSON, args...)
	if err := json.Unmarshal([]byte(out), v); err != nil {
		r.t.Fatalf("%q printed %q: %v", args, out, err)
	}
}

// quietID runs args with -q and returns the id it printed.
func (r *cliRunner) quietID(args ...string) string {
	r.t.Helper()
	out := strings.TrimSpace(r.must(modules.OutputQuiet, args...))
	if _, err := strconv.ParseInt(out, 10, 64); err != nil {
		r.t.Fatalf("%q printed %q, not an id", args, out)
	}
	return out
}

// remoteRunner returns the runner of the remote mode with the API key key,
// recording through rt.
func remoteRunner(t *testing.T, rt *recordingTransport, key string) *cliRunner {
	server, err := url.Parse("https://files.example.org")
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(client.Options{Server: server, APIKey: key, Transport: rt})
	if err != nil {
		t.Fatal(err)
	}
	return &cliRunner{t: t, remote: true, rt: rt, public: rt, open: func(env *cli.Env) cli.Backend { return cli.NewRemoteBackend(env, c) }}
}

// localRunner returns the runner of the local mode on the database and the
// storage of f; each command reads the settings from the database, and its
// public operations reach the web handler of f.
func localRunner(t *testing.T, f *apiFixture) *cliRunner {
	keyring, err := encryption.Load(f.c.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	return &cliRunner{t: t, public: newRecordingTransport(f), open: func(*cli.Env) cli.Backend {
		snap, err := settings.Load(context.Background(), f.c.db)
		if err != nil {
			t.Fatal(err)
		}
		b, err := cli.NewLocalBackend(f.c.dataDir, f.c.db, keyring, snap, nil)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}}
}

// writeSecret writes s and a line ending to a new file and returns its
// path.
func writeSecret(t *testing.T, s string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(s+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// cliUserScenario runs the user, group, API key and system commands that
// both modes have; reauth are the re-authentication arguments of the mode.
func cliUserScenario(t *testing.T, r *cliRunner, reauth ...string) {
	with := func(args ...string) []string { return append(args, reauth...) }
	mode := "local"
	if r.remote {
		mode = "remote"
	}
	email := mode + "-new@example.test"

	r.must(modules.OutputText, "system", "info")
	r.must(modules.OutputQuiet, "system", "timezones")
	var cfg services.SystemConfig
	r.mustJSON(&cfg, "system", "config")
	if cfg.SiteName != "SecureHands" || cfg.MailAvailable || cfg.Limits.MaxFilesPerUpload != services.MaxFilesPerUpload ||
		cfg.FooterLinks == nil || cfg.Encryption.E2E != "optional" || !cfg.Features.ServiceWorkerDownloads {
		t.Errorf("%s: system config = %+v", mode, cfg)
	}
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "system", "config")); got != "SecureHands" {
		t.Errorf("%s: system config -q = %q", mode, got)
	}
	doc := filepath.Join(t.TempDir(), "openapi.json")
	r.must(modules.OutputText, "system", "openapi", "-o", doc)
	if raw, err := os.ReadFile(doc); err != nil || !bytes.HasPrefix(raw, []byte("{")) {
		t.Errorf("%s: system openapi wrote %.20q, %v", mode, raw, err)
	}

	// Users.
	var page struct {
		Items []struct {
			ID    int64   `json:"id"`
			Email *string `json:"email"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
		Total      *int64  `json:"total"`
	}
	r.mustJSON(&page, "user", "list", "--limit", "1", "--with-total")
	if len(page.Items) != 1 || page.NextCursor == nil || page.Total == nil || *page.Total < 2 {
		t.Errorf("%s: user list --limit 1 = %+v", mode, page)
	}
	r.mustJSON(&page, "user", "list", "--limit", "1", "--all-pages")
	if len(page.Items) < 2 || page.NextCursor != nil {
		t.Errorf("%s: user list --all-pages = %+v", mode, page)
	}
	r.must(modules.OutputText, "user", "list", "--deleted", "--q", "example")
	r.must(modules.OutputText, "user", "lookup", "user@example.test")

	password := strings.TrimSpace(r.must(modules.OutputQuiet, with("user", "create", email, "--generate-password",
		"--display-name", "New user", "--quota", "1GiB", "--grant", models.PermissionRequestsCreate)...))
	if len(password) < 12 {
		t.Errorf("%s: user create -q printed %q", mode, password)
	}
	id := r.quietID("user", "show", email)
	if got := r.quietID("user", "show", id); got != id {
		t.Errorf("%s: user show by id = %s, want %s", mode, got, id)
	}
	r.must(modules.OutputText, "user", "update", email, "--display-name", "Renamed", "--quota", "default")
	r.must(modules.OutputText, with("user", "update", id, "--role", "admin")...)
	r.must(modules.OutputText, with("user", "update", id, "--role", "user")...)
	perms := r.must(modules.OutputQuiet, with("user", "perm", email, "--grant", models.PermissionLogsView, "--revoke",
		models.PermissionRequestsCreate)...)
	if !strings.Contains(perms, models.PermissionLogsView) || strings.Contains(perms, models.PermissionRequestsCreate) {
		t.Errorf("%s: user perm printed %q", mode, perms)
	}
	r.must(modules.OutputQuiet, "user", "perm", email)
	pwFile := writeSecret(t, "a new password for the user")
	r.must(modules.OutputText, with("user", "reissue-password", email, "--password-file", pwFile)...)
	if out := r.must(modules.OutputQuiet, with("user", "reissue-password", email, "--generate-password")...); len(strings.TrimSpace(out)) < 12 {
		t.Errorf("%s: user reissue-password -q printed %q", mode, out)
	}
	r.must(modules.OutputText, "user", "sessions", email)
	r.must(modules.OutputText, "user", "revoke-sessions", email)

	// Groups.
	gid := r.quietID(with("group", "create", mode+" photo club", "--description", "Shared work", "--grant", models.PermissionSharedView,
		"--member", "user@example.test", "--member", id)...)
	r.must(modules.OutputText, "group", "list", "--q", mode)
	r.must(modules.OutputText, "group", "show", strings.ToUpper(mode)+" PHOTO CLUB")
	if got := r.quietID("group", "lookup", mode+" photo club"); got != gid {
		t.Errorf("%s: group lookup = %s, want %s", mode, got, gid)
	}
	r.must(modules.OutputText, "group", "update", gid, "--name", mode+" crew", "--description", "")
	r.must(modules.OutputQuiet, with("group", "perm", mode+" crew", "--grant", models.PermissionSharedManage)...)
	r.must(modules.OutputQuiet, "group", "perm", gid)
	members := r.must(modules.OutputQuiet, "group", "members", mode+" crew")
	if len(strings.Fields(members)) != 2 {
		t.Errorf("%s: group members printed %q", mode, members)
	}
	r.must(modules.OutputText, with("group", "members", gid, "--remove", email, "--remove", "user@example.test")...)
	r.must(modules.OutputText, with("group", "members", gid, "--add", email, "--add", "user@example.test")...)
	if _, err := r.run(modules.OutputText, "group", "members", gid, "--add", email, "--limit", "5"); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("%s: group members --add with --limit = %v", mode, err)
	}
	r.must(modules.OutputText, with("group", "delete", gid, "-y")...)

	// API keys.
	owner := []string{}
	if !r.remote {
		owner = []string{"--user", email}
	}
	key := strings.TrimSpace(r.must(modules.OutputQuiet, with(append([]string{"apikey", "create", "ci",
		"--scope", models.ScopeMeRead + "," + models.ScopeFilesRead, "--expires-in", "30d"}, owner...)...)...))
	if !strings.HasPrefix(key, "shk_") {
		t.Errorf("%s: apikey create -q printed %q", mode, key)
	}
	var keys struct {
		Items []struct {
			ID     int64    `json:"id"`
			Name   string   `json:"name"`
			Scopes []string `json:"scopes"`
		} `json:"items"`
	}
	listArgs := []string{"apikey", "list"}
	if !r.remote {
		listArgs = append(listArgs, "--user", email)
	}
	r.mustJSON(&keys, listArgs...)
	i := slices.IndexFunc(keys.Items, func(k struct {
		ID     int64    `json:"id"`
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}) bool {
		return k.Name == "ci"
	})
	if i < 0 {
		t.Fatalf("%s: apikey list = %+v", mode, keys)
	}
	kid := strconv.FormatInt(keys.Items[i].ID, 10)
	r.must(modules.OutputText, "apikey", "list", "--all")
	r.must(modules.OutputText, "apikey", "list", "--user", "user@example.test")
	r.must(modules.OutputText, "apikey", "get", kid)
	r.must(modules.OutputText, "apikey", "rename", kid, "ci renamed")
	scopes := r.must(modules.OutputText, "apikey", "scopes", kid, "--remove", models.ScopeFilesRead)
	if strings.Contains(scopes, models.ScopeFilesRead) {
		t.Errorf("%s: apikey scopes printed %q", mode, scopes)
	}
	if _, err := r.run(modules.OutputText, "apikey", "scopes", kid, "--remove", models.ScopeMeRead); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("%s: removing the last scope = %v", mode, err)
	}
	r.must(modules.OutputText, "apikey", "expire", kid, "--expires-in", "10d")
	r.must(modules.OutputText, "apikey", "expire", kid, "--expires-at", time.Now().AddDate(0, 0, 5).Format(time.DateOnly))
	r.must(modules.OutputText, "apikey", "revoke", kid)
	r.must(modules.OutputText, "apikey", "delete", kid, "-y")

	// Deleting the user ends the scenario.
	if _, err := r.run(modules.OutputText, "user", "delete", email); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("%s: user delete without -y = %v", mode, err)
	}
	if _, err := r.run(modules.OutputText, "user", "delete", email, "--files", "delete"); modules.ExitCodeOf(err) != modules.ExitArgument ||
		err.Error() != "confirmation required: pass -y" {
		t.Errorf("%s: user delete --files delete without -y = %v", mode, err)
	}
	r.must(modules.OutputText, with("user", "delete", email, "-y")...)
	if _, err := r.run(modules.OutputText, "user", "show", email); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("%s: user show of a deleted user = %v", mode, err)
	}
}

// withEmbeddedAPI makes the API description of the tests the embedded one.
func withEmbeddedAPI(t *testing.T) {
	old := modules.APIFS
	modules.APIFS = testAPI
	t.Cleanup(func() { modules.APIFS = old })
}

func TestCLILocalMode(t *testing.T) {
	withEmbeddedAPI(t)
	f := newAPIFixture(t)
	r := localRunner(t, f)
	cliUserScenario(t, r)
	sink := newSMTPSink(t)
	cliAdminScenario(t, f, r, sink)
	// A password reset request reaches the site that the local mode set up,
	// once the server has read the settings.
	if err := f.c.settings.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.must(modules.OutputQuiet, "password-reset", "request", "https://files.example.org", f.user.Email); got != "requested\n" {
		t.Errorf("password-reset request -q = %q", got)
	}
	sink.take(t, f.user.Email)
	r.must(modules.OutputText, noMailSettings...)
	if got := r.must(modules.OutputQuiet, "settings", "get", settings.SMTPHost); got != "\n" {
		t.Errorf("smtp.host after the reset = %q", got)
	}
	cliFileScenario(t, f, r, nil, "")
	cliRequestScenario(t, f, r)
	s3ID, s3 := cliStorageScenario(t, r)
	cliLocalStorageScenario(t, r, s3ID, s3, f.admin.Email)

	// The operations of the local mode only.
	key := strings.TrimSpace(r.must(modules.OutputQuiet, "apikey", "create", "local", "--scope", models.ScopeMeRead,
		"--user", "user@example.test"))
	var keys struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}
	r.mustJSON(&keys, "apikey", "list", "--user", "user@example.test")
	id := strconv.FormatInt(keys.Items[0].ID, 10)
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "apikey", "show", id)); got != key {
		t.Errorf("apikey show = %q, want %q", got, key)
	}
	if _, err := r.run(modules.OutputText, "apikey", "revoke", "--user", "user@example.test"); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("apikey revoke --user without -y = %v", err)
	}
	if got := r.must(modules.OutputQuiet, "apikey", "revoke", "--user", "user@example.test", "-y"); got != "1\n" {
		t.Errorf("apikey revoke --user printed %q", got)
	}
	if _, err := r.run(modules.OutputText, "apikey", "show", id); modules.ExitCodeOf(err) != modules.ExitArgument ||
		!strings.Contains(err.Error(), "no longer stored") {
		t.Errorf("apikey show of a revoked key = %v", err)
	}
	r.must(modules.OutputText, "apikey", "revoke", "--all", "-y")
	cliLocalTwoFactorScenario(t, f, r)
	f.login(t, "user@example.test")
	if got := r.must(modules.OutputQuiet, "user", "revoke-sessions", "--all", "-y"); got != "1\n" {
		t.Errorf("user revoke-sessions --all printed %q", got)
	}
	if _, err := r.run(modules.OutputText, "apikey", "create", "x", "--scope", models.ScopeMeRead); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("apikey create without --user = %v", err)
	}
	for _, args := range [][]string{{"me", "show"}, {"me", "sessions", "list"}, {"me", "e2e", "status"}} {
		if _, err := r.run(modules.OutputText, args...); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("%q in the local mode = %v", args, err)
		}
	}
	// file reissue-links gives new download links and hotlinks to the files
	// of the owners chosen, after the confirmation.
	var pic []cliFile
	r.mustJSON(&pic, "file", "upload", writeScenarioFile(t, t.TempDir(), "pic.png", tinyPNG(t)), "--owner", f.admin.Email,
		"--expires-in", "7d", "--unlimited")
	picID := strconv.FormatInt(pic[0].ID, 10)
	hot := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "hotlink", "create", picID))
	for _, args := range [][]string{{"--all"}, {"--all", "--shared", "-y"}, {"-y"}} {
		if _, err := r.run(modules.OutputText, append([]string{"file", "reissue-links"}, args...)...); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("file reissue-links %q = %v", args, err)
		}
	}
	empty := r.quietID("group", "create", "Without files")
	if got := r.must(modules.OutputQuiet, "file", "reissue-links", "--group", empty, "-y"); got != "0\n" {
		t.Errorf("file reissue-links --group of a group without files printed %q", got)
	}
	if got := r.must(modules.OutputQuiet, "file", "reissue-links", "--user", f.admin.Email, "-y"); got == "0\n" {
		t.Errorf("file reissue-links --user printed %q", got)
	}
	var reissued cliFile
	r.mustJSON(&reissued, "file", "show", picID)
	if reissued.ShareURL == nil || *reissued.ShareURL == *pic[0].ShareURL || reissued.HotlinkURL == nil || *reissued.HotlinkURL == hot {
		t.Errorf("file reissue-links kept the links of %+v", reissued)
	}

	plain := writeSecret(t, "content")
	if _, err := r.run(modules.OutputText, "file", "upload", plain, "--e2e", "--shared", "--no-expiry", "--unlimited"); modules.ExitCodeOf(err) != modules.ExitArgument ||
		!strings.Contains(err.Error(), "requires --remote") {
		t.Errorf("file upload --e2e in the local mode = %v", err)
	}
}

func TestCLIRemoteMode(t *testing.T) {
	f := newAPIFixture(t)
	rt := newRecordingTransport(f)
	adminKey := f.addKey(t, f.admin, models.AllScopes...)
	r := remoteRunner(t, rt, adminKey)
	pw := writeSecret(t, apiPassword)
	cliUserScenario(t, r, "--reauth-password-file", pw)
	cliFileScenario(t, f, r, rt, adminKey)
	cliRequestScenario(t, f, r, "--reauth-password-file", pw)
	s3ID, _ := cliStorageScenario(t, r, "--reauth-password-file", pw)
	cliE2EScenario(t, f, rt, r, "--reauth-password-file", pw)
	r.expectExit(modules.ExitAuth, "does not reset passwords", "password-reset", "request", "https://files.example.org", f.user.Email)
	sink := newSMTPSink(t)
	cliAdminScenario(t, f, r, sink, "--reauth-password-file", pw)
	cliMailScenario(t, f, rt, r, sink, pw)
	r.must(modules.OutputText, append(noMailSettings, "--reauth-password-file", pw)...)

	// The account of the key owner.
	var me struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
	}
	r.mustJSON(&me, "me", "show")
	if me.Email != f.admin.Email {
		t.Errorf("me show = %+v", me)
	}
	r.must(modules.OutputText, "me", "update", "--display-name", "Head", "--theme", "dark", "--timezone", "Asia/Tokyo")
	r.must(modules.OutputText, "me", "update", "--chips", "e2e,images", "--no-shortcuts")
	var prefs struct {
		ListPreferences struct {
			Chips            []string `json:"chips"`
			ShortcutsEnabled *bool    `json:"shortcuts_enabled"`
		} `json:"list_preferences"`
	}
	r.mustJSON(&prefs, "me", "update", "--shortcuts")
	if !slices.Equal(prefs.ListPreferences.Chips, []string{"e2e", "images"}) || prefs.ListPreferences.ShortcutsEnabled == nil ||
		!*prefs.ListPreferences.ShortcutsEnabled {
		t.Errorf("me update --shortcuts = %+v", prefs)
	}
	r.must(modules.OutputText, "me", "groups")

	// The forwarding of imported links, saved through the settings.
	if got := r.must(modules.OutputQuiet, "compat", "status"); got != "disabled\n" {
		t.Errorf("compat status -q = %q", got)
	}
	for _, cmd := range []string{"enable", "disable"} {
		if got := r.must(modules.OutputQuiet, "compat", cmd, "--reauth-password-file", pw); got != cmd+"d\n" {
			t.Errorf("compat %s -q = %q", cmd, got)
		}
	}
	f.login(t, f.admin.Email)
	var sessions struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}
	r.mustJSON(&sessions, "me", "sessions", "list")
	if len(sessions.Items) != 1 {
		t.Fatalf("me sessions list = %+v", sessions)
	}
	r.must(modules.OutputText, "me", "sessions", "revoke", strconv.FormatInt(sessions.Items[0].ID, 10), "-y")
	r.must(modules.OutputText, "me", "sessions", "revoke", "--all", "-y")
	if _, err := r.run(modules.OutputText, "me", "email", "change", "new@example.test", "--reauth-password-file", pw); modules.ExitCodeOf(err) != modules.ExitAuth {
		t.Errorf("me email change without SMTP = %v", err)
	}
	r.must(modules.OutputText, "me", "email", "cancel")
	current, next := writeSecret(t, apiPassword), writeSecret(t, "a fresh secret phrase 42")
	r.must(modules.OutputText, "me", "password", "--current-password-file", current, "--password-file", next)
	cliTwoFactorScenario(t, f, r, next)

	// The local mode only commands and the API key without me:read.
	if _, err := r.run(modules.OutputText, "apikey", "show", "1"); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("apikey show in the remote mode = %v", err)
	}
	if _, err := r.run(modules.OutputText, "apikey", "revoke", "--all", "-y"); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("apikey revoke --all in the remote mode = %v", err)
	}
	for _, args := range [][]string{{"storage", "encrypt-existing", "--dry-run"}, {"storage", "delete", s3ID, "-y"}, {"file", "reissue-links", "--all", "-y"}} {
		if _, err := r.run(modules.OutputText, args...); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("%q in the remote mode = %v", args, err)
		}
	}
	if err := models.GrantUserPermission(context.Background(), f.c.db, f.user.ID, models.PermissionRequestsCreate, 1); err != nil {
		t.Fatal(err)
	}
	userKey := f.addKey(t, f.user, models.ScopeFilesRead, models.ScopeUsersRead)
	ur := remoteRunner(t, rt, userKey)
	if got := ur.quietID("user", "lookup", "admin@example.test"); got != strconv.FormatInt(f.admin.ID, 10) {
		t.Errorf("user lookup without me:read = %s", got)
	}
	if _, err := ur.run(modules.OutputText, "user", "list"); modules.ExitCodeOf(err) != modules.ExitAuth {
		t.Errorf("user list by a user = %v", err)
	}

	// version and licenses read only the executable, also with --remote.
	if got := r.must(modules.OutputQuiet, "version"); got != modules.AppVersion+"\n" {
		t.Errorf("version -q = %q", got)
	}
	oldLegal := modules.LegalFS
	modules.LegalFS = testLegal
	t.Cleanup(func() { modules.LegalFS = oldLegal })
	if got := r.must(modules.OutputText, "licenses", "--file", "notice"); !strings.HasPrefix(got, "SecureHands") {
		t.Errorf("licenses --file notice = %q", got)
	}

	checkCLIOperations(t, rt)
	checkRemoteCommands(t, rt)
}

// noMeReadWarning is the WARN of the remote mode when the API key lacks
// me:read.
const noMeReadWarning = " WARN API key lacks me:read; times are shown and interpreted in UTC"

func TestCLIRemoteWithoutMeRead(t *testing.T) {
	logs := captureLogs(t)
	f := newAPIFixture(t)
	key := f.addKey(t, f.admin, models.ScopeUsersRead, models.ScopeAPIKeysWrite)
	r := remoteRunner(t, newRecordingTransport(f), key)
	warnings := func() int { return strings.Count(logs.String(), noMeReadWarning) }

	// -q prints no dates and needs no time zone.
	r.quietID("user", "show", strconv.FormatInt(f.user.ID, 10))
	if out := r.must(modules.OutputQuiet, "user", "list"); !strings.Contains(out, strconv.FormatInt(f.user.ID, 10)) {
		t.Errorf("user list -q = %q", out)
	}
	if n := warnings(); n != 0 {
		t.Errorf("%d warnings without dates:\n%s", n, logs.String())
	}

	// The dates of the text and --json output are in UTC, with one warning
	// per command.
	r.must(modules.OutputText, "user", "show", strconv.FormatInt(f.user.ID, 10))
	if out := r.must(modules.OutputJSON, "user", "list"); !strings.Contains(out, "+00:00") {
		t.Errorf("user list --json = %s", out)
	}
	if n := warnings(); n != 2 {
		t.Errorf("%d warnings after two commands with dates:\n%s", n, logs.String())
	}

	// A date argument is read in UTC, with the warning also under -q.
	day := time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)
	r.quietID("apikey", "expire", strconv.FormatInt(f.keys[key], 10), "--expires-at", day)
	if n := warnings(); n != 3 {
		t.Errorf("%d warnings after a date argument under -q:\n%s", n, logs.String())
	}
	k, err := models.GetAPIKey(context.Background(), f.c.db, f.keys[key])
	if err != nil {
		t.Fatal(err)
	}
	if got := time.Unix(k.ExpiresAt, 0).UTC().Format(time.DateTime); got != day+" 23:59:59" {
		t.Errorf("expires_at = %s, want the end of %s in UTC", got, day)
	}
}

// pendingCLICommandsFile lists, one per line, the commands that the
// document names and the CLI does not have yet, and as "COMMAND:
// OPERATION_ID" the operations that a command lists and does not call yet.
const pendingCLICommandsFile = "../../testdata/pending_cli_commands.txt"

// checkCLIOperations checks the calls of the scenario against the x-sh-cli
// of the operations that have a route: every call is listed (on the
// operation, or on an operation whose x-sh-cli-via names it), and every
// listed command (except those that pendingCLICommandsFile names for it)
// called the operation, or its x-sh-cli-via operations.
func checkCLIOperations(t *testing.T, rt *recordingTransport) {
	raw, err := os.ReadFile("../../Documents/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string   `json:"operationId"`
			CLI         any      `json:"x-sh-cli"`
			CLIVia      []string `json:"x-sh-cli-via"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(rt.calls) < 40 {
		t.Errorf("the scenario recorded only %d calls", len(rt.calls))
	}
	pendingRaw, err := os.ReadFile(pendingOperationsFile)
	if err != nil {
		t.Fatal(err)
	}
	pending := strings.Fields(string(pendingRaw))
	pendingCommandsRaw, err := os.ReadFile(pendingCLICommandsFile)
	if err != nil {
		t.Fatal(err)
	}
	var pendingCommands []string
	pendingCalls := map[string][]string{}
	for line := range strings.Lines(string(pendingCommandsRaw)) {
		line = strings.TrimSpace(line)
		if cmd, op, ok := strings.Cut(line, ":"); ok {
			pendingCalls[cmd] = append(pendingCalls[cmd], strings.TrimSpace(op))
		} else if line != "" {
			pendingCommands = append(pendingCommands, line)
		}
	}
	pendingFor := func(cmd, operationID string) bool {
		return slices.Contains(pendingCommands, cmd) || slices.Contains(pendingCalls[cmd], operationID)
	}
	commands := map[string][]string{}
	via := map[string][]string{}
	for path, item := range doc.Paths {
		for method, op := range item {
			if slices.Contains(pending, op.OperationID) {
				continue
			}
			key := strings.ToUpper(method) + " " + path
			switch c := op.CLI.(type) {
			case string:
				if c != "-" && !pendingFor(c, op.OperationID) {
					commands[key] = []string{c}
				}
			case []any:
				for _, v := range c {
					s, _ := v.(string)
					if !pendingFor(s, op.OperationID) {
						commands[key] = append(commands[key], s)
					}
				}
			}
			via[key] = op.CLIVia
		}
	}
	for call := range rt.calls {
		listed := slices.Contains(commands[call.op], call.command)
		for op, targets := range via {
			if slices.Contains(targets, call.op) && slices.Contains(commands[op], call.command) {
				listed = true
			}
		}
		if !listed {
			t.Errorf("%s calls %s, which does not list it in x-sh-cli", call.command, call.op)
		}
	}
	for op, cmds := range commands {
		targets := via[op]
		if len(targets) == 0 {
			targets = []string{op}
		}
		for _, cmd := range cmds {
			if !slices.ContainsFunc(targets, func(target string) bool { return rt.calls[cliCall{op: target, command: cmd}] }) {
				t.Errorf("x-sh-cli of %s lists %s, which did not call %v", op, cmd, targets)
			}
		}
	}
}
