package models_test

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
)

func TestStorageBackends(t *testing.T) {
	db := openDB(t)
	local, err := models.GetUploadTargetStorageBackend(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if local.ID != models.LocalStorageBackendID || local.Kind != models.StorageKindLocal ||
		local.Name != "local" || local.Location != "{}" || !local.IsUploadTarget || local.CreatedAt <= 0 {
		t.Errorf("initial backend = %+v", local)
	}
	_, err = db.ExecContext(ctx, `UPDATE storage_backends SET name = 'disk' WHERE id = 1`)
	expectReason(t, err, models.ReasonStorageBackendImmutable)
	mustExec(t, db, `UPDATE storage_backends SET options = '{}', updated_at = 5 WHERE id = 1`)
	expectReason(t, models.DeleteStorageBackend(ctx, db, 1), models.ReasonStorageBackendUndeletable)

	expectCheck(t, models.InsertStorageBackend(ctx, db, &models.StorageBackend{
		Kind: models.StorageKindLocal, Name: "other", Location: "{}", Options: "{}", SecretEnc: []byte{1}, CreatedAt: 1}))
	s3 := models.StorageBackend{Kind: models.StorageKindS3, Name: "s3", Location: `{"bucket":"b"}`,
		Options: "{}", SecretEnc: []byte{1}, CreatedAt: 1}
	if err := models.InsertStorageBackend(ctx, db, &s3); err != nil {
		t.Fatal(err)
	}
	dup := s3
	dup.Name = "s3-again"
	if err := models.InsertStorageBackend(ctx, db, &dup); !models.IsUniqueViolation(err) {
		t.Errorf("a second backend at the same location = %v", err)
	}
	// Only one backend receives new uploads.
	_, err = db.ExecContext(ctx, `UPDATE storage_backends SET is_upload_target = 1 WHERE id = ?`, s3.ID)
	if !models.IsUniqueViolation(err) {
		t.Errorf("a second upload target = %v", err)
	}
	if list, err := models.ListStorageBackends(ctx, db); err != nil || len(list) != 2 {
		t.Errorf("ListStorageBackends = %d, %v", len(list), err)
	}
	if err := models.DeleteStorageBackend(ctx, db, s3.ID); err != nil {
		t.Fatal(err)
	}
}

func TestBlobReferencesAndGarbage(t *testing.T) {
	db := openDB(t)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	blob := newBlob(t, db, 1, 10)

	f1 := newFile(t, db, 1, blob, 10, owner)
	f2 := newFile(t, db, 2, blob, 10, owner)
	if b, err := models.GetBlob(ctx, db, blob); err != nil || b.RefCount != 2 {
		t.Errorf("ref_count with two files = %+v, %v", b, err)
	}
	mismatch := sentFile(3, blob, 11, owner)
	expectReason(t, models.InsertFile(ctx, db, &mismatch), models.ReasonSizeMismatch)
	_, err := db.ExecContext(ctx, `UPDATE files SET size_bytes = 11 WHERE id = ?`, f1)
	expectReason(t, err, models.ReasonSizeMismatch)
	expectReason(t, models.DeleteBlob(ctx, db, blob), models.ReasonBlobReferenced)

	if err := models.DeleteFile(ctx, db, f1); err != nil {
		t.Fatal(err)
	}
	if b, err := models.GetBlob(ctx, db, blob); err != nil || b.RefCount != 1 {
		t.Errorf("ref_count with one file = %+v, %v", b, err)
	}

	// Moving the file to another blob releases the old one.
	other := newBlob(t, db, 2, 10)
	mustExec(t, db, `UPDATE files SET blob_id = ? WHERE id = ?`, other, f2)
	if _, err := models.GetBlob(ctx, db, blob); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("released blob = %v", err)
	}
	before := time.Now().Unix()
	due, err := models.ListDueStorageGarbage(ctx, db, before+1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Reason != models.GarbageUnreferenced || due[0].ObjectKey != hex32(1) ||
		due[0].NotBefore < before-5 || due[0].S3UploadID != nil {
		t.Errorf("queued objects = %+v", due)
	}
	if err := models.RecordStorageGarbageFailure(ctx, db, due[0].ID, "timeout", 100, 160); err != nil {
		t.Fatal(err)
	}
	if err := models.RecordStorageGarbageFailure(ctx, db, due[0].ID, "timeout again", 200, 500); err != nil {
		t.Fatal(err)
	}
	if got, err := models.ListDueStorageGarbage(ctx, db, 500, 100); err != nil || len(got) != 1 ||
		got[0].Attempts != 2 || *got[0].FirstFailedAt != 100 || *got[0].LastError != "timeout again" {
		t.Errorf("after two failures = %+v, %v", got, err)
	}
	if err := models.DeleteStorageGarbage(ctx, db, due[0].ID); err != nil {
		t.Fatal(err)
	}

	// Rewriting the location of a blob queues the old object for later.
	mustExec(t, db, `UPDATE blobs SET object_key = ? WHERE id = ?`, hex32(3), other)
	var reason string
	var notBefore, enqueued int64
	if err := db.QueryRowContext(ctx, `SELECT reason, not_before, enqueued_at FROM storage_garbage WHERE object_key = ?`,
		hex32(2)).Scan(&reason, &notBefore, &enqueued); err != nil {
		t.Fatal(err)
	}
	if reason != models.GarbageRewritten || notBefore-enqueued != 6*3600 {
		t.Errorf("rewritten object: reason %s, delay %d", reason, notBefore-enqueued)
	}
	expectCheck(t, models.InsertStorageGarbage(ctx, db, &models.StorageGarbage{
		StorageBackendID: 1, ObjectKey: hex32(9), Reason: models.GarbageIncompleteUpload, EnqueuedAt: 1, NotBefore: 1}))
	if err := models.InsertStorageGarbage(ctx, db, &models.StorageGarbage{StorageBackendID: 1, ObjectKey: hex32(9),
		Reason: models.GarbageIncompleteUpload, S3UploadID: ptr("upload-1"), EnqueuedAt: 1, NotBefore: 1}); err != nil {
		t.Fatal(err)
	}
	expectCheck(t, models.InsertBlob(ctx, db, &models.Blob{StorageBackendID: 1, ObjectKey: "../../etc/passwd",
		StoredDigest: hex64(1), DigestChunkBytes: 1, CreatedAt: 1}))
	expectCheck(t, models.InsertBlob(ctx, db, &models.Blob{StorageBackendID: 1, ObjectKey: hex32(10),
		StoredDigest: hex64(1), DigestChunkBytes: 1, ServerHeader: []byte{1}, CreatedAt: 1}))
}

func TestMoveBlob(t *testing.T) {
	db := openDB(t)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	s3 := models.StorageBackend{Kind: models.StorageKindS3, Name: "s3", Location: `{"bucket":"b"}`, Options: "{}", CreatedAt: 1}
	if err := models.InsertStorageBackend(ctx, db, &s3); err != nil {
		t.Fatal(err)
	}
	first, second := newBlob(t, db, 1, 10), newBlob(t, db, 2, 20)
	newFile(t, db, 1, first, 10, owner)
	newFile(t, db, 2, second, 20, owner)

	if n, size, err := models.CountBlobsToMove(ctx, db, s3.ID, 0); err != nil || n != 2 || size != 30 {
		t.Errorf("to move to S3 = %d %d %v", n, size, err)
	}
	if n, _, err := models.CountBlobsToMove(ctx, db, models.LocalStorageBackendID, s3.ID); err != nil || n != 0 {
		t.Errorf("to move from S3 = %d %v", n, err)
	}
	b, err := models.NextBlobToMove(ctx, db, s3.ID, models.LocalStorageBackendID, 0)
	if err != nil || b.ID != first {
		t.Fatalf("next blob = %+v, %v", b, err)
	}
	// The move is refused once the blob points at another object.
	if ok, err := models.MoveBlob(ctx, db, first, models.LocalStorageBackendID, hex32(7), s3.ID, hex32(8)); err != nil || ok {
		t.Errorf("move from a stale key = %v %v", ok, err)
	}
	if ok, err := models.MoveBlob(ctx, db, first, s3.ID, b.ObjectKey, s3.ID, hex32(8)); err != nil || ok {
		t.Errorf("move from a stale storage = %v %v", ok, err)
	}
	if ok, err := models.MoveBlob(ctx, db, first, models.LocalStorageBackendID, b.ObjectKey, s3.ID, hex32(8)); err != nil || !ok {
		t.Fatalf("move = %v %v", ok, err)
	}
	moved, err := models.GetBlob(ctx, db, first)
	if err != nil || moved.StorageBackendID != s3.ID || moved.ObjectKey != hex32(8) || moved.StoredDigest != b.StoredDigest {
		t.Errorf("moved blob = %+v, %v", moved, err)
	}
	var reason string
	var backend int64
	if err := db.QueryRowContext(ctx, `SELECT storage_backend_id, reason FROM storage_garbage WHERE object_key = ?`,
		b.ObjectKey).Scan(&backend, &reason); err != nil || backend != models.LocalStorageBackendID || reason != models.GarbageRewritten {
		t.Errorf("old object: backend %d, reason %q, %v", backend, reason, err)
	}
	if b, err := models.NextBlobToMove(ctx, db, s3.ID, 0, first); err != nil || b.ID != second {
		t.Errorf("next blob after the first = %+v, %v", b, err)
	}
	if _, err := models.NextBlobToMove(ctx, db, s3.ID, 0, second); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("next blob after the last = %v", err)
	}
	if b, err := models.NextBlobToMove(ctx, db, models.LocalStorageBackendID, 0, 0); err != nil || b.ID != first {
		t.Errorf("next blob back to the local storage = %+v, %v", b, err)
	}
}

