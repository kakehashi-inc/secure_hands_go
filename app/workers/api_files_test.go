package workers

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// fileView is the part of a file of the API that the tests check.
type fileView struct {
	ID                 int64   `json:"id"`
	Name               string  `json:"name"`
	OwnerKind          string  `json:"owner_kind"`
	ShareURL           *string `json:"share_url"`
	DirectURL          *string `json:"direct_url"`
	DownloadsRemaining *int64  `json:"downloads_remaining"`
	DownloadCount      int64   `json:"download_count"`
	HasPassword        bool    `json:"has_password"`
}

// token returns the link token of the share URL of f.
func (f fileView) token(t *testing.T) string {
	t.Helper()
	if f.ShareURL == nil {
		t.Fatalf("file %d has no share URL", f.ID)
	}
	_, token, ok := strings.Cut(*f.ShareURL, "/s/")
	if !ok {
		t.Fatalf("share URL %q", *f.ShareURL)
	}
	return token
}

// path returns the API path of f with the suffix.
func (f fileView) path(suffix string) string {
	return "/api/v1/files/" + strconv.FormatInt(f.ID, 10) + suffix
}

// uploadFile uploads content through POST /api/v1/files for the session s
// with the JSON options opts.
func (f *apiFixture) uploadFile(t *testing.T, s *apiSession, opts, content string) fileView {
	t.Helper()
	rec := f.do(t, http.MethodPost, "/api/v1/files", content, s, "Content-Type", "application/octet-stream",
		headerUploadOptions, base64.RawURLEncoding.EncodeToString([]byte(opts)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload %s: %d %s", opts, rec.Code, rec.Body)
	}
	var file fileView
	decode(t, rec, &file)
	return file
}

// localUpload uploads content as the CLI in local mode.
func (f *apiFixture) localUpload(t *testing.T, opts services.UploadOptions, content string) fileView {
	t.Helper()
	opts.ExpiresIn = services.Value[int64](3600)
	opts.UnlimitedDownloads = services.Value(true)
	file, err := f.c.files.UploadFile(context.Background(), services.LocalActor(), opts, int64(len(content)),
		services.ChunkBody{Body: strings.NewReader(content)})
	if err != nil {
		t.Fatal(err)
	}
	return fileView{ID: file.ID, Name: file.Name, OwnerKind: file.OwnerKind, ShareURL: file.ShareURL}
}

// public sends a request without a session from ip with the header pairs.
func (f *apiFixture) public(method, path, ip string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = ip + ":5000"
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return serve(f.h, req)
}

func TestFileUploadAndDownloadAPI(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)

	// The expiry and the download limit must be given.
	rec := f.do(t, http.MethodPost, "/api/v1/files", "data", s, "Content-Type", "application/octet-stream",
		headerUploadOptions, base64.RawURLEncoding.EncodeToString([]byte(`{"name":"a.txt"}`)))
	expect(t, "upload without limits", rec, 400, `"code":"validation_failed"`)

	file := f.uploadFile(t, s, `{"name":"a.txt","expires_in":3600,"downloads_remaining":5}`, "hello world")
	if file.OwnerKind != services.OwnerKindUser || file.DownloadsRemaining == nil || *file.DownloadsRemaining != 5 {
		t.Errorf("uploaded file = %+v", file)
	}
	token := file.token(t)
	expect(t, "list", f.do(t, http.MethodGet, "/api/v1/files", "", s), 200, `"name":"a.txt"`)
	rec = f.do(t, http.MethodGet, file.path(""), "", s)
	expect(t, "get", rec, 200, `"name":"a.txt"`)
	if rec.Header().Get("ETag") == "" {
		t.Error("get: no ETag")
	}

	// The owner's download does not count.
	rec = f.do(t, http.MethodGet, file.path("/content"), "", s)
	if rec.Code != 200 || rec.Body.String() != "hello world" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") ||
		rec.Header().Get("Content-Security-Policy") != cspFileAttachment {
		t.Errorf("content: %d %q %v", rec.Code, rec.Body, rec.Header())
	}

	// The direct link counts each whole download and each range from the
	// start; a later range with the resume permit does not count.
	rec = f.public(http.MethodGet, "/dl/"+token, "198.51.100.1")
	if rec.Code != 200 || rec.Body.String() != "hello world" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("direct download: %d %q", rec.Code, rec.Body)
	}
	rec = f.public(http.MethodGet, "/dl/"+token, "198.51.100.1", "Range", "bytes=0-4")
	resume := rec.Header().Get(headerResume)
	if rec.Code != 206 || rec.Body.String() != "hello" || rec.Header().Get("Content-Range") != "bytes 0-4/11" || resume == "" {
		t.Errorf("range: %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Range"))
	}
	rec = f.public(http.MethodGet, "/dl/"+token, "198.51.100.1", "Range", "bytes=5-", headerResume, resume)
	if rec.Code != 206 || rec.Body.String() != " world" || rec.Header().Get("Content-Range") != "bytes 5-10/11" {
		t.Errorf("resumed range: %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Range"))
	}
	rec = f.public(http.MethodGet, "/dl/"+token, "198.51.100.1", "Range", "bytes=20-30")
	if rec.Code != 416 || rec.Header().Get("Content-Range") != "bytes */11" {
		t.Errorf("range outside: %d %q", rec.Code, rec.Header().Get("Content-Range"))
	}
	if rec := f.public(http.MethodGet, "/dl/"+token, "198.51.100.1", "Service-Worker", "script"); rec.Code != 403 || rec.Body.Len() != 0 {
		t.Errorf("service worker: %d %q", rec.Code, rec.Body)
	}
	expect(t, "unknown token", f.public(http.MethodGet, "/dl/"+strings.Repeat("a", 26), "198.51.100.1"), 404, `"code":"not_found"`)
	rec = f.public(http.MethodGet, "/dl/"+strings.Repeat("a", 26), "198.51.100.1", "Accept", "text/html")
	if rec.Code != 303 || rec.Header().Get("Location") != "/s/"+strings.Repeat("a", 26) {
		t.Errorf("browser on an unknown token: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := f.public(http.MethodGet, "/s/"+token, "198.51.100.1"); rec.Code != 200 {
		t.Errorf("share page: %d", rec.Code)
	}
	if rec := f.public(http.MethodGet, "/s/"+strings.Repeat("b", 26), "198.51.100.1"); rec.Code != 404 {
		t.Errorf("share page of an unknown token: %d", rec.Code)
	}
	rec = f.do(t, http.MethodGet, file.path(""), "", s)
	var after fileView
	decode(t, rec, &after)
	if after.DownloadCount != 2 || after.DownloadsRemaining == nil || *after.DownloadsRemaining != 3 {
		t.Errorf("after the downloads: %+v", after)
	}

	// A password locks the link until it is unlocked.
	expect(t, "set password", f.do(t, http.MethodPatch, file.path(""), `{"password":"blue harbor lantern 42"}`, s), 200, `"has_password":true`)
	expect(t, "locked", f.public(http.MethodGet, "/dl/"+token, "198.51.100.2"), 401, `"code":"password_required"`)
	unlock := func(password string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/public/shares/"+token+"/unlock",
			strings.NewReader(`{"password":"`+password+`"}`))
		req.RemoteAddr = "198.51.100.2:5000"
		req.Header.Set("Content-Type", "application/json")
		return serve(f.h, req)
	}
	expect(t, "wrong password", unlock("wrong password here"), 401, `"code":"password_incorrect"`)
	rec = unlock("blue harbor lantern 42")
	var unlocked services.ShareUnlocked
	decode(t, rec, &unlocked)
	if rec.Code != 200 || unlocked.UnlockToken == "" || len(rec.Result().Cookies()) != 1 ||
		!rec.Result().Cookies()[0].HttpOnly || rec.Result().Cookies()[0].Path != "/" {
		t.Fatalf("unlock: %d %s %v", rec.Code, rec.Body, rec.Result().Cookies())
	}
	if rec := f.public(http.MethodGet, "/dl/"+token, "198.51.100.2", headerUnlock, unlocked.UnlockToken); rec.Code != 200 {
		t.Errorf("unlocked download: %d %s", rec.Code, rec.Body)
	}
	expect(t, "locked share", f.public(http.MethodGet, "/api/v1/public/shares/"+token, "198.51.100.2"),
		200, `{"password_required":true}`)
	cookie := rec.Result().Cookies()[0]
	rec = f.public(http.MethodGet, "/api/v1/public/shares/"+token, "198.51.100.2",
		"Cookie", (&http.Cookie{Name: cookie.Name, Value: cookie.Value}).String())
	expect(t, "share unlocked by the cookie", rec, 200, `"password_required":false,"name":"a.txt"`)
	forged := []byte(unlocked.UnlockToken)
	forged[len(forged)-2] ^= 1
	expect(t, "forged unlock token", f.public(http.MethodGet, "/dl/"+token, "198.51.100.2", headerUnlock, string(forged)),
		401, `"code":"password_required"`)

	// Deletion, restoration and the end of the link.
	expect(t, "delete", f.do(t, http.MethodDelete, file.path(""), "", s), 204, "")
	expect(t, "deleted", f.do(t, http.MethodGet, file.path(""), "", s), 404, `"code":"not_found"`)
	expect(t, "link of a deleted file", f.public(http.MethodGet, "/dl/"+token, "198.51.100.3"), 404, `"code":"not_found"`)
	expect(t, "restore", f.do(t, http.MethodPost, file.path("/restore"), "", s), 200, `"name":"a.txt"`)
	expect(t, "regenerate links", f.do(t, http.MethodPost, file.path("/regenerate-links"), `{}`, s), 200, `"share_url"`)
	expect(t, "old link", f.public(http.MethodGet, "/dl/"+token, "198.51.100.3"), 404, `"code":"not_found"`)
}

