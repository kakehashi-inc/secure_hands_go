package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"secure_hands/app/models"
)

// requestFixture is a files fixture with groups.
type requestFixture struct {
	*filesFixture
	groups *Groups
}

func newRequestFixture(t *testing.T) *requestFixture {
	t.Helper()
	f := newFilesFixture(t)
	return &requestFixture{filesFixture: f, groups: NewGroups(f.users)}
}

// addCreator adds a user who may create links (requests.create).
func (f *requestFixture) addCreator(t *testing.T, email string) models.User {
	t.Helper()
	u := f.addUser(t, email, models.RoleUser)
	f.newGroup(t, "Creators "+strings.Split(email, "@")[0], []string{models.PermissionRequestsCreate}, u.ID)
	return u
}

// newGroup creates a group by the CLI in local mode.
func (f *requestFixture) newGroup(t *testing.T, name string, perms []string, members ...int64) GroupDetail {
	t.Helper()
	g, err := f.groups.CreateGroup(context.Background(), LocalActor(), GroupCreate{
		Name: set(name), Permissions: set(perms), MemberUserIDs: set(members),
	})
	if err != nil {
		t.Fatalf("CreateGroup(%s) = %v", name, err)
	}
	return g
}

// createLink creates a link of actor from in, with a title when in has
// none.
func (f *requestFixture) createLink(t *testing.T, actor *Actor, in FileRequestCreate) FileRequest {
	t.Helper()
	if !in.Title.Present() {
		in.Title = set("Documents")
	}
	out, err := f.files.CreateFileRequest(context.Background(), actor, in)
	if err != nil {
		t.Fatalf("CreateFileRequest = %v", err)
	}
	return out
}

// visitor returns a public request of the link out from an anonymous
// client with the acceptance and uploader tokens.
func visitor(out FileRequest, acceptance, uploader string) PublicRequest {
	return PublicRequest{
		Token: path.Base(out.URL), IP: netip.MustParseAddr("192.0.2.10"), UserAgent: "test",
		Acceptance: acceptance, Uploader: uploader, Outcome: &PublicOutcome{},
	}
}

// send uploads content named name through the link of req and returns the
// file and the uploader token.
func (f *requestFixture) send(t *testing.T, req PublicRequest, name, content string) (MyFile, string) {
	t.Helper()
	ctx := context.Background()
	created, uploader, err := f.files.CreatePublicUpload(ctx, req, PublicUploadCreate{
		Name: set(name), Size: set(int64(len(content))), Comment: set("from\r\nme\u202e"),
	})
	if err != nil {
		t.Fatalf("CreatePublicUpload = %v", err)
	}
	if err := f.files.PutPublicChunk(ctx, req, created.ID, created.UploadToken, 0,
		ChunkBody{Body: strings.NewReader(content), ContentLength: int64(len(content))}); err != nil {
		t.Fatalf("PutPublicChunk = %v", err)
	}
	file, ok, err := f.files.CompletePublicUpload(ctx, req, created.ID, created.UploadToken)
	if err != nil || !ok {
		t.Fatalf("CompletePublicUpload = %v %v", ok, err)
	}
	return file, uploader
}

