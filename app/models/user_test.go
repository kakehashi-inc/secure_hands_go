package models_test

import (
	"database/sql"
	"errors"
	"testing"

	"secure_hands/app/models"
)

func TestUserRoundTripAndChecks(t *testing.T) {
	db := openDB(t)
	id := newUser(t, db, "alice@example.test", models.RoleAdmin)
	u, err := models.GetUser(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "alice@example.test" || u.Theme != models.ThemeAuto || u.RowVersion != 1 ||
		u.UploadLastValues != "{}" || u.ListPreferences != "{}" || u.DeletedAt != nil || u.TOTPEnabled {
		t.Errorf("GetUser = %+v", u)
	}
	if got, err := models.GetActiveUserByEmail(ctx, db, "alice@example.test"); err != nil || got.ID != id {
		t.Errorf("GetActiveUserByEmail = %v, %v", got.ID, err)
	}
	if _, err := models.GetActiveUserByEmail(ctx, db, "nobody@example.test"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetActiveUserByEmail(unknown) = %v", err)
	}

	base := models.User{
		DisplayName: "B", PasswordHash: "$argon2id$x", Role: models.RoleUser, Language: "ja",
		Timezone: "Asia/Tokyo", CreatedAt: 1, UpdatedAt: 1,
	}
	bad := map[string]func(u *models.User){
		"upper-case email":         func(u *models.User) { u.Email = "Bob@example.test" },
		"email without local part": func(u *models.User) { u.Email = "@example.test" },
		"unknown language":         func(u *models.User) { u.Email = "b1@example.test"; u.Language = "xx" },
		"unknown role":             func(u *models.User) { u.Email = "b2@example.test"; u.Role = "root" },
		"other password hash":      func(u *models.User) { u.Email = "b3@example.test"; u.PasswordHash = "plain" },
		"empty display name":       func(u *models.User) { u.Email = "b4@example.test"; u.DisplayName = "" },
		"totp without secret":      func(u *models.User) { u.Email = "b5@example.test"; u.TOTPEnabled = true },
		"anonymized not deleted": func(u *models.User) {
			u.Email = "b6@example.test"
			u.DisplayName = ""
			u.AnonymizedAt = ptr(int64(5))
		},
	}
	for name, mutate := range bad {
		u := base
		mutate(&u)
		if err := models.InsertUser(ctx, db, &u); !models.IsCheckViolation(err) {
			t.Errorf("%s: InsertUser = %v, want a CHECK constraint failure", name, err)
		}
	}

	// The address is unique among users that are not deleted only.
	dup := base
	dup.Email = "alice@example.test"
	if err := models.InsertUser(ctx, db, &dup); !models.IsUniqueViolation(err) {
		t.Errorf("duplicate active email = %v", err)
	}
	other := newUser(t, db, "bob@example.test", models.RoleUser)
	if err := models.MarkUserDeleted(ctx, db, other, 50); err != nil {
		t.Fatal(err)
	}
	if again := newUser(t, db, "bob@example.test", models.RoleUser); again == other {
		t.Error("the address of a deleted user was not reusable")
	}
}

func TestUserAdminAndDeletionRules(t *testing.T) {
	db := openDB(t)
	admin := newUser(t, db, "admin@example.test", models.RoleAdmin)

	_, err := db.ExecContext(ctx, `UPDATE users SET role = 'user' WHERE id = ?`, admin)
	expectReason(t, err, models.ReasonLastActiveAdmin)
	expectReason(t, models.MarkUserDeleted(ctx, db, admin, 10), models.ReasonLastActiveAdmin)
	_, err = db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, admin)
	expectReason(t, err, models.ReasonUserUndeletable)

	second := newUser(t, db, "admin2@example.test", models.RoleAdmin)
	if n, err := models.CountActiveAdmins(ctx, db); err != nil || n != 2 {
		t.Errorf("CountActiveAdmins = %d, %v", n, err)
	}
	mustExec(t, db, `UPDATE users SET role = 'user' WHERE id = ?`, second)
	mustExec(t, db, `UPDATE users SET role = 'admin' WHERE id = ?`, second)
	if err := models.MarkUserDeleted(ctx, db, second, 20); err != nil {
		t.Fatalf("deleting one of two admins = %v", err)
	}

	// Deletion and anonymization cannot be undone or changed.
	_, err = db.ExecContext(ctx, `UPDATE users SET deleted_at = NULL WHERE id = ?`, second)
	expectReason(t, err, models.ReasonUserDeletionFinal)
	_, err = db.ExecContext(ctx, `UPDATE users SET deleted_at = 21 WHERE id = ?`, second)
	expectReason(t, err, models.ReasonUserDeletionFinal)
	mustExec(t, db, `UPDATE users SET email = 'deleted-' || id || '@anonymized.invalid', display_name = '',
		anonymized_at = 30 WHERE id = ?`, second)
	_, err = db.ExecContext(ctx, `UPDATE users SET anonymized_at = NULL, display_name = 'x' WHERE id = ?`, second)
	expectReason(t, err, models.ReasonUserAnonymizationFinal)
	_, err = db.ExecContext(ctx, `UPDATE users SET display_name = 'x' WHERE id = ?`, second)
	expectCheck(t, err)
}

