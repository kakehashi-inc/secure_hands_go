package models_test

import (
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