// TestFileRequestPermissions checks what the owner, the members (direct and
// through a group), others.view, others.manage and a stranger may do with
// a link and its received files.
func TestFileRequestPermissions(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	owner := f.addCreator(t, "owner@example.test")
	direct := f.addUser(t, "direct@example.test", models.RoleUser)
	grouped := f.addUser(t, "grouped@example.test", models.RoleUser)
	viewer := f.addUser(t, "viewer@example.test", models.RoleUser)
	manager := f.addUser(t, "manager@example.test", models.RoleUser)
	stranger := f.addUser(t, "stranger@example.test", models.RoleUser)
	g := f.newGroup(t, "Reviewers", []string{}, grouped.ID)
	f.newGroup(t, "Viewers", []string{models.PermissionOthersView}, viewer.ID)
	f.newGroup(t, "Managers", []string{models.PermissionOthersManage}, manager.ID)
	link := f.createLink(t, f.session(t, owner), FileRequestCreate{
		MemberUserIDs: set([]int64{direct.ID}), MemberGroupIDs: set([]int64{g.ID}),
	})
	sent, _ := f.send(t, visitor(link, "", ""), "report.txt", "hello")

	type outcome struct{ get, files, file, edit, regenerate, members string }
	const ok, notFound, forbidden = "", CodeNotFound, CodeForbidden
	cases := []struct {
		name string
		user models.User
		want outcome
	}{
		{"owner", owner, outcome{ok, ok, ok, ok, ok, ok}},
		{"direct member", direct, outcome{ok, ok, ok, ok, forbidden, forbidden}},
		{"group member", grouped, outcome{ok, ok, ok, ok, forbidden, forbidden}},
		{"others.view", viewer, outcome{ok, forbidden, forbidden, forbidden, forbidden, forbidden}},
		{"others.manage", manager, outcome{ok, forbidden, forbidden, ok, ok, forbidden}},
		{"stranger", stranger, outcome{notFound, notFound, notFound, notFound, notFound, notFound}},
		{"admin", f.admin, outcome{ok, ok, ok, ok, ok, ok}},
	}
	for _, tc := range cases {
		a := f.session(t, tc.user)
		_, err := f.files.GetFileRequest(ctx, a, link.ID)
		got := outcome{get: errCode(err)}
		_, err = f.files.ListFileRequestFiles(ctx, a, link.ID, url.Values{})
		got.files = errCode(err)
		_, err = f.files.GetFile(ctx, a, sent.ID)
		got.file = errCode(err)
		_, err = f.files.UpdateFileRequest(ctx, a, link.ID, FileRequestUpdate{Note: set(tc.name)}, "")
		got.edit = errCode(err)
		_, err = f.files.RegenerateFileRequestLink(ctx, a, link.ID)
		got.regenerate = errCode(err)
		err = f.files.PutFileRequestMember(ctx, a, link.ID, stranger.ID)
		if err == nil {
			err = f.files.RemoveFileRequestMember(ctx, a, link.ID, stranger.ID)
		}
		got.members = errCode(err)
		if got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}

	// The members find the file in the received list and a stranger does
	// not; others.view sees the row of the link, not its received files.
	page, err := f.files.ListReceivedFiles(ctx, f.session(t, grouped), url.Values{})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != sent.ID {
		t.Errorf("received list of a group member = %+v %v", page, err)
	}
	page, err = f.files.ListReceivedFiles(ctx, f.session(t, stranger), url.Values{})
	if err != nil || len(page.Items) != 0 {
		t.Errorf("received list of a stranger = %+v %v", page, err)
	}
	if _, err := f.files.ListReceivedFiles(ctx, f.session(t, viewer), url.Values{"file_request_id": {"1"}}); errCode(err) != forbidden {
		t.Errorf("received list of one link for others.view = %v", err)
	}
	if _, err := f.files.CreateFileRequestArchive(ctx, f.session(t, direct), link.ID, ArchiveRequest{}); err != nil {
		t.Errorf("archive of a member = %v", err)
	}
	if _, err := f.files.CreateFileRequestArchive(ctx, f.session(t, viewer), link.ID, ArchiveRequest{}); errCode(err) != forbidden {
		t.Errorf("archive of others.view = %v", err)
	}

	// The members, direct and through a group, neither delete the link nor
	// copy its received files.
	for _, u := range []models.User{direct, grouped} {
		a := f.session(t, u)
		if err := f.files.DeleteFileRequest(ctx, a, link.ID, FileRequestDelete{Received: ReceivedDelete}, ""); errCode(err) != forbidden {
			t.Errorf("deletion of the link by %s = %v", u.Email, err)
		}
		if _, err := f.files.DuplicateFile(ctx, a, sent.ID, FileDuplicate{}); errCode(err) != forbidden {
			t.Errorf("copy of a received file by %s = %v", u.Email, err)
		}
	}

	// Deleting the link moving its files leaves a received file without a
	// link of the owner: the owner and the administrators get its comment,
	// others.view gets the file with a null comment.
	if err := f.files.DeleteFileRequest(ctx, f.session(t, owner), link.ID, FileRequestDelete{Received: ReceivedMove}, ""); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		user    models.User
		comment bool
	}{{"owner", owner, true}, {"admin", f.admin, true}, {"others.view", viewer, false}} {
		a := f.session(t, tc.user)
		page, err := f.files.ListReceivedFiles(ctx, a, url.Values{"unlinked": {"true"}})
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != sent.ID {
			t.Errorf("%s: received files without a link = %+v %v", tc.name, page, err)
			continue
		}
		detail, err := f.files.GetFile(ctx, a, sent.ID)
		if err != nil {
			t.Errorf("%s: GetFile = %v", tc.name, err)
			continue
		}
		for _, got := range []File{page.Items[0], detail} {
			if (got.Comment != nil) != tc.comment || got.E2EComment != nil {
				t.Errorf("%s: comment %v, e2e_comment %v; want a comment: %v", tc.name, got.Comment, got.E2EComment, tc.comment)
			}
		}
	}
}

