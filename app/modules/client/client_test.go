package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

func TestParseServerURL(t *testing.T) {
	for raw, want := range map[string]string{
		"HTTPS://Files.Example.org:443/": "https://files.example.org",
		"http://127.0.0.1:8080/share":    "http://127.0.0.1:8080/share",
	} {
		u, err := ParseServerURL(raw)
		if err != nil || u.String() != want {
			t.Errorf("ParseServerURL(%q) = %v, %v; want %s", raw, u, err, want)
		}
	}
	for _, raw := range []string{"ftp://files.example.org", "https://user@files.example.org", "files.example.org", "https://files.example.org/?q=1"} {
		if _, err := ParseServerURL(raw); err == nil {
			t.Errorf("ParseServerURL(%q) accepted it", raw)
		}
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "LocalHost": true, "127.0.0.1": true, "127.10.0.3": true, "::1": true, "[::1]": true,
		"::ffff:127.0.0.1": true, "10.0.0.1": false, "localhost.example.org": false, "::": false, "fe80::1%lo": false,
	} {
		if got := IsLoopbackHost(host); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v", host, got)
		}
	}
}

func TestCheckScheme(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(modules.NewLogHandler(&logs, &logs, modules.OutputText)))
	t.Cleanup(func() { slog.SetDefault(old) })
	parse := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	for _, s := range []string{"https://files.example.org", "http://localhost:8080", "http://127.0.0.1", "http://[::1]:80"} {
		if err := CheckScheme(parse(s), false); err != nil {
			t.Errorf("CheckScheme(%s) = %v", s, err)
		}
	}
	err := CheckScheme(parse("http://files.example.org"), false)
	var exitErr *modules.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != modules.ExitArgument || exitErr.Message != RefuseHTTPMessage {
		t.Errorf("CheckScheme of plain HTTP = %v", err)
	}
	if logs.Len() != 0 {
		t.Errorf("logged %q", logs.String())
	}
	if err := CheckScheme(parse("http://files.example.org"), true); err != nil {
		t.Errorf("CheckScheme with allowHTTP = %v", err)
	}
	if !strings.Contains(logs.String(), " WARN "+HTTPWarning+"\n") {
		t.Errorf("no warning in %q", logs.String())
	}
}

// testServer starts a server of handler on the loopback address and returns
// a client of it with the API key shk_test.
func testServer(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL + "/base")
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{Server: u, APIKey: "shk_test"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// writeError writes an error answer of the API.
func writeError(w http.ResponseWriter, status int, code string, params map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, map[string]any{"error": map[string]any{"code": code, "message": "message of " + code, "params": params}})
}

func TestClientRequest(t *testing.T) {
	modules.AppVersion = "1.2.3"
	var got *http.Request
	var body []byte
	c := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("ETag", `"7"`)
		_, _ = w.Write([]byte(`{"id": 3, "email": "a@example.org", "unknown": true}`))
	})
	in := services.UserUpdate{DisplayName: services.Value("A"), QuotaBytes: services.Null[int64]()}
	var out services.UserLookup
	resp, err := c.Do(context.Background(), Request{
		Method: http.MethodPatch, Path: "/users/3", Query: url.Values{"q": {"x y"}}, Body: &in, IfMatch: `"6"`,
		Reauth: &services.Reauth{Password: "pw"},
	}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if out.ID != 3 || out.Email != "a@example.org" || resp.ETag() != 7 {
		t.Errorf("answer = %+v, etag %d", out, resp.ETag())
	}
	if got.Method != http.MethodPatch || got.URL.Path != "/base/api/v1/users/3" || got.URL.RawQuery != "q=x+y" {
		t.Errorf("request = %s %s", got.Method, got.URL)
	}
	for name, want := range map[string]string{
		"Authorization": "Bearer shk_test", "Accept": "application/json", "Content-Type": "application/json",
		"User-Agent": "secure_hands/1.2.3", "If-Match": `"6"`,
	} {
		if v := got.Header.Get(name); v != want {
			t.Errorf("%s = %q, want %q", name, v, want)
		}
	}
	if string(body) != `{"display_name":"A","quota_bytes":null}` {
		t.Errorf("body = %s", body)
	}
	raw, err := base64.RawURLEncoding.DecodeString(got.Header.Get("X-SH-Reauth"))
	if err != nil || string(raw) != `{"password":"pw"}` {
		t.Errorf("X-SH-Reauth = %q (%s), %v", got.Header.Get("X-SH-Reauth"), raw, err)
	}

	var doc []byte
	if _, err := c.Do(context.Background(), Request{Method: http.MethodGet, Path: "/openapi.json"}, &doc); err != nil ||
		!strings.HasPrefix(string(doc), `{"id": 3`) {
		t.Errorf("raw answer = %q, %v", doc, err)
	}
}

