package services

import (
	"context"
	"encoding/json/v2"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

func TestGetAndUpdateMe(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	if err := models.GrantUserPermission(ctx, f.db, user.ID, models.PermissionRequestsCreate, 1); err != nil {
		t.Fatal(err)
	}
	actor := f.session(t, user)

	me, err := f.users.GetMe(ctx, actor)
	if err != nil || me.ID != user.ID || me.Email != "user@example.test" || me.CSRFToken != f.sessions.CSRFToken(actor.Session) ||
		!reflect.DeepEqual(me.Permissions, []string{models.PermissionRequestsCreate}) || me.HasRequestAccess ||
		string(me.ListPreferences) != "{}" || me.Quota.LimitBytes != nil || me.PendingEmail != nil {
		t.Fatalf("GetMe = %+v, %v", me, err)
	}
	raw, err := json.Marshal(me)
	if err != nil || !strings.Contains(string(raw), `"quota":{"limit_bytes":null,"used_bytes":0,"breakdown":{"own_files":0,`) {
		t.Errorf("JSON = %s, %v", raw, err)
	}
	f.setSetting(t, settings.UploadUserQuotaBytes, "1000")
	if me, _ := f.users.GetMe(ctx, actor); me.Quota.LimitBytes == nil || *me.Quota.LimitBytes != 1000 {
		t.Errorf("quota of the setting = %v", me.Quota.LimitBytes)
	}
	if key, err := f.users.GetMe(ctx, f.apiKey(t, user, models.ScopeMeRead)); err != nil || key.CSRFToken != "" {
		t.Errorf("GetMe of a key = %q, %v", key.CSRFToken, err)
	}
	if _, err := f.users.GetMe(ctx, LocalActor()); errCode(err) != CodeBadRequest {
		t.Errorf("GetMe of the CLI in local mode = %v", err)
	}

	f.clearAudit(t)
	updated, err := f.users.UpdateMe(ctx, actor, MeUpdate{
		DisplayName: set("Me"), Language: set("ja"), Timezone: set("Asia/Tokyo"), Theme: set(models.ThemeDark),
	}, "")
	if err != nil || updated.DisplayName != "Me" || updated.Language != "ja" || updated.Timezone != "Asia/Tokyo" ||
		updated.Theme != models.ThemeDark || updated.RowVersion != user.RowVersion+1 {
		t.Fatalf("UpdateMe = %+v, %v", updated, err)
	}
	if rows := f.auditRows(t); len(rows) != 1 || rows[0].Details != `{"changed":["display_name"]}` {
		t.Errorf("audit = %+v", rows)
	}
	f.clearAudit(t)
	if _, err := f.users.UpdateMe(ctx, actor, MeUpdate{Theme: set(models.ThemeLight)}, ""); err != nil || len(f.auditRows(t)) != 0 {
		t.Errorf("theme only = %v, %v", err, f.actions(t))
	}

	shortcuts := false
	prefs := MeUpdate{ListPreferences: set(ListPreferences{Chips: []string{"e2e", "images"}, ShortcutsEnabled: &shortcuts})}
	if _, err := f.users.UpdateMe(ctx, actor, prefs, ""); !reflect.DeepEqual(fieldRules(err), []string{"If-Match:required"}) {
		t.Errorf("list preferences without If-Match = %v", err)
	}
	if _, err := f.users.UpdateMe(ctx, actor, prefs, ETag(1)); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("stale If-Match = %v", err)
	}
	updated, err = f.users.UpdateMe(ctx, actor, prefs, ETag(actor.User.RowVersion))
	if err != nil || string(updated.ListPreferences) != `{"chips":["e2e","images"],"shortcuts_enabled":false}` {
		t.Errorf("list preferences = %s, %v", updated.ListPreferences, err)
	}

	for name, tc := range map[string]struct {
		in    MeUpdate
		rules []string
	}{
		"null name":      {MeUpdate{DisplayName: null[string]()}, []string{"display_name:not_nullable"}},
		"bad language":   {MeUpdate{Language: set("xx")}, []string{"language:invalid_format"}},
		"bad theme":      {MeUpdate{Theme: set("blue")}, []string{"theme:invalid_format"}},
		"unknown chip":   {MeUpdate{ListPreferences: set(ListPreferences{Chips: []string{"nope"}})}, []string{"list_preferences.chips:invalid_format"}},
		"duplicate chip": {MeUpdate{ListPreferences: set(ListPreferences{Chips: []string{"e2e", "e2e"}})}, []string{"list_preferences.chips:invalid_format"}},
		"too many chips": {MeUpdate{ListPreferences: set(ListPreferences{Chips: ListChips[:7]})}, []string{"list_preferences.chips:too_long"}},
	} {
		if _, err := f.users.UpdateMe(ctx, actor, tc.in, "*"); !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s = %v %v", name, err, fieldRules(err))
		}
	}
}

