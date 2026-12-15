package models_test

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"secure_hands/app/models"
)

func TestGroupNameChecks(t *testing.T) {
	db := openDB(t)
	id := newGroup(t, db, "Editors")
	if g, err := models.GetActiveGroupByNameFold(ctx, db, "editors"); err != nil || g.ID != id || g.RowVersion != 1 {
		t.Errorf("GetActiveGroupByNameFold = %+v, %v", g, err)
	}
	for _, g := range []models.Group{
		{Name: "12345", NameFold: "12345"},             // digits only
		{Name: "a@b", NameFold: "a@b"},                 // contains @
		{Name: "\uff11\uff12", NameFold: "12"},         // full-width digits fold to digits
		{Name: "x\uff20y", NameFold: "x@y"},            // full-width @ folds to @
		{Name: "", NameFold: ""},                       // empty
		{Name: strings.Repeat("a", 65), NameFold: "x"}, // too long
	} {
		g.CreatedAt, g.UpdatedAt = 1, 1
		if err := models.InsertGroup(ctx, db, &g); !models.IsCheckViolation(err) {
			t.Errorf("InsertGroup(%q, %q) = %v, want a CHECK constraint failure", g.Name, g.NameFold, err)
		}
	}
	dup := models.Group{Name: "EDITORS", NameFold: "editors", CreatedAt: 1, UpdatedAt: 1}
	if err := models.InsertGroup(ctx, db, &dup); !models.IsUniqueViolation(err) {
		t.Errorf("duplicate name_fold = %v", err)
	}
	if list, err := models.ListActiveGroups(ctx, db); err != nil || len(list) != 1 {
		t.Errorf("ListActiveGroups = %v, %v", list, err)
	}
}