func TestChunkedUploadAPI(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	content := strings.Repeat("0123456789", 100)
	rec := f.do(t, http.MethodPost, "/api/v1/uploads",
		`{"name":"b.bin","size":`+strconv.Itoa(len(content))+`,"expires_in":3600,"unlimited_downloads":true}`, s)
	var created services.UploadCreated
	decode(t, rec, &created)
	if rec.Code != 201 || created.ChunkCount != 1 || created.ChunkSize%(1<<20) != 0 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	chunk := "/api/v1/uploads/" + created.ID + "/chunks/0"
	put := func(body, digest string) *httptest.ResponseRecorder {
		headers := []string{"Content-Type", "application/octet-stream"}
		if digest != "" {
			headers = append(headers, headerDigest, digest)
		}
		return f.do(t, http.MethodPut, chunk, body, s, headers...)
	}
	sum := sha256.Sum256([]byte(content))
	digest := "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":"
	expect(t, "short chunk", put(content[:10], ""), 400, `"code":"validation_failed"`)
	expect(t, "digest mismatch", put(strings.Repeat("x", len(content)), digest), 400, "digest_mismatch")
	expect(t, "chunk", put(content, digest), 204, "")
	expect(t, "same chunk again", put(content, digest), 204, "")
	expect(t, "other chunk", put(strings.Repeat("y", len(content)), ""), 409, `"reason":"chunk_conflict"`)
	expect(t, "session", f.do(t, http.MethodGet, "/api/v1/uploads/"+created.ID, "", s), 200, `"status":"open"`)

	complete := "/api/v1/uploads/" + created.ID + "/complete"
	rec = f.do(t, http.MethodPost, complete, "", s)
	var file fileView
	decode(t, rec, &file)
	if rec.Code != 201 || file.Name != "b.bin" {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(t, http.MethodPost, complete, "", s)
	var again fileView
	decode(t, rec, &again)
	if rec.Code != 200 || again.ID != file.ID {
		t.Errorf("complete again: %d %s", rec.Code, rec.Body)
	}
	expect(t, "chunk after completion", put(content, digest), 409, `"code":"state_conflict"`)
	if rec := f.do(t, http.MethodGet, file.path("/content"), "", s); rec.Body.String() != content {
		t.Errorf("content of the chunked upload: %d", rec.Code)
	}

	// An aborted session is gone; an unknown one is not found; another
	// user does not see the session.
	rec = f.do(t, http.MethodPost, "/api/v1/uploads", `{"name":"c.bin","size":3,"expires_in":3600,"unlimited_downloads":true}`, s)
	var aborted services.UploadCreated
	decode(t, rec, &aborted)
	other := f.newSession(t, f.addUser(t, "other@example.test", models.RoleUser))
	expect(t, "abort by another user", f.do(t, http.MethodDelete, "/api/v1/uploads/"+aborted.ID, "", other), 404, `"code":"upload_not_found"`)
	expect(t, "abort", f.do(t, http.MethodDelete, "/api/v1/uploads/"+aborted.ID, "", s), 204, "")
	expect(t, "chunk after abort", f.do(t, http.MethodPut, "/api/v1/uploads/"+aborted.ID+"/chunks/0", "abc", s,
		"Content-Type", "application/octet-stream"), 410, `"code":"upload_expired"`)
	expect(t, "unknown session", f.do(t, http.MethodGet, "/api/v1/uploads/"+strings.Repeat("a", 26), "", s), 404, `"code":"upload_not_found"`)
}

// TestDownloadRace checks that 100 clients from 100 IPs downloading a file
// with one download left get exactly one 200 between them, the others
// not_found, and that one download is logged.
func TestDownloadRace(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	file := f.uploadFile(t, s, `{"name":"once.txt","expires_in":3600,"downloads_remaining":1}`, "only once")
	token := file.token(t)
	answers := make([]*httptest.ResponseRecorder, 100)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() {
			answers[i] = f.public(http.MethodGet, "/dl/"+token, "203.0.113."+strconv.Itoa(i+1))
		})
	}
	wg.Wait()
	ok := 0
	for i, rec := range answers {
		switch rec.Code {
		case http.StatusOK:
			ok++
			if rec.Body.String() != "only once" {
				t.Errorf("client %d: body %q", i, rec.Body)
			}
		case http.StatusNotFound:
			if !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
				t.Errorf("client %d: body %q", i, rec.Body)
			}
		default:
			t.Errorf("client %d: %d", i, rec.Code)
		}
	}
	if n := f.countRows(t, `SELECT count(*) FROM access_logs WHERE event = ? AND file_id = ?`, models.EventFileDownload, file.ID); n != 1 {
		t.Errorf("%d file.download rows, want 1", n)
	}
	if ok != 1 {
		t.Errorf("%d downloads succeeded, want 1", ok)
	}
	row, err := models.GetFile(context.Background(), f.c.db, file.ID)
	if err != nil || row.DownloadsRemaining == nil || *row.DownloadsRemaining != 0 || row.DownloadCount != 1 {
		t.Errorf("file after the race = %+v, %v", row, err)
	}
}