func TestChangePassword(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	if _, err := f.db.Exec(`UPDATE users SET must_change_password = 1 WHERE id = ?`, user.ID); err != nil {
		t.Fatal(err)
	}
	actor := f.session(t, user)
	other := f.session(t, user)
	key := f.apiKey(t, user, models.ScopeMeWrite)
	f.clearAudit(t)

	change := PasswordChange{CurrentPassword: set(testPassword), NewPassword: set("a brand new password")}
	if _, err := f.users.ChangePassword(ctx, actor, PasswordChange{}); !reflect.DeepEqual(fieldRules(err), []string{"current_password:required", "new_password:required"}) {
		t.Errorf("empty = %v", fieldRules(err))
	}
	if _, err := f.users.ChangePassword(ctx, actor, PasswordChange{CurrentPassword: set(testPassword), NewPassword: set("short")}); !reflect.DeepEqual(fieldRules(err), []string{"new_password:too_short"}) {
		t.Errorf("short = %v", fieldRules(err))
	}
	if _, err := f.users.ChangePassword(ctx, actor, PasswordChange{CurrentPassword: set(testPassword), NewPassword: change.NewPassword, Reauth: &Reauth{Password: testPassword}}); !errors.Is(err, ErrBadReauth) {
		t.Errorf("session with reauth = %v", err)
	}
	if _, err := f.users.ChangePassword(ctx, actor, PasswordChange{CurrentPassword: set("wrong"), NewPassword: change.NewPassword}); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("wrong current = %v", err)
	}
	if rows := f.auditRows(t); len(rows) != 1 || rows[0].Action != ActionReauthFailed {
		t.Errorf("wrong current audit = %v", f.actions(t))
	}
	if !strings.Contains(f.authLogText(t), "WARN auth failure ip=192.0.2.10 kind=reauth") {
		t.Errorf("auth.log = %s", f.authLogText(t))
	}
	if _, err := f.users.ChangePassword(ctx, key, change); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("key without reauth = %v", err)
	}

	f.clearAudit(t)
	oldHash := actor.Session.TokenHash
	token, err := f.users.ChangePassword(ctx, actor, change)
	if err != nil || token == "" {
		t.Fatalf("ChangePassword = %q, %v", token, err)
	}
	auth, err := f.sessions.Lookup(ctx, token)
	if err != nil || auth.Session.ID != actor.Session.ID || auth.Session.State != models.SessionActive || auth.Session.TokenHash == oldHash {
		t.Errorf("rotated session = %+v, %v", auth.Session, err)
	}
	if _, err := models.GetSession(ctx, f.db, other.Session.ID); err == nil {
		t.Error("the other session stays")
	}
	stored, _ := models.GetUser(ctx, f.db, user.ID)
	if stored.MustChangePassword || stored.PasswordChangedAt == nil {
		t.Errorf("stored = %+v", stored)
	}
	if want := []string{ActionPasswordChange, ActionSessionRevoke}; !reflect.DeepEqual(f.actions(t), want) {
		t.Errorf("actions = %v", f.actions(t))
	}
	if k, _ := models.GetAPIKey(ctx, f.db, key.APIKey.ID); k.RevokedAt != nil {
		t.Error("the API key was revoked")
	}

	key.User = stored
	if token, err := f.users.ChangePassword(ctx, key, PasswordChange{
		CurrentPassword: set("a brand new password"), NewPassword: set("yet another password"),
		Reauth: &Reauth{Password: "a brand new password"},
	}); err != nil || token != "" {
		t.Errorf("by a key = %q, %v", token, err)
	}
}

