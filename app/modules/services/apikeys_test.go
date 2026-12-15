package services

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// keyFixture runs the API key operations over the account fixture with a
// keyring of its own.
type keyFixture struct {
	*accountFixture
	keyring *encryption.Keyring
	keys    *APIKeys
}

func newKeyFixture(t *testing.T) *keyFixture {
	t.Helper()
	f := newAccountFixture(t)
	keyring, err := encryption.Generate(f.clock.t)
	if err != nil {
		t.Fatal(err)
	}
	return &keyFixture{accountFixture: f, keyring: keyring, keys: NewAPIKeys(f.users, keyring)}
}

// keyUser adds a user with api_keys.create.
func (f *keyFixture) keyUser(t *testing.T, email string) models.User {
	t.Helper()
	user := f.addUser(t, email, models.RoleUser)
	if err := models.GrantUserPermission(context.Background(), f.db, user.ID, models.PermissionAPIKeysCreate, 1); err != nil {
		t.Fatal(err)
	}
	return user
}

// create creates a key by actor and fails the test on an error.
func (f *keyFixture) create(t *testing.T, actor *Actor, in APIKeyCreate) APIKeyCreated {
	t.Helper()
	k, err := f.keys.Create(context.Background(), actor, in)
	if err != nil {
		t.Fatalf("Create(%+v) = %v", in, err)
	}
	return k
}

// keyActor authenticates key and returns its actor as the server builds it.
func (f *keyFixture) keyActor(t *testing.T, key string) *Actor {
	t.Helper()
	ctx := context.Background()
	k, user, err := f.keys.Authenticate(ctx, key)
	if err != nil {
		t.Fatalf("Authenticate = %v", err)
	}
	scopes, err := models.ListAPIKeyScopes(ctx, f.db, k.ID)
	if err != nil {
		t.Fatal(err)
	}
	actor := &Actor{User: user, APIKey: &k, Scopes: scopes, IP: testIP, UserAgent: "test agent"}
	if err := LoadAccess(ctx, f.db, actor); err != nil {
		t.Fatal(err)
	}
	return actor
}

// authReason returns params.reason of the error of Authenticate(key), or
// "" when it succeeds.
func (f *keyFixture) authReason(t *testing.T, key string) string {
	t.Helper()
	_, _, err := f.keys.Authenticate(context.Background(), key)
	if err == nil {
		return ""
	}
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeUnauthenticated {
		t.Fatalf("Authenticate = %v", err)
	}
	return se.Params["reason"].(string)
}