// fileTableRow is one row of the file permission table: an actor with
// permissions granted directly or through a group, whether it is a member
// of the owning group, whether it owns the personal file (and moved the
// shared file "moved" there), and whether it is an administrator.
type fileTableRow struct {
	name     string
	perms    []string
	viaGroup bool
	member   bool
	owner    bool
	admin    bool
}

// The kinds of files of the table.
const (
	tableOwn    = "own"
	tableGroup  = "group"
	tableShared = "shared"
	tableMoved  = "moved"
)

// rights returns what the row may do with the file of the table kind: see
// it, download it and change it.
func (r fileTableRow) rights(kind string) (visible, download, manage bool) {
	has := func(p string) bool { return slices.Contains(r.perms, p) }
	switch {
	case r.admin:
		return true, true, true
	case kind == tableOwn && r.owner, kind == tableGroup && r.member:
		return true, true, true
	case kind == tableShared, kind == tableMoved:
		view := has(models.PermissionSharedView)
		return view || (kind == tableMoved && r.owner), view, has(models.PermissionSharedManage)
	}
	return has(models.PermissionOthersView), has(models.PermissionOthersView), has(models.PermissionOthersManage)
}

// TestFilePermissionTable checks, for each owner kind of a sent file (the
// user, its group, a group it is not in, another user, the shared area and
// the shared file it moved there) and each kind of actor, with a session
// and with an API key that has every scope, that a file the actor may not
// see is not found in the list and by id, that a visible file without the
// right to download or change it is forbidden, and that the allowed
// operations (get, content, edit, duplicate, hotlink, replace, delete and
// restore) succeed.
func TestFilePermissionTable(t *testing.T) {
	f := newAPIFixture(t)
	ctx := context.Background()
	local := services.LocalActor()
	member := f.addUser(t, "member@example.test", models.RoleUser)
	group, err := f.c.groups.CreateGroup(ctx, local, services.GroupCreate{
		Name:          services.Value("Owners"),
		MemberUserIDs: services.Value([]int64{member.ID}),
	})
	if err != nil {
		t.Fatal(err)
	}
	owned := f.uploadFile(t, f.newSession(t, f.user), `{"name":"user.txt","expires_in":3600,"unlimited_downloads":true}`, "user")
	moved := f.localUpload(t, services.UploadOptions{Name: services.Value("moved.txt"), Shared: services.Value(true)}, "moved")
	if _, err := f.c.db.Exec(`UPDATE files SET shared_by_user_id = ? WHERE id = ?`, f.user.ID, moved.ID); err != nil {
		t.Fatal(err)
	}
	files := map[string]fileView{
		tableOwn:    owned,
		tableGroup:  f.localUpload(t, services.UploadOptions{Name: services.Value("group.txt"), OwnerGroupID: services.Value(group.ID)}, "group"),
		tableShared: f.localUpload(t, services.UploadOptions{Name: services.Value("shared.txt"), Shared: services.Value(true)}, "shared"),
		tableMoved:  moved,
	}
	var rows []fileTableRow
	for _, perms := range [][]string{
		nil,
		{models.PermissionOthersView},
		{models.PermissionOthersView, models.PermissionOthersManage},
		{models.PermissionSharedView},
		{models.PermissionSharedView, models.PermissionSharedManage},
	} {
		name := strings.Join(perms, "+")
		if name == "" {
			name = "no permission"
		}
		rows = append(rows, fileTableRow{name: name + " directly", perms: perms},
			fileTableRow{name: name + " through a group", perms: perms, viaGroup: true})
	}
	rows = append(rows,
		fileTableRow{name: "owner", owner: true},
		fileTableRow{name: "group member", member: true},
		fileTableRow{name: "admin", admin: true},
	)
	for n, row := range rows {
		var user models.User
		switch {
		case row.owner:
			user = f.user
		case row.member:
			user = member
		case row.admin:
			user = f.admin
		default:
			user = f.addUser(t, fmt.Sprintf("table%d@example.test", n), models.RoleUser)
		}
		switch {
		case len(row.perms) > 0 && row.viaGroup:
			if _, err := f.c.groups.CreateGroup(ctx, local, services.GroupCreate{
				Name: services.Value(fmt.Sprintf("Grant %d", n)), Permissions: services.Value(row.perms),
				MemberUserIDs: services.Value([]int64{user.ID}),
			}); err != nil {
				t.Fatal(err)
			}
		case len(row.perms) > 0:
			if _, err := f.c.users.SetPermissions(ctx, local, user.ID, services.PermissionsInput{Permissions: services.Value(row.perms)}); err != nil {
				t.Fatal(err)
			}
		}
		source := f.uploadFile(t, f.newSession(t, user), `{"name":"source.txt","expires_in":3600,"unlimited_downloads":true}`, "source")
		for _, auth := range []string{"session", "key"} {
			c := caller{f: f}
			if auth == "session" {
				c.session = f.newSession(t, user)
			} else {
				c.key = f.addKey(t, user, models.AllScopes...)
			}
			var list struct {
				Items []fileView `json:"items"`
			}
			decode(t, c.do(t, http.MethodGet, "/api/v1/files?limit=200", "", reauthNone), &list)
			for kind, file := range files {
				name := row.name + " by " + auth + " on the " + kind + " file"
				visible, download, manage := row.rights(kind)
				listed := slices.ContainsFunc(list.Items, func(v fileView) bool { return v.ID == file.ID })
				if listed != visible {
					t.Errorf("%s: listed %v, want %v", name, listed, visible)
				}
				status := func(allowed bool, ok int) int {
					switch {
					case allowed:
						return ok
					case visible:
						return 403
					}
					return 404
				}
				expect(t, name+": get", c.do(t, http.MethodGet, file.path(""), "", reauthNone), status(visible, 200), "")
				expect(t, name+": content", c.do(t, http.MethodGet, file.path("/content"), "", reauthNone), status(download, 200), "")
				expect(t, name+": edit", c.do(t, http.MethodPatch, file.path(""), `{"name":"`+kind+`.txt"}`, reauthNone), status(manage, 200), "")
				expect(t, name+": duplicate", c.do(t, http.MethodPost, file.path("/duplicate"), `{}`, reauthNone), status(manage, 201), "")
				// The files are texts: an actor who may change the file
				// reaches the check of the format.
				hotlinkWant := ""
				if manage {
					hotlinkWant = `"cause":"not_media"`
				}
				expect(t, name+": hotlink", c.do(t, http.MethodPost, file.path("/hotlink"), "", reauthNone), status(manage, 409), hotlinkWant)
				expect(t, name+": hotlink delete", c.do(t, http.MethodDelete, file.path("/hotlink"), "", reauthNone), status(manage, 204), "")
				expect(t, name+": replace", c.do(t, http.MethodPost, file.path("/replace"),
					fmt.Sprintf(`{"source_file_id":%d,"name":"%s.txt"}`, source.ID, kind), reauthNone), status(manage, 200), "")
				expect(t, name+": delete", c.do(t, http.MethodDelete, file.path(""), "", reauthNone), status(manage, 204), "")
				if manage {
					expect(t, name+": restore", c.do(t, http.MethodPost, file.path("/restore"), "", reauthNone), 200, "")
				}
			}
		}
	}

	// An API key needs the scope of the route.
	for _, op := range []tableOp{
		{method: http.MethodGet, path: owned.path("")},
		{method: http.MethodGet, path: owned.path("/content")},
		{method: http.MethodPatch, path: owned.path(""), body: `{"name":"x.txt"}`},
		{method: http.MethodDelete, path: owned.path("")},
	} {
		scopes := routeScopes(t, f.c, op.method, op.path)
		lacking := slices.DeleteFunc(slices.Clone(models.AllScopes), func(s string) bool { return slices.Contains(scopes, s) })
		c := caller{f: f, key: f.addKey(t, f.user, lacking...)}
		expect(t, "key without "+strings.Join(scopes, ",")+": "+op.method+" "+op.path,
			c.do(t, op.method, op.path, op.body, reauthNone), 403, `"code":"insufficient_scope"`)
	}
}

