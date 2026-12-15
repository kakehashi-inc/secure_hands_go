package services

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// testPassword is the password of the users of the account fixture.
const testPassword = "correct horse battery"

// testIP is the client IP of the actors of the account fixture.
var testIP = netip.MustParseAddr("192.0.2.10")

// accountFixture runs the account services over a test database with cheap
// password hashing, a settable clock and the auth and audit log files of a
// data directory, with one administrator.
type accountFixture struct {
	db       *sql.DB
	dir      string
	clock    *testClock
	sessions *Sessions
	limits   *AuthLimits
	reauth   *Reauthenticator
	audit    *Audit
	auth     *Auth
	users    *Users
	hash     string // the hash of testPassword
	admin    models.User
}

func newAccountFixture(t *testing.T) *accountFixture {
	t.Helper()
	db, dir := openTestDB(t)
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	pool := security.NewPasswordPool(security.Argon2Params{Memory: 64, Time: 1, Threads: 1}, 2, time.Second)
	hash, err := pool.Hash(context.Background(), testPassword)
	if err != nil {
		t.Fatal(err)
	}
	files := modules.OpenLogFiles(dir, slog.DiscardHandler, modules.LogAuth, modules.LogAudit)
	t.Cleanup(files.Close)
	snapshot := loadSnapshot(t, db)
	log := NewAuthLog(files)
	log.now = clock.now
	limits := NewAuthLimits(snapshot, log)
	limits.now = clock.now
	sessions := newTestSessions(t, db, clock)
	reauth := NewReauthenticator(sessions, limits, log)
	reauth.passwords = pool
	audit := NewAudit(snapshot, files)
	audit.now = clock.now
	auth := NewAuth(db, snapshot, sessions, limits, log, audit)
	auth.passwords, auth.now = pool, clock.now
	reauth.OnResult = auth.RecordReauth
	users := NewUsers(db, snapshot, sessions, reauth, limits, audit)
	users.passwords, users.now = pool, clock.now
	f := &accountFixture{
		db: db, dir: dir, clock: clock, sessions: sessions, limits: limits, reauth: reauth,
		audit: audit, auth: auth, users: users, hash: hash,
	}
	f.admin = f.addUser(t, "admin@example.test", models.RoleAdmin)
	return f
}

// addUser adds an active user with testPassword.
func (f *accountFixture) addUser(t *testing.T, email, role string) models.User {
	t.Helper()
	return addTestUser(t, f.db, email, role, f.hash)
}