func TestCreateAPIKey(t *testing.T) {
	ctx := context.Background()
	f := newKeyFixture(t)
	ann := f.keyUser(t, "ann@example.test")
	sess := f.session(t, ann)
	now := f.clock.t.Unix()

	f.clearAudit(t)
	created := f.create(t, sess, APIKeyCreate{
		Name: set(" Deploy\u0301 "), Scopes: set([]string{models.ScopeFilesWrite, models.ScopeFilesRead, models.ScopeFilesRead}),
	})
	if !security.ValidAPIKey(created.Key) || created.KeyPrefix != created.Key[:security.APIKeyShownLength] {
		t.Errorf("key %q, prefix %q", created.Key, created.KeyPrefix)
	}
	wantExpiry := now + 90*86400
	if created.Name != "Deplo\u00fd" || created.Status != APIKeyActive || created.CreatedVia != models.CreatedViaWeb ||
		created.ExpiresAt.Time().Unix() != wantExpiry || created.LastUsedAt != nil || created.RevokedAt != nil ||
		!reflect.DeepEqual(created.Scopes, []string{models.ScopeFilesRead, models.ScopeFilesWrite}) ||
		created.User.ID != ann.ID || created.RowVersion != 1 {
		t.Errorf("created = %+v", created)
	}
	row, err := models.GetAPIKey(ctx, f.db, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := f.keyring.Open(encryption.PurposeAPIKey, encryption.ColumnAAD("api_keys", "key_enc", row.ID), row.KeyEnc)
	if err != nil || string(plain) != created.Key {
		t.Errorf("key_enc opens to %q, %v", plain, err)
	}
	if len(row.KeyMAC) != 64 || strings.Contains(row.KeyMAC, created.Key) {
		t.Errorf("key_mac = %q", row.KeyMAC)
	}
	want := ActionAPIKeyCreate + ` {"expires_at":"` + utcTime(wantExpiry).String() + `","scopes":["files:read","files:write"],"user_id":` +
		strconv.FormatInt(ann.ID, 10) + `}`
	if rows := f.auditRows(t); len(rows) != 1 || rows[0].Action+" "+rows[0].Details != want ||
		*rows[0].TargetType != TargetAPIKey || *rows[0].TargetID != created.ID {
		t.Errorf("audit = %+v", rows)
	}

	exp := i18n.NewUTCTime(f.clock.t.Add(48 * time.Hour))
	for name, tc := range map[string]struct {
		in    APIKeyCreate
		rules []string
	}{
		"nothing":       {APIKeyCreate{}, []string{"name:required", "scopes:required"}},
		"nulls":         {APIKeyCreate{Name: null[string](), Scopes: null[[]string](), ExpiresIn: null[int64]()}, []string{"name:not_nullable", "scopes:not_nullable", "expires_in:not_nullable"}},
		"blank name":    {APIKeyCreate{Name: set(" "), Scopes: set([]string{models.ScopeMeRead})}, []string{"name:too_short"}},
		"long name":     {APIKeyCreate{Name: set(strings.Repeat("n", 101)), Scopes: set([]string{models.ScopeMeRead})}, []string{"name:too_long"}},
		"control":       {APIKeyCreate{Name: set("a\tb"), Scopes: set([]string{models.ScopeMeRead})}, []string{"name:invalid_format"}},
		"no scopes":     {APIKeyCreate{Name: set("x"), Scopes: set([]string{})}, []string{"scopes:too_short"}},
		"bad scope":     {APIKeyCreate{Name: set("x"), Scopes: set([]string{"files:all"})}, []string{"scopes:invalid_format"}},
		"both expiries": {APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead}), ExpiresIn: set[int64](86400), ExpiresAt: set(exp)}, []string{"expires_in:not_allowed"}},
		"short life":    {APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead}), ExpiresIn: set[int64](86399)}, []string{"expires_in:out_of_range"}},
		"long life":     {APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead}), ExpiresIn: set[int64](365*86400 + 1)}, []string{"expires_in:out_of_range"}},
		"past":          {APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead}), ExpiresAt: set(i18n.NewUTCTime(f.clock.t))}, []string{"expires_at:out_of_range"}},
		"far":           {APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead}), ExpiresAt: set(i18n.NewUTCTime(f.clock.t.Add(366 * 24 * time.Hour)))}, []string{"expires_at:out_of_range"}},
	} {
		if _, err := f.keys.Create(ctx, sess, tc.in); !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s: %v %v", name, err, fieldRules(err))
		}
	}
	at := f.create(t, sess, APIKeyCreate{Name: set("At"), Scopes: set([]string{models.ScopeMeRead}), ExpiresAt: set(exp)})
	in := f.create(t, sess, APIKeyCreate{Name: set("In"), Scopes: set([]string{models.ScopeMeRead}), ExpiresIn: set[int64](3 * 86400)})
	if at.ExpiresAt != exp || in.ExpiresAt.Time().Unix() != now+3*86400 {
		t.Errorf("expiries %v and %v", at.ExpiresAt, in.ExpiresAt)
	}
	f.setSetting(t, settings.SecurityAPIKeyDefaultDays, "7")
	if k := f.create(t, sess, APIKeyCreate{Name: set("Default"), Scopes: set([]string{models.ScopeMeRead})}); k.ExpiresAt.Time().Unix() != now+7*86400 {
		t.Errorf("default expiry = %v", k.ExpiresAt)
	}

	// api_keys.create, judged again in the transaction, and a recent
	// re-authentication.
	bob := f.addUser(t, "bob@example.test", models.RoleUser)
	if _, err := f.keys.Create(ctx, f.session(t, bob), APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead})}); !errors.Is(err, ErrForbidden) {
		t.Errorf("without api_keys.create = %v", err)
	}
	if err := models.RevokeUserPermission(ctx, f.db, ann.ID, models.PermissionAPIKeysCreate); err != nil {
		t.Fatal(err)
	}
	if _, err := f.keys.Create(ctx, sess, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead})}); !errors.Is(err, ErrForbidden) {
		t.Errorf("after the permission was removed = %v", err)
	}
	if err := models.GrantUserPermission(ctx, f.db, ann.ID, models.PermissionAPIKeysCreate, now); err != nil {
		t.Fatal(err)
	}
	if err := LoadAccess(ctx, f.db, sess); err != nil {
		t.Fatal(err)
	}
	f.clock.t = f.clock.t.Add(ReauthValidity)
	if _, err := f.keys.Create(ctx, f.session(t, ann), APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead})}); err != nil {
		t.Errorf("by a new session = %v", err)
	}
	if _, err := f.keys.Create(ctx, sess, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead})}); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("without a recent reauth = %v", err)
	}
}

