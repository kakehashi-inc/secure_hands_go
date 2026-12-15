package cli

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

func TestCheckCommand(t *testing.T) {
	s, dash, file := "https://files.example.org", "-", "key.txt"
	for _, tc := range []struct {
		name string
		cmd  any
		conn ConnFlags
		want string
	}{
		{"local", &UserListCmd{}, ConnFlags{}, ""},
		{"remote", &UserListCmd{}, ConnFlags{Remote: true}, ""},
		{"server pair", &UserListCmd{}, ConnFlags{Remote: true, Server: &s, APIKeyFile: &file}, ""},
		{"server without remote", &UserListCmd{}, ConnFlags{Server: &s, APIKeyFile: &file}, connFlagsMessage},
		{"key file without remote", &UserListCmd{}, ConnFlags{APIKeyFile: &file}, connFlagsMessage},
		{"CA file without remote", &UserListCmd{}, ConnFlags{CAFile: &file}, connFlagsMessage},
		{"allow-http without remote", &UserListCmd{}, ConnFlags{AllowHTTP: true}, allowHTTPMessage},
		{"server alone", &UserListCmd{}, ConnFlags{Remote: true, Server: &s}, serverPairMessage},
		{"key file alone", &UserListCmd{}, ConnFlags{Remote: true, APIKeyFile: &file}, serverPairMessage},
		{"remote only", &MeShowCmd{}, ConnFlags{}, requiresRemoteMessage},
		{"remote only with --remote", &MeSessionsRevokeCmd{}, ConnFlags{Remote: true, AllowHTTP: true}, ""},
		{"local only", &UserUnlockCmd{}, ConnFlags{Remote: true}, localOnlyMessage},
		{"setup", &SetupCmd{}, ConnFlags{Remote: true}, localOnlyMessage},
		{"service", &ServiceStartCmd{}, ConnFlags{Remote: true}, localOnlyMessage},
		{"unblock-ip", &ServiceUnblockIPCmd{}, ConnFlags{Remote: true}, localOnlyMessage},
		{"login", &RemoteLoginCmd{}, ConnFlags{APIKeyFile: &dash, CAFile: &file, AllowHTTP: true}, ""},
		{"login with --remote", &RemoteLoginCmd{}, ConnFlags{Remote: true}, connectionMessage},
		{"status with --server", &RemoteStatusCmd{}, ConnFlags{Server: &s}, connectionMessage},
		{"two standard inputs", &UserCreateCmd{Password: PasswordFlags{PasswordFile: &dash}, Reauth: ReauthFlags{ReauthPasswordFile: &dash}},
			ConnFlags{Remote: true}, stdinOnceMessage},
		{"key file and password from the standard input", &UserReissuePasswordCmd{Password: PasswordFlags{PasswordFile: &dash}},
			ConnFlags{Remote: true, Server: &s, APIKeyFile: &dash}, stdinOnceMessage},
		{"one standard input", &MePasswordCmd{CurrentPasswordFile: &dash, PasswordFile: &file}, ConnFlags{Remote: true}, ""},
		{"public operation", &struct{ publicCommand }{}, ConnFlags{CAFile: &file, AllowHTTP: true}, ""},
		{"public operation with --server", &struct{ publicCommand }{}, ConnFlags{Server: &s, APIKeyFile: &file}, publicFlagsMessage},
		{"public operation with --remote", &struct{ publicCommand }{}, ConnFlags{Remote: true, AllowHTTP: true}, ""},
	} {
		err := CheckCommand(tc.cmd, tc.conn)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (modules.ExitCodeOf(err) != modules.ExitArgument || err.Error() != tc.want):
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestArgumentParsers(t *testing.T) {
	if email, id, err := parseUserArg("User@Example.ORG"); err != nil || email != "user@example.org" || id != 0 {
		t.Errorf("parseUserArg(email) = %q %d %v", email, id, err)
	}
	if email, id, err := parseUserArg("42"); err != nil || email != "" || id != 42 {
		t.Errorf("parseUserArg(42) = %q %d %v", email, id, err)
	}
	for _, bad := range []string{"bob", "-1", "0", "a@", ""} {
		if _, _, err := parseUserArg(bad); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("parseUserArg(%q) = %v", bad, err)
		}
	}
	if fold, id, err := parseGroupArg("Photo Club"); err != nil || fold != services.FoldName("photo club") || id != 0 {
		t.Errorf("parseGroupArg(name) = %q %d %v", fold, id, err)
	}
	if _, id, err := parseGroupArg("7"); err != nil || id != 7 {
		t.Errorf("parseGroupArg(7) = %d %v", id, err)
	}

	if d, err := parseDuration("--expires-in", "14d", "dhm"); err != nil || d != 14*24*time.Hour {
		t.Errorf("parseDuration(14d) = %v %v", d, err)
	}
	for _, bad := range []string{"12h", "d", "0d", "-1d", "1.5d", "99999999999999999d"} {
		if _, err := parseDuration("--expires-in", bad, "d"); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("parseDuration(%q, d) = %v", bad, err)
		}
	}
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]time.Time{
		"2026-03-01":                time.Date(2026, 3, 1, 23, 59, 59, 0, tokyo),
		"2026-03-01T08:30":          time.Date(2026, 3, 1, 8, 30, 0, 0, tokyo),
		"2026-03-01T08:30:00+00:00": time.Date(2026, 3, 1, 8, 30, 0, 0, time.UTC),
	} {
		if got, err := parseExpiry("--expires-at", in, tokyo); err != nil || !got.Equal(want) {
			t.Errorf("parseExpiry(%q) = %v %v, want %v", in, got, err, want)
		}
	}
	if _, err := parseExpiry("--expires-at", "tomorrow", tokyo); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("parseExpiry(tomorrow) = %v", err)
	}
	if n, err := parseSize("--quota", "2GiB"); err != nil || n != 2<<30 {
		t.Errorf("parseSize = %d %v", n, err)
	}
	if got := splitList([]string{"a, b", "", "c,,"}); strings.Join(got, "|") != "a|b|c" {
		t.Errorf("splitList = %q", got)
	}
	if got := changePermissions([]string{"a", "b"}, []string{"c,a"}, []string{"b"}); strings.Join(got, "|") != "a|c" {
		t.Errorf("changePermissions = %q", got)
	}
	unlimited, def := "unlimited", "default"
	if q, err := (&QuotaFlag{Quota: &unlimited}).value(); err != nil || q == nil || *q != 0 {
		t.Errorf("--quota unlimited = %v %v", q, err)
	}
	if q, err := (&QuotaFlag{Quota: &def}).value(); err != nil || q != nil {
		t.Errorf("--quota default = %v %v", q, err)
	}
}

