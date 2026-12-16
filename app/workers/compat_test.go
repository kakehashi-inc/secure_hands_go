package workers

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// compatFixture is the API fixture with a text file, an image with a
// hotlink and imported links to them: the download links Doc (and Pic) and
// the hotlink Pic.
type compatFixture struct {
	*apiFixture
	base         string // the public URL
	share, image string // the share token of the text file and the hotlink URL of the image
	doc, pic     int64
	ips          int // the requests sent from fresh IPs
}

func newCompatFixture(t *testing.T, publicURL string) *compatFixture {
	t.Helper()
	f := &compatFixture{apiFixture: newAPIFixtureAt(t, publicURL), base: publicURL}
	ctx := context.Background()
	f.setSetting(t, settings.ServerPublicURL, publicURL)
	doc := f.localUpload(t, services.UploadOptions{Name: services.Value("a.txt"), Shared: services.Value(true)}, "hello")
	pic := f.localUpload(t, services.UploadOptions{Name: services.Value("p.png"), Shared: services.Value(true)}, string(tinyPNG(t)))
	h, err := f.c.files.CreateHotlink(ctx, services.LocalActor(), pic.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.doc, f.pic, f.share, f.image = doc.ID, pic.ID, doc.token(t), h.HotlinkURL
	f.addLink(t, models.LegacyLinkDownload, "Doc", f.doc)
	f.addLink(t, models.LegacyLinkDownload, "Pic", f.pic)
	f.addLink(t, models.LegacyLinkHotlink, "Pic", f.pic)
	return f
}

// addLink registers the imported link of kind with id for the file fileID.
func (f *compatFixture) addLink(t *testing.T, kind, id string, fileID int64) {
	t.Helper()
	if err := models.InsertLegacyLink(context.Background(), f.c.db,
		models.LegacyLink{Kind: kind, LegacyID: id, FileID: &fileID, ImportedAt: 1}); err != nil {
		t.Fatal(err)
	}
}

// setSetting stores a setting and reloads the settings of the server.
func (f *compatFixture) setSetting(t *testing.T, key, value string) {
	t.Helper()
	ctx := context.Background()
	if err := models.SetSetting(ctx, f.c.db, key, value); err != nil {
		t.Fatal(err)
	}
	if err := f.c.settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
}

// fresh sends a request from an IP that sent none before, so that the
// unknown tokens of the requests do not add up.
func (f *compatFixture) fresh(method, path string) *httptest.ResponseRecorder {
	f.ips++
	return f.public(method, path, fmt.Sprintf("203.0.113.%d", f.ips))
}

// answer is a response without its Date header.
type answer struct {
	status int
	header http.Header
	body   string
}

func answerOf(rec *httptest.ResponseRecorder) answer {
	h := rec.Header().Clone()
	h.Del("Date")
	return answer{status: rec.Code, header: h, body: rec.Body.String()}
}

func (a answer) String() string {
	return fmt.Sprintf("%d %v %q", a.status, a.header, a.body)
}

func (a answer) equal(b answer) bool {
	if a.status != b.status || a.body != b.body || len(a.header) != len(b.header) {
		return false
	}
	for k, v := range a.header {
		if !slices.Equal(v, b.header[k]) {
			return false
		}
	}
	return true
}

// forwards checks that rec is the 302 of an imported link to location.
func forwards(t *testing.T, what string, rec *httptest.ResponseRecorder, location string) {
	t.Helper()
	h := rec.Header()
	if rec.Code != http.StatusFound || h.Get("Location") != location || h.Get("Cache-Control") != "no-store" ||
		rec.Body.Len() != 0 {
		t.Errorf("%s: %d Location %q Cache-Control %q body %q, want 302 to %q", what, rec.Code, h.Get("Location"),
			h.Get("Cache-Control"), rec.Body, location)
	}
}

func TestLegacyLinkRoutes(t *testing.T) {
	f := newCompatFixture(t, "https://files.example.org")
	page, direct := f.base+"/s/"+f.share, f.base+"/dl/"+f.share

	// The forwarding is off until compat.enabled is set; its 404 is the
	// common 404 of every request that does not forward.
	common := answerOf(f.fresh(http.MethodGet, "/d/Doc"))
	if common.status != http.StatusNotFound || common.body != "Not Found\n" ||
		common.header.Get("Content-Type") != "text/plain; charset=utf-8" || common.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("404 while off: %v", common)
	}
	f.setSetting(t, settings.CompatEnabled, "true")

	for _, c := range []struct{ path, location string }{
		{"/d/Doc", page},
		{"/d/Doc/", page},
		{"/d/Doc/a.txt", page},
		{"/d/Doc/a/b", page},
		{"/d/Doc?x=1", page},
		{"/d?id=Doc", page},
		{"/d?id=Doc&id=Nothing", page},
		{"/d/Pic", f.base + "/s/" + f.localToken(t, f.pic)},
		{"/dh/Doc", direct},
		{"/dh/Doc/a.txt", direct},
		{"/downloadFile?id=Doc", direct},
		{"/h/Pic", f.image},
		{"/h/Pic/", f.image},
		{"/hotlink/Pic", f.image},
		{"/hotlink/Pic/", f.image},
	} {
		forwards(t, c.path, f.fresh(http.MethodGet, c.path), c.location)
	}
	head := f.fresh(http.MethodHead, "/d/Doc")
	forwards(t, "HEAD", head, page)
	for _, path := range []string{"/d/Doc", "/d", "/downloadFile", "/dh/Doc", "/h/Pic", "/hotlink/Pic/"} {
		rec := f.fresh(http.MethodPost, path)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("POST %s: %d Allow %q", path, rec.Code, rec.Header().Get("Allow"))
		}
	}

	// Every request that does not forward gets the same 404.
	ctx := context.Background()
	detached := f.localUpload(t, services.UploadOptions{Name: services.Value("gone.txt"), Shared: services.Value(true)}, "gone")
	f.addLink(t, models.LegacyLinkDownload, "Detached", detached.ID)
	if err := models.ClearLegacyLinks(ctx, f.c.db, detached.ID, models.LegacyLinkDownload); err != nil {
		t.Fatal(err)
	}
	deleted := f.localUpload(t, services.UploadOptions{Name: services.Value("deleted.txt"), Shared: services.Value(true)}, "deleted")
	f.addLink(t, models.LegacyLinkDownload, "Deleted", deleted.ID)
	if err := f.c.files.DeleteFile(ctx, services.LocalActor(), deleted.ID, ""); err != nil {
		t.Fatal(err)
	}
	f.addLink(t, models.LegacyLinkHotlink, "Plain", f.doc)
	long := strings.Repeat("a", models.MaxLegacyIDLength+1)
	for _, path := range []string{
		"/d/" + long, "/d/" + long + "/a.txt", "/d?id=" + long, "/d/a%2Fb", "/d/%2E", "/d/%2E%2E", "/d/a%00", "/d/%C3%A9",
		"/d/a%20b", "/d/Nothing", "/d/doc", "/d/Detached", "/d/Deleted", "/dh/Deleted", "/h/Doc", "/h/Plain",
		"/h/Pic/a.png", "/hotlink/Pic/a.png", "/d", "/d?id=", "/d/", "/dh", "/dh/", "/h", "/h/", "/hotlink",
		"/hotlink/", "/downloadFile", "/downloadFile/Doc",
	} {
		if got := answerOf(f.fresh(http.MethodGet, path)); !got.equal(common) {
			t.Errorf("%s: %v, want %v", path, got, common)
		}
	}
	rec := f.fresh(http.MethodHead, "/d/Nothing")
	if rec.Code != http.StatusNotFound || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != common.header.Get("Content-Length") {
		t.Errorf("HEAD of an unknown link: %d %v %q", rec.Code, rec.Header(), rec.Body)
	}

	// compat.enabled is read on every request.
	f.setSetting(t, settings.CompatEnabled, "false")
	if got := answerOf(f.fresh(http.MethodGet, "/d/Doc")); !got.equal(common) {
		t.Errorf("turned off: %v", got)
	}
	f.setSetting(t, settings.CompatEnabled, "true")
	forwards(t, "turned on again", f.fresh(http.MethodGet, "/d/Doc"), page)
}