func TestCreateAPIKeyWithKey(t *testing.T) {
	ctx := context.Background()
	f := newKeyFixture(t)
	ann := f.keyUser(t, "ann@example.test")
	parent := f.create(t, f.session(t, ann), APIKeyCreate{
		Name: set("Parent"), Scopes: set([]string{models.ScopeFilesRead, models.ScopeAPIKeysWrite}), ExpiresIn: set[int64](10 * 86400),
	})
	actor := f.keyActor(t, parent.Key)
	limit := parent.ExpiresAt.Time().Unix()
	reauth := &Reauth{Password: testPassword}

	if _, err := f.keys.Create(ctx, actor, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeFilesRead})}); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("without reauth = %v", err)
	}
	_, err := f.keys.Create(ctx, actor, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeFilesRead, models.ScopeFilesWrite}), Reauth: reauth})
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeInsufficientScope || se.Params["scope"] != models.ScopeFilesWrite {
		t.Errorf("a scope the key lacks = %v", err)
	}
	_, err = f.keys.Create(ctx, actor, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeFilesRead}), ExpiresIn: set[int64](20 * 86400), Reauth: reauth})
	if !errors.As(err, &se) || !reflect.DeepEqual(se.Params["errors"], []FieldError{FieldLimit("expires_in", RuleOutOfRange, limit)}) {
		t.Errorf("a later expiry = %v", err)
	}
	child := f.create(t, actor, APIKeyCreate{Name: set("Child"), Scopes: set([]string{models.ScopeFilesRead}), Reauth: reauth})
	if child.CreatedVia != models.CreatedViaAPI || child.ExpiresAt.Time().Unix() != limit {
		t.Errorf("child = %+v", child)
	}
}