func TestFileChecks(t *testing.T) {
	db := openDB(t)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")
	blob := newBlob(t, db, 1, 10)
	req := newFileRequest(t, db, 50, &owner, nil)

	id := newFile(t, db, 1, blob, 10, owner)
	f, err := models.GetFile(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	if f.RowVersion != 1 || f.Received || f.DownloadCount != 0 || f.Comment != "" || *f.ShareToken != token(1) {
		t.Errorf("GetFile = %+v", f)
	}
	if got, err := models.GetFileByShareToken(ctx, db, token(1)); err != nil || got.ID != id {
		t.Errorf("GetFileByShareToken = %v, %v", got.ID, err)
	}

	received := func(n int) models.File {
		return models.File{FileRequestID: &req, Received: true, BlobID: blob, Name: "scan.png",
			NameFold: "scan.png", ContentType: "image/png", TypeCategory: models.TypeImage, SizeBytes: 10,
			UploaderTokenHash: ptr(hex64(n)), Comment: "for you", CreatedAt: 1, UpdatedAt: 1}
	}
	r := received(1)
	if err := models.InsertFile(ctx, db, &r); err != nil {
		t.Fatalf("received file = %v", err)
	}

	bad := map[string]models.File{}
	add := func(name string, base models.File, mutate func(f *models.File)) {
		mutate(&base)
		bad[name] = base
	}
	n := 100
	sent := func() models.File { n++; return sentFile(n, blob, 10, owner) }
	add("user and group owner", sent(), func(f *models.File) { f.OwnerGroupID = &group })
	add("invalid share token", sent(), func(f *models.File) { f.ShareToken = ptr("ABCDEFGHIJKLMNOPQRSTUVWXYZ") })
	add("sent file without share token", sent(), func(f *models.File) { f.ShareToken = nil })
	add("sent file with comment", sent(), func(f *models.File) { f.Comment = "x" })
	add("empty name", sent(), func(f *models.File) { f.Name, f.NameFold = "", "" })
	add("name over 255 bytes", sent(), func(f *models.File) { f.Name = strings.Repeat("\u3042", 86) })
	add("unknown type", sent(), func(f *models.File) { f.TypeCategory = "binary" })
	add("other password hash", sent(), func(f *models.File) { f.PasswordHash = ptr("$1$abc") })
	add("exhausted without time", sent(), func(f *models.File) { f.DownloadsRemaining = ptr(int64(0)) })
	add("hotlink with password", sent(), func(f *models.File) {
		f.HotlinkToken = ptr(token(900))
		f.PasswordHash = ptr("$argon2id$x")
	})
	add("shared by with owner", sent(), func(f *models.File) { f.SharedByUserID = &owner })
	add("e2e with name", sent(), func(f *models.File) { f.E2EMeta = []byte{1} })
	add("wrapped key without key id", sent(), func(f *models.File) {
		f.Name, f.NameFold, f.E2EMeta, f.E2EWrappedKey = "", "", []byte{1}, wrapped(61, 1)
	})
	add("received with share token", received(2), func(f *models.File) { f.ShareToken = ptr(token(901)) })
	add("received with owner and link", received(3), func(f *models.File) { f.OwnerUserID = &owner })
	add("received without owner or link", received(4), func(f *models.File) { f.FileRequestID, f.UploaderTokenHash = nil, nil })
	add("comment over 1000", received(5), func(f *models.File) { f.Comment = strings.Repeat("a", 1001) })
	add("uploader token without link", received(6), func(f *models.File) {
		f.FileRequestID, f.OwnerUserID = nil, &owner
	})
	add("deleted by uploader while not deleted", received(7), func(f *models.File) { f.DeletedByUploader = true })
	for name, f := range bad {
		if err := models.InsertFile(ctx, db, &f); !models.IsCheckViolation(err) {
			t.Errorf("%s: InsertFile = %v, want a CHECK constraint failure", name, err)
		}
	}

	// A received file can be deleted by its uploader; the user who deletes
	// is then not recorded.
	mustExec(t, db, `UPDATE files SET deleted_at = 5, deleted_by_uploader = 1 WHERE id = ?`, r.ID)
	_, err = db.ExecContext(ctx, `UPDATE files SET deleted_by_user_id = ? WHERE id = ?`, owner, r.ID)
	expectCheck(t, err)

	// Using up the downloads records the time of the last one.
	limited := sentFile(200, blob, 10, owner)
	limited.DownloadsRemaining = ptr(int64(1))
	if err := models.InsertFile(ctx, db, &limited); err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `UPDATE files SET downloads_remaining = 0 WHERE id = ?`, limited.ID)
	expectCheck(t, err)
	mustExec(t, db, `UPDATE files SET downloads_remaining = downloads_remaining - 1,
		download_count = download_count + 1, last_downloaded_at = 9 WHERE id = ?`, limited.ID)
}