func TestGroupDeletion(t *testing.T) {
	db := openDB(t)
	newUser(t, db, "admin@example.test", models.RoleAdmin)
	member := newUser(t, db, "member@example.test", models.RoleUser)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")

	if err := models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: group, UserID: member, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := models.GrantGroupPermission(ctx, db, group, models.PermissionOthersManage, 1); err != nil {
		t.Fatal(err)
	}
	if perms, err := models.ListGroupPermissions(ctx, db, group); err != nil || len(perms) != 2 {
		t.Errorf("group permissions = %+v, %v", perms, err)
	}
	expectReason(t, models.RevokeGroupPermission(ctx, db, group, models.PermissionOthersView), models.ReasonViewRequiredByManage)
	gk := models.GroupE2EKey{GroupID: group, PublicKey: publicKey(1), CreatedByUserID: member, CreatedAt: 1}
	if err := models.InsertGroupE2EKey(ctx, db, &gk); err != nil {
		t.Fatal(err)
	}
	req := newFileRequest(t, db, 1, &owner, nil)
	if err := models.InsertFileRequestMemberGroup(ctx, db, models.FileRequestMemberGroup{FileRequestID: req, GroupID: group, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	rk := models.FileRequestKey{FileRequestID: &req, PublicKey: publicKey(2), CreatedByUserID: owner, CreatedAt: 1}
	if err := models.InsertFileRequestKey(ctx, db, &rk); err != nil {
		t.Fatal(err)
	}
	share := models.FileRequestKeyShare{FileRequestKeyID: rk.ID, GroupID: &group, GroupKeyID: &gk.ID,
		WrappedByUserID: owner, WrappedPrivateKey: wrapped(126, 1), CreatedAt: 1}
	if err := models.InsertFileRequestKeyShare(ctx, db, &share); err != nil {
		t.Fatal(err)
	}

	// A group that owns a file outside the deletion grace period, a link or
	// an open upload cannot be deleted.
	blob := newBlob(t, db, 1, 10)
	f := sentFile(1, blob, 10, owner)
	f.OwnerUserID, f.OwnerGroupID = nil, &group
	if err := models.InsertFile(ctx, db, &f); err != nil {
		t.Fatal(err)
	}
	expectReason(t, models.MarkGroupDeleted(ctx, db, group, 50), models.ReasonGroupInUse)
	mustExec(t, db, `UPDATE files SET deleted_at = 40 WHERE id = ?`, f.ID)
	groupReq := newFileRequest(t, db, 2, nil, &group)
	expectReason(t, models.MarkGroupDeleted(ctx, db, group, 50), models.ReasonGroupInUse)
	mustExec(t, db, `UPDATE file_requests SET deleted_at = 40 WHERE id = ?`, groupReq)
	up := userUpload(1, member)
	up.OwnerGroupID = &group
	if err := models.InsertUploadSession(ctx, db, &up); err != nil {
		t.Fatal(err)
	}
	expectReason(t, models.MarkGroupDeleted(ctx, db, group, 50), models.ReasonGroupInUse)
	if ok, err := models.FinishUploadSession(ctx, db, up.ID, models.UploadAborted, nil, 45); err != nil || !ok {
		t.Fatalf("FinishUploadSession = %v, %v", ok, err)
	}

	if err := models.MarkGroupDeleted(ctx, db, group, 50); err != nil {
		t.Fatalf("MarkGroupDeleted = %v", err)
	}
	for table, query := range map[string]string{
		"group_members":              `SELECT count(*) FROM group_members WHERE group_id = ?`,
		"group_permissions":          `SELECT count(*) FROM group_permissions WHERE group_id = ?`,
		"file_request_member_groups": `SELECT count(*) FROM file_request_member_groups WHERE group_id = ?`,
		"file_request_key_shares":    `SELECT count(*) FROM file_request_key_shares WHERE group_id = ?`,
		"active group keys":          `SELECT count(*) FROM group_e2e_keys WHERE group_id = ? AND retired_at IS NULL`,
	} {
		if n := count(t, db, query, group); n != 0 {
			t.Errorf("%s of the deleted group = %d", table, n)
		}
	}
	if k, err := models.GetGroupE2EKey(ctx, db, gk.ID); err != nil || k.RetiredAt == nil || *k.RetiredAt != 50 {
		t.Errorf("group key after the deletion = %+v, %v", k, err)
	}

	// Nothing can be added to, moved to or restored into a deleted group.
	expectReason(t, models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: group, UserID: owner, AddedAt: 2}), models.ReasonGroupDeleted)
	expectReason(t, models.GrantGroupPermission(ctx, db, group, models.PermissionLogsView, 2), models.ReasonGroupDeleted)
	expectReason(t, models.InsertFileRequestMemberGroup(ctx, db, models.FileRequestMemberGroup{FileRequestID: req, GroupID: group, AddedAt: 2}), models.ReasonGroupDeleted)
	err := models.InsertGroupE2EKey(ctx, db, &models.GroupE2EKey{GroupID: group, PublicKey: publicKey(3), CreatedByUserID: member, CreatedAt: 2})
	expectReason(t, err, models.ReasonGroupDeleted)
	_, err = db.ExecContext(ctx, `UPDATE files SET deleted_at = NULL WHERE id = ?`, f.ID)
	expectReason(t, err, models.ReasonGroupDeleted)
	_, err = db.ExecContext(ctx, `UPDATE file_requests SET deleted_at = NULL WHERE id = ?`, groupReq)
	expectReason(t, err, models.ReasonGroupDeleted)
	f2 := sentFile(2, blob, 10, owner)
	f2.OwnerUserID, f2.OwnerGroupID = nil, &group
	expectReason(t, models.InsertFile(ctx, db, &f2), models.ReasonGroupDeleted)
	up2 := userUpload(2, member)
	up2.OwnerGroupID = &group
	expectReason(t, models.InsertUploadSession(ctx, db, &up2), models.ReasonGroupDeleted)

	// Deletion is final and the row stays.
	_, err = db.ExecContext(ctx, `UPDATE groups SET deleted_at = NULL WHERE id = ?`, group)
	expectReason(t, err, models.ReasonGroupDeletionFinal)
	_, err = db.ExecContext(ctx, `DELETE FROM groups WHERE id = ?`, group)
	expectReason(t, err, models.ReasonGroupUndeletable)
}