func TestAPIKeyAuthenticate(t *testing.T) {
	ctx := context.Background()
	f := newKeyFixture(t)
	ann := f.keyUser(t, "ann@example.test")
	created := f.create(t, f.session(t, ann), APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead}), ExpiresIn: set[int64](86400)})

	k, user, err := f.keys.Authenticate(ctx, created.Key)
	if err != nil || k.ID != created.ID || user.ID != ann.ID {
		t.Fatalf("Authenticate = %+v, %+v, %v", k, user, err)
	}
	other, err := security.NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if got := f.authReason(t, other); got != ReasonKeyInvalid {
		t.Errorf("an unknown key: %q", got)
	}

	// The last use is recorded at most every five minutes.
	if err := f.keys.Touch(ctx, &k); err != nil {
		t.Fatal(err)
	}
	first := f.clock.t.Unix()
	f.clock.t = f.clock.t.Add(APIKeyTouchInterval - time.Second)
	k, _, _ = f.keys.Authenticate(ctx, created.Key)
	if err := f.keys.Touch(ctx, &k); err != nil {
		t.Fatal(err)
	}
	if row, _ := models.GetAPIKey(ctx, f.db, k.ID); row.LastUsedAt == nil || *row.LastUsedAt != first || row.RowVersion != 1 {
		t.Errorf("after a touch within the interval: %+v", row)
	}
	f.clock.t = f.clock.t.Add(time.Second)
	if err := f.keys.Touch(ctx, &k); err != nil {
		t.Fatal(err)
	}
	if row, _ := models.GetAPIKey(ctx, f.db, k.ID); row.LastUsedAt == nil || *row.LastUsedAt != f.clock.t.Unix() {
		t.Errorf("after the interval: %+v", row)
	}
	if u, _ := models.GetUser(ctx, f.db, ann.ID); u.LastSeenAt == nil || *u.LastSeenAt != f.clock.t.Unix() {
		t.Errorf("last_seen_at of the owner = %v", u.LastSeenAt)
	}

	// A key made with another generation still authenticates once the
	// keyring holds both.
	f.clock.t = f.clock.t.Add(86400 * time.Second)
	if got := f.authReason(t, created.Key); got != ReasonKeyExpired {
		t.Errorf("an expired key: %q", got)
	}
	second := f.create(t, f.session(t, ann), APIKeyCreate{Name: set("y"), Scopes: set([]string{models.ScopeMeRead})})
	if _, err := f.keys.Revoke(ctx, f.session(t, ann), second.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.authReason(t, second.Key); got != ReasonKeyRevoked {
		t.Errorf("a revoked key: %q", got)
	}
	third := f.create(t, f.session(t, ann), APIKeyCreate{Name: set("z"), Scopes: set([]string{models.ScopeMeRead})})
	if _, err := f.db.Exec(`UPDATE users SET deleted_at = 1 WHERE id = ?`, ann.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.authReason(t, third.Key); got != ReasonKeyRevoked {
		t.Errorf("a key of a deleted user: %q", got)
	}
}

func TestListAndGetAPIKeys(t *testing.T) {
	ctx := context.Background()
	f := newKeyFixture(t)
	ann := f.keyUser(t, "ann@example.test")
	bob := f.keyUser(t, "bob@example.test")
	annSess, bobSess, admin := f.session(t, ann), f.session(t, bob), f.session(t, f.admin)
	var annKeys []int64
	for i := range 3 {
		annKeys = append(annKeys, f.create(t, annSess, APIKeyCreate{Name: set("a" + strconv.Itoa(i)), Scopes: set([]string{models.ScopeMeRead})}).ID)
	}
	bobKey := f.create(t, bobSess, APIKeyCreate{Name: set("b"), Scopes: set([]string{models.ScopeMeRead})})

	ids := func(page APIKeyPage) []int64 {
		var out []int64
		for _, item := range page.Items {
			out = append(out, item.ID)
		}
		return out
	}
	page, err := f.keys.List(ctx, annSess, APIKeyQuery{Limit: 2, WithTotal: true})
	if err != nil || !reflect.DeepEqual(ids(page), []int64{annKeys[2], annKeys[1]}) || page.NextCursor == nil || *page.Total != 3 {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	page, err = f.keys.List(ctx, annSess, APIKeyQuery{Limit: 2, Cursor: *page.NextCursor})
	if err != nil || !reflect.DeepEqual(ids(page), []int64{annKeys[0]}) || page.NextCursor != nil || page.Total != nil {
		t.Errorf("second page = %+v, %v", page, err)
	}
	if _, err := f.keys.List(ctx, bobSess, APIKeyQuery{Limit: 2, Cursor: "x"}); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("a bad cursor = %v", err)
	}
	for name, tc := range map[string]struct {
		actor *Actor
		query APIKeyQuery
		want  []int64
		code  string
	}{
		"own by id":        {annSess, APIKeyQuery{UserID: ann.ID}, []int64{annKeys[2], annKeys[1], annKeys[0]}, ""},
		"own by email":     {annSess, APIKeyQuery{UserEmail: "ANN@example.test"}, []int64{annKeys[2], annKeys[1], annKeys[0]}, ""},
		"other by id":      {annSess, APIKeyQuery{UserID: bob.ID}, nil, CodeForbidden},
		"other by email":   {annSess, APIKeyQuery{UserEmail: "bob@example.test"}, nil, CodeForbidden},
		"all by a user":    {annSess, APIKeyQuery{All: true}, nil, CodeForbidden},
		"admin by id":      {admin, APIKeyQuery{UserID: bob.ID}, []int64{bobKey.ID}, ""},
		"admin by email":   {admin, APIKeyQuery{UserEmail: "bob@example.test"}, []int64{bobKey.ID}, ""},
		"admin all":        {admin, APIKeyQuery{All: true}, []int64{bobKey.ID, annKeys[2], annKeys[1], annKeys[0]}, ""},
		"admin own":        {admin, APIKeyQuery{}, nil, ""},
		"local":            {LocalActor(), APIKeyQuery{}, []int64{bobKey.ID, annKeys[2], annKeys[1], annKeys[0]}, ""},
		"unknown id":       {admin, APIKeyQuery{UserID: 9999}, nil, CodeNotFound},
		"unknown email":    {admin, APIKeyQuery{UserEmail: "nobody@example.test"}, nil, CodeNotFound},
		"id and email":     {admin, APIKeyQuery{UserID: bob.ID, UserEmail: "bob@example.test"}, nil, CodeValidationFailed},
		"all and id":       {admin, APIKeyQuery{UserID: bob.ID, All: true}, nil, CodeValidationFailed},
		"limit out of use": {admin, APIKeyQuery{Limit: MaxPageLimit + 1}, nil, CodeValidationFailed},
	} {
		if tc.query.Limit == 0 {
			tc.query.Limit = DefaultPageLimit
		}
		page, err := f.keys.List(ctx, tc.actor, tc.query)
		if errCode(err) != tc.code || !reflect.DeepEqual(ids(page), tc.want) {
			t.Errorf("%s: %v, %v", name, ids(page), err)
		}
	}

	// The owner and the administrators see a key; anyone else gets 404.
	got, err := f.keys.Get(ctx, admin, bobKey.ID)
	if err != nil || got.Name != "b" || string(got.User.Email) != `"bob@example.test"` {
		t.Errorf("Get by an administrator = %+v, %v", got, err)
	}
	if _, err := f.keys.Get(ctx, annSess, bobKey.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get by another user = %v", err)
	}
	if _, err := f.keys.Get(ctx, annSess, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get of an unknown key = %v", err)
	}
}

func TestUpdateAPIKey(t *testing.T) {
	ctx := context.Background()
	f := newKeyFixture(t)
	ann := f.keyUser(t, "ann@example.test")
	sess := f.session(t, ann)
	k := f.create(t, sess, APIKeyCreate{
		Name: set("Old"), Scopes: set([]string{models.ScopeFilesRead, models.ScopeFilesWrite, models.ScopeMeRead}), ExpiresIn: set[int64](30 * 86400),
	})
	expires := k.ExpiresAt.Time()

	f.clearAudit(t)
	if same, err := f.keys.Update(ctx, sess, k.ID, APIKeyUpdate{Name: set("Old")}, ""); err != nil || same.RowVersion != 1 || len(f.auditRows(t)) != 0 {
		t.Errorf("an update without changes = %+v, %v", same, err)
	}
	shorter := i18n.NewUTCTime(expires.Add(-24 * time.Hour))
	got, err := f.keys.Update(ctx, sess, k.ID, APIKeyUpdate{
		Name: set(" New "), Scopes: set([]string{models.ScopeMeRead, models.ScopeFilesRead}), ExpiresAt: set(shorter),
	}, ETag(1))
	if err != nil || got.Name != "New" || got.ExpiresAt != shorter || got.RowVersion != 2 ||
		!reflect.DeepEqual(got.Scopes, []string{models.ScopeFilesRead, models.ScopeMeRead}) {
		t.Fatalf("Update = %+v, %v", got, err)
	}
	want := ActionAPIKeyUpdate + ` {"changed":["name","scopes","expires_at"],"expires_at":"` + shorter.String() +
		`","removed":["files:write"],"user_id":` + strconv.FormatInt(ann.ID, 10) + `}`
	if rows := f.auditRows(t); len(rows) != 1 || rows[0].Action+" "+rows[0].Details != want {
		t.Errorf("audit = %+v", rows)
	}

	for name, tc := range map[string]struct {
		in      APIKeyUpdate
		ifMatch string
		code    string
		rules   []string
	}{
		"stale":       {APIKeyUpdate{Name: set("x")}, ETag(1), CodePreconditionFailed, nil},
		"nulls":       {APIKeyUpdate{Name: null[string](), Scopes: null[[]string](), ExpiresAt: null[i18n.UTCTime]()}, "", CodeValidationFailed, []string{"name:not_nullable", "scopes:not_nullable", "expires_at:not_nullable"}},
		"more scopes": {APIKeyUpdate{Scopes: set([]string{models.ScopeFilesRead, models.ScopeFilesWrite})}, "", CodeValidationFailed, []string{"scopes:not_allowed"}},
		"later":       {APIKeyUpdate{ExpiresAt: set(i18n.NewUTCTime(expires))}, "", CodeValidationFailed, []string{"expires_at:out_of_range"}},
		"past":        {APIKeyUpdate{ExpiresAt: set(i18n.NewUTCTime(f.clock.t))}, "", CodeValidationFailed, []string{"expires_at:out_of_range"}},
	} {
		_, err := f.keys.Update(ctx, sess, k.ID, tc.in, tc.ifMatch)
		if errCode(err) != tc.code || !reflect.DeepEqual(fieldRules(err), tc.rules) {
			t.Errorf("%s: %v %v", name, err, fieldRules(err))
		}
	}

	// Only the owner changes a key; an administrator gets 403 and anyone
	// else 404. A user without api_keys.create still narrows the own keys.
	if _, err := f.keys.Update(ctx, f.session(t, f.admin), k.ID, APIKeyUpdate{Name: set("x")}, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("by an administrator = %v", err)
	}
	bob := f.addUser(t, "bob@example.test", models.RoleUser)
	if _, err := f.keys.Update(ctx, f.session(t, bob), k.ID, APIKeyUpdate{Name: set("x")}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("by another user = %v", err)
	}
	if err := models.RevokeUserPermission(ctx, f.db, ann.ID, models.PermissionAPIKeysCreate); err != nil {
		t.Fatal(err)
	}
	if _, err := f.keys.Update(ctx, f.session(t, ann), k.ID, APIKeyUpdate{Name: set("Kept")}, ""); err != nil {
		t.Errorf("without api_keys.create = %v", err)
	}
	if _, err := f.keys.Update(ctx, LocalActor(), k.ID, APIKeyUpdate{Name: set("Local")}, ""); err != nil {
		t.Errorf("by the CLI in local mode = %v", err)
	}
}

func TestRevokeDeleteAndShowAPIKey(t *testing.T) {
	ctx := context.Background()
	f := newKeyFixture(t)
	ann := f.keyUser(t, "ann@example.test")
	sess, admin, local := f.session(t, ann), f.session(t, f.admin), LocalActor()
	var kicks []int64
	recomputed := 0
	f.keys.Kick = func(at int64) { kicks = append(kicks, at) }
	f.keys.Recompute = func() { recomputed++ }
	k := f.create(t, sess, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead})})
	if want := []int64{k.ExpiresAt.Time().Unix()}; !reflect.DeepEqual(kicks, want) {
		t.Errorf("expiry timer after the creation: %v, want %v", kicks, want)
	}

	// Only the CLI in local mode shows the full key, and records it.
	if _, err := f.keys.Show(ctx, admin, k.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("Show by an administrator = %v", err)
	}
	f.clearAudit(t)
	if key, err := f.keys.Show(ctx, local, k.ID); err != nil || key != k.Key {
		t.Errorf("Show = %q, %v", key, err)
	}
	rows := f.auditRows(t)
	if len(rows) != 1 || rows[0].Action != ActionAPIKeyShowFull || rows[0].ActorType != models.ActorCLILocal ||
		!strings.Contains(rows[0].Details, `"mode":"local"`) || !strings.Contains(rows[0].Details, `"os_user":"`) {
		t.Errorf("audit of Show = %+v", rows)
	}

	// Another user cannot revoke; an administrator can, once.
	bob := f.addUser(t, "bob@example.test", models.RoleUser)
	if _, err := f.keys.Revoke(ctx, f.session(t, bob), k.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Revoke by another user = %v", err)
	}
	f.clearAudit(t)
	revoked, err := f.keys.Revoke(ctx, admin, k.ID)
	if err != nil || revoked.Status != APIKeyRevoked || revoked.RevokedAt == nil || revoked.RowVersion != 2 {
		t.Errorf("Revoke = %+v, %v", revoked, err)
	}
	if again, err := f.keys.Revoke(ctx, sess, k.ID); err != nil || again.RowVersion != 2 || len(f.auditRows(t)) != 1 {
		t.Errorf("Revoke again = %+v, %v", again, err)
	}
	if removal := f.clock.t.Add(APIKeyRowRetention).Unix(); kicks[len(kicks)-1] != removal || recomputed != 2 {
		t.Errorf("expiry timer after the revocations: kicks %v, want %d; recomputed %d times, want 2", kicks, removal, recomputed)
	}
	if row, _ := models.GetAPIKey(ctx, f.db, k.ID); row.KeyEnc != nil {
		t.Error("a revoked key keeps its encrypted value")
	}
	if _, err := f.keys.Show(ctx, local, k.ID); !errors.Is(err, ErrAPIKeyNotStored) {
		t.Errorf("Show of a revoked key = %v", err)
	}

	// Only the owner deletes, with If-Match.
	if err := f.keys.Delete(ctx, admin, k.ID, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("Delete by an administrator = %v", err)
	}
	if err := f.keys.Delete(ctx, sess, k.ID, ETag(1)); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("Delete with a stale ETag = %v", err)
	}
	f.clearAudit(t)
	if err := f.keys.Delete(ctx, sess, k.ID, ETag(2)); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if recomputed != 3 {
		t.Errorf("expiry timer after the deletion: recomputed %d times, want 3", recomputed)
	}
	if _, err := f.keys.Get(ctx, sess, k.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete = %v", err)
	}
	want := ActionAPIKeyDelete + ` {"user_id":` + strconv.FormatInt(ann.ID, 10) + `}`
	if rows := f.auditRows(t); len(rows) != 1 || rows[0].Action+" "+rows[0].Details != want {
		t.Errorf("audit of Delete = %+v", rows)
	}

	// An expired key no longer shows its full key.
	short := f.create(t, sess, APIKeyCreate{Name: set("short"), Scopes: set([]string{models.ScopeMeRead}), ExpiresIn: set[int64](86400)})
	f.clock.t = f.clock.t.Add(86400 * time.Second)
	if _, err := f.keys.Show(ctx, local, short.ID); !errors.Is(err, ErrAPIKeyNotStored) {
		t.Errorf("Show of an expired key = %v", err)
	}
}