// TestAccessLog checks the lines of the access log under a base path: the
// registered pattern of the matched route, null for requests that matched
// none, the event and the file of a download, and that no path, ID, query
// or token of a request is written.
func TestAccessLog(t *testing.T) {
	f := newAPIFixtureAt(t, "https://files.example.org/share")
	f.c.logFiles = modules.OpenLogFiles(f.c.dataDir, slog.Default().Handler(), modules.LogAccess)
	t.Cleanup(f.c.logFiles.Close)
	s := f.newSession(t, f.user)
	rec := f.do(t, http.MethodPost, "/share/api/v1/files", "logged", s, "Content-Type", "application/octet-stream",
		headerUploadOptions, base64.RawURLEncoding.EncodeToString([]byte(`{"name":"l.txt","expires_in":3600,"unlimited_downloads":true}`)))
	var file fileView
	decode(t, rec, &file)
	token := file.token(t)

	requests := []struct {
		method, path string
		status       int
		route        any
	}{
		{http.MethodGet, "/share/api/v1/files/987654?q=zzsecret", 404, "GET /api/v1/files/{id}"},
		{http.MethodGet, "/share/files?q=zzsecret", 200, "GET /"},
		{http.MethodGet, "/share/api/v1/nothing", 404, nil},
		{http.MethodDelete, "/share/api/v1/system/info", 405, nil},
		{http.MethodPost, "/share/files", 405, nil},
		{http.MethodGet, "/elsewhere", 404, nil},
		{http.MethodGet, "/share/dl/" + token, 200, "GET /dl/{token}"},
	}
	for _, r := range requests {
		if rec := f.do(t, r.method, r.path, "", s); rec.Code != r.status {
			t.Errorf("%s %s: %d", r.method, r.path, rec.Code)
		}
	}

	matches, _ := filepath.Glob(filepath.Join(f.c.dataDir, modules.LogsDirName, "access", "access-*.jsonl"))
	if len(matches) != 1 {
		t.Fatalf("access files %v", matches)
	}
	raw, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"987654", "zzsecret", token, "/share/"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the access log holds %q", secret)
		}
	}
	var lines []map[string]any
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	for sc.Scan() {
		var line map[string]any
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		lines = append(lines, line)
	}
	if len(lines) != len(requests)+1 {
		t.Fatalf("%d lines, want %d", len(lines), len(requests)+1)
	}
	if lines[0]["route"] != "POST /api/v1/files" || lines[0]["status"] != float64(201) || lines[0]["ip"] != "192.0.2.10" {
		t.Errorf("upload line %v", lines[0])
	}
	for i, r := range requests {
		line := lines[i+1]
		if line["route"] != r.route || line["method"] != r.method || line["status"] != float64(r.status) {
			t.Errorf("%s %s: line %v", r.method, r.path, line)
		}
		for _, key := range []string{"time", "ip", "bytes", "duration_ms", "user_agent", "event", "file_id", "file_request_id"} {
			if _, ok := line[key]; !ok {
				t.Errorf("%s %s: no %s in %v", r.method, r.path, key, line)
			}
		}
	}
	last := lines[len(lines)-1]
	if last["event"] != models.EventFileDownload || last["file_id"] != float64(file.ID) || last["bytes"] != float64(len("logged")) {
		t.Errorf("download line %v", last)
	}
}