func TestGroupKeyShares(t *testing.T) {
	db := openDB(t)
	member := newUser(t, db, "member@example.test", models.RoleUser)
	outsider := newUser(t, db, "outsider@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")
	other := newGroup(t, db, "Others")
	if err := models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: group, UserID: member, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if list, err := models.ListUserGroupMemberships(ctx, db, member); err != nil || len(list) != 1 || list[0].GroupID != group {
		t.Errorf("ListUserGroupMemberships = %+v, %v", list, err)
	}
	gk := models.GroupE2EKey{GroupID: group, PublicKey: publicKey(1), CreatedByUserID: member, CreatedAt: 1}
	if err := models.InsertGroupE2EKey(ctx, db, &gk); err != nil {
		t.Fatal(err)
	}
	second := models.GroupE2EKey{GroupID: group, PublicKey: publicKey(2), CreatedByUserID: member, CreatedAt: 2}
	if err := models.InsertGroupE2EKey(ctx, db, &second); !models.IsUniqueViolation(err) {
		t.Errorf("a second active generation = %v", err)
	}
	foreign := models.GroupE2EKey{GroupID: other, PublicKey: publicKey(3), PrevKeyID: &gk.ID,
		PrevPrivateWrapped: wrapped(126, 1), CreatedByUserID: member, CreatedAt: 2}
	expectReason(t, models.InsertGroupE2EKey(ctx, db, &foreign), models.ReasonGroupKeyMismatch)
	halfChain := models.GroupE2EKey{GroupID: other, PublicKey: publicKey(3), PrevPrivateWrapped: wrapped(126, 1),
		CreatedByUserID: member, CreatedAt: 2}
	expectCheck(t, models.InsertGroupE2EKey(ctx, db, &halfChain))
	_, err := db.ExecContext(ctx, `UPDATE group_e2e_keys SET group_id = ? WHERE id = ?`, other, gk.ID)
	expectReason(t, err, models.ReasonRowKeyImmutable)

	share := func(keyID, userID int64) models.GroupE2EKeyShare {
		return models.GroupE2EKeyShare{GroupE2EKeyID: keyID, UserID: userID, WrappedByUserID: member,
			WrappedPrivateKey: wrapped(126, 1), CreatedAt: 1}
	}
	if err := models.InsertGroupE2EKeyShare(ctx, db, share(gk.ID, member)); err != nil {
		t.Fatal(err)
	}
	expectReason(t, models.InsertGroupE2EKeyShare(ctx, db, share(gk.ID, outsider)), models.ReasonNotGroupMember)
	if list, err := models.ListGroupE2EKeyShares(ctx, db, gk.ID); err != nil || len(list) != 1 {
		t.Errorf("ListGroupE2EKeyShares = %+v, %v", list, err)
	}

	// Removing a member removes the member's shares.
	if err := models.DeleteGroupMember(ctx, db, group, member); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM group_e2e_key_shares`); n != 0 {
		t.Errorf("shares after removing the member = %d", n)
	}
	if err := models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: group, UserID: member, AddedAt: 3}); err != nil {
		t.Fatal(err)
	}
	if err := models.RetireGroupE2EKey(ctx, db, gk.ID, 4); err != nil {
		t.Fatal(err)
	}
	expectReason(t, models.InsertGroupE2EKeyShare(ctx, db, share(gk.ID, member)), models.ReasonGroupKeyRetired)
}

func TestDeletedGroupKeyChainIsRemovedInOneStatement(t *testing.T) {
	db := openDB(t)
	newUser(t, db, "admin@example.test", models.RoleAdmin)
	member := newUser(t, db, "member@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")
	var prev *int64
	var ids []int64
	for i := range 4 {
		k := models.GroupE2EKey{GroupID: group, PublicKey: publicKey(byte(i)), CreatedByUserID: member, CreatedAt: int64(i)}
		if prev != nil {
			k.PrevKeyID, k.PrevPrivateWrapped = prev, wrapped(126, byte(i))
		}
		if err := models.InsertGroupE2EKey(ctx, db, &k); err != nil {
			t.Fatal(err)
		}
		if i < 3 {
			if err := models.RetireGroupE2EKey(ctx, db, k.ID, int64(i)+1); err != nil {
				t.Fatal(err)
			}
		}
		prev = &k.ID
		ids = append(ids, k.ID)
	}
	if list, err := models.ListGroupE2EKeys(ctx, db, group); err != nil || len(list) != 4 {
		t.Fatalf("ListGroupE2EKeys = %d, %v", len(list), err)
	}
	if active, err := models.GetActiveGroupE2EKey(ctx, db, group); err != nil || active.ID != ids[3] {
		t.Errorf("GetActiveGroupE2EKey = %+v, %v", active, err)
	}

	// The generations of a group that is not deleted stay.
	if err := models.DeleteDeletedGroupE2EKeys(ctx, db, group); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM group_e2e_keys`); n != 4 {
		t.Errorf("generations of an active group after the delete = %d", n)
	}
	// Deleting a single generation in the middle of the chain is refused.
	if _, err := db.ExecContext(ctx, `DELETE FROM group_e2e_keys WHERE id = ?`, ids[1]); !models.IsForeignKeyViolation(err) {
		t.Errorf("deleting a generation that the next one points to = %v", err)
	}

	if err := models.MarkGroupDeleted(ctx, db, group, 9); err != nil {
		t.Fatal(err)
	}
	if err := models.DeleteDeletedGroupE2EKeys(ctx, db, group); err != nil {
		t.Fatalf("DeleteDeletedGroupE2EKeys = %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM group_e2e_keys`); n != 0 {
		t.Errorf("generations left = %d", n)
	}
}