func TestRevokeAllAPIKeys(t *testing.T) {
	ctx := context.Background()
	f := newKeyFixture(t)
	ann := f.keyUser(t, "ann@example.test")
	bob := f.keyUser(t, "bob@example.test")
	annSess, bobSess := f.session(t, ann), f.session(t, bob)
	for range 2 {
		f.create(t, annSess, APIKeyCreate{Name: set("a"), Scopes: set([]string{models.ScopeMeRead})})
	}
	f.create(t, bobSess, APIKeyCreate{Name: set("b"), Scopes: set([]string{models.ScopeMeRead})})

	if _, err := f.keys.RevokeAll(ctx, f.session(t, f.admin), 0); !errors.Is(err, ErrForbidden) {
		t.Errorf("RevokeAll by an administrator = %v", err)
	}
	if _, err := f.keys.RevokeAll(ctx, LocalActor(), 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("RevokeAll of an unknown user = %v", err)
	}
	f.clearAudit(t)
	if n, err := f.keys.RevokeAll(ctx, LocalActor(), ann.ID); err != nil || n != 2 {
		t.Errorf("RevokeAll of a user = %d, %v", n, err)
	}
	if n, err := f.keys.RevokeAll(ctx, LocalActor(), 0); err != nil || n != 1 {
		t.Errorf("RevokeAll = %d, %v", n, err)
	}
	if got := f.actions(t); !reflect.DeepEqual(got, []string{ActionAPIKeyRevoke, ActionAPIKeyRevoke, ActionAPIKeyRevoke}) {
		t.Errorf("audit = %v", got)
	}
}

func TestCreateAPIKeyLocal(t *testing.T) {
	ctx := context.Background()
	f := newKeyFixture(t)
	bob := f.addUser(t, "bob@example.test", models.RoleUser)
	local := LocalActor()
	if _, err := f.keys.Create(ctx, local, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead})}); !reflect.DeepEqual(fieldRules(err), []string{"user_id:required"}) {
		t.Errorf("without an owner = %v", err)
	}
	if _, err := f.keys.Create(ctx, local, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead}), UserID: 9999}); !errors.Is(err, ErrNotFound) {
		t.Errorf("for an unknown user = %v", err)
	}
	f.clearAudit(t)
	k := f.create(t, local, APIKeyCreate{Name: set("x"), Scopes: set([]string{models.ScopeMeRead}), UserID: bob.ID})
	if k.CreatedVia != models.CreatedViaCLI || k.User.ID != bob.ID {
		t.Errorf("created = %+v", k)
	}
	rows := f.auditRows(t)
	if len(rows) != 1 || rows[0].ActorType != models.ActorCLILocal || !strings.Contains(rows[0].Details, `"mode":"local"`) {
		t.Errorf("audit = %+v", rows)
	}
}
