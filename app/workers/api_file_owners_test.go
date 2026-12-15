package workers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/services"
)

// ownerFixture holds the users, groups and permissions of the owner-change
// tests: alice is in G, bob in G and H, carol has shared.manage, dave
// shared.manage and others.view, erin shared.manage, others.view and
// others.manage.
type ownerFixture struct {
	*apiFixture
	alice, bob, carol, dave, erin models.User
	g, h                          int64
}

func newOwnerFixture(t *testing.T) *ownerFixture {
	t.Helper()
	f := newAPIFixture(t)
	o := &ownerFixture{apiFixture: f, alice: f.user}
	o.bob = f.addUser(t, "bob@example.test", models.RoleUser)
	o.carol = f.addUser(t, "carol@example.test", models.RoleUser)
	o.dave = f.addUser(t, "dave@example.test", models.RoleUser)
	o.erin = f.addUser(t, "erin@example.test", models.RoleUser)
	ctx := context.Background()
	local := services.LocalActor()
	for _, g := range []struct {
		name    string
		members []int64
		to      *int64
	}{{"G", []int64{o.alice.ID, o.bob.ID}, &o.g}, {"H", []int64{o.bob.ID}, &o.h}} {
		group, err := f.c.groups.CreateGroup(ctx, local, services.GroupCreate{
			Name: services.Value(g.name), MemberUserIDs: services.Value(g.members),
		})
		if err != nil {
			t.Fatal(err)
		}
		*g.to = group.ID
	}
	for user, perms := range map[int64][]string{
		o.carol.ID: {models.PermissionSharedView, models.PermissionSharedManage},
		o.dave.ID:  {models.PermissionSharedView, models.PermissionSharedManage, models.PermissionOthersView},
		o.erin.ID: {models.PermissionSharedView, models.PermissionSharedManage, models.PermissionOthersView,
			models.PermissionOthersManage},
	} {
		o.setPermissions(t, user, perms...)
	}
	return o
}

// setPermissions replaces the direct permissions of the user.
func (o *ownerFixture) setPermissions(t *testing.T, user int64, perms ...string) {
	t.Helper()
	if _, err := o.c.users.SetPermissions(context.Background(), services.LocalActor(), user,
		services.PermissionsInput{Permissions: services.Value(perms)}); err != nil {
		t.Fatal(err)
	}
}

// fileOf uploads a file of the user with a session of the user, or of the
// group when group is not 0.
func (o *ownerFixture) fileOf(t *testing.T, user models.User, group int64) fileView {
	t.Helper()
	opts := `{"name":"f.txt","expires_in":3600,"unlimited_downloads":true}`
	if group != 0 {
		opts = fmt.Sprintf(`{"name":"f.txt","expires_in":3600,"unlimited_downloads":true,"owner_group_id":%d}`, group)
	}
	return o.uploadFile(t, o.newSession(t, user), opts, "content")
}

// sharedFile adds a shared file without a recorded mover.
func (o *ownerFixture) sharedFile(t *testing.T) fileView {
	t.Helper()
	return o.localUpload(t, services.UploadOptions{Name: services.Value("s.txt"), Shared: services.Value(true)}, "shared")
}

// transfer sends POST /files/{id}/transfer with body as user.
func (o *ownerFixture) transfer(t *testing.T, user models.User, file fileView, body string) *httptest.ResponseRecorder {
	t.Helper()
	return o.do(t, http.MethodPost, file.path("/transfer"), body, o.newSession(t, user))
}