// TestPublicOwnerName checks the owner that the upload page of a link
// names: the display name of a user, the name of a group, and the site name
// for a shared link.
func TestPublicOwnerName(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	u := f.addUser(t, "named@example.test", models.RoleUser)
	g := f.newGroup(t, "Receivers", nil, u.ID)
	for _, tc := range []struct {
		link models.FileRequest
		want string
	}{
		{models.FileRequest{OwnerUserID: &u.ID}, u.DisplayName},
		{models.FileRequest{OwnerGroupID: &g.ID}, "Receivers"},
		{models.FileRequest{}, "Site"},
	} {
		if got, err := f.files.publicOwnerName(ctx, &tc.link, "Site"); err != nil || got != tc.want {
			t.Errorf("publicOwnerName(%+v) = %q, %v; want %q", tc.link, got, err, tc.want)
		}
	}
}

// TestPublicRequestFlow follows an uploader through a link with an access
// password and a file limit.
func TestPublicRequestFlow(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	owner := f.addCreator(t, "owner@example.test")
	oa := f.session(t, owner)
	link := f.createLink(t, oa, FileRequestCreate{Password: set("first secret"), MaxFiles: set[int64](2)})

	locked, err := f.files.GetPublicRequest(ctx, visitor(link, "", ""))
	if l, ok := locked.(PublicRequestLocked); err != nil || !ok || !l.PasswordRequired || l.Title != "Documents" {
		t.Fatalf("locked view = %#v %v", locked, err)
	}
	if _, err := f.files.UnlockRequest(ctx, visitor(link, "", ""), "wrong"); errCode(err) != CodePasswordIncorrect {
		t.Errorf("wrong password = %v", err)
	}
	unlocked, err := f.files.UnlockRequest(ctx, visitor(link, "", ""), "first secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.files.CreatePublicUpload(ctx, visitor(link, "", ""), PublicUploadCreate{
		Name: set("a.txt"), Size: set[int64](1)}); errCode(err) != CodeNotFound {
		t.Errorf("upload without the acceptance token = %v", err)
	}
	mine, uploader := f.send(t, visitor(link, unlocked.AcceptanceToken, ""), "a.txt", "aaa")
	if mine.Comment != "from\nme" || mine.Name != "a.txt" {
		t.Errorf("my file = %+v", mine)
	}
	req := visitor(link, unlocked.AcceptanceToken, uploader)

	// A session opened before the password changes completes; the old
	// acceptance token stops working.
	created, _, err := f.files.CreatePublicUpload(ctx, req, PublicUploadCreate{Name: set("b.txt"), Size: set[int64](2)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.UpdateFileRequest(ctx, oa, link.ID, FileRequestUpdate{Password: set("second secret")}, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.files.PutPublicChunk(ctx, req, created.ID, created.UploadToken, 0,
		ChunkBody{Body: strings.NewReader("bb"), ContentLength: 2}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := f.files.CompletePublicUpload(ctx, req, created.ID, created.UploadToken); err != nil || !ok {
		t.Fatalf("completion after the password change = %v %v", ok, err)
	}
	if v, _ := f.files.GetPublicRequest(ctx, req); v != (PublicRequestLocked{PasswordRequired: true, SiteName: v.(PublicRequestLocked).SiteName, Title: "Documents"}) {
		t.Errorf("view with the old acceptance token = %#v", v)
	}
	if _, err := f.files.GetPublicUpload(ctx, req, created.ID, "shw_wrong"); errCode(err) != CodeUploadNotFound {
		t.Errorf("wrong write token = %v", err)
	}
	unlocked, err = f.files.UnlockRequest(ctx, req, "second secret")
	if err != nil {
		t.Fatal(err)
	}
	req.Acceptance = unlocked.AcceptanceToken

	// The link is full: its uploader sees it with none left and is told
	// so; anyone else gets not_found.
	view, err := f.files.GetPublicRequest(ctx, req)
	if v, ok := view.(PublicRequestView); err != nil || !ok || v.RemainingFiles == nil || *v.RemainingFiles != 0 || !v.HasMyFiles ||
		v.OwnerName != owner.DisplayName || v.E2EBlobMaxBytes != 500<<20 {
		t.Errorf("full link for its uploader = %#v %v", view, err)
	}
	if _, _, err := f.files.CreatePublicUpload(ctx, req, PublicUploadCreate{Name: set("c.txt"), Size: set[int64](1)}); errCode(err) != CodeRequestFull {
		t.Errorf("upload to a full link by its uploader = %v", err)
	}
	other := visitor(link, unlocked.AcceptanceToken, "")
	if _, err := f.files.GetPublicRequest(ctx, other); errCode(err) != CodeNotFound {
		t.Errorf("full link for someone else = %v", err)
	}

	// The uploader lists, renames, deletes and restores its files.
	list, err := f.files.ListMyFiles(ctx, req, "")
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("my files = %+v %v", list, err)
	}
	if _, err := f.files.UpdateMyFile(ctx, req, mine.ID, MyFileUpdate{Name: set("x.txt")}, ""); errCode(err) != CodeValidationFailed {
		t.Errorf("rename without If-Match = %v", err)
	}
	renamed, err := f.files.UpdateMyFile(ctx, req, mine.ID, MyFileUpdate{Name: set("x.txt")}, mine.ETag)
	if err != nil || renamed.Name != "x.txt" {
		t.Errorf("rename = %+v %v", renamed, err)
	}
	if err := f.files.DeleteMyFile(ctx, req, mine.ID); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.files.GetPublicRequest(ctx, other); v.(PublicRequestView).RemainingFiles == nil {
		t.Errorf("deleting a file frees its place: %#v", v)
	}
	if _, err := f.files.RestoreMyFile(ctx, req, mine.ID); err != nil {
		t.Errorf("restore = %v", err)
	}
	if _, err := f.files.ListMyFiles(ctx, visitor(link, unlocked.AcceptanceToken, "shu_unknown"), ""); errCode(err) != CodeNotFound {
		t.Errorf("my files of a malformed uploader token = %v", err)
	}
	for _, action := range []string{ActionRequestUploaderFileUpdate, ActionRequestUploaderFileDelete,
		ActionRequestUploaderFileRestore, ActionFileUpload} {
		if !slices.Contains(f.actions(t), action) {
			t.Errorf("%s is not audited: %v", action, f.actions(t))
		}
	}
}

// TestRestoreWithinFileLimit refuses to restore a received file into a
// link that another upload filled meanwhile, for its uploader and on the
// side of the link, and restores it once a file leaves the link.
func TestRestoreWithinFileLimit(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	owner := f.addCreator(t, "owner@example.test")
	oa := f.session(t, owner)
	link := f.createLink(t, oa, FileRequestCreate{MaxFiles: set[int64](1)})
	first, token := f.send(t, visitor(link, "", ""), "a.txt", "aaa")
	sender := visitor(link, "", token)
	if err := f.files.DeleteMyFile(ctx, sender, first.ID); err != nil {
		t.Fatal(err)
	}
	second, _ := f.send(t, visitor(link, "", ""), "b.txt", "bbb")
	if _, err := f.files.RestoreMyFile(ctx, sender, first.ID); errCode(err) != CodeRequestFull {
		t.Errorf("restore by the uploader into a full link = %v", err)
	}
	if err := f.files.DeleteFile(ctx, oa, second.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.RestoreMyFile(ctx, sender, first.ID); err != nil {
		t.Errorf("restore by the uploader with room = %v", err)
	}
	if _, err := f.files.RestoreFile(ctx, oa, second.ID); errCode(err) != CodeRequestFull {
		t.Errorf("restore by the owner into a full link = %v", err)
	}
	if got, err := f.files.GetFileRequest(ctx, oa, link.ID); err != nil || got.ReceivedCount != 1 {
		t.Errorf("link after the restores = %+v %v", got, err)
	}
}

// errReason returns params.reason of an *Error, "" when it has none.
func errReason(err error) string {
	var se *Error
	if !errors.As(err, &se) {
		return ""
	}
	reason, _ := se.Params["reason"].(string)
	return reason
}

// TestFileRequestMemberRules refuses the owner of a link, a user or a
// group, as its member, and a member beyond MaxRequestMembers users and
// groups together, added later or given at the creation.
func TestFileRequestMemberRules(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	owner := f.addCreator(t, "owner@example.test")
	oa := f.session(t, owner)
	owners := f.newGroup(t, "Owners", nil, owner.ID)
	link := f.createLink(t, oa, FileRequestCreate{})
	groupLink := f.createLink(t, oa, FileRequestCreate{OwnerGroupID: set(owners.ID)})
	if err := f.files.PutFileRequestMember(ctx, oa, link.ID, owner.ID); errReason(err) != ReasonOwnerCannotBeMember {
		t.Errorf("owner user as a member = %v", err)
	}
	if err := f.files.PutFileRequestMemberGroup(ctx, oa, groupLink.ID, owners.ID); errReason(err) != ReasonOwnerCannotBeMember {
		t.Errorf("owner group as a member = %v", err)
	}
	if _, err := f.files.CreateFileRequest(ctx, oa, FileRequestCreate{Title: set("Mine"),
		MemberUserIDs: set([]int64{owner.ID})}); errReason(err) != ReasonOwnerCannotBeMember {
		t.Errorf("creation with the owner as a member = %v", err)
	}
	if err := f.files.PutFileRequestMember(ctx, oa, groupLink.ID, owner.ID); err != nil {
		t.Errorf("a user of the owner group as a member = %v", err)
	}

	for i := range MaxRequestMembers - 1 {
		u := f.addUser(t, fmt.Sprintf("member%d@example.test", i), models.RoleUser)
		if err := f.files.PutFileRequestMember(ctx, oa, link.ID, u.ID); err != nil {
			t.Fatalf("member %d = %v", i+1, err)
		}
	}
	if err := f.files.PutFileRequestMemberGroup(ctx, oa, link.ID, f.newGroup(t, "Fiftieth", nil).ID); err != nil {
		t.Fatalf("member %d = %v", MaxRequestMembers, err)
	}
	full := []FieldError{FieldLimit(membersField, RuleOutOfRange, MaxRequestMembers)}
	for name, err := range map[string]error{
		"user":  f.files.PutFileRequestMember(ctx, oa, link.ID, f.addUser(t, "extra@example.test", models.RoleUser).ID),
		"group": f.files.PutFileRequestMemberGroup(ctx, oa, link.ID, f.newGroup(t, "Extra", nil).ID),
	} {
		var se *Error
		if !errors.As(err, &se) || se.Code != CodeValidationFailed || !reflect.DeepEqual(se.Params["errors"], full) {
			t.Errorf("a %s beyond %d members = %v", name, MaxRequestMembers, err)
		}
	}
	userIDs := make([]int64, MaxRequestMembers)
	for i := range userIDs {
		userIDs[i] = int64(i + 1)
	}
	_, err := f.files.CreateFileRequest(ctx, oa, FileRequestCreate{Title: set("Crowded"),
		MemberUserIDs: set(userIDs), MemberGroupIDs: set([]int64{owners.ID})})
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeValidationFailed || !reflect.DeepEqual(se.Params["errors"], full) {
		t.Errorf("creation with %d members = %v", MaxRequestMembers+1, err)
	}
}

// TestFileRequestOwnerChanges checks the owner changes of a link by users
// who are not administrators: the user who moves a link to the shared
// area becomes its member and takes it back after losing shared.view and
// shared.manage, leaving its members, and a shared link that nobody is
// recorded to have moved there changes owner by the administrators only.
func TestFileRequestOwnerChanges(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	mover := f.addCreator(t, "mover@example.test")
	sharing := f.newGroup(t, "Sharing", []string{models.PermissionSharedManage}, mover.ID)
	link := f.createLink(t, f.session(t, mover), FileRequestCreate{})
	f.clearAudit(t)
	moved, err := f.files.MoveFileRequestToShared(ctx, f.session(t, mover), link.ID, MoveToShared{})
	if err != nil || moved.OwnerKind != OwnerKindShared {
		t.Fatalf("MoveFileRequestToShared = %+v %v", moved, err)
	}
	if member, err := models.IsFileRequestMember(ctx, f.db, link.ID, mover.ID, nil); err != nil || !member {
		t.Errorf("the user who moved the link is a member: %v %v", member, err)
	}
	if got := f.actions(t); !slices.Equal(got, []string{ActionRequestMemberAdd, ActionRequestMoveToShared}) {
		t.Errorf("audit of the move to the shared area = %v", got)
	}

	if err := f.groups.RemoveGroupMember(ctx, LocalActor(), sharing.ID, mover.ID, false); err != nil {
		t.Fatal(err)
	}
	f.clearAudit(t)
	back, err := f.files.TransferFileRequest(ctx, f.session(t, mover), link.ID, FileRequestTransfer{OwnerUserID: set(mover.ID)})
	if err != nil || back.OwnerKind != OwnerKindUser {
		t.Fatalf("return to the user who moved it = %+v %v", back, err)
	}
	if member, err := models.IsFileRequestMember(ctx, f.db, link.ID, mover.ID, nil); err != nil || member {
		t.Errorf("the new owner stays a member: %v %v", member, err)
	}
	if got := f.actions(t); !slices.Equal(got, []string{ActionRequestMemberRemove, ActionRequestTransfer}) {
		t.Errorf("audit of the return = %v", got)
	}

	sharer := f.addUser(t, "sharer@example.test", models.RoleUser)
	f.newGroup(t, "Shared managers", []string{models.PermissionSharedManage}, sharer.ID)
	unrecorded, err := f.files.CreateFileRequest(ctx, LocalActor(), FileRequestCreate{Title: set("Common"), Shared: set(true)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.TransferFileRequest(ctx, f.session(t, sharer), unrecorded.ID,
		FileRequestTransfer{OwnerUserID: set(sharer.ID)}); errCode(err) != CodeForbidden {
		t.Errorf("a shared link without the user who moved it, taken by shared.manage = %v", err)
	}
	if got, err := f.files.TransferFileRequest(ctx, f.session(t, f.admin), unrecorded.ID,
		FileRequestTransfer{OwnerUserID: set(sharer.ID)}); err != nil || got.OwnerKind != OwnerKindUser {
		t.Errorf("the same link given by an administrator = %+v %v", got, err)
	}
}

// TestReceivedFileEvents sends file.changed of the received files of a
// link to those who handle them only (its owner, its members and the
// administrators), also when the files go with the purge of the link, and
// request.changed to those who see the row of the link as well.
func TestReceivedFileEvents(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	owner := f.addCreator(t, "owner@example.test")
	member := f.addUser(t, "member@example.test", models.RoleUser)
	viewer := f.addUser(t, "viewer@example.test", models.RoleUser)
	f.newGroup(t, "Viewers", []string{models.PermissionOthersView}, viewer.ID)
	oa := f.session(t, owner)
	link := f.createLink(t, oa, FileRequestCreate{MemberUserIDs: set([]int64{member.ID})})
	e := NewEvents(f.db)
	f.audit.Events = e
	streams := map[string]*EventStream{}
	for name, u := range map[string]models.User{"admin": f.admin, "owner": owner, "member": member, "viewer": viewer} {
		s, err := e.Open(f.session(t, u))
		if err != nil {
			t.Fatal(err)
		}
		streams[name] = s
	}
	check := func(step string, want map[string][]string) {
		t.Helper()
		for name, s := range streams {
			if got := received(s); !reflect.DeepEqual(got, want[name]) {
				t.Errorf("%s: %s received %v, want %v", step, name, got, want[name])
			}
		}
	}
	both := []string{EventFileChanged, EventRequestChanged}
	f.send(t, visitor(link, "", ""), "a.txt", "aaa")
	check("upload", map[string][]string{"admin": both, "owner": both, "member": both, "viewer": {EventRequestChanged}})

	if err := f.files.DeleteFileRequest(ctx, oa, link.ID, FileRequestDelete{Received: ReceivedDelete}, ""); err != nil {
		t.Fatal(err)
	}
	check("deletion", map[string][]string{"admin": {EventRequestChanged}, "owner": {EventRequestChanged},
		"member": {EventRequestChanged}, "viewer": {EventRequestChanged}})
	f.clock.t = f.clock.t.Add(FileDeleteGrace * 2e9)
	if err := (&filesExpiry{s: f.files}).run(ctx, f.clock.now().Unix()); err != nil {
		t.Fatal(err)
	}
	check("end of the grace period", map[string][]string{"admin": both, "owner": both, "member": both, "viewer": {EventRequestChanged}})

	// The purge of a deleted link removes the files still on it.
	other := f.createLink(t, oa, FileRequestCreate{MemberUserIDs: set([]int64{member.ID})})
	f.send(t, visitor(other, "", ""), "b.txt", "bbb")
	for _, s := range streams {
		received(s)
	}
	if _, err := f.db.Exec(`UPDATE file_requests SET deleted_at = ? WHERE id = ?`, f.clock.now().Unix(), other.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.files.purgeRequest(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	check("purge", map[string][]string{"admin": both, "owner": both, "member": both, "viewer": {EventRequestChanged}})
	if _, err := models.GetFileRequest(ctx, f.db, other.ID); err == nil {
		t.Error("the link was not purged")
	}
}

// TestDeleteFileRequestReceived deletes a link with its received files,
// restores it, then deletes it moving the files, and purges it.
func TestDeleteFileRequestReceived(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	owner := f.addCreator(t, "owner@example.test")
	oa := f.session(t, owner)
	link := f.createLink(t, oa, FileRequestCreate{})
	sent, _ := f.send(t, visitor(link, "", ""), "a.txt", "aaa")

	if err := f.files.DeleteFileRequest(ctx, oa, link.ID, FileRequestDelete{}, ""); errCode(err) != CodeValidationFailed {
		t.Errorf("delete without received = %v", err)
	}
	if err := f.files.DeleteFileRequest(ctx, oa, link.ID, FileRequestDelete{Received: ReceivedDelete}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.GetFile(ctx, oa, sent.ID); errCode(err) != CodeNotFound {
		t.Errorf("received file after the deletion = %v", err)
	}
	if _, err := f.files.RestoreFileRequest(ctx, oa, link.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.GetFile(ctx, oa, sent.ID); err != nil {
		t.Errorf("received file after the restore = %v", err)
	}
	if err := f.files.DeleteFileRequest(ctx, oa, link.ID, FileRequestDelete{Received: ReceivedMove}, ""); err != nil {
		t.Fatal(err)
	}
	moved, err := models.GetFile(ctx, f.db, sent.ID)
	if err != nil || moved.FileRequestID != nil || moved.UploaderTokenHash != nil || moved.OwnerUserID == nil ||
		*moved.OwnerUserID != owner.ID || !moved.Received {
		t.Errorf("moved file = %+v %v", moved, err)
	}
	f.clock.t = f.clock.t.Add(FileDeleteGrace * 2e9)
	if err := (&filesExpiry{s: f.files}).run(ctx, f.clock.now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetFileRequest(ctx, f.db, link.ID); err == nil {
		t.Error("the link was not purged")
	}
	if !slices.Contains(f.actions(t), ActionRequestPurge) {
		t.Errorf("request.purge is not audited: %v", f.actions(t))
	}
}

// TestReceivedRetention removes the received files past
// requests.received_retention_days.
func TestReceivedRetention(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	owner := f.addCreator(t, "owner@example.test")
	link := f.createLink(t, f.session(t, owner), FileRequestCreate{})
	sent, _ := f.send(t, visitor(link, "", ""), "a.txt", "aaa")
	f.setSetting(t, "requests.received_retention_days", "1")
	e := &filesExpiry{s: f.files}
	at, ok, err := e.next(ctx, f.clock.now().Unix())
	if err != nil || !ok || at != f.clock.now().Unix()+86400 {
		t.Errorf("next = %d %v %v", at, ok, err)
	}
	f.clock.t = f.clock.t.Add(86400e9)
	if err := e.run(ctx, f.clock.now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetFile(ctx, f.db, sent.ID); err == nil {
		t.Error("the received file was kept")
	}
}

// lastDetails returns the details of the last audit_logs row of action.
func (f *requestFixture) lastDetails(t *testing.T, action string) map[string]any {
	t.Helper()
	rows := f.actionsOf(t, action)
	if len(rows) == 0 {
		t.Fatalf("%s is not audited", action)
	}
	var details map[string]any
	if err := json.Unmarshal([]byte(rows[len(rows)-1].Details), &details); err != nil {
		t.Fatal(err)
	}
	return details
}

// TestDeleteUserOwnedItems requires a choice for the files and the links
// of a deleted user and transfers them, the new owner leaving the members
// of the links; with received=move, the user and the group deletions
// record the user that the received files moved to; moving the links to
// the shared area records the administrator who deleted their owner
// without making that administrator a member.
func TestDeleteUserOwnedItems(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	owner := f.addCreator(t, "owner@example.test")
	heir := f.addUser(t, "heir@example.test", models.RoleUser)
	oa := f.session(t, owner)
	file := f.upload(t, oa, "a.txt", "aaa", UploadOptions{})
	link := f.createLink(t, oa, FileRequestCreate{MemberUserIDs: set([]int64{heir.ID})})
	f.send(t, visitor(link, "", ""), "b.txt", "bbb")

	if err := f.users.DeleteUser(ctx, LocalActor(), owner.ID, UserDelete{}, ""); errCode(err) != CodeValidationFailed {
		t.Errorf("delete without files = %v", err)
	}
	if err := f.users.DeleteUser(ctx, LocalActor(), owner.ID, UserDelete{Files: OwnedDelete}, ""); errCode(err) != CodeValidationFailed {
		t.Errorf("delete without received = %v", err)
	}
	if err := f.users.DeleteUser(ctx, LocalActor(), owner.ID, UserDelete{Files: OwnedTransfer, ToUserID: heir.ID}, ""); err != nil {
		t.Fatal(err)
	}
	got, err := models.GetFile(ctx, f.db, file.ID)
	if err != nil || got.OwnerUserID == nil || *got.OwnerUserID != heir.ID {
		t.Errorf("transferred file = %+v %v", got, err)
	}
	r, err := models.GetFileRequest(ctx, f.db, link.ID)
	if err != nil || r.OwnerUserID == nil || *r.OwnerUserID != heir.ID {
		t.Errorf("transferred link = %+v %v", r, err)
	}
	if member, err := models.IsFileRequestMember(ctx, f.db, link.ID, heir.ID, nil); err != nil || member {
		t.Errorf("the new owner stays a member: %v %v", member, err)
	}
	removed := f.lastDetails(t, ActionRequestMemberRemove)
	if removed["member_type"] != "user" || removed["id"] != float64(heir.ID) {
		t.Errorf("request.member_remove of the transfer = %v", removed)
	}

	leaver := f.addCreator(t, "leaver@example.test")
	box := f.createLink(t, f.session(t, leaver), FileRequestCreate{})
	f.send(t, visitor(box, "", ""), "c.txt", "ccc")
	if err := f.users.DeleteUser(ctx, LocalActor(), leaver.ID,
		UserDelete{Files: OwnedDelete, Received: ReceivedMove, ReceiverUserID: heir.ID}, ""); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"type": "user", "id": float64(heir.ID)}
	if got := f.lastDetails(t, ActionUserDelete); got["received"] != ReceivedMove || !reflect.DeepEqual(got["to"], want) {
		t.Errorf("user.delete with received=move = %v", got)
	}
	g := f.newGroup(t, "Leaving", nil, heir.ID)
	groupBox := f.createLink(t, LocalActor(), FileRequestCreate{OwnerGroupID: set(g.ID)})
	f.send(t, visitor(groupBox, "", ""), "d.txt", "ddd")
	if err := f.groups.DeleteGroup(ctx, LocalActor(), g.ID,
		GroupDelete{Items: OwnedDelete, Received: ReceivedMove, ReceiverUserID: heir.ID}, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.lastDetails(t, ActionGroupDelete); got["received"] != ReceivedMove || !reflect.DeepEqual(got["to"], want) {
		t.Errorf("group.delete with received=move = %v", got)
	}

	mover := f.addCreator(t, "mover@example.test")
	movedBox := f.createLink(t, f.session(t, mover), FileRequestCreate{})
	if err := f.users.DeleteUser(ctx, f.session(t, f.admin), mover.ID, UserDelete{Files: OwnedMoveToShared}, ""); err != nil {
		t.Fatal(err)
	}
	r, err = models.GetFileRequest(ctx, f.db, movedBox.ID)
	if err != nil || r.OwnerUserID != nil || r.OwnerGroupID != nil || r.SharedByUserID == nil || *r.SharedByUserID != f.admin.ID {
		t.Errorf("link moved to the shared area by the user deletion = %+v %v", r, err)
	}
	if member, err := models.IsFileRequestMember(ctx, f.db, movedBox.ID, f.admin.ID, nil); err != nil || member {
		t.Errorf("the administrator who deleted the owner became a member: %v %v", member, err)
	}
}