func TestGroupListAndSave(t *testing.T) {
	db := openDB(t)
	newUser(t, db, "admin@example.test", models.RoleAdmin)
	beta := newGroup(t, db, "Beta")
	alpha := newGroup(t, db, "alpha")
	newGroup(t, db, "Gamma set")
	gone := newGroup(t, db, "Alphabet")
	if err := models.MarkGroupDeleted(ctx, db, gone, 5); err != nil {
		t.Fatal(err)
	}
	names := func(groups []models.Group) []string {
		var out []string
		for _, g := range groups {
			out = append(out, g.Name)
		}
		return out
	}
	list, err := models.ListGroups(ctx, db, models.GroupFilter{}, "", 0, 10)
	if err != nil || !slices.Equal(names(list), []string{"alpha", "Beta", "Gamma set"}) {
		t.Errorf("ListGroups = %v, %v", names(list), err)
	}
	list, err = models.ListGroups(ctx, db, models.GroupFilter{}, "alpha", alpha, 10)
	if err != nil || !slices.Equal(names(list), []string{"Beta", "Gamma set"}) {
		t.Errorf("ListGroups after alpha = %v, %v", names(list), err)
	}
	list, err = models.ListGroups(ctx, db, models.GroupFilter{Contains: "a"}, "", 0, 1)
	if err != nil || !slices.Equal(names(list), []string{"alpha"}) {
		t.Errorf("ListGroups limited = %v, %v", names(list), err)
	}
	list, err = models.ListGroups(ctx, db, models.GroupFilter{Deleted: true, Contains: "alpha"}, "", 0, 10)
	if err != nil || len(list) != 1 || list[0].ID != gone || list[0].DeletedAt == nil {
		t.Errorf("deleted groups = %+v, %v", list, err)
	}
	if n, err := models.CountGroups(ctx, db, models.GroupFilter{Contains: "ta"}); err != nil || n != 1 {
		t.Errorf("CountGroups(ta) = %d, %v", n, err)
	}

	g, err := models.GetGroup(ctx, db, beta)
	if err != nil {
		t.Fatal(err)
	}
	stale := g
	g.Name, g.NameFold, g.Description = "Beta 2", "beta 2", "notes"
	if ok, err := models.SaveGroup(ctx, db, &g, 9); err != nil || !ok || g.RowVersion != 2 || g.UpdatedAt != 9 {
		t.Errorf("SaveGroup = %v, %v, %+v", ok, err, g)
	}
	if ok, err := models.SaveGroup(ctx, db, &stale, 10); err != nil || ok {
		t.Errorf("SaveGroup of a stale row = %v, %v", ok, err)
	}
	g.NameFold = "gamma set"
	if _, err := models.SaveGroup(ctx, db, &g, 11); !models.IsUniqueViolation(err) {
		t.Errorf("SaveGroup to a name in use = %v", err)
	}
	deleted, err := models.GetGroup(ctx, db, gone)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := models.SaveGroup(ctx, db, &deleted, 12); err != nil || ok {
		t.Errorf("SaveGroup of a deleted group = %v, %v", ok, err)
	}
}

