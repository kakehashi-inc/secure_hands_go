package models_test

import (
	"reflect"
	"slices"
	"testing"

	"secure_hands/app/models"
)

func TestSaveUserAndList(t *testing.T) {
	db := openDB(t)
	id := newUser(t, db, "alice@example.test", models.RoleUser)
	newUser(t, db, "bob@example.test", models.RoleUser)
	carol := newUser(t, db, "carol@example.test", models.RoleUser)
	mustExec(t, db, `UPDATE users SET display_name = 'Ab Bob' WHERE id = ?`, carol)

	u, _ := models.GetUser(ctx, db, id)
	stale := u
	u.DisplayName, u.Theme = "Alice", models.ThemeDark
	if ok, err := models.SaveUser(ctx, db, &u, 50); !ok || err != nil || u.RowVersion != 2 || u.UpdatedAt != 50 {
		t.Fatalf("SaveUser = %v, %v, %+v", ok, err, u)
	}
	if got, _ := models.GetUser(ctx, db, id); got.DisplayName != "Alice" || got.Theme != models.ThemeDark || got.RowVersion != 2 {
		t.Errorf("stored = %+v", got)
	}
	if ok, err := models.SaveUser(ctx, db, &stale, 60); ok || err != nil {
		t.Errorf("SaveUser of a stale row = %v, %v", ok, err)
	}
	if err := models.SetUserLastLogin(ctx, db, id, 70); err != nil {
		t.Fatal(err)
	}
	if got, _ := models.GetUser(ctx, db, id); got.LastLoginAt == nil || *got.LastLoginAt != 70 || got.RowVersion != 2 {
		t.Errorf("last login = %+v", got)
	}

	emails := func(f models.UserFilter, after int64, limit int) []string {
		t.Helper()
		users, err := models.ListUsers(ctx, db, f, after, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, u := range users {
			out = append(out, u.Email)
		}
		return out
	}
	if got := emails(models.UserFilter{Contains: "bob"}, 0, 10); !reflect.DeepEqual(got, []string{"bob@example.test", "carol@example.test"}) {
		t.Errorf("contains bob = %v", got)
	}
	if got := emails(models.UserFilter{}, id, 1); !reflect.DeepEqual(got, []string{"bob@example.test"}) {
		t.Errorf("after the first = %v", got)
	}
	if err := models.MarkUserDeleted(ctx, db, carol, 80); err != nil {
		t.Fatal(err)
	}
	if got := emails(models.UserFilter{Deleted: true}, 0, 10); !reflect.DeepEqual(got, []string{"carol@example.test"}) {
		t.Errorf("deleted = %v", got)
	}
	if n, err := models.CountUsers(ctx, db, models.UserFilter{}); n != 2 || err != nil {
		t.Errorf("CountUsers = %d, %v", n, err)
	}
	u, _ = models.GetUser(ctx, db, carol)
	if ok, err := models.SaveUser(ctx, db, &u, 90); ok || err != nil {
		t.Errorf("SaveUser of a deleted user = %v, %v", ok, err)
	}
}

func TestUserAccessQueries(t *testing.T) {
	db := openDB(t)
	user := newUser(t, db, "user@example.test", models.RoleUser)
	other := newUser(t, db, "other@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")
	second := newGroup(t, db, "Authors")
	for _, g := range []int64{group, second} {
		if err := models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: g, UserID: user, AddedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{models.PermissionOthersManage, models.PermissionRequestsCreate} {
		if err := models.GrantUserPermission(ctx, db, user, p, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := models.GrantGroupPermission(ctx, db, group, models.PermissionLogsView, 1); err != nil {
		t.Fatal(err)
	}

	if ids, err := models.ListUserGroupIDs(ctx, db, user); err != nil || !reflect.DeepEqual(ids, []int64{group, second}) {
		t.Errorf("ListUserGroupIDs = %v, %v", ids, err)
	}
	groups, err := models.ListUsersGroups(ctx, db, []int64{user, other})
	if err != nil || len(groups[user]) != 2 || groups[user][0].Name != "Authors" || len(groups[other]) != 0 {
		t.Errorf("ListUsersGroups = %+v, %v", groups, err)
	}
	if gp, err := models.ListUserGroupPermissions(ctx, db, user); err != nil || len(gp) != 1 || gp[0].GroupID != group {
		t.Errorf("ListUserGroupPermissions = %+v, %v", gp, err)
	}
	effective, err := models.ListUserEffectivePermissions(ctx, db, user)
	slices.Sort(effective)
	want := []string{models.PermissionLogsView, models.PermissionOthersManage, models.PermissionOthersView, models.PermissionRequestsCreate}
	slices.Sort(want)
	if err != nil || !reflect.DeepEqual(effective, want) {
		t.Errorf("ListUserEffectivePermissions = %v, %v", effective, err)
	}
	removed, err := models.DeleteUserPermissions(ctx, db, user)
	if err != nil || len(removed) != 3 || count(t, db, `SELECT COUNT(*) FROM user_permissions WHERE user_id = ?`, user) != 0 {
		t.Errorf("DeleteUserPermissions = %v, %v", removed, err)
	}

	// Links: owned through a group, and as a member.
	for _, check := range []func() (bool, error){
		func() (bool, error) { return models.OwnsFileRequest(ctx, db, user) },
		func() (bool, error) { return models.HasRequestAccess(ctx, db, user) },
		func() (bool, error) { return models.HasRequestAccess(ctx, db, other) },
	} {
		if ok, err := check(); ok || err != nil {
			t.Errorf("without links = %v, %v", ok, err)
		}
	}
	req := newFileRequest(t, db, 1, nil, &group)
	if ok, err := models.OwnsFileRequest(ctx, db, user); !ok || err != nil {
		t.Errorf("OwnsFileRequest through a group = %v, %v", ok, err)
	}
	if err := models.InsertFileRequestMember(ctx, db, models.FileRequestMember{FileRequestID: req, UserID: other, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if ok, err := models.HasRequestAccess(ctx, db, other); !ok || err != nil {
		t.Errorf("HasRequestAccess of a member = %v, %v", ok, err)
	}
	if ok, err := models.OwnsFileRequest(ctx, db, other); ok || err != nil {
		t.Errorf("OwnsFileRequest of a member = %v, %v", ok, err)
	}
	mustExec(t, db, `UPDATE file_requests SET deleted_at = 5 WHERE id = ?`, req)
	if ok, err := models.HasRequestAccess(ctx, db, other); ok || err != nil {
		t.Errorf("HasRequestAccess of a deleted link = %v, %v", ok, err)
	}

	blob := newBlob(t, db, 1, 10)
	newFile(t, db, 1, blob, 10, user)
	newFile(t, db, 2, blob, 10, user)
	if counts, err := models.CountUsersSentFiles(ctx, db, []int64{user, other}); err != nil || counts[user] != 2 || counts[other] != 0 {
		t.Errorf("CountUsersSentFiles = %v, %v", counts, err)
	}
}

func TestUserSessionsAndUploads(t *testing.T) {
	db := openDB(t)
	user := newUser(t, db, "user@example.test", models.RoleUser)
	other := newUser(t, db, "other@example.test", models.RoleUser)
	mine := addSession(t, db, user, 1, models.SessionActive, 10)
	theirs := addSession(t, db, other, 2, models.SessionActive, 10)

	if ok, err := models.DeleteUserSession(ctx, db, user, theirs.ID); ok || err != nil {
		t.Errorf("DeleteUserSession of another user = %v, %v", ok, err)
	}
	if ok, err := models.DeleteUserSession(ctx, db, user, mine.ID); !ok || err != nil {
		t.Errorf("DeleteUserSession = %v, %v", ok, err)
	}

	open := userUpload(1, user)
	if err := models.InsertUploadSession(ctx, db, &open); err != nil {
		t.Fatal(err)
	}
	done := userUpload(2, user)
	if err := models.InsertUploadSession(ctx, db, &done); err != nil {
		t.Fatal(err)
	}
	if ok, err := models.FinishUploadSession(ctx, db, done.ID, models.UploadCompleted, nil, 5); !ok || err != nil {
		t.Fatalf("FinishUploadSession = %v, %v", ok, err)
	}
	if n, err := models.AbortUserUploadSessions(ctx, db, user, 20); n != 1 || err != nil {
		t.Errorf("AbortUserUploadSessions = %d, %v", n, err)
	}
	if got, _ := models.GetUploadSession(ctx, db, open.ID); got.Status != models.UploadAborted || got.FinishedAt == nil || *got.FinishedAt != 20 {
		t.Errorf("aborted = %+v", got)
	}
}