func TestFileTransferRules(t *testing.T) {
	o := newOwnerFixture(t)
	userBody := func(u models.User) string { return `{"owner_user_id":` + strconv.FormatInt(u.ID, 10) + `}` }
	groupBody := func(id int64) string { return `{"owner_group_id":` + strconv.FormatInt(id, 10) + `}` }

	// The own file to a group of the user, not to a group the user is not
	// in, and not to another user.
	expect(t, "own to own group", o.transfer(t, o.alice, o.fileOf(t, o.alice, 0), groupBody(o.g)), 200, `"owner_kind":"group"`)
	expect(t, "own to another group", o.transfer(t, o.alice, o.fileOf(t, o.alice, 0), groupBody(o.h)), 403, `"reason":"not_group_member"`)
	expect(t, "own to another user", o.transfer(t, o.alice, o.fileOf(t, o.alice, 0), userBody(o.bob)), 403, `"code":"forbidden"`)

	// A file of a group to another group of both, not by a member of the
	// first only, and never to a user.
	expect(t, "group to group of both", o.transfer(t, o.bob, o.fileOf(t, o.bob, o.g), groupBody(o.h)), 200, `"owner_kind":"group"`)
	expect(t, "group to a group of the other", o.transfer(t, o.alice, o.fileOf(t, o.bob, o.g), groupBody(o.h)), 403,
		`"reason":"not_group_member"`)
	expect(t, "group to self", o.transfer(t, o.alice, o.fileOf(t, o.alice, o.g), userBody(o.alice)), 403, `"code":"forbidden"`)

	// others.manage changes the file of another user but does not take it.
	expect(t, "other's file to self", o.transfer(t, o.erin, o.fileOf(t, o.alice, 0), userBody(o.erin)), 403, `"code":"forbidden"`)

	// The user who moved a file to the shared area takes it back, also
	// after losing shared.view and shared.manage.
	moved := o.fileOf(t, o.carol, 0)
	expect(t, "move to shared", o.do(t, http.MethodPost, moved.path("/move-to-shared"), "", o.newSession(t, o.carol)), 200,
		fmt.Sprintf(`"shared_by_user":{"id":%d`, o.carol.ID))
	o.setPermissions(t, o.carol.ID)
	expect(t, "the mover sees it", o.do(t, http.MethodGet, moved.path(""), "", o.newSession(t, o.carol)), 200, `"owner_kind":"shared"`)
	expect(t, "the mover changes it", o.do(t, http.MethodPatch, moved.path(""), `{"name":"x.txt"}`, o.newSession(t, o.carol)), 403,
		`"code":"forbidden"`)
	expect(t, "another user takes it", o.transfer(t, o.erin, moved, userBody(o.erin)), 403, `"code":"forbidden"`)
	expect(t, "the mover takes it back", o.transfer(t, o.carol, moved, `{"owner_email":"carol@example.test"}`), 200,
		`"owner_kind":"user"`)

	// A shared file without a recorded mover moves only by an admin.
	unrecorded := o.sharedFile(t)
	expect(t, "unrecorded shared to self", o.transfer(t, o.erin, unrecorded, userBody(o.erin)), 403, `"code":"forbidden"`)
	expect(t, "unrecorded shared to a group", o.transfer(t, o.alice, unrecorded, groupBody(o.g)), 404, `"code":"not_found"`)
	expect(t, "admin moves unrecorded shared", o.transfer(t, o.admin, unrecorded, userBody(o.alice)), 200, `"owner_kind":"user"`)

	// An admin moves any file to any user or group.
	expect(t, "admin to a user", o.transfer(t, o.admin, o.fileOf(t, o.alice, 0), userBody(o.bob)), 200,
		fmt.Sprintf(`"owner_user":{"id":%d`, o.bob.ID))
	expect(t, "admin to a group", o.transfer(t, o.admin, o.fileOf(t, o.alice, o.g), groupBody(o.h)), 200, `"owner_kind":"group"`)

	// Exactly one target, and the members that conflict are named.
	file := o.fileOf(t, o.alice, 0)
	rec := o.transfer(t, o.alice, file, fmt.Sprintf(`{"owner_user_id":%d,"owner_group_id":%d}`, o.alice.ID, o.g))
	expect(t, "two targets", rec, 400, `"field":"owner_group_id","rule":"not_allowed"`)
	if strings.Contains(rec.Body.String(), "owner_email") {
		t.Errorf("two targets named owner_email: %s", rec.Body)
	}
	expect(t, "user and address", o.transfer(t, o.alice, file, fmt.Sprintf(`{"owner_user_id":%d,"owner_email":"a@b.test"}`, o.alice.ID)),
		400, `"field":"owner_email","rule":"not_allowed"`)
	expect(t, "no target", o.transfer(t, o.alice, file, `{}`), 400, `"field":"owner_user_id","rule":"required"`)
}

func TestMoveToSharedRules(t *testing.T) {
	o := newOwnerFixture(t)
	move := func(user models.User, file fileView) *httptest.ResponseRecorder {
		return o.do(t, http.MethodPost, file.path("/move-to-shared"), "", o.newSession(t, user))
	}
	expect(t, "own file without shared.manage", move(o.alice, o.fileOf(t, o.alice, 0)), 403, `"code":"forbidden"`)
	expect(t, "group file without shared.manage", move(o.alice, o.fileOf(t, o.alice, o.g)), 403, `"code":"forbidden"`)
	expect(t, "own file with shared.manage", move(o.carol, o.fileOf(t, o.carol, 0)), 200, `"owner_kind":"shared"`)
	expect(t, "other's file with shared.manage and others.view", move(o.dave, o.fileOf(t, o.alice, 0)), 403, `"code":"forbidden"`)
	expect(t, "other's file with others.manage too", move(o.erin, o.fileOf(t, o.alice, 0)), 200,
		fmt.Sprintf(`"shared_by_user":{"id":%d`, o.erin.ID))
	expect(t, "admin", move(o.admin, o.fileOf(t, o.alice, o.g)), 200, `"owner_kind":"shared"`)
}

