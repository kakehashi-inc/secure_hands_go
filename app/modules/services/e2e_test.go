package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/settings"
)

// newE2EFixture returns a request fixture on a site whose public URL is
// https, where end-to-end encryption is available.
func newE2EFixture(t *testing.T) *requestFixture {
	t.Helper()
	f := newRequestFixture(t)
	f.setSetting(t, settings.ServerPublicURL, "https://files.example.org")
	return f
}

// newPublicKey returns a new P-256 public key in base64url.
func newPublicKey(t *testing.T) string {
	t.Helper()
	k, err := encryption.NewE2EKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return b64(k.PublicKey())
}

// randomB64 returns n random bytes in base64url.
func randomB64(t *testing.T, n int) string {
	return b64(randomContent(t, n))
}

// userKeyCreate returns the body of a new end-to-end key.
func userKeyCreate(t *testing.T) UserE2EKeyCreate {
	t.Helper()
	_, rec, _, err := encryption.NewE2EUserKey("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	return UserE2EKeyCreate{
		PassphraseKDF: Value(rec.PassphraseKDF), UMKByPassphrase: Value(b64(rec.UMKByPassphrase)),
		UMKByRecovery: Value(b64(rec.UMKByRecovery)), ECDHPrivateWrapped: Value(b64(rec.ECDHPrivateWrapped)),
		ECDHPublicKey: Value(b64(rec.ECDHPublicKey)),
	}
}

// createUserKey registers an end-to-end key for actor.
func (f *requestFixture) createUserKey(t *testing.T, actor *Actor) UserE2EKey {
	t.Helper()
	k, err := f.users.CreateMyE2EKey(context.Background(), actor, userKeyCreate(t))
	if err != nil {
		t.Fatalf("CreateMyE2EKey = %v", err)
	}
	return k
}

// userShare returns a share of a link key for the user u with the key k.
func userShare(t *testing.T, u models.User, k UserE2EKey) KeyShare {
	return KeyShare{UserID: u.ID, UserKeyID: k.UserKeyID, WrappedPrivateKey: randomB64(t, encryption.E2EECDHWrapSize)}
}

// groupShare returns a share of a group key for the user u with the key k.
func groupShare(t *testing.T, u models.User, k UserE2EKey) UserKeyShare {
	return UserKeyShare{UserID: u.ID, UserKeyID: k.UserKeyID, WrappedPrivateKey: randomB64(t, encryption.E2EECDHWrapSize)}
}

// e2eLink creates an end-to-end encrypted link of actor from in with a new
// key and the shares.
func (f *requestFixture) e2eLink(t *testing.T, actor *Actor, in FileRequestCreate, shares ...KeyShare) FileRequest {
	t.Helper()
	in.E2E = Value(true)
	in.E2EKey = Value(RequestE2EKeyInput{PublicKey: Value(newPublicKey(t)), Shares: Value(shares)})
	return f.createLink(t, actor, in)
}