// remoteTestServer is an API that answers GET /system/info and GET /me for
// the API key key; withMe false answers /me with insufficient_scope.
func remoteTestServer(t *testing.T, key string, withMe bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthenticated","message":"invalid API key","params":{}}}`))
			return
		}
		switch r.URL.Path {
		case "/api/v1/system/info":
			_, _ = w.Write([]byte(`{"version":"2.0.0","api_version":1}`))
		case "/api/v1/me":
			if !withMe {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"insufficient_scope","message":"the API key lacks the scope me:read","params":{}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":1,"email":"owner@example.org","timezone":"Asia/Tokyo","role":"admin"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"no such API operation","params":{"reason":"no_route"}}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// configHome points os.UserConfigDir at a new directory and returns the
// path of cli.json under it.
func configHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	path, err := client.ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, dir) {
		t.Fatalf("ConfigPath = %s, not under %s", path, dir)
	}
	return path
}

func TestRemoteLoginStatusLogout(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(modules.NewLogHandler(&logs, &logs, modules.OutputText)))
	t.Cleanup(func() { slog.SetDefault(old) })
	cfgPath := configHome(t)
	key, err := security.NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte("  "+key+"  \nignored\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := remoteTestServer(t, key, true)

	env, _, _ := newEnv(modules.OutputText)
	if err := (&RemoteStatusCmd{}).Run(env); modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != notLoggedInMessage {
		t.Errorf("status before login = %v", err)
	}
	env, _, _ = newEnv(modules.OutputText)
	if err := (&RemoteLoginCmd{URL: srv.URL}).Run(env); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("login without a key on no terminal = %v", err)
	}
	env, _, _ = newEnv(modules.OutputText)
	env.Conn.APIKeyFile = &keyFile
	if err := (&RemoteLoginCmd{URL: "http://files.example.org"}).Run(env); modules.ExitCodeOf(err) != modules.ExitArgument ||
		err.Error() != client.RefuseHTTPMessage {
		t.Errorf("login over plain HTTP = %v", err)
	}
	if _, err := os.Stat(cfgPath); err == nil {
		t.Fatal("a refused login saved cli.json")
	}

	env, out, _ := newEnv(modules.OutputText)
	env.Conn.APIKeyFile = &keyFile
	if err := (&RemoteLoginCmd{URL: srv.URL + "/"}).Run(env); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Logged in.", srv.URL, "owner@example.org", "2.0.0", cfgPath} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("login printed %q, without %q", out, want)
		}
	}
	if strings.Contains(out.String(), key) {
		t.Error("login printed the API key")
	}
	cfg, err := client.LoadConfig(cfgPath)
	if err != nil || cfg.Server != srv.URL || cfg.APIKey != key || cfg.AllowHTTP || cfg.CAFile != nil {
		t.Fatalf("saved %+v, %v", cfg, err)
	}

	// --remote uses the saved connection.
	env, _, _ = newEnv(modules.OutputText)
	env.Conn.Remote = true
	b, err := OpenRemoteBackend(env)
	if err != nil {
		t.Fatal(err)
	}
	if loc, err := b.Location(context.Background()); err != nil || loc.String() != "Asia/Tokyo" {
		t.Errorf("Location = %v, %v", loc, err)
	}
	if _, err := b.ListTimezones(context.Background()); modules.ExitCodeOf(client.ExitErrorOf(err)) != modules.ExitExec ||
		!strings.Contains(err.Error(), "(version 2.0.0) does not support this operation") {
		t.Errorf("an operation the server lacks = %v", err)
	}

	env, out, _ = newEnv(modules.OutputJSON)
	if err := (&RemoteStatusCmd{}).Run(env); err != nil {
		t.Fatal(err)
	}
	var conn connection
	if err := json.Unmarshal(out.Bytes(), &conn); err != nil || conn.UserEmail == nil || *conn.UserEmail != "owner@example.org" ||
		conn.ServerVersion != "2.0.0" || conn.KeyPrefix != security.ShownAPIKey(key) {
		t.Errorf("status --json = %s, %v", out, err)
	}
	env, _, _ = newEnv(modules.OutputText)
	env.Conn.AllowHTTP = true
	if err := (&RemoteStatusCmd{}).Run(env); modules.ExitCodeOf(err) != modules.ExitArgument || err.Error() != loginFlagsMessage {
		t.Errorf("status with --allow-http = %v", err)
	}

	// A key without me:read logs in with a warning.
	otherKey, _ := security.NewAPIKey()
	noMe := remoteTestServer(t, otherKey, false)
	if err := os.WriteFile(keyFile, []byte(otherKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	env, out, _ = newEnv(modules.OutputQuiet)
	env.Conn.APIKeyFile = &keyFile
	if err := (&RemoteLoginCmd{URL: noMe.URL}).Run(env); err != nil || out.String() != noMe.URL+"\n" {
		t.Errorf("login -q = %q, %v", out, err)
	}
	if !strings.Contains(logs.String(), " WARN "+noMeReadWarning) {
		t.Errorf("no warning about me:read in %q", logs.String())
	}
	// A key the server rejects saves nothing.
	if err := os.WriteFile(keyFile, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, _, _ = newEnv(modules.OutputText)
	env.Conn.APIKeyFile = &keyFile
	if err := client.ExitErrorOf((&RemoteLoginCmd{URL: noMe.URL}).Run(env)); modules.ExitCodeOf(err) != modules.ExitAuth {
		t.Errorf("login with a rejected key = %v", err)
	}
	if cfg, err := client.LoadConfig(cfgPath); err != nil || cfg.APIKey != otherKey {
		t.Errorf("after a rejected login: %+v, %v", cfg, err)
	}

	env, out, _ = newEnv(modules.OutputText)
	if err := (&RemoteLogoutCmd{}).Run(env); err != nil || !strings.Contains(out.String(), "Logged out") {
		t.Errorf("logout = %q, %v", out, err)
	}
	env, out, _ = newEnv(modules.OutputText)
	if err := (&RemoteLogoutCmd{}).Run(env); err != nil || !strings.Contains(out.String(), "Not logged in") {
		t.Errorf("second logout = %q, %v", out, err)
	}
}

func TestOpenPublicClient(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"2.0.0","api_version":1}`))
	}))
	t.Cleanup(srv.Close)
	server, err := client.ParseServerURL(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	env, _, _ := newEnv(modules.OutputText)
	c, err := OpenPublicClient(env, server)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := c.SystemInfo(context.Background()); err != nil || info.Version != "2.0.0" || len(auth) != 1 || auth[0] != "" {
		t.Errorf("SystemInfo = %+v, %v; Authorization %q", info, err, auth)
	}

	remote, _ := client.ParseServerURL("http://files.example.org")
	if _, err := OpenPublicClient(env, remote); modules.ExitCodeOf(err) != modules.ExitArgument || err.Error() != client.RefuseHTTPMessage {
		t.Errorf("plain HTTP to another host = %v", err)
	}
	env.Conn.AllowHTTP = true
	if _, err := OpenPublicClient(env, remote); err != nil {
		t.Errorf("plain HTTP with --allow-http = %v", err)
	}
	missing := filepath.Join(t.TempDir(), "ca.pem")
	env.Conn.CAFile = &missing
	if _, err := OpenPublicClient(env, server); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("a missing CA file = %v", err)
	}
}