func TestBulkAndArchiveLimits(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	ids := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = strconv.Itoa(900000 + i)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	rec := f.do(t, http.MethodPost, "/api/v1/files/bulk", `{"action":"delete","file_ids":`+ids(services.MaxBulkFiles)+`}`, s)
	var out struct {
		Results []struct {
			OK    bool `json:"ok"`
			Error *struct {
				Code string `json:"code"`
			} `json:"error"`
		} `json:"results"`
	}
	decode(t, rec, &out)
	if rec.Code != 200 || len(out.Results) != services.MaxBulkFiles || out.Results[0].Error == nil ||
		out.Results[0].Error.Code != services.CodeNotFound {
		t.Errorf("bulk of %d: %d, %d results", services.MaxBulkFiles, rec.Code, len(out.Results))
	}
	expect(t, "bulk of one more", f.do(t, http.MethodPost, "/api/v1/files/bulk",
		`{"action":"delete","file_ids":`+ids(services.MaxBulkFiles+1)+`}`, s), 400, `"rule":"too_long"`)
	expect(t, "archive of one more", f.do(t, http.MethodPost, "/api/v1/files/archive",
		`{"file_ids":`+ids(services.MaxBulkFiles+1)+`}`, s), 400, `"rule":"too_long"`)
}

// TestViewerDownloads checks that a user who only sees a shared file gets
// its content and a ZIP archive of it without consuming a download, and
// cannot copy it.
func TestViewerDownloads(t *testing.T) {
	o := newOwnerFixture(t)
	viewer := o.addUser(t, "viewer@example.test", models.RoleUser)
	o.setPermissions(t, viewer.ID, models.PermissionSharedView)
	created, err := o.c.files.UploadFile(context.Background(), services.LocalActor(), services.UploadOptions{
		FileLimits: services.FileLimits{ExpiresIn: services.Value[int64](3600), DownloadsRemaining: services.Value[int64](5)},
		Name:       services.Value("view.txt"), Shared: services.Value(true),
	}, 4, services.ChunkBody{Body: strings.NewReader("view")})
	if err != nil {
		t.Fatal(err)
	}
	file := fileView{ID: created.ID}
	s := o.newSession(t, viewer)
	if rec := o.do(t, http.MethodGet, file.path("/content"), "", s); rec.Code != 200 || rec.Body.String() != "view" {
		t.Errorf("content: %d %q", rec.Code, rec.Body)
	}
	var ticket services.ArchiveTicket
	decode(t, o.do(t, http.MethodPost, "/api/v1/files/archive", fmt.Sprintf(`{"file_ids":[%d]}`, file.ID), s), &ticket)
	if rec := o.do(t, http.MethodGet, "/api/v1/files/archive/"+ticket.Ticket+"/content", "", s); rec.Code != 200 ||
		rec.Header().Get("Content-Type") != "application/zip" {
		t.Errorf("archive: %d %v", rec.Code, rec.Header())
	}
	expect(t, "duplicate by a viewer", o.do(t, http.MethodPost, file.path("/duplicate"), `{}`, s), 403, `"code":"forbidden"`)
	row, err := models.GetFile(context.Background(), o.c.db, file.ID)
	if err != nil || row.DownloadCount != 0 || row.DownloadsRemaining == nil || *row.DownloadsRemaining != 5 || row.LastDownloadedAt != nil {
		t.Errorf("file after the viewer's downloads = %+v, %v", row, err)
	}
}

// TestFileListByEmail checks the owner and uploader addresses of GET
// /files: an address of no active user is not_found, and a user who may
// not look users up may use only the own address.
func TestFileListByEmail(t *testing.T) {
	o := newOwnerFixture(t)
	gone := o.addUser(t, "gone@example.test", models.RoleUser)
	if _, err := o.c.db.Exec(`UPDATE users SET deleted_at = unixepoch() WHERE id = ?`, gone.ID); err != nil {
		t.Fatal(err)
	}
	loner := o.addUser(t, "loner@example.test", models.RoleUser)
	admin := o.newSession(t, o.admin)
	for _, q := range []string{
		"owner_email=nobody@example.test", "uploaded_by_email=nobody@example.test",
		"owner_email=gone@example.test", "owner_email=not-an-address",
	} {
		expect(t, "admin: "+q, o.do(t, http.MethodGet, "/api/v1/files?"+q, "", admin), 404, `"code":"not_found"`)
	}
	expect(t, "admin: a known address", o.do(t, http.MethodGet, "/api/v1/files?owner_email=bob@example.test", "", admin), 200, `"items"`)
	expect(t, "member: unknown address", o.do(t, http.MethodGet, "/api/v1/files?owner_email=nobody@example.test", "",
		o.newSession(t, o.alice)), 404, `"code":"not_found"`)
	lonerSession := o.newSession(t, loner)
	expect(t, "without lookup: another address", o.do(t, http.MethodGet, "/api/v1/files?owner_email=bob@example.test", "", lonerSession),
		403, `"code":"forbidden"`)
	expect(t, "without lookup: unknown address", o.do(t, http.MethodGet, "/api/v1/files?uploaded_by_email=nobody@example.test", "",
		lonerSession), 403, `"code":"forbidden"`)
	expect(t, "without lookup: own address", o.do(t, http.MethodGet, "/api/v1/files?owner_email=loner@example.test", "", lonerSession),
		200, `"items"`)
}