func TestReplaceFilePasswordHash(t *testing.T) {
	db := openDB(t)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	blob := newBlob(t, db, 1, 10)
	legacy := "$sh-legacy-sha1-scrypt$v=1$ln=15,r=8,p=3$AAECAwQFBgcICQoLDA0ODw$" +
		"i0ZVreXexxn4Byr1nCxmB8vBRKchn3SEXzYzIcVz75M"
	argon := "$argon2id$v=19$m=19456,t=2,p=1$gIGCg4SFhoeIiYqLjI2Ojw$9VKgJhlL59LqLILJtUjKRj+hKfOvvbS8V9aBI5kKE/M"
	f := sentFile(1, blob, 10, owner)
	f.PasswordHash, f.PasswordVersion = &legacy, 2
	if err := models.InsertFile(ctx, db, &f); err != nil {
		t.Fatal(err)
	}
	if ok, err := models.ReplaceFilePasswordHash(ctx, db, f.ID, legacy, argon); err != nil || !ok {
		t.Fatalf("ReplaceFilePasswordHash = %v, %v", ok, err)
	}
	got, err := models.GetFile(ctx, db, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if *got.PasswordHash != argon || got.PasswordVersion != 2 || got.RowVersion != f.RowVersion || got.UpdatedAt != f.UpdatedAt {
		t.Errorf("after the replacement: hash %s version %d row %d updated %d", *got.PasswordHash,
			got.PasswordVersion, got.RowVersion, got.UpdatedAt)
	}
	// The hash is no longer the legacy one: nothing changes.
	if ok, err := models.ReplaceFilePasswordHash(ctx, db, f.ID, legacy, "$argon2id$other"); err != nil || ok {
		t.Errorf("second ReplaceFilePasswordHash = %v, %v", ok, err)
	}
}

func TestEndToEndFileColumns(t *testing.T) {
	db := openDB(t)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	blob := newBlob(t, db, 1, 10)
	uk := models.UserE2EKey{UserID: owner, UMKByPassphrase: wrapped(60, 1), UMKByRecovery: wrapped(60, 2),
		ECDHPrivateWrapped: wrapped(60, 3), PassphraseKDF: "{}", ECDHPublicKey: publicKey(1), CreatedAt: 1, UpdatedAt: 1}
	if err := models.InsertUserE2EKey(ctx, db, &uk); err != nil {
		t.Fatal(err)
	}
	f := sentFile(1, blob, 10, owner)
	f.Name, f.NameFold, f.E2EMeta, f.E2EUserKeyID, f.E2EWrappedKey = "", "", []byte{1}, &uk.ID, wrapped(61, 1)
	if err := models.InsertFile(ctx, db, &f); err != nil {
		t.Fatalf("E2E file = %v", err)
	}
	wrongSize := sentFile(2, blob, 10, owner)
	wrongSize.Name, wrongSize.NameFold, wrongSize.E2EMeta = "", "", []byte{1}
	wrongSize.E2EUserKeyID, wrongSize.E2EWrappedKey = &uk.ID, wrapped(126, 1)
	expectCheck(t, models.InsertFile(ctx, db, &wrongSize))
	if _, err := db.ExecContext(ctx, `DELETE FROM user_e2e_keys WHERE id = ?`, uk.ID); !models.IsForeignKeyViolation(err) {
		t.Errorf("deleting a key that a file points to = %v", err)
	}

	// A revoked key stays while a file points to it and goes with the file.
	if err := models.RevokeUserE2EKeys(ctx, db, owner, 20); err != nil {
		t.Fatal(err)
	}
	if err := models.DeleteUnusedRevokedUserE2EKeys(ctx, db, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetUserE2EKey(ctx, db, uk.ID); err != nil {
		t.Errorf("revoked key that a file points to after the cleanup = %v", err)
	}
	if err := models.DeleteFile(ctx, db, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetUserE2EKey(ctx, db, uk.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("revoked key after deleting its last file = %v", err)
	}
}

func TestFileRequestMembers(t *testing.T) {
	db := openDB(t)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	member := newUser(t, db, "member@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")
	other := newGroup(t, db, "Others")
	req := newFileRequest(t, db, 1, &owner, nil)
	groupReq := newFileRequest(t, db, 2, nil, &group)

	if got, err := models.GetFileRequestByToken(ctx, db, token(1)); err != nil || got.ID != req || got.RowVersion != 1 {
		t.Errorf("GetFileRequestByToken = %+v, %v", got, err)
	}
	expectReason(t, models.InsertFileRequestMember(ctx, db, models.FileRequestMember{FileRequestID: req, UserID: owner, AddedAt: 1}),
		models.ReasonOwnerCannotBeMember)
	if err := models.InsertFileRequestMember(ctx, db, models.FileRequestMember{FileRequestID: req, UserID: member, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	expectReason(t, models.InsertFileRequestMemberGroup(ctx, db, models.FileRequestMemberGroup{FileRequestID: groupReq, GroupID: group, AddedAt: 1}),
		models.ReasonOwnerCannotBeMember)
	if err := models.InsertFileRequestMemberGroup(ctx, db, models.FileRequestMemberGroup{FileRequestID: req, GroupID: other, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	_, err := db.ExecContext(ctx, `UPDATE file_requests SET owner_user_id = ? WHERE id = ?`, member, req)
	expectReason(t, err, models.ReasonOwnerCannotBeMember)
	_, err = db.ExecContext(ctx, `UPDATE file_requests SET owner_user_id = NULL, owner_group_id = ? WHERE id = ?`, other, req)
	expectReason(t, err, models.ReasonOwnerCannotBeMember)
	if list, err := models.ListFileRequestMembers(ctx, db, req); err != nil || len(list) != 1 {
		t.Errorf("ListFileRequestMembers = %+v, %v", list, err)
	}
	if list, err := models.ListFileRequestMemberGroups(ctx, db, req); err != nil || len(list) != 1 {
		t.Errorf("ListFileRequestMemberGroups = %+v, %v", list, err)
	}
	if removed, err := models.DeleteFileRequestMember(ctx, db, req, member); err != nil || !removed {
		t.Fatalf("DeleteFileRequestMember = %v, %v", removed, err)
	}
	if removed, err := models.DeleteFileRequestMember(ctx, db, req, member); err != nil || removed {
		t.Errorf("DeleteFileRequestMember of a user who is not a member = %v, %v", removed, err)
	}
	if removed, err := models.DeleteFileRequestMemberGroup(ctx, db, req, other); err != nil || !removed {
		t.Fatalf("DeleteFileRequestMemberGroup = %v, %v", removed, err)
	}
	expectCheck(t, models.InsertFileRequest(ctx, db, &models.FileRequest{RequestToken: token(3), OwnerUserID: &owner,
		OwnerGroupID: &group, Title: "x", CreatedAt: 1, UpdatedAt: 1}))
	expectCheck(t, models.InsertFileRequest(ctx, db, &models.FileRequest{RequestToken: token(4), Title: "",
		CreatedAt: 1, UpdatedAt: 1}))

	// Link keys and their shares.
	rk := models.FileRequestKey{FileRequestID: &req, PublicKey: publicKey(1), CreatedByUserID: owner, CreatedAt: 1}
	if err := models.InsertFileRequestKey(ctx, db, &rk); err != nil {
		t.Fatal(err)
	}
	expectCheck(t, models.InsertFileRequestKey(ctx, db, &models.FileRequestKey{FileRequestID: &req,
		PublicKey: make([]byte, 64), CreatedByUserID: owner, CreatedAt: 1}))
	if got, err := models.GetActiveFileRequestKey(ctx, db, req); err != nil || got.ID != rk.ID {
		t.Errorf("GetActiveFileRequestKey = %+v, %v", got, err)
	}
	gk := models.GroupE2EKey{GroupID: other, PublicKey: publicKey(2), CreatedByUserID: owner, CreatedAt: 1}
	if err := models.InsertGroupE2EKey(ctx, db, &gk); err != nil {
		t.Fatal(err)
	}
	both := models.FileRequestKeyShare{FileRequestKeyID: rk.ID, UserID: &owner, GroupID: &other, GroupKeyID: &gk.ID,
		WrappedByUserID: owner, WrappedPrivateKey: wrapped(126, 1), CreatedAt: 1}
	expectCheck(t, models.InsertFileRequestKeyShare(ctx, db, &both))
	mismatch := models.FileRequestKeyShare{FileRequestKeyID: rk.ID, GroupID: &group, GroupKeyID: &gk.ID,
		WrappedByUserID: owner, WrappedPrivateKey: wrapped(126, 1), CreatedAt: 1}
	expectReason(t, models.InsertFileRequestKeyShare(ctx, db, &mismatch), models.ReasonGroupKeyMismatch)
	toUser := models.FileRequestKeyShare{FileRequestKeyID: rk.ID, UserID: &owner,
		WrappedByUserID: owner, WrappedPrivateKey: wrapped(126, 1), CreatedAt: 1}
	if err := models.InsertFileRequestKeyShare(ctx, db, &toUser); err != nil {
		t.Fatal(err)
	}
	again := toUser
	if err := models.InsertFileRequestKeyShare(ctx, db, &again); !models.IsUniqueViolation(err) {
		t.Errorf("a second share for the same user = %v", err)
	}
	if list, err := models.ListFileRequestKeyShares(ctx, db, rk.ID); err != nil || len(list) != 1 {
		t.Errorf("ListFileRequestKeyShares = %+v, %v", list, err)
	}
	if err := models.DeleteFileRequestKeyShare(ctx, db, toUser.ID); err != nil {
		t.Fatal(err)
	}
	groupShare := models.FileRequestKeyShare{FileRequestKeyID: rk.ID, GroupID: &other, GroupKeyID: &gk.ID,
		WrappedByUserID: owner, WrappedPrivateKey: wrapped(126, 2), CreatedAt: 1}
	if err := models.InsertFileRequestKeyShare(ctx, db, &groupShare); err != nil {
		t.Fatal(err)
	}
	// A key detached from its link must be retired.
	_, err = db.ExecContext(ctx, `UPDATE file_request_keys SET file_request_id = NULL WHERE id = ?`, rk.ID)
	expectCheck(t, err)

	// Deleting the link removes its members, keys and shares.
	if err := models.DeleteFileRequest(ctx, db, req); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM file_request_key_shares`); n != 0 {
		t.Errorf("shares after deleting the link = %d", n)
	}
	if _, err := models.GetFileRequestKey(ctx, db, rk.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("key after deleting the link = %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM file_request_member_groups`); n != 0 {
		t.Errorf("member groups after deleting the link = %d", n)
	}

	// A retired key without a link can be removed on its own.
	loose := models.FileRequestKey{PublicKey: publicKey(3), CreatedByUserID: owner, CreatedAt: 1, RetiredAt: ptr(int64(2))}
	if err := models.InsertFileRequestKey(ctx, db, &loose); err != nil {
		t.Fatal(err)
	}
	if err := models.DeleteFileRequestKey(ctx, db, loose.ID); err != nil {
		t.Fatal(err)
	}
}

func TestUploadSessions(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	req := newFileRequest(t, db, 1, &owner, nil)

	s := userUpload(1, u)
	if err := models.InsertUploadSession(ctx, db, &s); err != nil {
		t.Fatal(err)
	}
	if got, err := models.GetUploadSessionByPublicID(ctx, db, s.PublicID); err != nil || got.ID != s.ID || got.Status != models.UploadOpen {
		t.Errorf("GetUploadSessionByPublicID = %+v, %v", got, err)
	}
	for i := range 2 {
		if err := models.PutUploadChunk(ctx, db, models.UploadChunk{UploadSessionID: s.ID, ChunkIndex: 0,
			ReceivedSize: 10, ReceivedSHA256: hex64(i), StoredSHA256: hex64(i), ReceivedAt: int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if chunks, err := models.ListUploadChunks(ctx, db, s.ID); err != nil || len(chunks) != 1 || chunks[0].ReceivedSHA256 != hex64(1) {
		t.Errorf("ListUploadChunks = %+v, %v", chunks, err)
	}

	request := models.UploadSession{
		PublicID: token(2), WriteTokenHash: hex64(2), Kind: models.UploadKindRequest, FileRequestID: &req,
		StorageBackendID: 1, ObjectKey: hex32(2), Name: "scan.pdf", DeclaredContentType: "application/pdf",
		DeclaredSize: 10, ChunkBytes: 10, ChunkCount: 1, UploaderTokenHash: ptr(hex64(3)), Comment: "hello",
		UploaderIP: ptr("198.51.100.7"), Status: models.UploadOpen, CreatedAt: 1, LastActivityAt: 1, ExpiresAt: 100,
	}
	if err := models.InsertUploadSession(ctx, db, &request); err != nil {
		t.Fatalf("link upload = %v", err)
	}

	n := 10
	next := func(base models.UploadSession) models.UploadSession {
		n++
		base.PublicID, base.WriteTokenHash, base.ObjectKey = token(n), hex64(n), hex32(n)
		return base
	}
	bad := map[string]models.UploadSession{}
	add := func(name string, base models.UploadSession, mutate func(s *models.UploadSession)) {
		s := next(base)
		mutate(&s)
		bad[name] = s
	}
	add("link upload with user", request, func(s *models.UploadSession) { s.UserID = &u })
	add("link upload without token", request, func(s *models.UploadSession) { s.UploaderTokenHash = nil })
	add("link upload as shared", request, func(s *models.UploadSession) { s.AsShared = true })
	add("user upload with token", s, func(s *models.UploadSession) { s.UploaderTokenHash = ptr(hex64(99)) })
	add("user upload with comment", s, func(s *models.UploadSession) { s.Comment = "x" })
	add("user upload with link", s, func(s *models.UploadSession) { s.FileRequestID = &req })
	add("no user and not shared", s, func(s *models.UploadSession) { s.UserID = nil })
	add("both expiry forms", s, func(s *models.UploadSession) {
		s.FileExpiresAt, s.FileExpiresIn = ptr(int64(100)), ptr(int64(3600))
	})
	add("expiry under a minute", s, func(s *models.UploadSession) { s.FileExpiresIn = ptr(int64(59)) })
	add("failed without code", s, func(s *models.UploadSession) {
		s.Status, s.FinishedAt = models.UploadFailed, ptr(int64(5))
	})
	add("open with code", s, func(s *models.UploadSession) { s.ErrorCode = ptr("internal_error") })
	add("finished without time", s, func(s *models.UploadSession) { s.Status = models.UploadCompleted })
	add("open with finish time", s, func(s *models.UploadSession) { s.FinishedAt = ptr(int64(5)) })
	add("unknown status", s, func(s *models.UploadSession) { s.Status = "paused" })
	add("e2e meta without header", s, func(s *models.UploadSession) { s.Name, s.E2EMeta = "", []byte{1} })
	add("partial server encryption", s, func(s *models.UploadSession) { s.ServerHeader = []byte{1} })
	for name, bs := range bad {
		if err := models.InsertUploadSession(ctx, db, &bs); !models.IsCheckViolation(err) {
			t.Errorf("%s: InsertUploadSession = %v, want a CHECK constraint failure", name, err)
		}
	}

	// A local-mode upload as shared has no user.
	shared := next(s)
	shared.UserID, shared.AsShared = nil, true
	if err := models.InsertUploadSession(ctx, db, &shared); err != nil {
		t.Errorf("shared upload without user = %v", err)
	}

	if err := models.SetUploadSessionDataKey(ctx, db, s.ID, make([]byte, 64), 1, make([]byte, 60)); err != nil {
		t.Fatal(err)
	}
	if ok, err := models.FinishUploadSession(ctx, db, s.ID, models.UploadFailed, ptr("internal_error"), 7); err != nil || !ok {
		t.Fatalf("FinishUploadSession = %v, %v", ok, err)
	}
	if ok, err := models.FinishUploadSession(ctx, db, s.ID, models.UploadCompleted, nil, 8); err != nil || ok {
		t.Errorf("finishing a finished session = %v, %v", ok, err)
	}
	got, err := models.GetUploadSession(ctx, db, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != models.UploadFailed || *got.ErrorCode != "internal_error" || *got.FinishedAt != 7 ||
		got.ServerHeader != nil || got.KEKID != nil || got.WrappedDEK != nil {
		t.Errorf("finished session = %+v", got)
	}
	if err := models.DeleteUploadSession(ctx, db, s.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM upload_chunks`); n != 0 {
		t.Errorf("chunks after deleting the session = %d", n)
	}
	// A link with uploads cannot be removed.
	if err := models.DeleteFileRequest(ctx, db, req); !models.IsForeignKeyViolation(err) {
		t.Errorf("deleting a link with an upload = %v", err)
	}
}