func TestGroupCountsAndMembers(t *testing.T) {
	db := openDB(t)
	newUser(t, db, "admin@example.test", models.RoleAdmin)
	ann := newUser(t, db, "ann@example.test", models.RoleUser)
	bob := newUser(t, db, "bob@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")
	other := newGroup(t, db, "Readers")
	for _, m := range []models.GroupMember{
		{GroupID: group, UserID: ann, AddedAt: 1}, {GroupID: group, UserID: bob, AddedByUserID: &ann, AddedAt: 2},
		{GroupID: other, UserID: bob, AddedAt: 3},
	} {
		if err := models.InsertGroupMember(ctx, db, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := models.GrantGroupPermission(ctx, db, group, models.PermissionSharedManage, 1); err != nil {
		t.Fatal(err)
	}
	if n, err := models.CountGroupsMembers(ctx, db, []int64{group, other}); err != nil || n[group] != 2 || n[other] != 1 {
		t.Errorf("CountGroupsMembers = %v, %v", n, err)
	}
	if p, err := models.ListGroupsPermissions(ctx, db, []int64{group, other}); err != nil ||
		!slices.Equal(p[group], []string{models.PermissionSharedManage, models.PermissionSharedView}) || len(p[other]) != 0 {
		t.Errorf("ListGroupsPermissions = %v, %v", p, err)
	}
	if m, err := models.GetGroupMember(ctx, db, group, bob); err != nil || m.AddedByUserID == nil || *m.AddedByUserID != ann {
		t.Errorf("GetGroupMember = %+v, %v", m, err)
	}
	if _, err := models.GetGroupMember(ctx, db, other, ann); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetGroupMember of a user outside the group = %v", err)
	}
	if list, err := models.ListGroupMembersAfter(ctx, db, group, ann, 10); err != nil || len(list) != 1 || list[0].UserID != bob {
		t.Errorf("ListGroupMembersAfter = %+v, %v", list, err)
	}
	if all, err := models.ListGroupsMembers(ctx, db, []int64{group, other}); err != nil || len(all[group]) != 2 || len(all[other]) != 1 {
		t.Errorf("ListGroupsMembers = %+v, %v", all, err)
	}
	if users, err := models.ListUsersByIDs(ctx, db, []int64{bob, ann, 999}); err != nil || len(users) != 2 || users[0].ID != ann {
		t.Errorf("ListUsersByIDs = %+v, %v", users, err)
	}

	// Sent files and links owned by the group, deleted ones excluded.
	for n, size := range []int64{10, 20, 40} {
		f := sentFile(n+1, newBlob(t, db, n+1, size), size, ann)
		f.OwnerUserID, f.OwnerGroupID = nil, &group
		if err := models.InsertFile(ctx, db, &f); err != nil {
			t.Fatal(err)
		}
		if size == 40 {
			mustExec(t, db, `UPDATE files SET deleted_at = 5 WHERE id = ?`, f.ID)
		}
	}
	newFileRequest(t, db, 1, nil, &group)
	if n, err := models.CountGroupsSentFiles(ctx, db, []int64{group, other}); err != nil || n[group] != 2 || n[other] != 0 {
		t.Errorf("CountGroupsSentFiles = %v, %v", n, err)
	}
	if size, err := models.SumGroupSentFileSizes(ctx, db, group); err != nil || size != 30 {
		t.Errorf("SumGroupSentFileSizes = %d, %v", size, err)
	}
	if size, err := models.SumGroupSentFileSizes(ctx, db, other); err != nil || size != 0 {
		t.Errorf("SumGroupSentFileSizes of a group without files = %d, %v", size, err)
	}
	if n, err := models.CountGroupsFileRequests(ctx, db, []int64{group, other}); err != nil || n[group] != 1 || n[other] != 0 {
		t.Errorf("CountGroupsFileRequests = %v, %v", n, err)
	}

	// Members with an end-to-end key and holders of the group key.
	userKey := models.UserE2EKey{UserID: ann, UMKByPassphrase: wrapped(60, 1), UMKByRecovery: wrapped(60, 2),
		ECDHPrivateWrapped: wrapped(60, 3), PassphraseKDF: "{}", ECDHPublicKey: publicKey(9), CreatedAt: 1, UpdatedAt: 1}
	if err := models.InsertUserE2EKey(ctx, db, &userKey); err != nil {
		t.Fatal(err)
	}
	if ids, err := models.ListUsersWithActiveE2EKey(ctx, db, []int64{ann, bob}); err != nil || !slices.Equal(ids, []int64{ann}) {
		t.Errorf("ListUsersWithActiveE2EKey = %v, %v", ids, err)
	}
	gk := models.GroupE2EKey{GroupID: group, PublicKey: publicKey(1), CreatedByUserID: ann, CreatedAt: 1}
	if err := models.InsertGroupE2EKey(ctx, db, &gk); err != nil {
		t.Fatal(err)
	}
	if err := models.InsertGroupE2EKeyShare(ctx, db, models.GroupE2EKeyShare{GroupE2EKeyID: gk.ID, UserID: ann,
		WrappedByUserID: ann, WrappedPrivateKey: wrapped(126, 1), CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if ids, err := models.ListGroupE2EKeyHolders(ctx, db, gk.ID); err != nil || !slices.Equal(ids, []int64{ann}) {
		t.Errorf("ListGroupE2EKeyHolders = %v, %v", ids, err)
	}
	if n, err := models.SuggestRekeyOfMemberGroups(ctx, db, bob, 0, 7); err != nil || n != 0 {
		t.Errorf("SuggestRekeyOfMemberGroups for a user without shares = %d, %v", n, err)
	}
	if n, err := models.SuggestRekeyOfMemberGroups(ctx, db, ann, other, 7); err != nil || n != 0 {
		t.Errorf("SuggestRekeyOfMemberGroups for another group = %d, %v", n, err)
	}
	if n, err := models.SuggestRekeyOfMemberGroups(ctx, db, ann, group, 7); err != nil || n != 1 {
		t.Errorf("SuggestRekeyOfMemberGroups = %d, %v", n, err)
	}
	if g, err := models.GetGroup(ctx, db, group); err != nil || g.E2ERekeySuggestedAt == nil || *g.E2ERekeySuggestedAt != 7 {
		t.Errorf("group after SuggestRekeyOfMemberGroups = %+v, %v", g, err)
	}

	// Links whose key is wrapped for the group.
	req := newFileRequest(t, db, 2, &bob, nil)
	rk := models.FileRequestKey{FileRequestID: &req, PublicKey: publicKey(2), CreatedByUserID: bob, CreatedAt: 1}
	if err := models.InsertFileRequestKey(ctx, db, &rk); err != nil {
		t.Fatal(err)
	}
	share := models.FileRequestKeyShare{FileRequestKeyID: rk.ID, GroupID: &group, GroupKeyID: &gk.ID,
		WrappedByUserID: bob, WrappedPrivateKey: wrapped(126, 1), CreatedAt: 1}
	if err := models.InsertFileRequestKeyShare(ctx, db, &share); err != nil {
		t.Fatal(err)
	}
	if n, err := models.SuggestRekeyOfGroupRecipientLinks(ctx, db, other, 8); err != nil || n != 0 {
		t.Errorf("SuggestRekeyOfGroupRecipientLinks of another group = %d, %v", n, err)
	}
	if n, err := models.SuggestRekeyOfGroupRecipientLinks(ctx, db, group, 8); err != nil || n != 1 {
		t.Errorf("SuggestRekeyOfGroupRecipientLinks = %d, %v", n, err)
	}
	if r, err := models.GetFileRequest(ctx, db, req); err != nil || r.E2ERekeySuggestedAt == nil || *r.E2ERekeySuggestedAt != 8 {
		t.Errorf("link after SuggestRekeyOfGroupRecipientLinks = %+v, %v", r, err)
	}
}

func TestGroupUploadSessions(t *testing.T) {
	db := openDB(t)
	newUser(t, db, "admin@example.test", models.RoleAdmin)
	ann := newUser(t, db, "ann@example.test", models.RoleUser)
	bob := newUser(t, db, "bob@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")
	blob := newBlob(t, db, 1, 10)
	f := sentFile(1, blob, 10, ann)
	f.OwnerUserID, f.OwnerGroupID = nil, &group
	if err := models.InsertFile(ctx, db, &f); err != nil {
		t.Fatal(err)
	}
	add := func(n int, userID int64, owner *int64, replace *int64) int64 {
		t.Helper()
		s := userUpload(n, userID)
		s.OwnerGroupID = owner
		if replace != nil {
			s.Kind, s.ReplaceFileID = models.UploadKindReplace, replace
		}
		if err := models.InsertUploadSession(ctx, db, &s); err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	annOwn := add(1, ann, &group, nil)
	annReplace := add(2, ann, nil, &f.ID)
	bobOwn := add(3, bob, &group, nil)
	annPrivate := add(4, ann, nil, nil)
	status := func(id int64) string {
		var s string
		if err := db.QueryRow(`SELECT status || ':' || coalesce(error_code, '') FROM upload_sessions WHERE id = ?`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	if n, err := models.CountGroupFinalizingUploads(ctx, db, group); err != nil || n != 0 {
		t.Errorf("CountGroupFinalizingUploads = %d, %v", n, err)
	}
	mustExec(t, db, `UPDATE upload_sessions SET status = 'completing' WHERE id = ?`, annReplace)
	if n, err := models.CountGroupFinalizingUploads(ctx, db, group); err != nil || n != 1 {
		t.Errorf("CountGroupFinalizingUploads with a completing replacement = %d, %v", n, err)
	}
	mustExec(t, db, `UPDATE upload_sessions SET status = 'open' WHERE id = ?`, annReplace)

	if n, err := models.AbortGroupUploadSessions(ctx, db, group, ann, "upload_revoked", 9); err != nil || n != 2 {
		t.Errorf("AbortGroupUploadSessions of a member = %d, %v", n, err)
	}
	for id, want := range map[int64]string{annOwn: "aborted:upload_revoked", annReplace: "aborted:upload_revoked", bobOwn: "open:", annPrivate: "open:"} {
		if got := status(id); got != want {
			t.Errorf("session %d = %s, want %s", id, got, want)
		}
	}
	if n, err := models.AbortGroupUploadSessions(ctx, db, group, 0, "upload_revoked", 9); err != nil || n != 1 || status(bobOwn) != "aborted:upload_revoked" {
		t.Errorf("AbortGroupUploadSessions of the group = %d, %v", n, err)
	}
}

func TestDeletedGroupKeysStayWhileReferenced(t *testing.T) {
	db := openDB(t)
	newUser(t, db, "admin@example.test", models.RoleAdmin)
	ann := newUser(t, db, "ann@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")
	gk := models.GroupE2EKey{GroupID: group, PublicKey: publicKey(1), CreatedByUserID: ann, CreatedAt: 1}
	if err := models.InsertGroupE2EKey(ctx, db, &gk); err != nil {
		t.Fatal(err)
	}
	up := userUpload(1, ann)
	up.OwnerGroupID, up.E2EGroupKeyID, up.E2EWrappedKey = &group, &gk.ID, wrapped(126, 1)
	up.Name, up.E2EHeader, up.E2EMeta = "", wrapped(40, 1), []byte{1}
	if err := models.InsertUploadSession(ctx, db, &up); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE upload_sessions SET status = 'aborted', finished_at = 2 WHERE id = ?`, up.ID)
	if err := models.MarkGroupDeleted(ctx, db, group, 5); err != nil {
		t.Fatal(err)
	}
	if err := models.DeleteDeletedGroupE2EKeys(ctx, db, group); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM group_e2e_keys WHERE group_id = ?`, group); n != 1 {
		t.Errorf("generations while an upload session points to one = %d", n)
	}
	mustExec(t, db, `DELETE FROM upload_sessions WHERE id = ?`, up.ID)
	if err := models.DeleteDeletedGroupE2EKeys(ctx, db, group); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM group_e2e_keys WHERE group_id = ?`, group); n != 0 {
		t.Errorf("generations after the session is gone = %d", n)
	}
}
