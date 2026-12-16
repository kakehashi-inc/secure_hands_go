package workers

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// captureLogs sends the log lines of the test to a buffer.
func captureLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(modules.NewLogHandler(buf, buf, modules.OutputText)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

// lockedBuffer is a bytes.Buffer safe for concurrent writers.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// serve sends one request to h and returns the response.
func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// get sends GET path to h with the given header pairs.
func get(h http.Handler, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return serve(h, req)
}

// wantHeaders checks the given header values of rec; an empty value means
// that the header must be absent.
func wantHeaders(t *testing.T, what string, rec *httptest.ResponseRecorder, pairs ...string) {
	t.Helper()
	for i := 0; i+1 < len(pairs); i += 2 {
		if got := rec.Header().Get(pairs[i]); got != pairs[i+1] {
			t.Errorf("%s: %s = %q, want %q", what, pairs[i], got, pairs[i+1])
		}
	}
}

const pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; font-src 'self'; " +
	"connect-src 'self'; manifest-src 'self'; worker-src 'self'; frame-src 'self'; frame-ancestors 'none'; " +
	"base-uri 'none'; form-action 'self'; object-src 'none'; require-trusted-types-for 'script'; trusted-types sh-sw"

func TestResponseHeaders(t *testing.T) {
	c := newTestCore(t, "https://files.example.org")
	h := c.webHandler()

	common := []string{
		"X-Content-Type-Options", "nosniff", "Referrer-Policy", "no-referrer",
		"X-Robots-Tag", "noindex, nofollow", "Strict-Transport-Security", "max-age=31536000",
	}
	restricted := []string{
		"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox",
		"X-Frame-Options", "DENY", "Cross-Origin-Resource-Policy", "same-origin", "Cache-Control", "no-store",
	}
	for _, tc := range []struct {
		path    string
		status  int
		ctype   string
		headers []string
	}{
		{"/", http.StatusOK, "text/html; charset=utf-8", []string{
			"Content-Security-Policy", pageCSP + "; upgrade-insecure-requests",
			"Cross-Origin-Opener-Policy", "same-origin", "Cross-Origin-Resource-Policy", "same-origin",
			"X-Frame-Options", "DENY", "Cache-Control", "no-store", "Vary", "", "ETag", "",
			"Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), hid=(), " +
				"bluetooth=(), midi=(), display-capture=(), clipboard-read=(), clipboard-write=(self), web-share=(self)",
		}},
		{"/files/123", http.StatusOK, "text/html; charset=utf-8", []string{"Cache-Control", "no-store"}},
		{"/healthz", http.StatusOK, "application/json; charset=utf-8", restricted},
		{"/api/v1/unknown", http.StatusNotFound, "application/json; charset=utf-8", restricted},
		{"/robots.txt", http.StatusOK, "text/plain; charset=utf-8", []string{
			"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox",
			"X-Frame-Options", "DENY", "Cache-Control", "public, max-age=86400",
		}},
		{"/legal/LICENSE.txt", http.StatusOK, "text/plain; charset=utf-8", []string{
			"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox",
			"X-Frame-Options", "DENY", "Cross-Origin-Resource-Policy", "same-origin", "Cache-Control", "no-cache",
		}},
		{"/legal/THIRD_PARTY_LICENSES.txt", http.StatusNotFound, "text/plain; charset=utf-8", restricted},
		{"/assets/index-abc.css", http.StatusOK, "text/css; charset=utf-8", []string{
			"Content-Security-Policy", "", "X-Frame-Options", "",
			"Cross-Origin-Resource-Policy", "same-origin", "Cache-Control", "public, max-age=31536000, immutable",
		}},
		{"/assets/missing.js", http.StatusNotFound, "text/plain; charset=utf-8", restricted},
		{"/icons/apple-touch-icon.png", http.StatusOK, "image/png", []string{
			"Content-Security-Policy", "", "Cross-Origin-Resource-Policy", "same-origin", "Cache-Control", "no-cache",
		}},
		{"/favicon.ico", http.StatusOK, "image/x-icon", []string{"Cache-Control", "no-cache"}},
		{"/boot/theme.js", http.StatusOK, "text/javascript; charset=utf-8", []string{
			"Content-Security-Policy", "", "Cache-Control", "no-cache",
		}},
		{"/_sw/download.js", http.StatusOK, "text/javascript; charset=utf-8", []string{
			"Content-Security-Policy", "default-src 'none'", "Cache-Control", "no-cache",
		}},
		{"/fonts/material-icons.woff2", http.StatusOK, "font/woff2", []string{"Cache-Control", "no-cache"}},
		{"/manifest.webmanifest", http.StatusOK, "application/manifest+json", []string{
			"Content-Security-Policy", "", "Cross-Origin-Resource-Policy", "same-origin", "Cache-Control", "no-cache",
		}},
		{"/branding/logo-0123456789abcdef.png", http.StatusNotFound, "text/plain; charset=utf-8", restricted},
		{"/_sw/missing.js", http.StatusNotFound, "text/plain; charset=utf-8", restricted},
	} {
		rec := get(h, tc.path)
		if rec.Code != tc.status {
			t.Errorf("GET %s: status %d, want %d", tc.path, rec.Code, tc.status)
		}
		wantHeaders(t, "GET "+tc.path, rec, "Content-Type", tc.ctype)
		wantHeaders(t, "GET "+tc.path, rec, common...)
		wantHeaders(t, "GET "+tc.path, rec, tc.headers...)
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("GET %s has a CORS header", tc.path)
		}
	}

	// HEAD is served by the GET routes; other methods are a text 405 outside
	// the API and a JSON 405 or 404 inside it.
	if rec := serve(h, httptest.NewRequest(http.MethodHead, "/healthz", nil)); rec.Code != http.StatusOK {
		t.Errorf("HEAD /healthz: %d", rec.Code)
	}
	rec := serve(h, httptest.NewRequest(http.MethodPost, "/files", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("POST /files: %d, Allow %q, %q", rec.Code, rec.Header().Get("Allow"), rec.Header().Get("Content-Type"))
	}
	for _, p := range []string{"/api", "/api/", "/api/v1/nothing"} {
		rec := serve(h, httptest.NewRequest(http.MethodOptions, p, nil))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
			t.Errorf("OPTIONS %s: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	rec = serve(h, httptest.NewRequest(http.MethodOptions, "/api/v1/files", nil))
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Body.String(), `"code":"method_not_allowed"`) ||
		rec.Header().Get("Allow") == "" {
		t.Errorf("OPTIONS /api/v1/files: %d %q, Allow %q", rec.Code, rec.Body.String(), rec.Header().Get("Allow"))
	}
	if rec := serve(h, httptest.NewRequest(http.MethodOptions, "*", nil)); rec.Code != http.StatusNotFound {
		t.Errorf("OPTIONS *: %d", rec.Code)
	}

	// Plain HTTP drops HSTS and upgrade-insecure-requests.
	plain := newTestCore(t, "http://files.example.org").webHandler()
	rec = get(plain, "/")
	wantHeaders(t, "http GET /", rec, "Strict-Transport-Security", "", "Content-Security-Policy", pageCSP)

	// A database that cannot be reached makes the health check fail.
	c.db.Close()
	rec = get(h, "/healthz")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `{"status":"unavailable"}`) ||
		strings.Contains(rec.Body.String(), "version") {
		t.Errorf("GET /healthz with a closed database: %d %q", rec.Code, rec.Body.String())
	}
}

func TestStaticFiles(t *testing.T) {
	h := newTestCore(t, "https://files.example.org").webHandler()

	plain := get(h, "/assets/index-abc.js")
	etag := plain.Header().Get("ETag")
	if plain.Body.String() != testJS || len(etag) != 34 || plain.Header().Get("Content-Encoding") != "" ||
		plain.Header().Get("Vary") != "Accept-Encoding" {
		t.Errorf("plain: ETag %q, Content-Encoding %q, Vary %q", etag, plain.Header().Get("Content-Encoding"), plain.Header().Get("Vary"))
	}
	for _, ae := range []string{"gzip", "br, gzip;q=0.5", "*", "deflate, *;q=0.1"} {
		rec := get(h, "/assets/index-abc.js", "Accept-Encoding", ae)
		if rec.Header().Get("Content-Encoding") != "gzip" || rec.Header().Get("ETag") != strings.TrimSuffix(etag, `"`)+`-gz"` {
			t.Errorf("Accept-Encoding %q: Content-Encoding %q, ETag %q", ae, rec.Header().Get("Content-Encoding"), rec.Header().Get("ETag"))
			continue
		}
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := io.ReadAll(zr); err != nil || string(b) != testJS {
			t.Errorf("gzip body: %v", err)
		}
	}
	for _, ae := range []string{"gzip;q=0", "br", "*, gzip;q=0", "identity"} {
		if rec := get(h, "/assets/index-abc.js", "Accept-Encoding", ae); rec.Header().Get("Content-Encoding") != "" {
			t.Errorf("Accept-Encoding %q was answered with gzip", ae)
		}
	}
	// Small or binary files are not compressed.
	if rec := get(h, "/assets/index-abc.css", "Accept-Encoding", "gzip"); rec.Header().Get("Content-Encoding") != "" ||
		rec.Header().Get("Vary") != "" {
		t.Errorf("small css: Content-Encoding %q, Vary %q", rec.Header().Get("Content-Encoding"), rec.Header().Get("Vary"))
	}
	if rec := get(h, "/assets/index-abc.js", "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", rec.Code)
	}
	if rec := get(h, "/assets/index-abc.js", "Range", "bytes=0-6"); rec.Code != http.StatusPartialContent || rec.Body.String() != "console" {
		t.Errorf("Range: %d %q", rec.Code, rec.Body.String())
	}
}