func TestClientErrors(t *testing.T) {
	c := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/base/api/v1/system/info":
			_, _ = w.Write([]byte(`{"version":"0.9.0","api_version":1}`))
		case "/base/api/v1/validation":
			writeError(w, http.StatusBadRequest, services.CodeValidationFailed,
				map[string]any{"errors": []any{map[string]any{"field": "name", "rule": "too_long", "limit": 100}}})
		case "/base/api/v1/missing":
			writeError(w, http.StatusNotFound, services.CodeNotFound, nil)
		case "/base/api/v1/route":
			writeError(w, http.StatusNotFound, services.CodeNotFound, map[string]any{"reason": services.ReasonNoRoute})
		case "/base/api/v1/method":
			w.WriteHeader(http.StatusMethodNotAllowed)
		case "/base/api/v1/key":
			writeError(w, http.StatusUnauthorized, services.CodeUnauthenticated, nil)
		case "/base/api/v1/totp":
			writeError(w, http.StatusForbidden, services.CodeTOTPEnrollmentRequired, nil)
		case "/base/api/v1/busy":
			w.Header().Set("Retry-After", "2")
			writeError(w, http.StatusServiceUnavailable, services.CodeServerBusy, nil)
		case "/base/api/v1/limit":
			writeError(w, http.StatusTooManyRequests, services.CodeRateLimited, nil)
		case "/base/api/v1/broken":
			w.WriteHeader(http.StatusInternalServerError)
		case "/base/api/v1/redirect":
			http.Redirect(w, r, "https://elsewhere.example.org/", http.StatusFound)
		case "/base/api/v1/garbage":
			_, _ = w.Write([]byte(`not json`))
		case "/base/api/v1/slow":
			time.Sleep(200 * time.Millisecond)
		}
	})
	unsupported := "the server (version 0.9.0) does not support this operation; update the server"
	for path, want := range map[string]struct {
		code      int
		errorCode string
		message   string
	}{
		"/validation": {modules.ExitArgument, services.CodeValidationFailed, "message of validation_failed (name: too_long 100)"},
		"/missing":    {modules.ExitArgument, services.CodeNotFound, "message of not_found"},
		"/route":      {modules.ExitExec, "", unsupported},
		"/method":     {modules.ExitExec, "", unsupported},
		"/key":        {modules.ExitAuth, services.CodeUnauthenticated, "message of unauthenticated"},
		"/totp":       {modules.ExitAuth, services.CodeTOTPEnrollmentRequired, TOTPEnrollmentMessage},
		"/busy":       {modules.ExitTimeout, services.CodeServerBusy, "message of server_busy"},
		"/limit":      {modules.ExitExec, services.CodeRateLimited, "message of rate_limited"},
		"/broken":     {modules.ExitExec, "", "the server answered 500 Internal Server Error"},
		"/redirect":   {modules.ExitExec, "", `the server answered with a redirect to "https://elsewhere.example.org/": use the public URL of the site`},
		"/garbage":    {modules.ExitExec, "", "the server sent an answer that cannot be read"},
	} {
		var out map[string]any
		_, err := c.Do(context.Background(), Request{Method: http.MethodGet, Path: path}, &out)
		var exitErr *modules.ExitError
		if !errors.As(ExitErrorOf(err), &exitErr) || exitErr.Code != want.code || exitErr.ErrorCode != want.errorCode ||
			!strings.HasPrefix(exitErr.Message, want.message) {
			t.Errorf("%s: %#v, want %+v", path, ExitErrorOf(err), want)
		}
	}
	var apiErr *APIError
	if _, err := c.Do(context.Background(), Request{Method: http.MethodGet, Path: "/busy"}, nil); !errors.As(err, &apiErr) || apiErr.RetryAfter != 2 {
		t.Errorf("Retry-After of %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/slow"}, nil); modules.ExitCodeOf(err) != modules.ExitTimeout {
		t.Errorf("a slow answer = %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	u, _ := url.Parse("http://" + addr)
	closed, err := New(Options{Server: u})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := closed.SystemInfo(context.Background()); modules.ExitCodeOf(err) != modules.ExitExec ||
		!strings.Contains(err.Error(), "cannot reach http://"+addr) {
		t.Errorf("a closed port = %v", err)
	}
}

func TestExitErrorOfServiceErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{services.ErrForbidden, modules.ExitAuth},
		{services.ErrEmailTaken, modules.ExitArgument},
		{services.ServerBusy(2), modules.ExitTimeout},
		{services.Invalid(services.Field("name", services.RuleRequired)), modules.ExitArgument},
	} {
		var exitErr *modules.ExitError
		if !errors.As(ExitErrorOf(tc.err), &exitErr) || exitErr.Code != tc.code || exitErr.ErrorCode == "" {
			t.Errorf("ExitErrorOf(%v) = %#v, want code %d", tc.err, ExitErrorOf(tc.err), tc.code)
		}
	}
	plain := errors.New("plain")
	if ExitErrorOf(plain) != plain || ExitErrorOf(nil) != nil {
		t.Error("ExitErrorOf changed an error that is not of the API")
	}
	msg := ExitErrorOf(services.Invalid(services.FieldLimit("name", services.RuleTooLong, 100))).Error()
	if !strings.Contains(msg, "(name: too_long 100)") {
		t.Errorf("validation message = %q", msg)
	}
	conflict := services.StateConflict(services.ReasonHotlinkNotAllowed, "the file cannot have a hotlink", 0)
	conflict.Params["cause"] = services.HotlinkCausePassword
	if msg := ExitErrorOf(conflict).Error(); !strings.Contains(msg, "(reason: hotlink_not_allowed; cause: password)") {
		t.Errorf("conflict message = %q", msg)
	}
	policy := services.PolicyViolation(services.PolicyServerEncryptionRequired)
	if msg := ExitErrorOf(policy).Error(); !strings.HasSuffix(msg, "(policy: server_encryption_required)") {
		t.Errorf("policy message = %q", msg)
	}
	unavailable := services.NewError(services.CodeStorageUnavailable, "the connection check of the storage failed")
	unavailable.Params["steps"] = []map[string]any{{"step": "put_object", "ok": true},
		{"step": "get_object", "ok": false, "message": "access denied"}}
	var exitErr *modules.ExitError
	if !errors.As(ExitErrorOf(unavailable), &exitErr) || exitErr.Code != modules.ExitExec ||
		!strings.HasSuffix(exitErr.Message, "(failed step get_object: access denied)") {
		t.Errorf("connection check message = %#v", ExitErrorOf(unavailable))
	}
}
