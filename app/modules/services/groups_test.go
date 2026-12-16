package services

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
)

// groupFixture is the account fixture with the group operations.
type groupFixture struct {
	*accountFixture
	groups *Groups
}

func newGroupFixture(t *testing.T) *groupFixture {
	t.Helper()
	f := newAccountFixture(t)
	return &groupFixture{accountFixture: f, groups: NewGroups(f.users)}
}

// newGroup creates a group by the CLI in local mode with the permissions
// and members given.
func (f *groupFixture) newGroup(t *testing.T, name string, perms []string, members ...int64) GroupDetail {
	t.Helper()
	g, err := f.groups.CreateGroup(context.Background(), LocalActor(), GroupCreate{
		Name: set(name), Permissions: set(perms), MemberUserIDs: set(members),
	})
	if err != nil {
		t.Fatalf("CreateGroup(%s) = %v", name, err)
	}
	return g
}

// testPublicKey returns a 65-byte uncompressed point placeholder.
func testPublicKey(n byte) []byte {
	k := make([]byte, 65)
	k[0], k[1] = 4, n
	return k
}

// addUserKey gives the user an end-to-end key.
func (f *groupFixture) addUserKey(t *testing.T, userID int64) {
	t.Helper()
	k := models.UserE2EKey{
		UserID: userID, UMKByPassphrase: make([]byte, 60), UMKByRecovery: make([]byte, 60),
		ECDHPrivateWrapped: make([]byte, 60), PassphraseKDF: "{}", ECDHPublicKey: testPublicKey(byte(userID)),
		CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertUserE2EKey(context.Background(), f.db, &k); err != nil {
		t.Fatal(err)
	}
}

// addGroupKey gives the group a key generation created by the user, with
// shares for holders, and returns it.
func (f *groupFixture) addGroupKey(t *testing.T, groupID, createdBy int64, holders ...int64) models.GroupE2EKey {
	t.Helper()
	ctx := context.Background()
	k := models.GroupE2EKey{GroupID: groupID, PublicKey: testPublicKey(byte(groupID)), CreatedByUserID: createdBy, CreatedAt: 1}
	if err := models.InsertGroupE2EKey(ctx, f.db, &k); err != nil {
		t.Fatal(err)
	}
	for _, id := range holders {
		if err := models.InsertGroupE2EKeyShare(ctx, f.db, models.GroupE2EKeyShare{
			GroupE2EKeyID: k.ID, UserID: id, WrappedByUserID: createdBy, WrappedPrivateKey: make([]byte, 126), CreatedAt: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

// addGroupUpload adds an open upload of the user that creates a file of the
// group and returns its id.
func (f *groupFixture) addGroupUpload(t *testing.T, n int, userID, groupID int64) int64 {
	t.Helper()
	s := models.UploadSession{
		PublicID: strings.Repeat("u", 25) + string(rune('a'+n%26)), WriteTokenHash: strings.Repeat("0", 63) + strconv.Itoa(n%10),
		Kind: models.UploadKindUser, UserID: &userID, OwnerGroupID: &groupID, StorageBackendID: models.LocalStorageBackendID,
		ObjectKey: strings.Repeat("0", 31) + strconv.Itoa(n%10), Name: "notes.txt", DeclaredContentType: "text/plain",
		DeclaredSize: 10, ChunkBytes: 10, ChunkCount: 1, Status: models.UploadOpen, CreatedAt: 1, LastActivityAt: 1,
		ExpiresAt: f.clock.t.Unix() + 3600,
	}
	if err := models.InsertUploadSession(context.Background(), f.db, &s); err != nil {
		t.Fatal(err)
	}
	return s.ID
}

// uploadStatus returns the status and error code of an upload session.
func (f *groupFixture) uploadStatus(t *testing.T, id int64) string {
	t.Helper()
	var s string
	if err := f.db.QueryRow(`SELECT status || ':' || coalesce(error_code, '') FROM upload_sessions WHERE id = ?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// lastAudit returns the action and details of the newest audit_logs row.
func (f *groupFixture) lastAudit(t *testing.T) string {
	t.Helper()
	rows := f.auditRows(t)
	if len(rows) == 0 {
		return ""
	}
	return rows[len(rows)-1].Action + " " + rows[len(rows)-1].Details
}

func TestNormalizeGroupName(t *testing.T) {
	for in, want := range map[string]string{
		" Editors\u0007 ":       "Editors|editors",
		"Ｅｄｉ":                   "Ｅｄｉ|edi",
		"Résumé":               "Résumé|résumé",
		"2024 plans":            "2024 plans|2024 plans",
		"":                      "name:too_short",
		" \t ":                  "name:too_short",
		strings.Repeat("a", 65): "name:too_long",
		strings.Repeat("é", 64): strings.Repeat("é", 64) + "|" + strings.Repeat("é", 64),
		"12345":                 "name:invalid_format",
		"１２":                    "name:invalid_format",
		"a@b":                   "name:invalid_format",
		"＠home":                 "name:invalid_format",
	} {
		name, fold, err := NormalizeGroupName(in, "name")
		got := name + "|" + fold
		if err != nil {
			got = strings.Join(fieldRules(err), ",")
		}
		if got != want {
			t.Errorf("NormalizeGroupName(%q) = %q, want %q", in, got, want)
		}
	}
	if d, err := normalizeGroupDescription(" one\r\ntwo\rthree\u0001\n "); err != nil || d != "one\ntwo\nthree" {
		t.Errorf("description = %q, %v", d, err)
	}
	if _, err := normalizeGroupDescription(strings.Repeat("x", 501)); !reflect.DeepEqual(fieldRules(err), []string{"description:too_long"}) {
		t.Errorf("long description = %v", err)
	}
}

func TestCreateGroup(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	admin := f.session(t, f.admin)
	ann := f.addUser(t, "ann@example.test", models.RoleUser)
	bob := f.addUser(t, "bob@example.test", models.RoleUser)

	f.clearAudit(t)
	g, err := f.groups.CreateGroup(ctx, admin, GroupCreate{
		Name: set(" Editors\u0007 "), Description: set("first\r\nsecond"), Permissions: set([]string{models.PermissionSharedManage}),
		MemberUserIDs: set([]int64{bob.ID, ann.ID, bob.ID}), MemberEmails: set([]string{"ANN@example.test"}),
	})
	if err != nil {
		t.Fatalf("CreateGroup = %v", err)
	}
	if g.Name != "Editors" || g.Description != "first\nsecond" || g.MemberCount != 2 || g.RowVersion != 1 || g.DeletedAt != nil ||
		!reflect.DeepEqual(g.Permissions, []string{models.PermissionSharedView, models.PermissionSharedManage}) ||
		g.E2EKey != nil || g.TotalSize != 0 {
		t.Errorf("created = %+v", g)
	}
	wantAudit := []string{
		ActionGroupCreate + ` {"members":2,"permissions":["shared.view","shared.manage"]}`,
		ActionGroupMemberAdd + ` {"user_id":` + strconv.FormatInt(ann.ID, 10) + `}`,
		ActionGroupMemberAdd + ` {"user_id":` + strconv.FormatInt(bob.ID, 10) + `}`,
	}
	var gotAudit []string
	for _, row := range f.auditRows(t) {
		gotAudit = append(gotAudit, row.Action+" "+row.Details)
		if row.TargetType == nil || *row.TargetType != TargetGroup || *row.TargetID != g.ID {
			t.Errorf("audit target = %+v", row)
		}
	}
	if !reflect.DeepEqual(gotAudit, wantAudit) {
		t.Errorf("audit = %v", gotAudit)
	}
	if m, err := models.GetGroupMember(ctx, f.db, g.ID, ann.ID); err != nil || m.AddedByUserID == nil || *m.AddedByUserID != f.admin.ID {
		t.Errorf("member = %+v, %v", m, err)
	}

	for name, tc := range map[string]struct {
		in    GroupCreate
		code  string
		rules []string
	}{
		"no name":         {GroupCreate{}, CodeValidationFailed, []string{"name:required"}},
		"null name":       {GroupCreate{Name: null[string]()}, CodeValidationFailed, []string{"name:not_nullable"}},
		"blank name":      {GroupCreate{Name: set("  ")}, CodeValidationFailed, []string{"name:too_short"}},
		"digits":          {GroupCreate{Name: set("42")}, CodeValidationFailed, []string{"name:invalid_format"}},
		"long text":       {GroupCreate{Name: set("x"), Description: set(strings.Repeat("d", 501))}, CodeValidationFailed, []string{"description:too_long"}},
		"null members":    {GroupCreate{Name: set("x"), MemberUserIDs: null[[]int64]()}, CodeValidationFailed, []string{"member_user_ids:not_nullable"}},
		"admin role":      {GroupCreate{Name: set("x"), Permissions: set([]string{"admin"})}, CodeValidationFailed, []string{"permissions:invalid_format"}},
		"bad member id":   {GroupCreate{Name: set("x"), MemberUserIDs: set([]int64{0})}, CodeValidationFailed, []string{"member_user_ids:invalid_format"}},
		"too many ids":    {GroupCreate{Name: set("x"), MemberUserIDs: set(make([]int64, MaxGroupCreateMembers+1))}, CodeValidationFailed, []string{"member_user_ids:too_long", "member_user_ids:invalid_format"}},
		"too many emails": {GroupCreate{Name: set("x"), MemberEmails: set(make([]string, MaxGroupCreateMembers+1))}, CodeValidationFailed, []string{"member_emails:too_long"}},
		"taken":           {GroupCreate{Name: set("EDITORS")}, CodeGroupNameTaken, nil},
		"taken wide":      {GroupCreate{Name: set("Ｅｄｉｔｏｒｓ")}, CodeGroupNameTaken, nil},
		"unknown id":      {GroupCreate{Name: set("x"), MemberUserIDs: set([]int64{9999})}, CodeNotFound, nil},
		"unknown email":   {GroupCreate{Name: set("x"), MemberEmails: set([]string{"nobody@example.test"})}, CodeNotFound, nil},
	} {
		_, err := f.groups.CreateGroup(ctx, admin, tc.in)
		if errCode(err) != tc.code || !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s: %v %v", name, err, fieldRules(err))
		}
	}
	if n, _ := models.CountGroups(ctx, f.db, models.GroupFilter{}); n != 1 {
		t.Errorf("groups after the refused creations = %d", n)
	}

	// Only administrators, re-authenticated, judged again in the transaction.
	user := f.session(t, ann)
	if _, err := f.groups.CreateGroup(ctx, user, GroupCreate{Name: set("x")}); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}
	second := f.addUser(t, "second@example.test", models.RoleAdmin)
	demoted := f.session(t, second)
	if _, err := f.db.Exec(`UPDATE users SET role = 'user' WHERE id = ?`, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.groups.CreateGroup(ctx, demoted, GroupCreate{Name: set("x")}); !errors.Is(err, ErrForbidden) {
		t.Errorf("by an administrator demoted after the authentication = %v", err)
	}
	f.clock.t = f.clock.t.Add(ReauthValidity)
	if _, err := f.groups.CreateGroup(ctx, admin, GroupCreate{Name: set("x")}); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("without a recent reauth = %v", err)
	}
	key := f.apiKey(t, f.admin, models.ScopeUsersWrite)
	if _, err := f.groups.CreateGroup(ctx, key, GroupCreate{Name: set("By key"), Reauth: &Reauth{Password: testPassword}}); err != nil {
		t.Errorf("by an API key with reauth = %v", err)
	}
	local, err := f.groups.CreateGroup(ctx, LocalActor(), GroupCreate{Name: set("Local"), MemberUserIDs: set([]int64{ann.ID})})
	if err != nil {
		t.Fatalf("by the CLI in local mode = %v", err)
	}
	if m, err := models.GetGroupMember(ctx, f.db, local.ID, ann.ID); err != nil || m.AddedByUserID != nil {
		t.Errorf("member added in local mode = %+v, %v", m, err)
	}
	if rows := f.auditRows(t); rows[len(rows)-1].ActorType != models.ActorCLILocal {
		t.Errorf("local actor recorded as %s", rows[len(rows)-1].ActorType)
	}
}

func TestUpdateGroup(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	admin := f.session(t, f.admin)
	g := f.newGroup(t, "Editors", nil)
	f.newGroup(t, "Readers", nil)

	f.clearAudit(t)
	got, err := f.groups.UpdateGroup(ctx, admin, g.ID, GroupUpdate{Name: set("editors"), Description: set("notes")}, `"1"`)
	if err != nil || got.Name != "editors" || got.Description != "notes" || got.RowVersion != 2 {
		t.Fatalf("UpdateGroup = %+v, %v", got, err)
	}
	if f.lastAudit(t) != ActionGroupUpdate+` {"changed":["name","description"]}` {
		t.Errorf("audit = %s", f.lastAudit(t))
	}
	f.clearAudit(t)
	if same, err := f.groups.UpdateGroup(ctx, admin, g.ID, GroupUpdate{Name: set(" editors ")}, ""); err != nil || same.RowVersion != 2 || len(f.auditRows(t)) != 0 {
		t.Errorf("unchanged = %+v, %v, %v", same, err, f.actions(t))
	}
	if _, err := f.groups.UpdateGroup(ctx, admin, g.ID, GroupUpdate{Description: set("x")}, `"1"`); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("stale If-Match = %v", err)
	}
	if _, err := f.groups.UpdateGroup(ctx, admin, g.ID, GroupUpdate{Name: set("READERS")}, ""); !errors.Is(err, ErrGroupNameTaken) {
		t.Errorf("taken = %v", err)
	}
	if _, err := f.groups.UpdateGroup(ctx, admin, g.ID, GroupUpdate{Name: null[string](), Description: null[string]()}, ""); !reflect.DeepEqual(fieldRules(err), []string{"name:not_nullable", "description:not_nullable"}) {
		t.Errorf("null = %v", err)
	}
	if _, err := f.groups.UpdateGroup(ctx, admin, 9999, GroupUpdate{Description: set("x")}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown = %v", err)
	}
	user := f.session(t, f.addUser(t, "plain@example.test", models.RoleUser))
	if _, err := f.groups.UpdateGroup(ctx, user, g.ID, GroupUpdate{Description: set("x")}, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}
	if err := f.groups.DeleteGroup(ctx, LocalActor(), g.ID, GroupDelete{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.groups.UpdateGroup(ctx, admin, g.ID, GroupUpdate{Description: set("x")}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted = %v", err)
	}
}

func TestDeleteGroup(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	admin := f.session(t, f.admin)
	ann := f.addUser(t, "ann@example.test", models.RoleUser)
	g := f.newGroup(t, "Editors", []string{models.PermissionOthersView}, ann.ID)
	other := f.newGroup(t, "Readers", nil)
	gone := f.newGroup(t, "Gone", nil)
	if err := f.groups.DeleteGroup(ctx, LocalActor(), gone.ID, GroupDelete{}, ""); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		in    GroupDelete
		code  string
		rules []string
	}{
		"bad items":           {GroupDelete{Items: "keep"}, CodeValidationFailed, []string{"items:invalid_format"}},
		"bad received":        {GroupDelete{Received: "keep"}, CodeValidationFailed, []string{"received:invalid_format"}},
		"to without transfer": {GroupDelete{Items: OwnedDelete, ToUserID: ann.ID}, CodeValidationFailed, []string{"items:not_allowed"}},
		"transfer without to": {GroupDelete{Items: OwnedTransfer}, CodeValidationFailed, []string{"to_user_id:required"}},
		"two destinations":    {GroupDelete{Items: OwnedTransfer, ToUserID: ann.ID, ToGroupID: other.ID}, CodeValidationFailed, []string{"to_user_id:not_allowed"}},
		"to itself":           {GroupDelete{Items: OwnedTransfer, ToGroupID: g.ID}, CodeValidationFailed, []string{"to_group_id:not_allowed"}},
		"to a deleted group":  {GroupDelete{Items: OwnedTransfer, ToGroupID: gone.ID}, CodeNotFound, nil},
		"unknown user":        {GroupDelete{Items: OwnedTransfer, ToUserEmail: "nobody@example.test"}, CodeNotFound, nil},
	} {
		err := f.groups.DeleteGroup(ctx, admin, g.ID, tc.in, "")
		if errCode(err) != tc.code || !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s: %v %v", name, err, fieldRules(err))
		}
	}
	if err := f.groups.DeleteGroup(ctx, admin, g.ID, GroupDelete{}, `"9"`); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("stale If-Match = %v", err)
	}

	// A completing upload of the group refuses the deletion; open ones are
	// aborted with it.
	completing := f.addGroupUpload(t, 1, ann.ID, g.ID)
	open := f.addGroupUpload(t, 2, ann.ID, g.ID)
	if _, err := f.db.Exec(`UPDATE upload_sessions SET status = 'completing' WHERE id = ?`, completing); err != nil {
		t.Fatal(err)
	}
	err := f.groups.DeleteGroup(ctx, admin, g.ID, GroupDelete{}, "")
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeStateConflict || se.Params["reason"] != ReasonUploadFinalizing || se.RetryAfter != 2 {
		t.Errorf("with a completing upload = %v", err)
	}
	if _, err := f.db.Exec(`UPDATE upload_sessions SET status = 'failed', error_code = 'x', finished_at = 2 WHERE id = ?`, completing); err != nil {
		t.Fatal(err)
	}

	// A link of the group needs items.
	link := models.FileRequest{RequestToken: strings.Repeat("a", 26), OwnerGroupID: &g.ID, Title: "Docs", CreatedAt: 1, UpdatedAt: 1}
	if err := models.InsertFileRequest(ctx, f.db, &link); err != nil {
		t.Fatal(err)
	}
	if err := f.groups.DeleteGroup(ctx, admin, g.ID, GroupDelete{}, ""); !reflect.DeepEqual(fieldRules(err), []string{"items:required"}) {
		t.Errorf("with a link = %v", err)
	}
	if f.uploadStatus(t, open) != "open:" {
		t.Errorf("a refused deletion aborted the upload: %s", f.uploadStatus(t, open))
	}
	if _, err := f.db.Exec(`UPDATE file_requests SET deleted_at = 3 WHERE id = ?`, link.ID); err != nil {
		t.Fatal(err)
	}

	f.addUserKey(t, ann.ID)
	f.addGroupKey(t, g.ID, ann.ID, ann.ID)
	f.clearAudit(t)
	if err := f.groups.DeleteGroup(ctx, admin, g.ID, GroupDelete{Items: OwnedTransfer, ToUserEmail: "Ann@example.test", Received: ReceivedMove}, `"1"`); err != nil {
		t.Fatalf("DeleteGroup = %v", err)
	}
	if f.uploadStatus(t, open) != "aborted:"+CodeUploadRevoked {
		t.Errorf("open upload = %s", f.uploadStatus(t, open))
	}
	want := ActionGroupDelete + ` {"items":"transfer","received":"move","to":{"id":` + strconv.FormatInt(ann.ID, 10) + `,"type":"user"}}`
	if f.lastAudit(t) != want {
		t.Errorf("audit = %s", f.lastAudit(t))
	}
	d, err := f.groups.GetGroup(ctx, admin, g.ID)
	if err != nil || d.DeletedAt == nil || d.MemberCount != 0 || len(d.Permissions) != 0 || d.E2EKey != nil {
		t.Errorf("deleted group = %+v, %v", d, err)
	}
	if n, _ := models.CountGroupsMembers(ctx, f.db, []int64{g.ID}); n[g.ID] != 0 {
		t.Errorf("members left: %d", n[g.ID])
	}
	if page, err := f.groups.ListGroupMembers(ctx, admin, g.ID, GroupMemberQuery{Limit: 10}); err != nil || len(page.Items) != 0 {
		t.Errorf("members of the deleted group = %+v, %v", page, err)
	}
	if err := f.groups.DeleteGroup(ctx, admin, g.ID, GroupDelete{}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete = %v", err)
	}
	if again, err := f.groups.CreateGroup(ctx, LocalActor(), GroupCreate{Name: set("editors")}); err != nil || again.ID == g.ID {
		t.Errorf("the name of a deleted group = %+v, %v", again, err)
	}
	user := f.session(t, ann)
	if err := f.groups.DeleteGroup(ctx, user, other.ID, GroupDelete{}, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}
}

func TestSetGroupPermissions(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	admin := f.session(t, f.admin)
	g := f.newGroup(t, "Editors", []string{models.PermissionRequestsCreate})

	f.clearAudit(t)
	got, err := f.groups.SetGroupPermissions(ctx, admin, g.ID, PermissionsInput{Permissions: set([]string{models.PermissionOthersManage})})
	if err != nil || !reflect.DeepEqual(got.Permissions, []string{models.PermissionOthersView, models.PermissionOthersManage}) {
		t.Fatalf("SetGroupPermissions = %+v, %v", got, err)
	}
	if f.lastAudit(t) != ActionGroupPermissions+` {"added":["others.view","others.manage"],"removed":["requests.create"]}` {
		t.Errorf("audit = %s", f.lastAudit(t))
	}
	f.clearAudit(t)
	if _, err := f.groups.SetGroupPermissions(ctx, admin, g.ID, PermissionsInput{Permissions: set([]string{models.PermissionOthersManage})}); err != nil || len(f.auditRows(t)) != 0 {
		t.Errorf("unchanged = %v, %v", err, f.actions(t))
	}
	if _, err := f.groups.SetGroupPermissions(ctx, admin, g.ID, PermissionsInput{Permissions: set([]string{})}); err != nil ||
		f.lastAudit(t) != ActionGroupPermissions+` {"added":[],"removed":["others.view","others.manage"]}` {
		t.Errorf("cleared = %v, %s", err, f.lastAudit(t))
	}
	for name, tc := range map[string]struct {
		in    PermissionsInput
		rules []string
	}{
		"admin":   {PermissionsInput{Permissions: set([]string{models.RoleAdmin})}, []string{"permissions:invalid_format"}},
		"unknown": {PermissionsInput{Permissions: set([]string{"files.delete"})}, []string{"permissions:invalid_format"}},
		"null":    {PermissionsInput{Permissions: null[[]string]()}, []string{"permissions:not_nullable"}},
		"absent":  {PermissionsInput{}, []string{"permissions:required"}},
	} {
		if _, err := f.groups.SetGroupPermissions(ctx, admin, g.ID, tc.in); !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s: %v", name, err)
		}
	}
	user := f.session(t, f.addUser(t, "plain@example.test", models.RoleUser))
	if _, err := f.groups.SetGroupPermissions(ctx, user, g.ID, PermissionsInput{Permissions: set([]string{})}); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}
	if _, err := f.groups.SetGroupPermissions(ctx, admin, 9999, PermissionsInput{Permissions: set([]string{})}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown group = %v", err)
	}
}

func TestGroupMembers(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	admin := f.session(t, f.admin)
	ann := f.addUser(t, "ann@example.test", models.RoleUser)
	bob := f.addUser(t, "bob@example.test", models.RoleUser)
	carl := f.addUser(t, "carl@example.test", models.RoleUser)
	gone := f.addUser(t, "gone@example.test", models.RoleUser)
	if err := models.MarkUserDeleted(ctx, f.db, gone.ID, 5); err != nil {
		t.Fatal(err)
	}
	g := f.newGroup(t, "Editors", nil)
	other := f.newGroup(t, "Readers", nil)

	f.clearAudit(t)
	m, err := f.groups.AddGroupMember(ctx, admin, g.ID, GroupMemberAdd{UserID: set(ann.ID)})
	if err != nil || m.ID != ann.ID || *m.Email != "ann@example.test" || m.E2EStatus != E2ENoKey {
		t.Errorf("AddGroupMember by id = %+v, %v", m, err)
	}
	if m, err := f.groups.AddGroupMember(ctx, admin, g.ID, GroupMemberAdd{Email: set("BOB@example.test")}); err != nil || m.ID != bob.ID {
		t.Errorf("AddGroupMember by email = %+v, %v", m, err)
	}
	if err := f.groups.PutGroupMember(ctx, admin, g.ID, carl.ID); err != nil {
		t.Errorf("PutGroupMember = %v", err)
	}
	if got := f.actions(t); !reflect.DeepEqual(got, []string{ActionGroupMemberAdd, ActionGroupMemberAdd, ActionGroupMemberAdd}) {
		t.Errorf("audit = %v", got)
	}
	f.clearAudit(t)
	if m, err := f.groups.AddGroupMember(ctx, admin, g.ID, GroupMemberAdd{UserID: set(ann.ID)}); err != nil || m.ID != ann.ID {
		t.Errorf("adding a member again = %+v, %v", m, err)
	}
	if err := f.groups.PutGroupMember(ctx, admin, g.ID, ann.ID); err != nil || len(f.auditRows(t)) != 0 {
		t.Errorf("putting a member again = %v, %v", err, f.actions(t))
	}
	for name, tc := range map[string]struct {
		in    GroupMemberAdd
		code  string
		rules []string
	}{
		"both":         {GroupMemberAdd{UserID: set(ann.ID), Email: set("ann@example.test")}, CodeValidationFailed, []string{"email:not_allowed"}},
		"none":         {GroupMemberAdd{}, CodeValidationFailed, []string{"user_id:required"}},
		"zero id":      {GroupMemberAdd{UserID: set(int64(0))}, CodeValidationFailed, []string{"user_id:invalid_format"}},
		"null id":      {GroupMemberAdd{UserID: null[int64]()}, CodeValidationFailed, []string{"user_id:not_nullable"}},
		"unknown id":   {GroupMemberAdd{UserID: set(int64(9999))}, CodeNotFound, nil},
		"deleted user": {GroupMemberAdd{UserID: set(gone.ID)}, CodeNotFound, nil},
		"bad email":    {GroupMemberAdd{Email: set("nope")}, CodeNotFound, nil},
	} {
		_, err := f.groups.AddGroupMember(ctx, admin, g.ID, tc.in)
		if errCode(err) != tc.code || !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s: %v %v", name, err, fieldRules(err))
		}
	}
	if err := f.groups.PutGroupMember(ctx, admin, 9999, ann.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown group = %v", err)
	}

	// The states of the end-to-end keys of the members.
	f.addUserKey(t, ann.ID)
	f.addUserKey(t, bob.ID)
	f.addGroupKey(t, g.ID, ann.ID, ann.ID)
	page, err := f.groups.ListGroupMembers(ctx, admin, g.ID, GroupMemberQuery{Limit: 2, WithTotal: true})
	if err != nil || len(page.Items) != 2 || page.NextCursor == nil || *page.Total != 3 ||
		page.Items[0].E2EStatus != E2EReady || page.Items[1].E2EStatus != E2EAwaitingShare {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	next, err := f.groups.ListGroupMembers(ctx, admin, g.ID, GroupMemberQuery{Limit: 2, Cursor: *page.NextCursor})
	if err != nil || len(next.Items) != 1 || next.Items[0].ID != carl.ID || next.Items[0].E2EStatus != E2ENoKey || next.NextCursor != nil {
		t.Errorf("second page = %+v, %v", next, err)
	}
	if _, err := f.groups.ListGroupMembers(ctx, admin, other.ID, GroupMemberQuery{Limit: 2, Cursor: *page.NextCursor}); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("cursor of another group = %v", err)
	}
	if _, err := f.groups.ListGroupMembers(ctx, admin, g.ID, GroupMemberQuery{Limit: 0}); !reflect.DeepEqual(fieldRules(err), []string{"limit:out_of_range"}) {
		t.Errorf("limit 0 = %v", err)
	}
	user := f.session(t, ann)
	if _, err := f.groups.ListGroupMembers(ctx, user, g.ID, GroupMemberQuery{Limit: 2}); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}

	// Removing a member aborts its uploads for the group and, when it held a
	// share of the key, marks the group for a new key.
	upload := f.addGroupUpload(t, 1, ann.ID, g.ID)
	bobUpload := f.addGroupUpload(t, 2, bob.ID, g.ID)
	f.clearAudit(t)
	if err := f.groups.RemoveGroupMember(ctx, admin, g.ID, bob.ID, false); err != nil {
		t.Fatalf("RemoveGroupMember without a share = %v", err)
	}
	if f.lastAudit(t) != ActionGroupMemberRemove+` {"key_shares_removed":false,"user_id":`+strconv.FormatInt(bob.ID, 10)+`}` {
		t.Errorf("audit = %s", f.lastAudit(t))
	}
	if d, _ := f.groups.GetGroup(ctx, admin, g.ID); d.E2ERekeySuggestedAt != nil {
		t.Error("removing a member without a share marked the group")
	}
	if f.uploadStatus(t, bobUpload) != "aborted:"+CodeUploadRevoked || f.uploadStatus(t, upload) != "open:" {
		t.Errorf("uploads = %s, %s", f.uploadStatus(t, bobUpload), f.uploadStatus(t, upload))
	}
	if err := f.groups.RemoveGroupMember(ctx, admin, g.ID, ann.ID, false); err != nil {
		t.Fatalf("RemoveGroupMember = %v", err)
	}
	if f.lastAudit(t) != ActionGroupMemberRemove+` {"key_shares_removed":true,"user_id":`+strconv.FormatInt(ann.ID, 10)+`}` {
		t.Errorf("audit = %s", f.lastAudit(t))
	}
	d, err := f.groups.GetGroup(ctx, admin, g.ID)
	if err != nil || d.E2ERekeySuggestedAt == nil || d.E2EKeyHolders != 0 || d.MemberCount != 1 {
		t.Errorf("group after the removal = %+v, %v", d, err)
	}
	if f.uploadStatus(t, upload) != "aborted:"+CodeUploadRevoked {
		t.Errorf("upload of the removed member = %s", f.uploadStatus(t, upload))
	}
	if err := f.groups.RemoveGroupMember(ctx, admin, g.ID, ann.ID, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing a user who is not a member = %v", err)
	}
	if err := f.groups.RemoveGroupMember(ctx, user, g.ID, carl.ID, false); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}
}

func TestGroupDetailAndList(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	admin := f.session(t, f.admin)
	ann := f.addUser(t, "ann@example.test", models.RoleUser)
	g := f.newGroup(t, "Editors", []string{models.PermissionLogsView}, ann.ID)
	for _, name := range []string{"alpha", "Beta", "gamma"} {
		f.newGroup(t, name, nil)
	}
	f.addUserKey(t, ann.ID)
	key := f.addGroupKey(t, g.ID, ann.ID, ann.ID)

	d, err := f.groups.GetGroup(ctx, admin, g.ID)
	want := &GroupE2EKey{
		GroupKeyID: key.ID, PublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey),
		Fingerprint: security.KeyFingerprint(key.PublicKey),
	}
	if err != nil || !reflect.DeepEqual(d.E2EKey, want) || d.E2EKeyHolders != 1 || d.MemberCount != 1 ||
		!reflect.DeepEqual(d.Permissions, []string{models.PermissionLogsView}) {
		t.Errorf("GetGroup = %+v, %v", d, err)
	}
	if _, err := f.groups.GetGroup(ctx, admin, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown = %v", err)
	}

	var seen []string
	query := GroupQuery{Limit: 3, WithTotal: true}
	for page := 0; ; page++ {
		got, err := f.groups.ListGroups(ctx, admin, query)
		if err != nil {
			t.Fatalf("page %d = %v", page, err)
		}
		if got.Total == nil || *got.Total != 4 {
			t.Errorf("total = %v", got.Total)
		}
		for _, g := range got.Items {
			seen = append(seen, g.Name)
		}
		if got.NextCursor == nil {
			break
		}
		query.Cursor = *got.NextCursor
	}
	if !reflect.DeepEqual(seen, []string{"alpha", "Beta", "Editors", "gamma"}) {
		t.Errorf("pages = %v", seen)
	}
	got, err := f.groups.ListGroups(ctx, admin, GroupQuery{Limit: 10, Q: " ＥDIT"})
	if err != nil || len(got.Items) != 1 || got.Items[0].ID != g.ID || got.Items[0].MemberCount != 1 {
		t.Errorf("q = %+v, %v", got, err)
	}
	first, _ := f.groups.ListGroups(ctx, admin, GroupQuery{Limit: 1})
	if _, err := f.groups.ListGroups(ctx, admin, GroupQuery{Limit: 1, Q: "a", Cursor: *first.NextCursor}); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("cursor of other conditions = %v", err)
	}
	if _, err := f.groups.ListGroups(ctx, admin, GroupQuery{Limit: 1, Q: strings.Repeat("q", 65)}); !reflect.DeepEqual(fieldRules(err), []string{"q:too_long"}) {
		t.Errorf("long q = %v", err)
	}
	if _, err := f.groups.ListGroups(ctx, f.session(t, ann), GroupQuery{Limit: 1}); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}
}

func TestLookupGroup(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	plain := f.addUser(t, "plain@example.test", models.RoleUser)
	member := f.addUser(t, "member@example.test", models.RoleUser)
	g := f.newGroup(t, "Editors", nil, member.ID)
	other := f.newGroup(t, "Readers", nil)

	actor := f.session(t, plain)
	if _, err := f.groups.LookupGroup(ctx, actor, "Editors"); !errors.Is(err, ErrForbidden) {
		t.Errorf("without the right = %v", err)
	}
	if _, err := f.groups.LookupGroup(ctx, actor, " "); !reflect.DeepEqual(fieldRules(err), []string{"name:required"}) {
		t.Errorf("empty = %v", err)
	}
	if _, err := f.groups.LookupGroup(ctx, actor, strings.Repeat("n", 65)); !reflect.DeepEqual(fieldRules(err), []string{"name:too_long"}) {
		t.Errorf("long = %v", err)
	}

	// A member finds its own group and, as a member of a group, others.
	in := f.session(t, member)
	if got, err := f.groups.LookupGroup(ctx, in, " EDITORS "); err != nil || got.ID != g.ID || got.Name != "Editors" {
		t.Errorf("own group = %+v, %v", got, err)
	}
	if got, err := f.groups.LookupGroup(ctx, in, "ｒｅａｄｅｒｓ"); err != nil || got.ID != other.ID {
		t.Errorf("other group = %+v, %v", got, err)
	}

	if err := models.GrantUserPermission(ctx, f.db, plain.ID, models.PermissionSharedView, 1); err != nil {
		t.Fatal(err)
	}
	actor = f.session(t, plain)
	if got, err := f.groups.LookupGroup(ctx, actor, "readers"); err != nil || got.ID != other.ID {
		t.Errorf("with shared.view = %+v, %v", got, err)
	}
	if _, err := f.groups.LookupGroup(ctx, actor, "nothing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown = %v", err)
	}
	if err := f.groups.DeleteGroup(ctx, LocalActor(), other.ID, GroupDelete{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.groups.LookupGroup(ctx, actor, "readers"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted = %v", err)
	}
	var err error
	for range security.LookupLimit {
		if _, err = f.groups.LookupGroup(ctx, actor, "Editors"); err != nil {
			break
		}
	}
	if errCode(err) != CodeRateLimited {
		t.Errorf("after the limit = %v", err)
	}
	if _, err := f.groups.LookupGroup(ctx, in, "editors"); err != nil {
		t.Errorf("own group of another user after the limit of the first = %v", err)
	}
	if got, err := f.groups.LookupGroup(ctx, LocalActor(), "Editors"); err != nil || got.ID != g.ID {
		t.Errorf("local = %+v, %v", got, err)
	}
}

func TestListMyGroups(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	ann := f.addUser(t, "ann@example.test", models.RoleUser)
	bob := f.addUser(t, "bob@example.test", models.RoleUser)
	g := f.newGroup(t, "Zeta", []string{models.PermissionSharedManage}, ann.ID, bob.ID)
	h := f.newGroup(t, "alpha", nil, ann.ID, f.admin.ID)
	f.newGroup(t, "Others", nil, bob.ID)
	f.addUserKey(t, ann.ID)
	key := f.addGroupKey(t, g.ID, ann.ID, ann.ID)

	got, err := f.groups.ListMyGroups(ctx, f.session(t, ann))
	if err != nil || len(got.Items) != 2 || got.Items[0].ID != h.ID || got.Items[1].ID != g.ID {
		t.Fatalf("ListMyGroups = %+v, %v", got, err)
	}
	z := got.Items[1]
	if !reflect.DeepEqual(z.Permissions, []string{models.PermissionSharedView, models.PermissionSharedManage}) ||
		z.E2EKey == nil || z.E2EKey.GroupKeyID != key.ID || z.E2EKeyHolders != 1 ||
		!reflect.DeepEqual(z.Members, []MemberUser{{ID: ann.ID, DisplayName: ann.DisplayName}, {ID: bob.ID, DisplayName: bob.DisplayName}}) {
		t.Errorf("group = %+v", z)
	}
	if got.Items[0].E2EKey != nil || len(got.Items[0].Permissions) != 0 {
		t.Errorf("group without a key = %+v", got.Items[0])
	}
	mine, err := f.groups.ListMyGroups(ctx, f.session(t, f.admin))
	if err != nil || len(mine.Items) != 1 || mine.Items[0].Members[0].Email != "admin@example.test" {
		t.Errorf("for an administrator = %+v, %v", mine, err)
	}
	if none, err := f.groups.ListMyGroups(ctx, f.session(t, f.addUser(t, "c@example.test", models.RoleUser))); err != nil || none.Items == nil || len(none.Items) != 0 {
		t.Errorf("without groups = %+v, %v", none, err)
	}
	if _, err := f.groups.ListMyGroups(ctx, LocalActor()); err == nil {
		t.Error("the CLI in local mode has no groups of its own")
	}
}

func TestGroupPermissionsTakeEffect(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	ann := f.addUser(t, "ann@example.test", models.RoleUser)
	if err := models.GrantUserPermission(ctx, f.db, ann.ID, models.PermissionRequestsCreate, 1); err != nil {
		t.Fatal(err)
	}
	g := f.newGroup(t, "Editors", []string{models.PermissionOthersManage}, ann.ID)
	actor := f.session(t, ann)
	want := []string{models.PermissionRequestsCreate, models.PermissionOthersView, models.PermissionOthersManage}
	if !reflect.DeepEqual(actor.Permissions, orderPermissions(want)) || !reflect.DeepEqual(actor.GroupIDs, []int64{g.ID}) {
		t.Errorf("access = %v %v", actor.Permissions, actor.GroupIDs)
	}
	if err := f.groups.RemoveGroupMember(ctx, LocalActor(), g.ID, ann.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := LoadAccess(ctx, f.db, actor); err != nil || !reflect.DeepEqual(actor.Permissions, []string{models.PermissionRequestsCreate}) || len(actor.GroupIDs) != 0 {
		t.Errorf("access after the removal = %v %v, %v", actor.Permissions, actor.GroupIDs, err)
	}

	// A user deleted after the authentication cannot write.
	second := f.addUser(t, "second@example.test", models.RoleAdmin)
	admin := f.session(t, second)
	if err := models.MarkUserDeleted(ctx, f.db, second.ID, 9); err != nil {
		t.Fatal(err)
	}
	if _, err := f.groups.UpdateGroup(ctx, admin, g.ID, GroupUpdate{Description: set("x")}, ""); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("by a deleted administrator = %v", err)
	}
}

func TestDeleteUserMarksGroupKeys(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	ann := f.addUser(t, "ann@example.test", models.RoleUser)
	bob := f.addUser(t, "bob@example.test", models.RoleUser)
	held := f.newGroup(t, "Held", nil, ann.ID, bob.ID)
	plain := f.newGroup(t, "Plain", nil, ann.ID, bob.ID)
	f.addUserKey(t, ann.ID)
	f.addGroupKey(t, held.ID, bob.ID, ann.ID)
	if err := f.users.DeleteUser(ctx, LocalActor(), ann.ID, UserDelete{}, ""); err != nil {
		t.Fatal(err)
	}
	if g, _ := models.GetGroup(ctx, f.db, held.ID); g.E2ERekeySuggestedAt == nil {
		t.Error("the group whose key the user held is not marked")
	}
	if g, _ := models.GetGroup(ctx, f.db, plain.ID); g.E2ERekeySuggestedAt != nil {
		t.Error("a group without a share of the user is marked")
	}
}