func TestStaticContentTypes(t *testing.T) {
	// The MIME table of the process (filled from the OS) maps the extensions
	// of the build to other types; the served types stay those of the code.
	for ext, override := range map[string]string{
		".js": "application/x-unknown", ".css": "text/plain", ".png": "application/x-unknown",
		".woff2": "application/x-unknown", ".ico": "application/x-unknown", ".txt": "application/x-unknown",
	} {
		old := mime.TypeByExtension(ext)
		if err := mime.AddExtensionType(ext, override); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if old != "" {
				_ = mime.AddExtensionType(ext, old)
			}
		})
	}
	h := newTestCore(t, "https://files.example.org").webHandler()
	for p, want := range map[string]string{
		"/assets/index-abc.js":        "text/javascript; charset=utf-8",
		"/_sw/download.js":            "text/javascript; charset=utf-8",
		"/boot/theme.js":              "text/javascript; charset=utf-8",
		"/assets/index-abc.css":       "text/css; charset=utf-8",
		"/icons/apple-touch-icon.png": "image/png",
		"/favicon.ico":                "image/x-icon",
		"/fonts/material-icons.woff2": "font/woff2",
		"/legal/LICENSE.txt":          "text/plain; charset=utf-8",
	} {
		if rec := get(h, p); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != want {
			t.Errorf("GET %s: %d %q, want %q", p, rec.Code, rec.Header().Get("Content-Type"), want)
		}
	}

	for name, want := range map[string]string{
		"a.MJS": "text/javascript; charset=utf-8", "a.svg": "image/svg+xml", "a.json": "application/json",
		"a.webmanifest": "application/manifest+json", "a.webp": "image/webp", "a.bin": "application/octet-stream",
		"noext": "application/octet-stream",
	} {
		if got := contentType(name); got != want {
			t.Errorf("contentType(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestIndexPage(t *testing.T) {
	c := newTestCore(t, "https://files.example.org/share")
	h := c.webHandler()

	rec := get(h, "/share/files")
	body := rec.Body.String()
	for _, want := range []string{
		`<html lang="en" dir="ltr">`,
		`<title>SecureHands</title>`,
		`<meta name="robots" content="noindex, nofollow">`,
		`<meta property="og:type" content="website">`,
		`<meta property="og:site_name" content="SecureHands">`,
		`<meta property="og:title" content="SecureHands">`,
		`<meta name="sh-base-path" content="/share">`,
		`<meta name="sh-site-name" content="SecureHands">`,
		`<link rel="manifest" href="/share/manifest.webmanifest">`,
		`<link rel="icon" href="/share/favicon.ico" sizes="any" />`,
		`href='/share/icons/apple-touch-icon.png'`,
		`href="//cdn.example.org"`,
		`src="/share/assets/index-abc.js"`,
		`href="/share/assets/index-abc.css"`,
		`<div id="unsupported" hidden>This page cannot be displayed in your browser.`,
		`<noscript>This page cannot be displayed in your browser.`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index.html lacks %s:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"og:description", "sh-privacy-url", "sh-footer-links", "sh-login-notice", "sh-theme", "sh-logo", `lang="ja"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("index.html has %s", unwanted)
		}
	}
	if strings.Count(body, "<title>") != 1 {
		t.Errorf("index.html has %d titles", strings.Count(body, "<title>"))
	}
	wantHeaders(t, "index", rec, "Content-Language", "en")

	// The language follows Accept-Language; the title and og:description
	// follow the page.
	for _, tc := range []struct{ path, lang, accept, title, description string }{
		{"/share/login", "ja", "ja-JP,en;q=0.5", "ログイン - SecureHands", ""},
		{"/share/s/abc", "de", "de-CH", "Datei herunterladen - SecureHands", "Eine Datei wurde freigegeben"},
		{"/share/r/abc", "zh-Hant", "zh-TW", "傳送檔案 - SecureHands", "正在接收檔案"},
		{"/share/s/abc/x", "en", "", "SecureHands", ""},
		{"/share/", "en", "nb", "SecureHands", ""},
		{"/share/login", "en", "ms, x-klingon", "Log in - SecureHands", ""},
	} {
		rec := get(h, tc.path, "Accept-Language", tc.accept)
		body := rec.Body.String()
		if !strings.Contains(body, `<html lang="`+tc.lang+`"`) || rec.Header().Get("Content-Language") != tc.lang {
			t.Errorf("%s (%s): lang %q", tc.path, tc.accept, rec.Header().Get("Content-Language"))
		}
		if !strings.Contains(body, "<title>"+tc.title+"</title>") {
			t.Errorf("%s: title is not %q", tc.path, tc.title)
		}
		if tc.description != "" && !strings.Contains(body, `<meta property="og:description" content="`+tc.description+`">`) ||
			tc.description == "" && strings.Contains(body, "og:description") {
			t.Errorf("%s: og:description is not %q", tc.path, tc.description)
		}
	}

	// The branding settings are inserted when they have values, escaped
	// for their attributes.
	ctx := context.Background()
	for key, value := range map[string]string{
		settings.SiteName:             `A "B" <C> & D`,
		settings.SitePrivacyPolicyURL: "https://example.org/privacy?a=1&b=2",
		settings.SiteFooterLinks:      `[{"label":"Help <1>","url":"https://example.org/help"}]`,
		settings.SiteLoginNotice:      "Line 1\nLine \"2\"",
	} {
		if err := models.SetSetting(ctx, c.db, key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	body = get(h, "/share/login", "Accept-Language", "en").Body.String()
	for _, want := range []string{
		`<title>Log in - A &#34;B&#34; &lt;C&gt; &amp; D</title>`,
		`<meta property="og:site_name" content="A &#34;B&#34; &lt;C&gt; &amp; D">`,
		`<meta name="sh-privacy-url" content="https://example.org/privacy?a=1&amp;b=2">`,
		`<meta name="sh-footer-links" content="[{&#34;label&#34;:&#34;Help &lt;1&gt;&#34;,&#34;url&#34;:&#34;https://example.org/help&#34;}]">`,
		`<meta name="sh-login-notice" content="Line 1` + "\n" + `Line &#34;2&#34;">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index.html lacks %s:\n%s", want, body)
		}
	}

	// The manifest uses the site name and the base path.
	var m webManifest
	rec = get(h, "/share/manifest.webmanifest")
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != `A "B" <C> & D` || m.StartURL != "/share/" || m.Scope != "/share/" || len(m.Icons) != 8 ||
		m.Icons[0].Src != "/share/icons/icon-72x72.png" {
		t.Errorf("manifest: %+v", m)
	}
	// Every icon is for any purpose: the template icons are not maskable.
	for _, icon := range m.Icons {
		if icon.Purpose != "any" {
			t.Errorf("manifest icon %s has purpose %q", icon.Src, icon.Purpose)
		}
	}
	// The manifest is JSON outside HTML: "<", ">" and "&" are not escaped.
	if !strings.Contains(rec.Body.String(), `"name":"A \"B\" <C> & D"`) {
		t.Errorf("manifest body %s", rec.Body.String())
	}
	if rec := get(h, "/share/manifest.webmanifest", "If-None-Match", rec.Header().Get("ETag")); rec.Code != http.StatusNotModified {
		t.Errorf("manifest If-None-Match: %d", rec.Code)
	}
}

func TestNewIndexTemplate(t *testing.T) {
	for name, doc := range map[string]string{
		"no html":       "<head></head>",
		"no head end":   "<html><head><title>x</title>",
		"control chars": "<html><head>\x01</head></html>",
	} {
		if _, err := newIndexTemplate([]byte(doc), ""); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	tmpl, err := newIndexTemplate([]byte(`<html LANG='x'><head><script src="./a.js"></script></head><body>{{.Lang}}</body></html>`), "")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, indexData{Lang: "ja", Title: "t"}); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.HasPrefix(out, `<html lang="ja"><head><title>t</title>`) ||
		!strings.Contains(out, "<link rel=\"manifest\" href=\"\">\n<script src=\"/a.js\"></script></head>") ||
		!strings.Contains(out, "<body>{{.Lang}}</body>") {
		t.Errorf("rendered %q", out)
	}
}

func TestBasePath(t *testing.T) {
	h := newTestCore(t, "https://files.example.org/share").webHandler()
	for _, tc := range []struct {
		method, target string
		status         int
		location       string
	}{
		{http.MethodGet, "/share", http.StatusPermanentRedirect, "/share/"},
		{http.MethodHead, "/share?x=1", http.StatusPermanentRedirect, "/share/?x=1"},
		{http.MethodPost, "/share", http.StatusNotFound, ""},
		{http.MethodGet, "/share/", http.StatusOK, ""},
		{http.MethodGet, "/share/healthz", http.StatusOK, ""},
		{http.MethodGet, "/healthz", http.StatusNotFound, ""},
		{http.MethodGet, "/", http.StatusNotFound, ""},
		{http.MethodGet, "/sharex/", http.StatusNotFound, ""},
		{http.MethodGet, "/share/assets", http.StatusTemporaryRedirect, "/share/assets/"},
		{http.MethodGet, "/share/a/../files", http.StatusTemporaryRedirect, "/share/files"},
		{http.MethodGet, "/share/api/v1/x", http.StatusNotFound, ""},
	} {
		rec := serve(h, httptest.NewRequest(tc.method, tc.target, nil))
		if rec.Code != tc.status || rec.Header().Get("Location") != tc.location {
			t.Errorf("%s %s: %d %q, want %d %q", tc.method, tc.target, rec.Code, rec.Header().Get("Location"), tc.status, tc.location)
		}
		// A redirect has no body that could link outside the base path.
		if tc.location != "" && (rec.Body.Len() != 0 || rec.Header().Get("Content-Type") != "") {
			t.Errorf("%s %s: redirect body %q, Content-Type %q", tc.method, tc.target, rec.Body.String(), rec.Header().Get("Content-Type"))
		}
		if rec.Code == http.StatusNotFound && !strings.HasPrefix(tc.target, "/share/api/") &&
			(rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" || rec.Header().Get("X-Robots-Tag") == "") {
			t.Errorf("%s %s: 404 headers %v", tc.method, tc.target, rec.Header())
		}
	}
}

// testRoutes are API and page routes that exercise the route wrapper.
func testRoutes(c *core) []route {
	echo := func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "too large")
			return
		}
		_, _ = io.WriteString(w, recordOf(r).route+" "+string(b))
	}
	return append(c.routes(),
		route{pattern: "POST /api/v1/test/json", handler: echo, auth: authPublic, body: bodyJSON},
		route{pattern: "PUT /api/v1/test/chunk", handler: echo, auth: authPublic, body: bodyOctet},
		route{pattern: "DELETE /api/v1/test/none", handler: echo, auth: authPublic},
		route{pattern: "GET /api/v1/test/session", handler: echo, auth: authSession},
		route{pattern: "POST /api/v1/test/any", handler: echo, auth: authAny, body: bodyJSON},
		route{pattern: "GET /api/v1/test/unset", handler: echo},
		route{pattern: "GET /api/v1/test/panic", handler: func(http.ResponseWriter, *http.Request) { panic("boom") }, auth: authPublic},
		route{pattern: "GET /panic/{token}", handler: func(http.ResponseWriter, *http.Request) { panic("boom") }},
		route{pattern: "GET /redirect", handler: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/files?x=1", http.StatusSeeOther)
		}},
	)
}

func TestRouteWrapper(t *testing.T) {
	logs := captureLogs(t)
	c := newTestCore(t, "https://files.example.org/share")
	h := c.buildHandler(testRoutes(c))
	request := func(method, path, ctype, body string, headers ...string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, "/share"+path, r)
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		return serve(h, req)
	}

	for _, tc := range []struct {
		name, method, path, ctype, body string
		headers                         []string
		status                          int
		want                            string
	}{
		{"json", http.MethodPost, "/api/v1/test/json", "application/json", `{}`, nil, 200, "POST /api/v1/test/json {}"},
		{"json utf-8", http.MethodPost, "/api/v1/test/json", "application/json; charset=UTF-8", `{}`, nil, 200, "{}"},
		{"json latin1", http.MethodPost, "/api/v1/test/json", "application/json; charset=latin1", `{}`, nil, 415, `"code":"unsupported_media_type"`},
		{"json other param", http.MethodPost, "/api/v1/test/json", "application/json; x=1", `{}`, nil, 415, "unsupported_media_type"},
		{"json as text", http.MethodPost, "/api/v1/test/json", "text/plain", `{}`, nil, 415, "unsupported_media_type"},
		{"json without type", http.MethodPost, "/api/v1/test/json", "", `{}`, nil, 415, "unsupported_media_type"},
		{"json too large", http.MethodPost, "/api/v1/test/json", "application/json", strings.Repeat("a", maxJSONBodyBytes+1), nil, 413, "payload_too_large"},
		{"json at limit", http.MethodPost, "/api/v1/test/json", "application/json", strings.Repeat("a", maxJSONBodyBytes), nil, 200, "POST"},
		{"chunk", http.MethodPut, "/api/v1/test/chunk", "application/octet-stream", "data", nil, 200, "PUT /api/v1/test/chunk data"},
		{"chunk as json", http.MethodPut, "/api/v1/test/chunk", "application/json", "data", nil, 415, "unsupported_media_type"},
		{"no body", http.MethodDelete, "/api/v1/test/none", "", "", nil, 200, "DELETE /api/v1/test/none"},
		{"unwanted body", http.MethodDelete, "/api/v1/test/none", "application/json", "{}", nil, 400, `"code":"bad_request"`},
		{"session route", http.MethodGet, "/api/v1/test/session", "", "", nil, 401, `"code":"unauthenticated"`},
		{"any route before the body rule", http.MethodPost, "/api/v1/test/any", "text/plain", "{}", nil, 401, `"code":"unauthenticated"`},
		{"any route after cross-origin", http.MethodPost, "/api/v1/test/any", "application/json", "{}",
			[]string{"Sec-Fetch-Site", "cross-site"}, 403, `"code":"cross_origin_rejected"`},
		{"API route without auth kind", http.MethodGet, "/api/v1/test/unset", "", "", nil, 401, `"code":"unauthenticated"`},
		{"unwanted body on a page", http.MethodGet, "/files", "text/plain", "x", nil, 400, "request body is not allowed"},
		{"wrong method", http.MethodGet, "/api/v1/test/json", "", "", nil, 405, `"code":"method_not_allowed"`},
		{"options", http.MethodOptions, "/api/v1/test/json", "", "", nil, 405, `"code":"method_not_allowed"`},

		// Cross-origin protection comes before the Content-Type check.
		{"cross-site", http.MethodPost, "/api/v1/test/json", "text/plain", `{}`,
			[]string{"Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example"}, 403, `"code":"cross_origin_rejected"`},
		{"same-site other origin", http.MethodPost, "/api/v1/test/json", "application/json", `{}`,
			[]string{"Sec-Fetch-Site", "same-site", "Origin", "https://other.example.org"}, 403, "Cross-origin request rejected"},
		{"same-site public origin", http.MethodPost, "/api/v1/test/json", "application/json", `{}`,
			[]string{"Sec-Fetch-Site", "same-site", "Origin", "https://files.example.org"}, 200, "{}"},
		{"same-origin", http.MethodPost, "/api/v1/test/json", "application/json", `{}`,
			[]string{"Sec-Fetch-Site", "same-origin", "Origin", "https://proxy.internal"}, 200, "{}"},
		{"none", http.MethodPost, "/api/v1/test/json", "application/json", `{}`, []string{"Sec-Fetch-Site", "none"}, 200, "{}"},
		{"old browser, Origin is Host", http.MethodPost, "/api/v1/test/json", "application/json", `{}`,
			[]string{"Origin", "http://example.com"}, 200, "{}"},
		{"old browser, other Origin", http.MethodPost, "/api/v1/test/json", "application/json", `{}`,
			[]string{"Origin", "https://evil.example"}, 403, "cross_origin_rejected"},
		{"cross-site GET", http.MethodGet, "/healthz", "", "", []string{"Sec-Fetch-Site", "cross-site"}, 200, `"ok"`},
	} {
		rec := request(tc.method, tc.path, tc.ctype, tc.body, tc.headers...)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: %d %.200q, want %d %q", tc.name, rec.Code, rec.Body.String(), tc.status, tc.want)
		}
		if rec.Code == http.StatusForbidden {
			wantHeaders(t, tc.name, rec, "Content-Type", "application/json; charset=utf-8", "Cache-Control", "no-store")
		}
		if rec.Code == http.StatusMethodNotAllowed {
			wantHeaders(t, tc.name, rec, "Allow", "POST")
		}
	}
	if out := logs.String(); !strings.Contains(out, "WARN cross-origin request rejected route=\"POST /api/v1/test/json\" method=POST origin=https://evil.example sec_fetch_site=cross-site") {
		t.Errorf("cross-origin log: %q", out)
	}

	// A body of unknown length is probed.
	req := httptest.NewRequest(http.MethodDelete, "/share/api/v1/test/none", strings.NewReader("x"))
	req.ContentLength = -1
	if rec := serve(h, req); rec.Code != http.StatusBadRequest {
		t.Errorf("chunked body: %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodDelete, "/share/api/v1/test/none", strings.NewReader(""))
	req.ContentLength = -1
	if rec := serve(h, req); rec.Code != http.StatusOK {
		t.Errorf("empty chunked body: %d", rec.Code)
	}

	// A Location from the application root gets the base path.
	if rec := request(http.MethodGet, "/redirect", "", ""); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/share/files?x=1" {
		t.Errorf("redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// A panic is a 500, JSON for the API, and an ERROR line with the route
	// pattern and the stack but not the path.
	rec := request(http.MethodGet, "/api/v1/test/panic", "", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"internal_error"`) {
		t.Errorf("API panic: %d %q", rec.Code, rec.Body.String())
	}
	rec = request(http.MethodGet, "/panic/secret-token", "", "")
	if rec.Code != http.StatusInternalServerError || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("page panic: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	wantHeaders(t, "panic", rec, "X-Robots-Tag", "noindex, nofollow", "Cache-Control", "no-store")
	out := logs.String()
	if !strings.Contains(out, `ERROR panic while serving a request method=GET route="GET /panic/{token}" panic=boom stack=`) ||
		strings.Contains(out, "secret-token") {
		t.Errorf("panic log: %q", out)
	}
}

// deadlineWriter is a ResponseWriter that records the deadlines set on it.
type deadlineWriter struct {
	*httptest.ResponseRecorder
	read, write []time.Time
}

func (d *deadlineWriter) SetReadDeadline(t time.Time) error {
	d.read = append(d.read, t)
	return nil
}

func (d *deadlineWriter) SetWriteDeadline(t time.Time) error {
	d.write = append(d.write, t)
	return nil
}

func TestDeadlines(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	now := start
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = time.Now })

	d := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	w := newResponseWriter(d, "")
	w.setDeadline(deadlineFixed)
	if len(d.read) != 1 || !d.read[0].Equal(start.Add(30*time.Second)) || !d.write[0].Equal(start.Add(30*time.Second)) {
		t.Fatalf("fixed: %v %v", d.read, d.write)
	}
	// A fixed deadline does not move.
	_, _ = w.Write([]byte("x"))
	if len(d.write) != 1 {
		t.Errorf("a write moved a fixed deadline: %v", d.write)
	}

	w.setDeadline(deadlineProgress)
	if !d.write[1].Equal(start.Add(60 * time.Second)) {
		t.Errorf("progress start: %v", d.write[1])
	}
	now = start.Add(500 * time.Millisecond)
	_, _ = w.Write([]byte("x"))
	if len(d.write) != 2 {
		t.Errorf("moved within a second: %v", d.write)
	}
	now = start.Add(1500 * time.Millisecond)
	_, _ = w.Write([]byte("x"))
	if len(d.write) != 3 || !d.write[2].Equal(now.Add(60*time.Second)) || !d.read[2].Equal(now.Add(60*time.Second)) {
		t.Errorf("write progress: %v", d.write)
	}
	body := &progressBody{ReadCloser: io.NopCloser(strings.NewReader("abc")), w: w}
	now = start.Add(3 * time.Second)
	if _, err := body.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if len(d.write) != 4 || !d.write[3].Equal(now.Add(60*time.Second)) {
		t.Errorf("read progress: %v", d.write)
	}
}

func TestRouteTable(t *testing.T) {
	c := newTestCore(t, "https://files.example.org")
	seen := map[string]bool{}
	for _, rt := range c.routes() {
		if seen[rt.pattern] {
			t.Errorf("route %s appears twice", rt.pattern)
		}
		seen[rt.pattern] = true
		if rt.handler == nil {
			t.Errorf("route %s has no handler", rt.pattern)
		}
		if api := isAPIPattern(rt.pattern); api != (rt.auth != authNone) {
			t.Errorf("route %s: auth kind %d for an API route %v", rt.pattern, rt.auth, api)
		}
		checkRouteAuthRules(t, rt)
	}
	// Registering the table must not panic on conflicting patterns.
	_ = c.webHandler()
}

// checkRouteAuthRules checks the states and the re-authentication of rt:
// only authenticated routes accept states other than active, mfa_pending
// only on session routes; only routes of the session or an API key carry a
// re-authentication mode, the body mode with a JSON body and the header
// mode without one.
func checkRouteAuthRules(t *testing.T, rt route) {
	t.Helper()
	authenticated := rt.auth == authSession || rt.auth == authAny
	if rt.states != 0 && !authenticated {
		t.Errorf("route %s: states without authentication", rt.pattern)
	}
	if rt.states.has(stateMFAPending) && rt.auth != authSession {
		t.Errorf("route %s: mfa_pending on a route that API keys reach", rt.pattern)
	}
	switch rt.reauth {
	case reauthNone:
	case reauthBody:
		if rt.auth != authAny || rt.body != bodyJSON {
			t.Errorf("route %s: body re-authentication needs auth any and a JSON body", rt.pattern)
		}
	case reauthHeader:
		if rt.auth != authAny || rt.body == bodyJSON {
			t.Errorf("route %s: header re-authentication needs auth any and no JSON body", rt.pattern)
		}
	default:
		t.Errorf("route %s: unknown re-authentication mode %d", rt.pattern, rt.reauth)
	}
}

func TestOpenAPIRoute(t *testing.T) {
	c := newTestCore(t, "https://files.example.org")
	h := c.webHandler()
	restricted := []string{
		"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox",
		"X-Frame-Options", "DENY", "Cross-Origin-Resource-Policy", "same-origin", "Cache-Control", "no-store",
	}

	// The route requires a session or an API key.
	for _, auth := range []string{"Bearer shk_" + strings.Repeat("A", 46), ""} {
		rec := get(h, "/api/v1/openapi.json", "Authorization", auth)
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"code":"unauthenticated"`) ||
			strings.Contains(rec.Body.String(), "openapi") {
			t.Errorf("GET with %q: %d %q", auth, rec.Code, rec.Body.String())
		}
		wantHeaders(t, "GET with "+auth, rec, "Content-Type", "application/json; charset=utf-8")
		wantHeaders(t, "GET with "+auth, rec, restricted...)
	}
	if rec := get(h, "/api/v1/openapi.json"); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET without credentials: %d", rec.Code)
	}
	u := models.User{
		Email: "u@example.test", DisplayName: "u", Role: models.RoleUser, Language: "en", Timezone: "UTC",
		PasswordHash: "$argon2id$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertUser(context.Background(), c.db, &u); err != nil {
		t.Fatal(err)
	}
	token, _, _, err := c.sessions.Create(context.Background(), services.NewSession{UserID: u.ID, State: models.SessionActive})
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(h, "/api/v1/openapi.json", "Cookie", "__Host-sh_session="+token); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "openapi") {
		t.Errorf("GET with a session: %d %.100q", rec.Code, rec.Body.String())
	}
	based := newTestCore(t, "https://files.example.org/share").webHandler()
	if rec := get(based, "/share/api/v1/openapi.json"); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /share/api/v1/openapi.json: %d", rec.Code)
	}
	if rec := serve(h, httptest.NewRequest(http.MethodPost, "/api/v1/openapi.json", nil)); rec.Code != http.StatusMethodNotAllowed ||
		rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST /api/v1/openapi.json: %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}

	// The handler serves the embedded file as it is.
	rec := httptest.NewRecorder()
	c.handleOpenAPI(rec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil))
	want, err := testAPI.ReadFile(modules.OpenAPIFile)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != string(want) {
		t.Errorf("handleOpenAPI: %d %q", rec.Code, rec.Body.String())
	}
	wantHeaders(t, "handleOpenAPI", rec, "Content-Type", "application/json")
	wantHeaders(t, "handleOpenAPI", rec, restricted...)
	if rec.Header().Get("ETag") == "" {
		t.Error("handleOpenAPI: no ETag")
	}

	// Without an API description the handler answers the JSON 404.
	none := newTestCore(t, "https://files.example.org")
	if err := none.initWeb(testFrontend, testLegal, nil, "https://files.example.org"); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	none.handleOpenAPI(rec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
		t.Errorf("handleOpenAPI without a file: %d %q", rec.Code, rec.Body.String())
	}
}