// localToken returns the share token of the file with id.
func (f *compatFixture) localToken(t *testing.T, id int64) string {
	t.Helper()
	file, err := models.GetFile(context.Background(), f.c.db, id)
	if err != nil || file.ShareToken == nil {
		t.Fatalf("file %d: %v", id, err)
	}
	return *file.ShareToken
}

func TestLegacyLinkRateLimit(t *testing.T) {
	f := newCompatFixture(t, "https://files.example.org")
	f.setSetting(t, settings.CompatEnabled, "true")
	const ip = "198.51.100.60"
	paths := []string{"/d/Nothing", "/h/Nothing", "/d/a%2Fb", "/dh/", "/downloadFile"}
	for i := range 30 {
		if rec := f.public(http.MethodGet, paths[i%len(paths)], ip); rec.Code != http.StatusNotFound {
			t.Fatalf("miss %d: %d", i, rec.Code)
		}
		forwards(t, "forwarded between the misses", f.public(http.MethodGet, "/d/Doc", ip), f.base+"/s/"+f.share)
	}
	if rec := f.public(http.MethodGet, "/d/Nothing", ip); rec.Code != http.StatusNotFound {
		t.Fatalf("31st miss: %d", rec.Code)
	}
	for _, path := range []string{"/d/Doc", "/d/Nothing", "/s/" + f.share} {
		rec := f.public(http.MethodGet, path, ip)
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "300" {
			t.Errorf("%s while blocked: %d Retry-After %q", path, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	rec := f.public(http.MethodGet, "/d/Doc", ip)
	if rec.Body.String() != "Too Many Requests\n" || rec.Header().Get("Cache-Control") != "no-store" ||
		rec.Header().Get("Location") != "" {
		t.Errorf("429: %v %q", rec.Header(), rec.Body)
	}
	forwards(t, "other IP", f.public(http.MethodGet, "/d/Doc", "198.51.100.61"), f.base+"/s/"+f.share)
}

func TestLegacyLinkRoutesUnderBasePath(t *testing.T) {
	f := newCompatFixture(t, "https://files.example.org/share")
	f.setSetting(t, settings.CompatEnabled, "true")
	if !strings.HasPrefix(f.image, "https://files.example.org/share/i/") {
		t.Fatalf("hotlink URL %q", f.image)
	}
	forwards(t, "download page", f.fresh(http.MethodGet, "/share/d/Doc/a.txt"), "https://files.example.org/share/s/"+f.share)
	forwards(t, "direct download", f.fresh(http.MethodGet, "/share/downloadFile?id=Doc"), "https://files.example.org/share/dl/"+f.share)
	forwards(t, "hotlink", f.fresh(http.MethodGet, "/share/h/Pic"), f.image)
	expect(t, "unknown link", f.fresh(http.MethodGet, "/share/d/Nothing"), 404, "Not Found\n")
	if rec := f.fresh(http.MethodGet, "/d/Doc"); rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
		t.Errorf("outside the base path: %d %v", rec.Code, rec.Header())
	}
}

// legacyVector is a hash of testdata/legacy_password_vectors.json.
type legacyVector struct {
	Name       string `json:"name"`
	Password   string `json:"password"`
	LegacySalt string `json:"legacy_salt"`
	Encoded    string `json:"encoded"`
}

// TestLegacyLinkAcceptance follows the forwarding to the routes of the
// files, which apply the password, the downloads left and the expiry.
func TestLegacyLinkAcceptance(t *testing.T) {
	f := newCompatFixture(t, "https://files.example.org")
	ctx := context.Background()
	f.setSetting(t, settings.CompatEnabled, "true")
	const ip = "198.51.100.70"
	follow := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := f.public(http.MethodGet, path, ip)
		location, ok := strings.CutPrefix(rec.Header().Get("Location"), f.base)
		if rec.Code != http.StatusFound || !ok {
			t.Fatalf("%s: %d %q", path, rec.Code, rec.Header().Get("Location"))
		}
		return f.public(http.MethodGet, location, ip)
	}
	upload := func(name string, opts services.UploadOptions) int64 {
		t.Helper()
		opts.Name, opts.Shared = services.Value(name), services.Value(true)
		opts.ExpiresIn = services.Value[int64](3600)
		file, err := f.c.files.UploadFile(ctx, services.LocalActor(), opts, 6, services.ChunkBody{Body: strings.NewReader("secret")})
		if err != nil {
			t.Fatal(err)
		}
		return file.ID
	}

	// The download limit.
	once := upload("once.txt", services.UploadOptions{FileLimits: services.FileLimits{DownloadsRemaining: services.Value[int64](1)}})
	f.addLink(t, models.LegacyLinkDownload, "Once", once)
	expect(t, "last download", follow("/dh/Once"), 200, "secret")
	expect(t, "exhausted", follow("/dh/Once"), 404, `"code":"not_found"`)

	// The expiry.
	old := upload("old.txt", services.UploadOptions{FileLimits: services.FileLimits{UnlimitedDownloads: services.Value(true)}})
	f.addLink(t, models.LegacyLinkDownload, "Old", old)
	expect(t, "before the expiry", follow("/dh/Old"), 200, "secret")
	if _, err := f.c.db.Exec(`UPDATE files SET expires_at = unixepoch() - 10 WHERE id = ?`, old); err != nil {
		t.Fatal(err)
	}
	expect(t, "expired", follow("/dh/Old"), 404, `"code":"not_found"`)

	// The legacy password is checked and replaced on the first match.
	raw, err := os.ReadFile("../../testdata/legacy_password_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hashes []legacyVector `json:"hashes"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(doc.Hashes, func(v legacyVector) bool { return v.Name == "fullwidth" })
	if i < 0 {
		t.Fatal("no fullwidth vector")
	}
	v := doc.Hashes[i]
	secret := upload("secret.txt", services.UploadOptions{Password: services.Value("temporary password"),
		FileLimits: services.FileLimits{UnlimitedDownloads: services.Value(true)}})
	if _, err := f.c.db.Exec(`UPDATE files SET password_hash = ? WHERE id = ?`, v.Encoded, secret); err != nil {
		t.Fatal(err)
	}
	keyring, err := encryption.Load(f.c.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := keyring.SealSetting(settings.CompatLegacyPasswordSalt, []byte(v.LegacySalt))
	if err != nil {
		t.Fatal(err)
	}
	f.setSetting(t, settings.CompatLegacyPasswordSalt, sealed)
	f.addLink(t, models.LegacyLinkDownload, "Secret", secret)
	expect(t, "locked", follow("/dh/Secret"), 401, `"code":"password_required"`)
	token := f.localToken(t, secret)
	unlock := func(password string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]string{"password": password})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/public/shares/"+token+"/unlock", strings.NewReader(string(body)))
		req.RemoteAddr = ip + ":5000"
		req.Header.Set("Content-Type", "application/json")
		return serve(f.h, req)
	}
	expect(t, "wrong password", unlock("password123x"), 401, `"code":"password_incorrect"`)
	rec := unlock(v.Password)
	var unlocked services.ShareUnlocked
	decode(t, rec, &unlocked)
	if rec.Code != 200 || unlocked.UnlockToken == "" {
		t.Fatalf("unlock: %d %s", rec.Code, rec.Body)
	}
	expect(t, "unlocked download", f.public(http.MethodGet, "/dl/"+token, ip, headerUnlock, unlocked.UnlockToken), 200, "secret")
	file, err := models.GetFile(ctx, f.c.db, secret)
	if err != nil || file.PasswordHash == nil || !strings.HasPrefix(*file.PasswordHash, "$argon2id$") {
		t.Errorf("hash after the match: %v, %v", file.PasswordHash, err)
	}
	expect(t, "NFKC form after the replacement", unlock("password123"), 200, `"unlock_token"`)
}