func TestEmailChange(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	actor := f.session(t, user)
	in := EmailChangeInput{Email: set("new@example.test")}

	if _, err := f.users.RequestEmailChange(ctx, actor, in); errCode(err) != CodeForbidden {
		t.Errorf("without SMTP = %v", err)
	}
	f.setSetting(t, settings.SMTPHost, "smtp.example.test")
	for name, tc := range map[string]struct {
		in   EmailChangeInput
		code string
	}{
		"missing": {EmailChangeInput{}, CodeValidationFailed},
		"null":    {EmailChangeInput{Email: null[string]()}, CodeValidationFailed},
		"bad":     {EmailChangeInput{Email: set("bad")}, CodeValidationFailed},
		"same":    {EmailChangeInput{Email: set("USER@example.test")}, CodeValidationFailed},
		"taken":   {EmailChangeInput{Email: set("admin@example.test")}, CodeEmailTaken},
		"new":     {in, CodeMailUnavailable},
	} {
		if _, err := f.users.RequestEmailChange(ctx, actor, tc.in); errCode(err) != tc.code {
			t.Errorf("%s = %v", name, err)
		}
	}
	if _, err := models.GetEmailChangeRequest(ctx, f.db, user.ID); err == nil {
		t.Error("a request was stored")
	}
	f.clock.t = f.clock.t.Add(ReauthValidity)
	if _, err := f.users.RequestEmailChange(ctx, actor, in); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("without a recent reauth = %v", err)
	}

	if err := models.PutEmailChangeRequest(ctx, f.db, models.EmailChangeRequest{
		UserID: user.ID, NewEmail: "pending@example.test", CodeMAC: strings.Repeat("a", 64),
		ExpiresAt: f.clock.t.Unix() + 600, CreatedAt: f.clock.t.Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	if me, _ := f.users.GetMe(ctx, actor); me.PendingEmail == nil || *me.PendingEmail != "pending@example.test" || me.PendingEmailExpiresAt == nil {
		t.Errorf("pending = %+v", me)
	}
	f.clock.t = f.clock.t.Add(10 * time.Minute)
	if me, _ := f.users.GetMe(ctx, actor); me.PendingEmail != nil {
		t.Errorf("expired pending = %v", *me.PendingEmail)
	}
	if err := f.users.CancelEmailChange(ctx, actor); err != nil {
		t.Errorf("CancelEmailChange = %v", err)
	}
	if _, err := models.GetEmailChangeRequest(ctx, f.db, user.ID); err == nil {
		t.Error("the request stays")
	}
}

func TestMySessions(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	actor := f.session(t, user)
	second := f.session(t, user)
	if _, _, _, err := f.sessions.Create(ctx, NewSession{UserID: user.ID, State: models.SessionMFAPending, IP: testIP}); err != nil {
		t.Fatal(err)
	}
	admin := f.session(t, f.admin)

	list, err := f.users.ListMySessions(ctx, actor)
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("ListMySessions = %+v, %v", list, err)
	}
	for _, item := range list.Items {
		if item.Current != (item.ID == actor.Session.ID) || *item.IP != testIP.String() {
			t.Errorf("item = %+v", item)
		}
	}
	if byAdmin, err := f.users.ListUserSessions(ctx, admin, user.ID); err != nil || len(byAdmin.Items) != 2 || byAdmin.Items[0].Current {
		t.Errorf("ListUserSessions = %+v, %v", byAdmin, err)
	}

	f.clearAudit(t)
	if current, err := f.users.RevokeMySession(ctx, actor, admin.Session.ID); !errors.Is(err, ErrNotFound) || current {
		t.Errorf("revoke a session of another user = %v, %v", current, err)
	}
	if current, err := f.users.RevokeMySession(ctx, actor, second.Session.ID); err != nil || current {
		t.Errorf("revoke another session = %v, %v", current, err)
	}
	if rows := f.auditRows(t); len(rows) != 1 || *rows[0].TargetID != second.Session.ID || rows[0].Details != `{"reason":"self"}` {
		t.Errorf("audit = %+v", rows)
	}
	if current, err := f.users.RevokeMySessions(ctx, actor, true); err != nil || current {
		t.Errorf("revoke the others = %v, %v", current, err)
	}
	if sessions, _ := models.ListUserSessions(ctx, f.db, user.ID); len(sessions) != 1 || sessions[0].ID != actor.Session.ID {
		t.Errorf("left = %+v", sessions)
	}
	if current, err := f.users.RevokeMySessions(ctx, actor, false); err != nil || !current {
		t.Errorf("revoke all = %v, %v", current, err)
	}
	if current, err := f.users.RevokeUserSessions(ctx, admin, f.admin.ID); err != nil || !current {
		t.Errorf("admin revokes the own sessions = %v, %v", current, err)
	}
}

func TestPasswordPoolWaitEnds(t *testing.T) {
	f := newAccountFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	pool := security.NewPasswordPool(security.Argon2Params{Memory: 64, Time: 1, Threads: 1}, 1, time.Minute)
	f.auth.passwords, f.reauth.passwords, f.users.passwords = pool, pool, pool
	admin := f.session(t, f.admin)
	actor := f.session(t, user)
	held, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()

	// Each operation waits for the taken slot until its context ends.
	for name, call := range map[string]func(context.Context) error{
		"login": func(ctx context.Context) error {
			_, _, err := f.auth.Login(ctx, LoginInput{Email: set(user.Email), Password: set(testPassword)}, testIP, "ua")
			return err
		},
		"re-authentication": func(ctx context.Context) error {
			return f.reauth.Verify(ctx, actor, &Reauth{Password: testPassword})
		},
		"password change": func(ctx context.Context) error {
			_, err := f.users.ChangePassword(ctx, actor, PasswordChange{CurrentPassword: set(testPassword), NewPassword: set("a brand new password")})
			return err
		},
		"user creation": func(ctx context.Context) error {
			_, err := f.users.CreateUser(ctx, admin, UserCreate{Email: set("new@example.test"), Password: set("a brand new password")})
			return err
		},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		err := call(ctx)
		cancel()
		var se *Error
		if !errors.As(err, &se) || se.Code != CodeServerBusy || se.RetryAfter != security.PasswordBusyRetryAfter {
			t.Errorf("%s with a context that ends while waiting = %v", name, err)
		}
	}
	if log := f.authLogText(t); strings.Contains(log, "auth failure") {
		t.Errorf("an ended wait counted as a failure:\n%s", log)
	}
	if _, err := models.GetActiveUserByEmail(context.Background(), f.db, "new@example.test"); err == nil {
		t.Error("a user was created without a password hash")
	}
}