// e2eHeader returns a header of the end-to-end layer in base64url.
func e2eHeader(t *testing.T) string {
	t.Helper()
	key, err := encryption.NewE2EFileKey()
	if err != nil {
		t.Fatal(err)
	}
	h, err := encryption.NewSHC1Header(key, encryption.LayerE2E, encryption.SHC1ChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	return b64(h.Bytes())
}

// sendE2E uploads size bytes of ciphertext through the end-to-end
// encrypted link r and returns the received file.
func (f *requestFixture) sendE2E(t *testing.T, r FileRequest, size int64) models.File {
	t.Helper()
	ctx := context.Background()
	req := visitor(r, "", "")
	created, uploader, err := f.files.CreatePublicUpload(ctx, req, PublicUploadCreate{Size: Value(size), E2E: Value(UploadE2E{
		Header: Value(e2eHeader(t)), Meta: Value(randomB64(t, encryption.E2EMetaEnvelopeSize)),
		WrappedKey: Value(randomB64(t, encryption.E2EECDHWrapSize)), RequestKeyID: Value(r.E2EKey.RequestKeyID),
		Comment: Value(randomB64(t, encryption.E2ECommentEnvelopeSize)),
	})})
	if err != nil {
		t.Fatalf("CreatePublicUpload = %v", err)
	}
	if created.ChunkBodySize != e2eBodyChunk(created.ChunkSize) || created.ChunkCount != 1 {
		t.Fatalf("chunk sizes = %+v", created)
	}
	req.Uploader = uploader
	body := randomContent(t, int(size))
	sum := sha256.Sum256(body)
	if err := f.files.PutPublicChunk(ctx, req, created.ID, created.UploadToken, 0,
		ChunkBody{Body: bytes.NewReader(body), ContentLength: size, SHA256: sum[:]}); err != nil {
		t.Fatalf("PutPublicChunk = %v", err)
	}
	mine, ok, err := f.files.CompletePublicUpload(ctx, req, created.ID, created.UploadToken)
	if err != nil || !ok {
		t.Fatalf("CompletePublicUpload = %v %v", ok, err)
	}
	file, err := models.GetFile(ctx, f.db, mine.ID)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// TestUserE2EKeyLifecycle registers, changes and resets an end-to-end key:
// a public URL that is not a secure connection refuses it, the version
// guards the changes, a new recovery key needs the re-authentication, and
// the reset removes a key that no file names.
func TestUserE2EKeyLifecycle(t *testing.T) {
	f := newE2EFixture(t)
	ctx := context.Background()
	ann := f.addUser(t, "ann@example.com", models.RoleUser)
	actor := f.session(t, ann)
	if k, err := f.users.GetMyE2EKey(ctx, actor); k != nil || err != nil {
		t.Fatalf("GetMyE2EKey without a key = %+v, %v", k, err)
	}
	in := userKeyCreate(t)
	f.setSetting(t, settings.ServerPublicURL, "http://files.example.org")
	if _, err := f.users.CreateMyE2EKey(ctx, actor, in); errReason(err) != ReasonE2ERequiresHTTPS {
		t.Fatalf("CreateMyE2EKey over http = %v", err)
	}
	f.setSetting(t, settings.ServerPublicURL, "http://localhost:8080")
	bad := in
	bad.ECDHPublicKey = Value(b64(make([]byte, encryption.E2EPublicKeySize)))
	if _, err := f.users.CreateMyE2EKey(ctx, actor, bad); errCode(err) != CodeValidationFailed {
		t.Fatalf("CreateMyE2EKey with a bad public key = %v", err)
	}
	k, err := f.users.CreateMyE2EKey(ctx, actor, in)
	if err != nil || k.Version != 1 || k.Fingerprint == "" {
		t.Fatalf("CreateMyE2EKey = %+v, %v", k, err)
	}
	if _, err := f.users.CreateMyE2EKey(ctx, actor, in); errCode(err) != CodeStateConflict {
		t.Fatalf("second CreateMyE2EKey = %v", err)
	}
	upd := UserE2EKeyUpdate{Version: Value[int64](2), PassphraseKDF: in.PassphraseKDF,
		UMKByPassphrase: Value(randomB64(t, encryption.E2EWrapSize))}
	if _, err := f.users.UpdateMyE2EKey(ctx, actor, upd); errReason(err) != ReasonE2EKeyVersionMismatch {
		t.Fatalf("UpdateMyE2EKey with another version = %v", err)
	}
	upd.Version = Value[int64](1)
	got, err := f.users.UpdateMyE2EKey(ctx, actor, upd)
	if err != nil || got.Version != 2 || got.UMKByPassphrase != upd.UMKByPassphrase.Value {
		t.Fatalf("UpdateMyE2EKey = %+v, %v", got, err)
	}
	rotate := UserE2EKeyUpdate{Version: Value[int64](2), UMKByRecovery: Value(randomB64(t, encryption.E2EWrapSize))}
	if _, err := f.users.UpdateMyE2EKey(ctx, f.apiKey(t, ann, models.ScopeMeWrite), rotate); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("a new recovery key by an API key without the re-authentication = %v", err)
	}
	if got, err = f.users.UpdateMyE2EKey(ctx, actor, rotate); err != nil || got.Version != 3 || got.UMKByRecovery != rotate.UMKByRecovery.Value {
		t.Fatalf("UpdateMyE2EKey(recovery) = %+v, %v", got, err)
	}
	for _, action := range []string{ActionE2EKeyCreate, ActionE2EKeyPassphraseChange, ActionE2EKeyRecoveryRotate} {
		if n := len(f.actionsOf(t, action)); n != 1 {
			t.Errorf("%s audited %d times", action, n)
		}
	}
	if err := f.users.ResetMyE2EKey(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if k, err := f.users.GetMyE2EKey(ctx, actor); k != nil || err != nil {
		t.Fatalf("GetMyE2EKey after the reset = %+v, %v", k, err)
	}
	// No file names the revoked key, so the reset deletes its row as well.
	if old, err := models.GetUserE2EKey(ctx, f.db, k.UserKeyID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("revoked key without files = %+v, %v", old, err)
	}
	if err := f.users.ResetMyE2EKey(ctx, actor); err != nil || len(f.actionsOf(t, ActionE2EKeyReset)) != 1 {
		t.Fatalf("a reset without a key = %v", err)
	}
	f.setSetting(t, settings.EncryptionE2EPolicy, settings.PolicyDisabled)
	if _, err := f.users.CreateMyE2EKey(ctx, actor, userKeyCreate(t)); errCode(err) != CodePolicyViolation {
		t.Fatalf("CreateMyE2EKey while disabled = %v", err)
	}
}

// TestGroupKeys creates the first generation of a group key, hands it on to
// a member, makes the next generation on top of it, and marks the group for
// a new generation when a holder leaves it; only members, administrators
// included, reach the keys.
func TestGroupKeys(t *testing.T) {
	f := newE2EFixture(t)
	ctx := context.Background()
	ann := f.addUser(t, "ann@example.com", models.RoleUser)
	bob := f.addUser(t, "bob@example.com", models.RoleUser)
	carl := f.addUser(t, "carl@example.com", models.RoleUser)
	g := f.newGroup(t, "Keys", nil, ann.ID, bob.ID)
	annA, bobA := f.session(t, ann), f.session(t, bob)
	for _, other := range []models.User{carl, f.admin} {
		if _, err := f.groups.GetMyGroupKeys(ctx, f.session(t, other), g.ID); errReason(err) != ReasonNotGroupMember {
			t.Fatalf("GetMyGroupKeys by %s = %v", other.Email, err)
		}
	}
	annKey := f.createUserKey(t, annA)
	newGen := func(shares ...UserKeyShare) GroupKeyCreate {
		return GroupKeyCreate{PublicKey: Value(newPublicKey(t)), Shares: Value(shares)}
	}
	if _, err := f.groups.CreateMyGroupKey(ctx, bobA, g.ID, newGen(groupShare(t, ann, annKey))); errCode(err) != CodeValidationFailed {
		t.Fatalf("CreateMyGroupKey without the own share = %v", err)
	}
	first, err := f.groups.CreateMyGroupKey(ctx, annA, g.ID, newGen(groupShare(t, ann, annKey)))
	if err != nil || first.PrevGroupKeyID != nil {
		t.Fatalf("CreateMyGroupKey = %+v, %v", first, err)
	}
	if _, err := f.groups.CreateMyGroupKey(ctx, annA, g.ID, newGen(groupShare(t, ann, annKey))); errReason(err) != ReasonGroupKeyChanged {
		t.Fatalf("CreateMyGroupKey without the previous generation = %v", err)
	}
	bobKey := f.createUserKey(t, bobA)
	ring, err := f.groups.GetMyGroupKeys(ctx, bobA, g.ID)
	if err != nil || ring.MyShare != nil || len(ring.Generations) != 1 || len(ring.Members) != 2 ||
		ring.Members[1].E2EStatus != E2EAwaitingShare {
		t.Fatalf("GetMyGroupKeys = %+v, %v", ring, err)
	}
	pending, err := f.users.ListPendingShares(ctx, annA, "")
	if err != nil || len(pending.Groups) != 1 || len(pending.Groups[0].Users) != 1 || pending.Groups[0].Users[0].UserID != bob.ID {
		t.Fatalf("ListPendingShares = %+v, %v", pending, err)
	}
	share := GroupKeySharesInput{GroupKeyID: Value(first.GroupKeyID), Shares: Value([]UserKeyShare{groupShare(t, bob, bobKey)})}
	if err := f.groups.ShareMyGroupKey(ctx, bobA, g.ID, share); errReason(err) != ReasonE2EKeyUnavailable {
		t.Fatalf("ShareMyGroupKey by a member without the key = %v", err)
	}
	if err := f.groups.ShareMyGroupKey(ctx, annA, g.ID, share); err != nil {
		t.Fatal(err)
	}
	if ring, err = f.groups.GetMyGroupKeys(ctx, bobA, g.ID); err != nil || ring.MyShare == nil || ring.MyShare.UserKeyID != bobKey.UserKeyID {
		t.Fatalf("GetMyGroupKeys after the share = %+v, %v", ring, err)
	}
	next := newGen(groupShare(t, bob, bobKey), groupShare(t, ann, annKey))
	next.PrevGroupKeyID, next.PrevPrivateWrapped = Value(first.GroupKeyID), Value(randomB64(t, encryption.E2EECDHWrapSize))
	second, err := f.groups.CreateMyGroupKey(ctx, bobA, g.ID, next)
	if err != nil || second.PrevGroupKeyID == nil || *second.PrevGroupKeyID != first.GroupKeyID {
		t.Fatalf("next generation = %+v, %v", second, err)
	}
	if err := f.groups.ShareMyGroupKey(ctx, annA, g.ID, share); errReason(err) != ReasonGroupKeyChanged {
		t.Fatalf("ShareMyGroupKey of a retired generation = %v", err)
	}

	// A file of the group carries the envelope of its active generation,
	// which its members see.
	limits := FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}
	groupUpload := func(e UploadE2E) (UploadCreated, error) {
		e.Header, e.Meta = Value(e2eHeader(t)), Value(randomB64(t, encryption.E2EMetaEnvelopeSize))
		return f.files.CreateUpload(ctx, annA, UploadCreate{Size: Value[int64](16), E2E: Value(e), OwnerGroupID: Value(g.ID), FileLimits: limits})
	}
	if _, err := groupUpload(UploadE2E{}); errCode(err) != CodeValidationFailed {
		t.Fatalf("a file of the group without the group envelope = %v", err)
	}
	wrapped := Value(randomB64(t, encryption.E2EECDHWrapSize))
	if _, err := groupUpload(UploadE2E{WrappedKey: wrapped, GroupKeyID: Value(first.GroupKeyID)}); errReason(err) != ReasonGroupKeyChanged {
		t.Fatalf("a file of the group with a retired generation = %v", err)
	}
	created, err := groupUpload(UploadE2E{WrappedKey: wrapped, GroupKeyID: Value(second.GroupKeyID)})
	if err != nil {
		t.Fatalf("a file of the group = %v", err)
	}
	if err := f.files.PutChunk(ctx, annA, created.ID, 0, ChunkBody{Body: bytes.NewReader(randomContent(t, 16)), ContentLength: 16}); err != nil {
		t.Fatal(err)
	}
	file, _, err := f.files.CompleteUpload(ctx, annA, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.files.GetFile(ctx, bobA, file.ID); err != nil || got.E2EEnvelope == nil || got.E2EEnvelope.GroupKeyID != second.GroupKeyID {
		t.Fatalf("file of the group = %+v, %v", got, err)
	}
	if err := f.groups.RemoveGroupMember(ctx, f.session(t, f.admin), g.ID, bob.ID, false); err != nil {
		t.Fatal(err)
	}
	group, err := models.GetGroup(ctx, f.db, g.ID)
	if err != nil || group.E2ERekeySuggestedAt == nil {
		t.Fatalf("group after a holder left = %+v, %v", group, err)
	}
	if ring, err = f.groups.GetMyGroupKeys(ctx, annA, g.ID); err != nil || len(ring.Members) != 1 || ring.E2ERekeySuggestedAt == nil {
		t.Fatalf("GetMyGroupKeys after a holder left = %+v, %v", ring, err)
	}
}

// TestRequestKeys follows the key of an end-to-end encrypted link: the
// recipients and their shares, a received file with its envelopes, a
// member leaving, a new key, and the move of the received files of the
// deleted link with a detached copy of the key.
func TestRequestKeys(t *testing.T) {
	f := newE2EFixture(t)
	ctx := context.Background()
	ann := f.addCreator(t, "ann@example.com")
	bob := f.addUser(t, "bob@example.com", models.RoleUser)
	annA, bobA, adminA := f.session(t, ann), f.session(t, bob), f.session(t, f.admin)
	if _, err := f.files.CreateFileRequest(ctx, annA, FileRequestCreate{Title: Value("x"), E2E: Value(true)}); errCode(err) != CodeValidationFailed {
		t.Fatalf("an end-to-end link without e2e_key = %v", err)
	}
	withoutKey := FileRequestCreate{Title: Value("x"), E2E: Value(true), E2EKey: Value(RequestE2EKeyInput{
		PublicKey: Value(newPublicKey(t)), Shares: Value([]KeyShare{{UserID: ann.ID, UserKeyID: 1, WrappedPrivateKey: randomB64(t, encryption.E2EECDHWrapSize)}}),
	})}
	if _, err := f.files.CreateFileRequest(ctx, annA, withoutKey); errReason(err) != ReasonE2EKeyRequired {
		t.Fatalf("an end-to-end link by a user without a key = %v", err)
	}
	annKey, bobKey := f.createUserKey(t, annA), f.createUserKey(t, bobA)
	r := f.e2eLink(t, annA, FileRequestCreate{MemberUserIDs: Value([]int64{bob.ID})}, userShare(t, ann, annKey), userShare(t, bob, bobKey))
	if !r.E2E || r.E2EKey == nil {
		t.Fatalf("link = %+v", r)
	}
	recipients, err := f.files.ListFileRequestKeyRecipients(ctx, annA, r.ID)
	if err != nil || len(recipients.Items) != 3 {
		t.Fatalf("recipients = %+v, %v", recipients, err)
	}
	for _, it := range recipients.Items {
		want, named := E2EReady, true
		if it.Source == KeySourceAdmin {
			want, named = E2ENoKey, false
		}
		if it.E2EStatus != want || (it.User != nil) != named {
			t.Errorf("recipient %+v", it)
		}
	}
	adminKey := f.createUserKey(t, adminA)
	adminShare := KeySharesInput{RequestKeyID: Value(r.E2EKey.RequestKeyID), Shares: Value([]KeyShare{userShare(t, f.admin, adminKey)})}
	if err := f.files.ShareFileRequestKey(ctx, bobA, r.ID, adminShare); err != nil {
		t.Fatalf("ShareFileRequestKey = %v", err)
	}
	outsider := KeySharesInput{RequestKeyID: Value(r.E2EKey.RequestKeyID), Shares: Value([]KeyShare{
		userShare(t, f.addUser(t, "carl@example.com", models.RoleUser), adminKey)})}
	if err := f.files.ShareFileRequestKey(ctx, bobA, r.ID, outsider); errCode(err) != CodeValidationFailed {
		t.Fatalf("a share for a user who is not a recipient = %v", err)
	}
	keys, err := f.files.GetFileRequestKeys(ctx, adminA, r.ID)
	if err != nil || len(keys.Items) != 1 || keys.Items[0].UserKeyID != adminKey.UserKeyID {
		t.Fatalf("GetFileRequestKeys = %+v, %v", keys, err)
	}

	file := f.sendE2E(t, r, 100)
	if file.E2EMeta == nil || file.E2ERequestKeyID == nil || file.E2EComment == nil || file.Name != "" || file.ContentType != e2eContentType {
		t.Fatalf("received file = %+v", file)
	}
	dto, err := f.files.GetFile(ctx, bobA, file.ID)
	if err != nil || dto.E2EHeader == nil || dto.E2EEnvelope == nil || dto.E2EEnvelope.RequestKeyID != *file.E2ERequestKeyID || dto.E2EComment == nil {
		t.Fatalf("GetFile = %+v, %v", dto, err)
	}
	index, err := f.files.GetReceivedE2EIndex(ctx, annA, nil)
	if err != nil || len(index.Items) != 1 || index.Items[0].Envelope == nil || index.Truncated {
		t.Fatalf("GetReceivedE2EIndex = %+v, %v", index, err)
	}

	// A member who leaves loses its share and the link is marked for a new
	// key, which clears the mark.
	if err := f.files.RemoveFileRequestMember(ctx, annA, r.ID, bob.ID); err != nil {
		t.Fatalf("RemoveFileRequestMember = %v", err)
	}
	if link, err := models.GetFileRequest(ctx, f.db, r.ID); err != nil || link.E2ERekeySuggestedAt == nil {
		t.Fatalf("link after a member left = %+v, %v", link, err)
	}
	stale := RequestKeyRotate{E2EKey: Value(RequestE2EKeyInput{PublicKey: Value(newPublicKey(t)), Shares: Value([]KeyShare{
		userShare(t, ann, annKey), userShare(t, bob, bobKey)})})}
	if _, err := f.files.RotateFileRequestKey(ctx, annA, r.ID, stale); errCode(err) != CodeValidationFailed {
		t.Fatalf("a new key for a user who left = %v", err)
	}
	rotated, err := f.files.RotateFileRequestKey(ctx, annA, r.ID, RequestKeyRotate{E2EKey: Value(RequestE2EKeyInput{
		PublicKey: Value(newPublicKey(t)), Shares: Value([]KeyShare{userShare(t, ann, annKey)})})})
	if err != nil || rotated.E2EKey == nil || rotated.E2EKey.RequestKeyID == r.E2EKey.RequestKeyID || rotated.E2ERekeySuggestedAt != nil {
		t.Fatalf("RotateFileRequestKey = %+v, %v", rotated, err)
	}
	if err := f.files.ShareFileRequestKey(ctx, annA, r.ID, adminShare); err != nil {
		t.Fatalf("a share of a retired key that the user has = %v", err)
	}
	unknown := adminShare
	unknown.RequestKeyID = Value(rotated.E2EKey.RequestKeyID + 100)
	if err := f.files.ShareFileRequestKey(ctx, annA, r.ID, unknown); errReason(err) != ReasonRequestKeyChanged {
		t.Fatalf("a share of a key of no link = %v", err)
	}
	pending, err := f.users.ListPendingShares(ctx, annA, "")
	if err != nil || len(pending.Requests) != 1 || pending.Requests[0].RequestKeyID != rotated.E2EKey.RequestKeyID ||
		len(pending.Requests[0].Users) != 1 || pending.Requests[0].Users[0].UserID != f.admin.ID {
		t.Fatalf("pending = %+v, %v", pending, err)
	}

	// The received files move with a copy of the key that the administrator
	// can open; a new owner side that cannot open it needs accept_e2e_loss.
	if err := f.files.DeleteFileRequest(ctx, adminA, r.ID, FileRequestDelete{Received: ReceivedMove}, ""); err != nil {
		t.Fatalf("DeleteFileRequest(move) = %v", err)
	}
	moved, err := models.GetFile(ctx, f.db, file.ID)
	if err != nil || moved.FileRequestID != nil || moved.E2ERequestKeyID == nil || *moved.E2ERequestKeyID == *file.E2ERequestKeyID {
		t.Fatalf("moved file = %+v, %v", moved, err)
	}
	detachedKey, err := models.GetFileRequestKey(ctx, f.db, *moved.E2ERequestKeyID)
	if err != nil {
		t.Fatal(err)
	}
	detached, err := f.files.GetDetachedRequestKey(ctx, adminA, file.ID)
	if err != nil || len(detached.Items) != 1 || detached.Items[0].UserID != f.admin.ID ||
		detached.Items[0].PublicKey != b64(detachedKey.PublicKey) {
		t.Fatalf("GetDetachedRequestKey = %+v, %v", detached, err)
	}
	g := f.newGroup(t, "Receivers", nil, bob.ID)
	if _, err := f.files.TransferFile(ctx, adminA, file.ID, FileTransfer{OwnerGroupID: Value(g.ID)}); errReason(err) != ReasonE2ELossNotAccepted {
		t.Fatalf("TransferFile of a received file without a link = %v", err)
	}
	if _, err := f.files.TransferFile(ctx, adminA, file.ID, FileTransfer{OwnerGroupID: Value(g.ID), AcceptE2ELoss: Value(true)}); err != nil {
		t.Fatalf("TransferFile with accept_e2e_loss = %v", err)
	}
}

// TestE2ELossChecks refuses to remove the last member who can open the
// key of a link (last_key_holder) and makes an administrator confirm the
// deletion of that member (e2e_loss_not_accepted).
func TestE2ELossChecks(t *testing.T) {
	f := newE2EFixture(t)
	ctx := context.Background()
	ann := f.addCreator(t, "ann@example.com")
	bob := f.addUser(t, "bob@example.com", models.RoleUser)
	annA, bobA := f.session(t, ann), f.session(t, bob)
	annKey, bobKey := f.createUserKey(t, annA), f.createUserKey(t, bobA)
	r := f.e2eLink(t, annA, FileRequestCreate{MemberUserIDs: Value([]int64{bob.ID})}, userShare(t, ann, annKey), userShare(t, bob, bobKey))
	f.sendE2E(t, r, encryption.SHC1DoubleChunkSize+17)
	if err := f.users.ResetMyE2EKey(ctx, annA); err != nil {
		t.Fatal(err)
	}
	err := f.files.RemoveFileRequestMember(ctx, annA, r.ID, bob.ID)
	var se *Error
	if errReason(err) != ReasonLastKeyHolder || !errors.As(err, &se) || se.Params["received_files"] != int64(1) || se.Params["files"] != int64(0) {
		t.Fatalf("RemoveFileRequestMember of the last holder = %v", err)
	}
	if err := f.users.DeleteUser(ctx, LocalActor(), bob.ID, UserDelete{}, ""); errReason(err) != ReasonE2ELossNotAccepted {
		t.Fatalf("DeleteUser of the last holder = %v", err)
	}
	if err := f.users.DeleteUser(ctx, LocalActor(), bob.ID, UserDelete{AcceptE2ELoss: true}, ""); err != nil {
		t.Fatalf("DeleteUser with accept_e2e_loss = %v", err)
	}
	if link, err := models.GetFileRequest(ctx, f.db, r.ID); err != nil || link.E2ERekeySuggestedAt == nil {
		t.Fatalf("link after the deletion = %+v, %v", link, err)
	}
}

// TestE2EUploads uploads ciphertext without an owner envelope, reads a
// range of it as stored, leaves it out of archives, copies it with an
// envelope, lists it in the index, and refuses end-to-end uploads once the
// public URL is not a secure connection, when a plain upload stays allowed
// whatever the policy.
func TestE2EUploads(t *testing.T) {
	f := newE2EFixture(t)
	ctx := context.Background()
	ann := f.addUser(t, "ann@example.com", models.RoleUser)
	annA := f.session(t, ann)
	e2e := UploadE2E{Header: Value(e2eHeader(t)), Meta: Value(randomB64(t, encryption.E2EMetaEnvelopeSize))}
	limits := FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}
	for _, size := range []int64{0, encryption.TagSize - 1, encryption.SHC1DoubleChunkSize + encryption.TagSize} {
		if _, err := f.files.CreateUpload(ctx, annA, UploadCreate{Size: Value(size), E2E: Value(e2e), FileLimits: limits}); errCode(err) != CodeValidationFailed {
			t.Errorf("size %d = %v", size, err)
		}
	}
	if _, err := f.files.CreateUpload(ctx, annA, UploadCreate{Name: Value("a.txt"), Size: Value[int64](40), E2E: Value(e2e), FileLimits: limits}); errCode(err) != CodeValidationFailed {
		t.Errorf("an end-to-end upload with a name = %v", err)
	}
	created, err := f.files.CreateUpload(ctx, annA, UploadCreate{Size: Value[int64](40), E2E: Value(e2e), FileLimits: limits, ServerEncryption: Value(true)})
	if err != nil || created.ChunkBodySize != e2eBodyChunk(created.ChunkSize) || created.ChunkSize%encryption.SHC1ChunkSize != 0 {
		t.Fatalf("CreateUpload = %+v, %v", created, err)
	}
	body := randomContent(t, 40)
	sum := sha256.Sum256(body)
	if err := f.files.PutChunk(ctx, annA, created.ID, 0, ChunkBody{Body: bytes.NewReader(body), ContentLength: 40, SHA256: sum[:]}); err != nil {
		t.Fatal(err)
	}
	file, _, err := f.files.CompleteUpload(ctx, annA, created.ID)
	if err != nil || !file.E2E || file.E2EEnvelope != nil || file.E2EHeader == nil || file.Name != "" || file.Size != 40 || !file.ServerEncryption {
		t.Fatalf("an end-to-end upload without an envelope = %+v, %v", file, err)
	}
	if content, err := f.readContent(t, annA, file.ID, "bytes=10-19"); err != nil || !bytes.Equal(content, body[10:20]) {
		t.Fatalf("range of the ciphertext = %x, %v", content, err)
	}
	if _, err := f.files.CreateArchive(ctx, annA, ArchiveRequest{FileIDs: Value([]int64{file.ID})}); errCode(err) != CodeValidationFailed {
		t.Errorf("an archive of end-to-end files only = %v", err)
	}
	plain := f.upload(t, annA, "plain.txt", "plain", UploadOptions{})
	if ticket, err := f.files.CreateArchive(ctx, annA, ArchiveRequest{FileIDs: Value([]int64{file.ID, plain.ID})}); err != nil || ticket.Files != 1 {
		t.Errorf("an archive with an end-to-end file = %+v, %v", ticket, err)
	}

	userKey := f.createUserKey(t, annA)
	if _, err := f.files.DuplicateFile(ctx, annA, file.ID, FileDuplicate{FileLimits: limits}); errReason(err) != ReasonE2EKeyRequired {
		t.Errorf("DuplicateFile without e2e = %v", err)
	}
	envelope := E2EEnvelope{WrappedKey: randomB64(t, encryption.E2EWrapSize), UserKeyID: userKey.UserKeyID}
	dup, err := f.files.DuplicateFile(ctx, annA, file.ID, FileDuplicate{FileLimits: limits, E2E: Value(envelope)})
	if err != nil || !dup.E2E || dup.E2EEnvelope == nil || dup.E2EEnvelope.UserKeyID != userKey.UserKeyID {
		t.Fatalf("DuplicateFile = %+v, %v", dup, err)
	}
	if got, err := f.files.GetFile(ctx, f.session(t, f.admin), dup.ID); err != nil || got.E2EEnvelope != nil {
		t.Errorf("an administrator sees the envelope of another user = %+v, %v", got, err)
	}
	index, err := f.files.GetFileE2EIndex(ctx, annA, nil)
	if err != nil || len(index.Items) != 2 || index.Truncated {
		t.Fatalf("GetFileE2EIndex = %+v, %v", index, err)
	}

	f.setSetting(t, settings.ServerPublicURL, "http://files.example.org")
	if _, err := f.files.CreateUpload(ctx, annA, UploadCreate{Size: Value[int64](40), E2E: Value(e2e), FileLimits: limits}); errCode(err) != CodePolicyViolation {
		t.Errorf("an end-to-end upload over http = %v", err)
	}
	f.setSetting(t, settings.EncryptionE2EPolicy, settings.PolicyRequired)
	f.upload(t, annA, "b.txt", "b", UploadOptions{})
}

// TestE2ELinkChanges turns the end-to-end encryption of a link on and off
// and moves an end-to-end encrypted link to a group that cannot open its
// key: its owner is refused (last_key_holder) and an administrator
// confirms the loss.
func TestE2ELinkChanges(t *testing.T) {
	f := newE2EFixture(t)
	ctx := context.Background()
	ann := f.addCreator(t, "ann@example.com")
	annA := f.session(t, ann)
	annKey := f.createUserKey(t, annA)
	r := f.createLink(t, annA, FileRequestCreate{})
	if r.E2E || r.E2EKey != nil {
		t.Fatalf("plain link = %+v", r)
	}
	if _, err := f.files.UpdateFileRequest(ctx, annA, r.ID, FileRequestUpdate{E2E: Value(true)}, ""); errCode(err) != CodeValidationFailed {
		t.Fatalf("turning on without e2e_key = %v", err)
	}
	on, err := f.files.UpdateFileRequest(ctx, annA, r.ID, FileRequestUpdate{E2E: Value(true), E2EKey: Value(RequestE2EKeyInput{
		PublicKey: Value(newPublicKey(t)), Shares: Value([]KeyShare{userShare(t, ann, annKey)})})}, "")
	if err != nil || !on.E2E || on.E2EKey == nil {
		t.Fatalf("turning on = %+v, %v", on, err)
	}
	off, err := f.files.UpdateFileRequest(ctx, annA, r.ID, FileRequestUpdate{E2E: Value(false)}, "")
	if err != nil || off.E2E || off.E2EKey != nil {
		t.Fatalf("turning off = %+v, %v", off, err)
	}
	if keys, err := models.ListFileRequestKeys(ctx, f.db, r.ID); err != nil || len(keys) != 1 || keys[0].RetiredAt == nil {
		t.Fatalf("keys after turning off = %+v, %v", keys, err)
	}

	e2e := f.e2eLink(t, annA, FileRequestCreate{}, userShare(t, ann, annKey))
	f.sendE2E(t, e2e, 16)
	g := f.newGroup(t, "Receivers", nil, ann.ID)
	annA = f.session(t, ann)
	if _, err := f.files.TransferFileRequest(ctx, annA, e2e.ID, FileRequestTransfer{OwnerGroupID: Value(g.ID)}); errReason(err) != ReasonLastKeyHolder {
		t.Fatalf("TransferFileRequest by the owner = %v", err)
	}
	adminA := f.session(t, f.admin)
	if _, err := f.files.TransferFileRequest(ctx, adminA, e2e.ID, FileRequestTransfer{OwnerGroupID: Value(g.ID)}); errReason(err) != ReasonE2ELossNotAccepted {
		t.Fatalf("TransferFileRequest by an administrator = %v", err)
	}
	moved, err := f.files.TransferFileRequest(ctx, adminA, e2e.ID, FileRequestTransfer{OwnerGroupID: Value(g.ID), AcceptE2ELoss: Value(true)})
	if err != nil || moved.E2ERekeySuggestedAt == nil {
		t.Fatalf("TransferFileRequest with accept_e2e_loss = %+v, %v", moved, err)
	}
	f.setSetting(t, settings.EncryptionE2EPolicy, settings.PolicyRequired)
	if _, err := f.files.UpdateFileRequest(ctx, adminA, e2e.ID, FileRequestUpdate{E2E: Value(false)}, ""); errCode(err) != CodePolicyViolation {
		t.Fatalf("turning off while required = %v", err)
	}
}