// session returns the actor of a new active session of user.
func (f *accountFixture) session(t *testing.T, user models.User) *Actor {
	t.Helper()
	ctx := context.Background()
	_, sess, _, err := f.sessions.Create(ctx, NewSession{UserID: user.ID, State: models.SessionActive, IP: testIP, UserAgent: "test agent"})
	if err != nil {
		t.Fatal(err)
	}
	user, err = models.GetUser(ctx, f.db, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	actor := &Actor{User: user, Session: &sess, IP: testIP, UserAgent: "test agent"}
	if err := LoadAccess(ctx, f.db, actor); err != nil {
		t.Fatal(err)
	}
	return actor
}

// apiKey returns the actor of a new API key of user with scopes.
func (f *accountFixture) apiKey(t *testing.T, user models.User, scopes ...string) *Actor {
	t.Helper()
	ctx := context.Background()
	var n int64
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM api_keys`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	key := models.APIKey{
		UserID: user.ID, Name: "key", KeyPrefix: "shk_abcdefgh", KeyMAC: fmt.Sprintf("%064x", n+1),
		CreatedVia: "api", ExpiresAt: f.clock.t.Unix() + 86400, CreatedAt: f.clock.t.Unix(),
	}
	if err := models.InsertAPIKey(ctx, f.db, &key); err != nil {
		t.Fatal(err)
	}
	actor := &Actor{User: user, APIKey: &key, Scopes: scopes, IP: testIP, UserAgent: "test agent"}
	if err := LoadAccess(ctx, f.db, actor); err != nil {
		t.Fatal(err)
	}
	return actor
}

// setSetting stores a setting.
func (f *accountFixture) setSetting(t *testing.T, key, value string) {
	t.Helper()
	if err := models.SetSetting(context.Background(), f.db, key, value); err != nil {
		t.Fatal(err)
	}
}

// auditRows returns the audit_logs rows, the oldest first.
func (f *accountFixture) auditRows(t *testing.T) []models.AuditLog {
	t.Helper()
	rows, err := models.ListAuditLogs(context.Background(), f.db, 1000)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(rows)
	return rows
}

// actions returns the actions of the audit_logs rows, the oldest first.
func (f *accountFixture) actions(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, row := range f.auditRows(t) {
		out = append(out, row.Action)
	}
	return out
}

// clearAudit removes every audit_logs row.
func (f *accountFixture) clearAudit(t *testing.T) {
	t.Helper()
	if _, err := f.db.Exec(`DELETE FROM audit_logs`); err != nil {
		t.Fatal(err)
	}
}

// auditFile returns the lines of the audit log files, decoded.
func (f *accountFixture) auditFile(t *testing.T) []map[string]any {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(f.dir, "logs", "audit", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(b)) {
			var m map[string]any
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatalf("audit line %q: %v", line, err)
			}
			out = append(out, m)
		}
	}
	return out
}

// errCode returns the code of an *Error, "" for nil and "?" for any other
// error.
func errCode(err error) string {
	var se *Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &se):
		return se.Code
	}
	return "?"
}

// fieldRules returns the entries of params.errors of a validation_failed
// error as "field:rule".
func fieldRules(err error) []string {
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeValidationFailed {
		return nil
	}
	var out []string
	for _, fe := range se.Params["errors"].([]FieldError) {
		out = append(out, fe.Field+":"+fe.Rule)
	}
	return out
}

// set returns a present Optional of v.
func set[T any](v T) Optional[T] {
	return Optional[T]{Set: true, Value: v}
}

// null returns the Optional of a member that is null.
func null[T any]() Optional[T] {
	return Optional[T]{Set: true, Null: true}
}

func TestCreateUser(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	admin := f.session(t, f.admin)
	f.setSetting(t, settings.UsersDefaultPermissions, `["others.manage"]`)

	created, err := f.users.CreateUser(ctx, admin, UserCreate{
		Email: set(" New.User@Example.TEST "), GeneratePassword: set(true),
	})
	if err != nil {
		t.Fatalf("CreateUser = %v", err)
	}
	defaults := settings.Defaults()
	if *created.Email != "new.user@example.test" || created.DisplayName != "new.user" || created.Role != models.RoleUser ||
		!created.MustChangePassword || created.Language != defaults.String(settings.SiteDefaultLanguage) ||
		created.Timezone != defaults.String(settings.SiteDefaultTimezone) || created.QuotaBytes != nil {
		t.Errorf("defaults = %+v", created)
	}
	if len(created.Password) != security.GeneratedPasswordLength {
		t.Errorf("generated password %q", created.Password)
	}
	if want := []string{models.PermissionOthersView, models.PermissionOthersManage}; !reflect.DeepEqual(orderPermissions(created.Permissions), orderPermissions(want)) {
		t.Errorf("permissions = %v", created.Permissions)
	}
	stored, err := models.GetUser(ctx, f.db, created.ID)
	if err != nil || stored.PasswordChangedAt == nil {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	lease, _ := f.users.passwords.Acquire(ctx)
	ok, _ := lease.Verify(created.Password, stored.PasswordHash)
	lease.Release()
	if !ok {
		t.Error("the generated password does not verify")
	}
	rows := f.auditRows(t)
	last := rows[len(rows)-1]
	if last.Action != ActionUserCreate || *last.TargetID != created.ID || last.ActorType != models.ActorUser ||
		last.Details != `{"permissions":["others.view","others.manage"],"role":"user"}` {
		t.Errorf("audit = %+v %s", last, last.Details)
	}

	// A given password is checked and not returned; an admin gets no rows.
	adm, err := f.users.CreateUser(ctx, admin, UserCreate{
		Email: set("second@example.test"), Password: set("another long password"), Role: set(models.RoleAdmin),
		DisplayName: set("  Second\u0007 "), MustChangePassword: set(false), QuotaBytes: set(int64(1024)),
	})
	if err != nil || adm.Password != "" || adm.DisplayName != "Second" || adm.MustChangePassword ||
		len(adm.Permissions) != 0 || len(adm.EffectivePermissions) != len(models.AllPermissions) || *adm.Quota.LimitBytes != 1024 {
		t.Errorf("admin = %+v, %v", adm, err)
	}

	for name, tc := range map[string]struct {
		in    UserCreate
		code  string
		rules []string
	}{
		"no email":       {UserCreate{GeneratePassword: set(true)}, CodeValidationFailed, []string{"email:required"}},
		"bad email":      {UserCreate{Email: set("nope"), GeneratePassword: set(true)}, CodeValidationFailed, []string{"email:invalid_format"}},
		"null role":      {UserCreate{Email: set("x@example.test"), Role: null[string](), GeneratePassword: set(true)}, CodeValidationFailed, []string{"role:not_nullable"}},
		"bad role":       {UserCreate{Email: set("x@example.test"), Role: set("root"), GeneratePassword: set(true)}, CodeValidationFailed, []string{"role:invalid_format"}},
		"admin perms":    {UserCreate{Email: set("x@example.test"), Role: set(models.RoleAdmin), Permissions: set([]string{}), GeneratePassword: set(true)}, CodeValidationFailed, []string{"permissions:not_allowed"}},
		"unknown perm":   {UserCreate{Email: set("x@example.test"), Permissions: set([]string{"root"}), GeneratePassword: set(true)}, CodeValidationFailed, []string{"permissions:invalid_format"}},
		"no password":    {UserCreate{Email: set("x@example.test")}, CodeValidationFailed, []string{"password:required"}},
		"both passwords": {UserCreate{Email: set("x@example.test"), Password: set("long enough pw"), GeneratePassword: set(true)}, CodeValidationFailed, []string{"generate_password:not_allowed"}},
		"generate false": {UserCreate{Email: set("x@example.test"), GeneratePassword: set(false)}, CodeValidationFailed, []string{"generate_password:not_allowed"}},
		"short password": {UserCreate{Email: set("x@example.test"), Password: set("short")}, CodeValidationFailed, []string{"password:too_short"}},
		"bad timezone":   {UserCreate{Email: set("x@example.test"), Timezone: set("Mars/Base"), GeneratePassword: set(true)}, CodeValidationFailed, []string{"timezone:invalid_format"}},
		"negative quota": {UserCreate{Email: set("x@example.test"), QuotaBytes: set(int64(-1)), GeneratePassword: set(true)}, CodeValidationFailed, []string{"quota_bytes:out_of_range"}},
		"taken":          {UserCreate{Email: set("NEW.USER@example.test"), GeneratePassword: set(true)}, CodeEmailTaken, nil},
	} {
		_, err := f.users.CreateUser(ctx, admin, tc.in)
		if errCode(err) != tc.code || !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s: %v %v", name, err, fieldRules(err))
		}
	}

	// Only administrators, re-authenticated.
	user := f.session(t, f.addUser(t, "plain@example.test", models.RoleUser))
	if _, err := f.users.CreateUser(ctx, user, UserCreate{Email: set("y@example.test"), GeneratePassword: set(true)}); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}
	f.clock.t = f.clock.t.Add(ReauthValidity)
	if _, err := f.users.CreateUser(ctx, admin, UserCreate{Email: set("y@example.test"), GeneratePassword: set(true)}); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("without a recent reauth = %v", err)
	}
	key := f.apiKey(t, f.admin, models.ScopeUsersWrite)
	if _, err := f.users.CreateUser(ctx, key, UserCreate{
		Email: set("y@example.test"), GeneratePassword: set(true), Reauth: &Reauth{Password: testPassword},
	}); err != nil {
		t.Errorf("by an API key with reauth = %v", err)
	}
	if _, err := f.users.CreateUser(ctx, LocalActor(), UserCreate{Email: set("z@example.test"), GeneratePassword: set(true)}); err != nil {
		t.Errorf("by the CLI in local mode = %v", err)
	}
	if rows := f.auditRows(t); rows[len(rows)-1].ActorType != models.ActorCLILocal {
		t.Errorf("local actor recorded as %s", rows[len(rows)-1].ActorType)
	}
}

func TestUpdateUser(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	admin := f.session(t, f.admin)
	target := f.addUser(t, "target@example.test", models.RoleUser)
	if err := models.PutEmailChangeRequest(ctx, f.db, models.EmailChangeRequest{
		UserID: target.ID, NewEmail: "pending@example.test", CodeMAC: strings.Repeat("a", 64),
		ExpiresAt: f.clock.t.Unix() + 600, CreatedAt: f.clock.t.Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	f.clearAudit(t)

	got, err := f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{
		DisplayName: set("Target"), Language: set("ja"), Timezone: set("Asia/Tokyo"), QuotaBytes: set(int64(5)),
	}, ETag(target.RowVersion))
	if err != nil || got.DisplayName != "Target" || got.Language != "ja" || got.Timezone != "Asia/Tokyo" ||
		*got.QuotaBytes != 5 || got.RowVersion != target.RowVersion+1 {
		t.Fatalf("UpdateUser = %+v, %v", got, err)
	}
	if rows := f.auditRows(t); len(rows) != 1 || rows[0].Details != `{"changed":["display_name","language","timezone","quota_bytes"]}` {
		t.Errorf("audit = %+v", rows)
	}
	// A stale ETag, nothing to change, null quota.
	if _, err := f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{DisplayName: set("X")}, ETag(target.RowVersion)); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("stale If-Match = %v", err)
	}
	same, err := f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{DisplayName: set("Target")}, "")
	if err != nil || same.RowVersion != got.RowVersion {
		t.Errorf("no change = %+v, %v", same, err)
	}
	if got, err = f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{QuotaBytes: null[int64]()}, ""); err != nil || got.QuotaBytes != nil {
		t.Errorf("null quota = %+v, %v", got.QuotaBytes, err)
	}

	// The address changes at once and drops the pending change; the role
	// change records the permission rows.
	f.clearAudit(t)
	got, err = f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{Email: set("Moved@Example.test"), Role: set(models.RoleAdmin)}, "*")
	if err != nil || *got.Email != "moved@example.test" || got.Role != models.RoleAdmin || len(got.Permissions) != 0 {
		t.Fatalf("email and role = %+v, %v", got, err)
	}
	if _, err := models.GetEmailChangeRequest(ctx, f.db, target.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("pending email change = %v", err)
	}
	if want := []string{ActionEmailChange, ActionUserRoleChange}; !reflect.DeepEqual(f.actions(t), want) {
		t.Errorf("actions = %v", f.actions(t))
	}
	f.clearAudit(t)
	f.setSetting(t, settings.UsersDefaultPermissions, `["shared.manage"]`)
	got, err = f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{Role: set(models.RoleUser), AcceptE2ELoss: set(true)}, "")
	if err != nil || !reflect.DeepEqual(got.Permissions, []string{models.PermissionSharedView, models.PermissionSharedManage}) {
		t.Fatalf("demotion = %+v, %v", got.Permissions, err)
	}
	rows := f.auditRows(t)
	if len(rows) != 2 || rows[0].Details != `{"after":"user","before":"admin"}` ||
		rows[1].Details != `{"added":["shared.view","shared.manage"],"removed":[]}` {
		t.Errorf("demotion audit = %+v", rows)
	}

	for name, tc := range map[string]struct {
		id    int64
		in    UserUpdate
		code  string
		rules []string
	}{
		"null email":     {target.ID, UserUpdate{Email: null[string]()}, CodeValidationFailed, []string{"email:not_nullable"}},
		"bad name":       {target.ID, UserUpdate{DisplayName: set(" ")}, CodeValidationFailed, []string{"display_name:too_short"}},
		"long name":      {target.ID, UserUpdate{DisplayName: set(strings.Repeat("a", 101))}, CodeValidationFailed, []string{"display_name:too_long"}},
		"e2e without":    {target.ID, UserUpdate{AcceptE2ELoss: set(true)}, CodeValidationFailed, []string{"accept_e2e_loss:not_allowed"}},
		"taken":          {target.ID, UserUpdate{Email: set("admin@example.test")}, CodeEmailTaken, nil},
		"own address":    {f.admin.ID, UserUpdate{Email: set("me@example.test")}, CodeForbidden, nil},
		"last admin":     {f.admin.ID, UserUpdate{Role: set(models.RoleUser)}, CodeLastAdmin, nil},
		"unknown":        {999, UserUpdate{DisplayName: set("X")}, CodeNotFound, nil},
		"reauth on name": {target.ID, UserUpdate{DisplayName: set("Y"), Reauth: &Reauth{Password: testPassword}}, CodeBadRequest, nil},
	} {
		_, err := f.users.UpdateUser(ctx, admin, tc.id, tc.in, "")
		if errCode(err) != tc.code || !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s: %v %v", name, err, fieldRules(err))
		}
	}

	// Renaming needs no re-authentication; the address does.
	f.clock.t = f.clock.t.Add(ReauthValidity)
	if _, err := f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{DisplayName: set("Later")}, ""); err != nil {
		t.Errorf("rename without a recent reauth = %v", err)
	}
	if _, err := f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{Email: set("later@example.test")}, ""); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("address without a recent reauth = %v", err)
	}
}

func TestSetPermissionsAndReissue(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	admin := f.session(t, f.admin)
	target := f.addUser(t, "target@example.test", models.RoleUser)
	f.session(t, target)
	f.session(t, target)

	got, err := f.users.SetPermissions(ctx, admin, target.ID, PermissionsInput{Permissions: set([]string{models.PermissionOthersManage, models.PermissionOthersManage})})
	if err != nil || !reflect.DeepEqual(got.Permissions, []string{models.PermissionOthersView, models.PermissionOthersManage}) {
		t.Fatalf("SetPermissions = %v, %v", got, err)
	}
	f.clearAudit(t)
	if _, err := f.users.SetPermissions(ctx, admin, target.ID, PermissionsInput{Permissions: set([]string{})}); err != nil {
		t.Fatalf("SetPermissions to none = %v", err)
	}
	if rows := f.auditRows(t); len(rows) != 1 || rows[0].Details != `{"added":[],"removed":["others.view","others.manage"]}` {
		t.Errorf("audit = %+v", rows)
	}
	if _, err := f.users.SetPermissions(ctx, admin, target.ID, PermissionsInput{}); !reflect.DeepEqual(fieldRules(err), []string{"permissions:required"}) {
		t.Errorf("without permissions = %v", err)
	}
	if _, err := f.users.SetPermissions(ctx, admin, f.admin.ID, PermissionsInput{Permissions: set([]string{})}); !reflect.DeepEqual(fieldRules(err), []string{"permissions:not_allowed"}) {
		t.Errorf("for an admin = %v", err)
	}

	f.clearAudit(t)
	pw, err := f.users.ReissuePassword(ctx, admin, target.ID, PasswordReissue{GeneratePassword: set(true)})
	if err != nil || pw.Password == "" {
		t.Fatalf("ReissuePassword = %v, %v", pw, err)
	}
	stored, _ := models.GetUser(ctx, f.db, target.ID)
	if !stored.MustChangePassword {
		t.Error("must_change_password is not set")
	}
	if sessions, _ := models.ListUserSessions(ctx, f.db, target.ID); len(sessions) != 0 {
		t.Errorf("sessions left: %d", len(sessions))
	}
	if want := []string{ActionUserPasswordReissue, ActionSessionRevoke, ActionSessionRevoke}; !reflect.DeepEqual(f.actions(t), want) {
		t.Errorf("actions = %v", f.actions(t))
	}
	if pw, err := f.users.ReissuePassword(ctx, admin, target.ID, PasswordReissue{Password: set("a fresh long password")}); err != nil || pw.Password != "" {
		t.Errorf("given password = %v, %v", pw, err)
	}
	if _, err := f.users.ReissuePassword(ctx, admin, f.admin.ID, PasswordReissue{GeneratePassword: set(true)}); errCode(err) != CodeForbidden {
		t.Errorf("own password = %v", err)
	}
}

func TestDeleteUser(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	admin := f.session(t, f.admin)
	target := f.addUser(t, "target@example.test", models.RoleUser)
	other := f.addUser(t, "other@example.test", models.RoleUser)
	f.session(t, target)
	key := f.apiKey(t, target)
	group := models.Group{Name: "G", NameFold: "g", CreatedAt: 1, UpdatedAt: 1}
	if err := models.InsertGroup(ctx, f.db, &group); err != nil {
		t.Fatal(err)
	}
	if err := models.InsertGroupMember(ctx, f.db, models.GroupMember{GroupID: group.ID, UserID: target.ID, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		in   UserDelete
		code string
	}{
		"bad files":           {UserDelete{Files: "keep"}, CodeValidationFailed},
		"bad received":        {UserDelete{Received: "keep"}, CodeValidationFailed},
		"to without transfer": {UserDelete{Files: OwnedDelete, ToUserID: other.ID}, CodeValidationFailed},
		"transfer without to": {UserDelete{Files: OwnedTransfer}, CodeValidationFailed},
		"two destinations":    {UserDelete{Files: OwnedTransfer, ToUserID: other.ID, ToGroupID: group.ID}, CodeValidationFailed},
		"to the target":       {UserDelete{Files: OwnedTransfer, ToUserID: target.ID}, CodeValidationFailed},
		"unknown destination": {UserDelete{Files: OwnedTransfer, ToUserEmail: "nobody@example.test"}, CodeNotFound},
	} {
		if err := f.users.DeleteUser(ctx, admin, target.ID, tc.in, ""); errCode(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := f.users.DeleteUser(ctx, admin, f.admin.ID, UserDelete{}, ""); errCode(err) != CodeForbidden {
		t.Errorf("self = %v", err)
	}
	if err := f.users.DeleteUser(ctx, admin, target.ID, UserDelete{}, `"99"`); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("stale If-Match = %v", err)
	}

	f.clearAudit(t)
	if err := f.users.DeleteUser(ctx, admin, target.ID, UserDelete{Files: OwnedTransfer, ToUserEmail: "OTHER@example.test", Received: ReceivedMove}, ""); err != nil {
		t.Fatalf("DeleteUser = %v", err)
	}
	stored, _ := models.GetUser(ctx, f.db, target.ID)
	if stored.DeletedAt == nil {
		t.Fatal("not deleted")
	}
	if sessions, _ := models.ListUserSessions(ctx, f.db, target.ID); len(sessions) != 0 {
		t.Errorf("sessions left: %d", len(sessions))
	}
	if k, _ := models.GetAPIKey(ctx, f.db, key.APIKey.ID); k.RevokedAt == nil {
		t.Error("the API key is not revoked")
	}
	if ids, _ := models.ListUserGroupIDs(ctx, f.db, target.ID); len(ids) != 0 {
		t.Errorf("groups left: %v", ids)
	}
	rows := f.auditRows(t)
	if len(rows) != 2 || rows[0].Action != ActionSessionRevoke || rows[0].Details != `{"reason":"user_deleted"}` ||
		rows[1].Action != ActionUserDelete ||
		rows[1].Details != `{"files":"transfer","received":"move","to":{"id":`+strconv.FormatInt(other.ID, 10)+`,"type":"user"}}` {
		t.Errorf("audit = %+v", rows)
	}

	// The deleted user is shown, and every write is not_found.
	if d, err := f.users.GetUser(ctx, admin, target.ID); err != nil || d.DeletedAt == nil {
		t.Errorf("GetUser of a deleted user = %+v, %v", d, err)
	}
	if _, err := f.users.UpdateUser(ctx, admin, target.ID, UserUpdate{DisplayName: set("X")}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a deleted user = %v", err)
	}
	if err := f.users.DeleteUser(ctx, admin, target.ID, UserDelete{}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete = %v", err)
	}

	// The last active administrator stays.
	second := f.addUser(t, "second@example.test", models.RoleAdmin)
	if err := f.users.DeleteUser(ctx, LocalActor(), f.admin.ID, UserDelete{}, ""); err != nil {
		t.Fatalf("delete an admin = %v", err)
	}
	if err := f.users.DeleteUser(ctx, LocalActor(), second.ID, UserDelete{}, ""); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("delete the last admin = %v", err)
	}
}

func TestListUsers(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	admin := f.session(t, f.admin)
	for _, email := range []string{"alice@example.test", "bob@example.test", "carol@example.test", "dave@example.test"} {
		f.addUser(t, email, models.RoleUser)
	}
	gone := f.addUser(t, "gone@example.test", models.RoleUser)
	if err := models.MarkUserDeleted(ctx, f.db, gone.ID, 5); err != nil {
		t.Fatal(err)
	}

	var seen []string
	query := UserQuery{Limit: 2, WithTotal: true}
	for page := 0; ; page++ {
		got, err := f.users.ListUsers(ctx, admin, query)
		if err != nil {
			t.Fatalf("page %d = %v", page, err)
		}
		if got.Total == nil || *got.Total != 5 {
			t.Errorf("total = %v", got.Total)
		}
		for _, u := range got.Items {
			seen = append(seen, *u.Email)
		}
		if got.NextCursor == nil {
			break
		}
		query.Cursor = *got.NextCursor
	}
	want := []string{"admin@example.test", "alice@example.test", "bob@example.test", "carol@example.test", "dave@example.test"}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("pages = %v", seen)
	}

	got, err := f.users.ListUsers(ctx, admin, UserQuery{Limit: 50, Q: " BOB"})
	if err != nil || len(got.Items) != 1 || *got.Items[0].Email != "bob@example.test" || got.Total != nil {
		t.Errorf("q = %+v, %v", got, err)
	}
	got, err = f.users.ListUsers(ctx, admin, UserQuery{Limit: 50, Deleted: true})
	if err != nil || len(got.Items) != 1 || got.Items[0].ID != gone.ID || got.Items[0].DeletedAt == nil {
		t.Errorf("deleted = %+v, %v", got, err)
	}

	first, _ := f.users.ListUsers(ctx, admin, UserQuery{Limit: 1})
	if _, err := f.users.ListUsers(ctx, admin, UserQuery{Limit: 1, Q: "a", Cursor: *first.NextCursor}); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("cursor of other conditions = %v", err)
	}
	if _, err := f.users.ListUsers(ctx, admin, UserQuery{Limit: 1, Cursor: "garbage"}); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("garbage cursor = %v", err)
	}
	for limit, rule := range map[int]string{0: "limit:out_of_range", 201: "limit:out_of_range"} {
		if _, err := f.users.ListUsers(ctx, admin, UserQuery{Limit: limit}); !reflect.DeepEqual(fieldRules(err), []string{rule}) {
			t.Errorf("limit %d = %v", limit, err)
		}
	}
	user := f.session(t, f.addUser(t, "plain@example.test", models.RoleUser))
	if _, err := f.users.ListUsers(ctx, user, UserQuery{Limit: 1}); !errors.Is(err, ErrForbidden) {
		t.Errorf("by a user = %v", err)
	}
}

func TestLookup(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	plain := f.addUser(t, "plain@example.test", models.RoleUser)
	actor := f.session(t, plain)

	if got, err := f.users.Lookup(ctx, actor, "PLAIN@example.test"); err != nil || got.ID != plain.ID {
		t.Errorf("own address = %+v, %v", got, err)
	}
	if _, err := f.users.Lookup(ctx, actor, "admin@example.test"); !errors.Is(err, ErrForbidden) {
		t.Errorf("without the right = %v", err)
	}
	if _, err := f.users.Lookup(ctx, actor, ""); !reflect.DeepEqual(fieldRules(err), []string{"email:required"}) {
		t.Errorf("empty = %v", err)
	}
	if err := models.GrantUserPermission(ctx, f.db, plain.ID, models.PermissionRequestsCreate, 1); err != nil {
		t.Fatal(err)
	}
	actor = f.session(t, plain)
	if got, err := f.users.Lookup(ctx, actor, "Admin@Example.test"); err != nil || got.ID != f.admin.ID || got.Email != "admin@example.test" {
		t.Errorf("lookup = %+v, %v", got, err)
	}
	if _, err := f.users.Lookup(ctx, actor, "nobody@example.test"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown = %v", err)
	}
	if _, err := f.users.Lookup(ctx, actor, "not an address"); !errors.Is(err, ErrNotFound) {
		t.Errorf("malformed = %v", err)
	}
	var err error
	for range security.LookupLimit {
		if _, err = f.users.Lookup(ctx, actor, "admin@example.test"); err != nil {
			break
		}
	}
	if errCode(err) != CodeRateLimited {
		t.Errorf("after the limit = %v", err)
	}
	if _, err := f.users.Lookup(ctx, actor, "plain@example.test"); err != nil {
		t.Errorf("own address after the limit = %v", err)
	}
}

func TestRevokeAllSessions(t *testing.T) {
	f := newAccountFixture(t)
	ctx := context.Background()
	user := f.addUser(t, "user@example.test", models.RoleUser)
	f.session(t, f.admin)
	f.session(t, user)
	f.session(t, user)
	f.clearAudit(t)

	if _, err := f.users.RevokeAllSessions(ctx, f.session(t, f.admin)); !errors.Is(err, ErrForbidden) {
		t.Errorf("RevokeAllSessions by a session = %v", err)
	}
	n, err := f.users.RevokeAllSessions(ctx, LocalActor())
	if err != nil || n != 4 {
		t.Fatalf("RevokeAllSessions = %d, %v", n, err)
	}
	var left int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d sessions are left: %v", left, err)
	}
	rows := f.auditRows(t)
	if len(rows) != 4 {
		t.Fatalf("audit rows = %+v", rows)
	}
	for _, row := range rows {
		if row.Action != ActionSessionRevoke || row.ActorType != models.ActorCLILocal || !strings.Contains(row.Details, `"reason":"admin"`) {
			t.Errorf("audit row = %+v", row)
		}
	}
	if n, err := f.users.RevokeAllSessions(ctx, LocalActor()); err != nil || n != 0 {
		t.Errorf("RevokeAllSessions without sessions = %d, %v", n, err)
	}
}