func TestUserSoftDeleteCleansUp(t *testing.T) {
	db := openDB(t)
	newUser(t, db, "admin@example.test", models.RoleAdmin)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	gone := newUser(t, db, "gone@example.test", models.RoleUser)
	group := newGroup(t, db, "Editors")

	s := models.Session{
		UserID: gone, TokenHash: hex64(1), State: models.SessionActive, CSRFSecret: make([]byte, 32),
		CreatedAt: 1, RotatedAt: 1, LastSeenAt: 1, IdleExpiresAt: 100, AbsoluteExpiresAt: 200,
	}
	if err := models.InsertSession(ctx, db, &s); err != nil {
		t.Fatal(err)
	}
	k := models.APIKey{
		UserID: gone, Name: "ci", KeyPrefix: "shk_abcdefgh", KeyMAC: hex64(2), KeyEnc: []byte{1},
		CreatedVia: models.CreatedViaCLI, ExpiresAt: 1000, CreatedAt: 1,
	}
	if err := models.InsertAPIKey(ctx, db, &k); err != nil {
		t.Fatal(err)
	}
	if err := models.PutPasswordResetToken(ctx, db, models.PasswordResetToken{
		UserID: gone, TokenHash: hex64(3), ExpiresAt: 1800, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := models.PutEmailChangeRequest(ctx, db, models.EmailChangeRequest{
		UserID: gone, NewEmail: "new@example.test", CodeMAC: hex64(4), ExpiresAt: 1800, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: group, UserID: gone, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	gk := models.GroupE2EKey{GroupID: group, PublicKey: publicKey(1), CreatedByUserID: gone, CreatedAt: 1}
	if err := models.InsertGroupE2EKey(ctx, db, &gk); err != nil {
		t.Fatal(err)
	}
	if err := models.InsertGroupE2EKeyShare(ctx, db, models.GroupE2EKeyShare{
		GroupE2EKeyID: gk.ID, UserID: gone, WrappedByUserID: gone, WrappedPrivateKey: wrapped(126, 1), CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	req := newFileRequest(t, db, 1, &owner, nil)
	if err := models.InsertFileRequestMember(ctx, db, models.FileRequestMember{FileRequestID: req, UserID: gone, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	rk := models.FileRequestKey{FileRequestID: &req, PublicKey: publicKey(2), CreatedByUserID: owner, CreatedAt: 1}
	if err := models.InsertFileRequestKey(ctx, db, &rk); err != nil {
		t.Fatal(err)
	}
	share := models.FileRequestKeyShare{FileRequestKeyID: rk.ID, UserID: &gone, WrappedByUserID: owner,
		WrappedPrivateKey: wrapped(126, 2), CreatedAt: 1}
	if err := models.InsertFileRequestKeyShare(ctx, db, &share); err != nil {
		t.Fatal(err)
	}

	if err := models.MarkUserDeleted(ctx, db, gone, 77); err != nil {
		t.Fatal(err)
	}
	for table, query := range map[string]string{
		"sessions":                `SELECT count(*) FROM sessions WHERE user_id = ?`,
		"password_reset_tokens":   `SELECT count(*) FROM password_reset_tokens WHERE user_id = ?`,
		"email_change_requests":   `SELECT count(*) FROM email_change_requests WHERE user_id = ?`,
		"group_members":           `SELECT count(*) FROM group_members WHERE user_id = ?`,
		"group_e2e_key_shares":    `SELECT count(*) FROM group_e2e_key_shares WHERE user_id = ?`,
		"file_request_members":    `SELECT count(*) FROM file_request_members WHERE user_id = ?`,
		"file_request_key_shares": `SELECT count(*) FROM file_request_key_shares WHERE user_id = ?`,
	} {
		if n := count(t, db, query, gone); n != 0 {
			t.Errorf("%s rows of the deleted user = %d", table, n)
		}
	}
	got, err := models.GetAPIKey(ctx, db, k.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RevokedAt == nil || *got.RevokedAt != 77 || got.KeyEnc != nil || got.RowVersion != 2 {
		t.Errorf("API key after the deletion = %+v", got)
	}
	// A deleted user cannot be added again.
	err = models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: group, UserID: gone, AddedAt: 2})
	expectReason(t, err, models.ReasonUserDeleted)
	err = models.InsertFileRequestMember(ctx, db, models.FileRequestMember{FileRequestID: req, UserID: gone, AddedAt: 2})
	expectReason(t, err, models.ReasonUserDeleted)
}

func TestPermissionsKeepViewWithManage(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	if err := models.GrantUserPermission(ctx, db, u, models.PermissionSharedManage, 5); err != nil {
		t.Fatal(err)
	}
	if err := models.GrantUserPermission(ctx, db, u, models.PermissionSharedManage, 6); err != nil {
		t.Fatalf("granting a held permission again = %v", err)
	}
	perms, err := models.ListUserPermissions(ctx, db, u)
	if err != nil {
		t.Fatal(err)
	}
	if len(perms) != 2 || perms[0].Permission != models.PermissionSharedManage ||
		perms[1].Permission != models.PermissionSharedView || perms[1].GrantedAt != 5 {
		t.Errorf("permissions after granting shared.manage = %+v", perms)
	}
	expectReason(t, models.RevokeUserPermission(ctx, db, u, models.PermissionSharedView), models.ReasonViewRequiredByManage)
	_, err = db.ExecContext(ctx, `UPDATE user_permissions SET permission = 'logs.view' WHERE user_id = ?`, u)
	expectReason(t, err, models.ReasonRowKeyImmutable)
	if err := models.RevokeUserPermission(ctx, db, u, models.PermissionSharedManage); err != nil {
		t.Fatal(err)
	}
	if err := models.RevokeUserPermission(ctx, db, u, models.PermissionSharedView); err != nil {
		t.Fatal(err)
	}
	expectCheck(t, models.GrantUserPermission(ctx, db, u, "admin", 1))
	for _, p := range models.AllPermissions {
		if err := models.GrantUserPermission(ctx, db, u, p, 1); err != nil {
			t.Errorf("GrantUserPermission(%s) = %v", p, err)
		}
	}
}

func TestSessionsAndAPIKeys(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	s := models.Session{
		UserID: u, TokenHash: hex64(1), State: models.SessionMFAPending, CSRFSecret: make([]byte, 32),
		CreatedAt: 1, RotatedAt: 1, LastSeenAt: 1, IdleExpiresAt: 100, AbsoluteExpiresAt: 200,
		IP: ptr("192.0.2.1"), UserAgent: ptr("test"),
	}
	if err := models.InsertSession(ctx, db, &s); err != nil {
		t.Fatal(err)
	}
	if got, err := models.GetSessionByTokenHash(ctx, db, hex64(1)); err != nil || got.ID != s.ID || *got.IP != "192.0.2.1" {
		t.Errorf("GetSessionByTokenHash = %+v, %v", got, err)
	}
	badSessions := []func(s *models.Session){
		func(s *models.Session) { s.TokenHash = hex64(2); s.CSRFSecret = make([]byte, 16) },
		func(s *models.Session) { s.TokenHash = hex64(3); s.IdleExpiresAt = 300 },
		func(s *models.Session) { s.TokenHash = hex64(4); s.PrevTokenHash = ptr(hex64(5)) },
		func(s *models.Session) { s.TokenHash = hex64(6); s.State = "unknown" },
		func(s *models.Session) { s.TokenHash = "ABC" },
	}
	for _, mutate := range badSessions {
		bad := s
		mutate(&bad)
		expectCheck(t, models.InsertSession(ctx, db, &bad))
	}
	if list, err := models.ListUserSessions(ctx, db, u); err != nil || len(list) != 1 {
		t.Errorf("ListUserSessions = %d, %v", len(list), err)
	}
	if err := models.DeleteSession(ctx, db, s.ID); err != nil {
		t.Fatal(err)
	}

	k := models.APIKey{
		UserID: u, Name: "deploy", KeyPrefix: "shk_12345678", KeyMAC: hex64(9), KeyEnc: []byte{1, 2},
		CreatedVia: models.CreatedViaWeb, ExpiresAt: 1000, CreatedAt: 1,
	}
	if err := models.InsertAPIKey(ctx, db, &k); err != nil {
		t.Fatal(err)
	}
	for _, scope := range models.AllScopes {
		if err := models.AddAPIKeyScope(ctx, db, k.ID, scope); err != nil {
			t.Errorf("AddAPIKeyScope(%s) = %v", scope, err)
		}
	}
	expectCheck(t, models.AddAPIKeyScope(ctx, db, k.ID, "files:admin"))
	if scopes, err := models.ListAPIKeyScopes(ctx, db, k.ID); err != nil || len(scopes) != len(models.AllScopes) {
		t.Errorf("ListAPIKeyScopes = %v, %v", scopes, err)
	}
	_, err := db.ExecContext(ctx, `UPDATE api_keys SET revoked_at = 5 WHERE id = ?`, k.ID)
	expectCheck(t, err)
	mustExec(t, db, `UPDATE api_keys SET revoked_at = 5, key_enc = NULL WHERE id = ?`, k.ID)
	if got, err := models.GetAPIKeyByMAC(ctx, db, hex64(9)); err != nil || got.RevokedAt == nil {
		t.Errorf("GetAPIKeyByMAC = %+v, %v", got, err)
	}
	if err := models.DeleteAPIKey(ctx, db, k.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM api_key_scopes`); n != 0 {
		t.Errorf("scopes left after deleting the key = %d", n)
	}

	codes := []string{hex64(20), hex64(21)}
	for _, c := range codes {
		if err := models.InsertUserTOTPRecoveryCode(ctx, db, &models.UserTOTPRecoveryCode{UserID: u, CodeHash: c, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := models.UseUserTOTPRecoveryCode(ctx, db, u, codes[0], 9); err != nil || !ok {
		t.Errorf("first use = %v, %v", ok, err)
	}
	if ok, err := models.UseUserTOTPRecoveryCode(ctx, db, u, codes[0], 10); err != nil || ok {
		t.Errorf("second use = %v, %v", ok, err)
	}
	if list, err := models.ListUserTOTPRecoveryCodes(ctx, db, u); err != nil || len(list) != 2 || list[0].UsedAt == nil {
		t.Errorf("ListUserTOTPRecoveryCodes = %+v, %v", list, err)
	}
	if err := models.DeleteUserTOTPRecoveryCodes(ctx, db, u); err != nil {
		t.Fatal(err)
	}

	// The pending reset and address change are one per user.
	for i, n := range []int{30, 31} {
		if err := models.PutPasswordResetToken(ctx, db, models.PasswordResetToken{
			UserID: u, TokenHash: hex64(n), ExpiresAt: int64(1800 + i), CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := models.GetPasswordResetTokenByHash(ctx, db, hex64(31)); err != nil || got.ExpiresAt != 1801 {
		t.Errorf("GetPasswordResetTokenByHash = %+v, %v", got, err)
	}
	if _, err := models.GetPasswordResetTokenByHash(ctx, db, hex64(30)); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("replaced token = %v", err)
	}
	expectCheck(t, models.PutPasswordResetToken(ctx, db, models.PasswordResetToken{
		UserID: u, TokenHash: hex64(32), FailedAttempts: 6, ExpiresAt: 1800, CreatedAt: 1}))
	// The tries of a second factor are taken on the row of the token, up
	// to the limit.
	for want := range int64(5) {
		if n, err := models.TakePasswordResetAttempt(ctx, db, hex64(31), 5); err != nil || n != want+1 {
			t.Fatalf("TakePasswordResetAttempt %d = %d, %v", want+1, n, err)
		}
	}
	if n, err := models.TakePasswordResetAttempt(ctx, db, hex64(31), 5); err != nil || n != 0 {
		t.Errorf("TakePasswordResetAttempt 6 = %d, %v", n, err)
	}
	if n, err := models.TakePasswordResetAttempt(ctx, db, hex64(30), 5); err != nil || n != 0 {
		t.Errorf("TakePasswordResetAttempt of a replaced token = %d, %v", n, err)
	}
	if ok, err := models.DeletePasswordResetTokenByHash(ctx, db, hex64(30)); err != nil || ok {
		t.Errorf("DeletePasswordResetTokenByHash of a replaced token = %v, %v", ok, err)
	}
	if ok, err := models.DeletePasswordResetTokenByHash(ctx, db, hex64(31)); err != nil || !ok {
		t.Errorf("DeletePasswordResetTokenByHash = %v, %v", ok, err)
	}
	if _, err := models.GetPasswordResetTokenByHash(ctx, db, hex64(31)); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("after the removal = %v", err)
	}
	if n, err := models.TakePasswordResetAttempt(ctx, db, hex64(31), 5); err != nil || n != 0 {
		t.Errorf("TakePasswordResetAttempt after the removal = %d, %v", n, err)
	}

	// A token is used once and only before it expires.
	if err := models.PutPasswordResetToken(ctx, db, models.PasswordResetToken{
		UserID: u, TokenHash: hex64(33), ExpiresAt: 1800, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		hash string
		now  int64
		want bool
	}{{hex64(34), 1, false}, {hex64(33), 1800, false}, {hex64(33), 1799, true}, {hex64(33), 1, false}} {
		if used, err := models.UsePasswordResetToken(ctx, db, u, c.hash, c.now); err != nil || used != c.want {
			t.Errorf("UsePasswordResetToken %d = %v, %v", i+1, used, err)
		}
	}
	if err := models.PutPasswordResetToken(ctx, db, models.PasswordResetToken{
		UserID: u, TokenHash: hex64(35), ExpiresAt: 1800, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		if removed, err := models.DeletePasswordResetToken(ctx, db, u); err != nil || removed != want {
			t.Errorf("DeletePasswordResetToken = %v, %v", removed, err)
		}
	}
	expectCheck(t, models.PutEmailChangeRequest(ctx, db, models.EmailChangeRequest{
		UserID: u, NewEmail: "New@example.test", CodeMAC: hex64(40), ExpiresAt: 1800, CreatedAt: 1}))
	expectCheck(t, models.PutEmailChangeRequest(ctx, db, models.EmailChangeRequest{
		UserID: u, NewEmail: "new@example.test", CodeMAC: hex64(40), ExpiresAt: 1, CreatedAt: 1}))
	if err := models.PutEmailChangeRequest(ctx, db, models.EmailChangeRequest{
		UserID: u, NewEmail: "new@example.test", CodeMAC: hex64(40), ExpiresAt: 1800, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if got, err := models.GetEmailChangeRequest(ctx, db, u); err != nil || got.NewEmail != "new@example.test" {
		t.Errorf("GetEmailChangeRequest = %+v, %v", got, err)
	}
	if err := models.DeleteEmailChangeRequest(ctx, db, u); err != nil {
		t.Fatal(err)
	}
}

func TestUserE2EKeys(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	k := models.UserE2EKey{
		UserID: u, UMKByPassphrase: wrapped(60, 1), UMKByRecovery: wrapped(60, 2),
		ECDHPrivateWrapped: wrapped(60, 3), PassphraseKDF: `{"alg":"PBKDF2"}`, ECDHPublicKey: publicKey(1),
		CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertUserE2EKey(ctx, db, &k); err != nil {
		t.Fatal(err)
	}
	second := k
	if err := models.InsertUserE2EKey(ctx, db, &second); !models.IsUniqueViolation(err) {
		t.Errorf("a second active key = %v", err)
	}
	_, err := db.ExecContext(ctx, `UPDATE user_e2e_keys SET umk_by_recovery = NULL WHERE id = ?`, k.ID)
	expectCheck(t, err)
	if err := models.RevokeUserE2EKeys(ctx, db, u, 9); err != nil {
		t.Fatal(err)
	}
	got, err := models.GetUserE2EKey(ctx, db, k.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RevokedAt == nil || got.UMKByPassphrase != nil || got.ECDHPrivateWrapped != nil || len(got.ECDHPublicKey) != 65 {
		t.Errorf("revoked key = %+v", got)
	}
	if _, err := models.GetActiveUserE2EKey(ctx, db, u); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetActiveUserE2EKey after revoking = %v", err)
	}
	if err := models.DeleteUnusedRevokedUserE2EKeys(ctx, db, u); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetUserE2EKey(ctx, db, k.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("revoked key that nothing points to after the cleanup = %v", err)
	}
}
