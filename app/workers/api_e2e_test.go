package workers

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// e2eKeyBody returns the body of PUT /api/v1/me/e2e-key for a new key.
func e2eKeyBody(t *testing.T) string {
	t.Helper()
	_, rec, _, err := encryption.NewE2EUserKey("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	kdf, err := json.Marshal(rec.PassphraseKDF)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`{"passphrase_kdf":%s,"umk_by_passphrase":%q,"umk_by_recovery":%q,"ecdh_private_wrapped":%q,"ecdh_public_key":%q}`,
		kdf, enc(rec.UMKByPassphrase), enc(rec.UMKByRecovery), enc(rec.ECDHPrivateWrapped), enc(rec.ECDHPublicKey))
}

// TestE2EAPI goes through the routes of the end-to-end keys: the secure
// public URL they need, the version of a change, the re-authentication of
// a reset by an API key, the group keys that only members reach, the
// indexes, and the scopes of every route.
func TestE2EAPI(t *testing.T) {
	ctx := context.Background()
	f := newAPIFixture(t)
	setSetting := func(key, value string) {
		t.Helper()
		if err := models.SetSetting(ctx, f.c.db, key, value); err != nil {
			t.Fatal(err)
		}
		if err := f.c.settings.Reload(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s := f.newSession(t, f.user)
	admin := f.newSession(t, f.admin)
	setSetting(settings.ServerPublicURL, "http://files.example.org")
	expect(t, "key over http", f.do(t, http.MethodPut, "/api/v1/me/e2e-key", e2eKeyBody(t), s), 409, `"reason":"e2e_requires_https"`)
	setSetting(settings.ServerPublicURL, "https://files.example.org")
	expect(t, "no key", f.do(t, http.MethodGet, "/api/v1/me/e2e-key", "", s), 200, "null")
	expect(t, "create", f.do(t, http.MethodPut, "/api/v1/me/e2e-key", e2eKeyBody(t), s), 201, `"version":1`)
	expect(t, "create again", f.do(t, http.MethodPut, "/api/v1/me/e2e-key", e2eKeyBody(t), s), 409, `"code":"state_conflict"`)
	expect(t, "get", f.do(t, http.MethodGet, "/api/v1/me/e2e-key", "", s), 200, `"version":1`)
	wrap := base64.RawURLEncoding.EncodeToString(make([]byte, encryption.E2EWrapSize))
	expect(t, "patch without version", f.do(t, http.MethodPatch, "/api/v1/me/e2e-key", `{"umk_by_recovery":"`+wrap+`"}`, s),
		400, `"field":"version","rule":"required"`)
	expect(t, "patch", f.do(t, http.MethodPatch, "/api/v1/me/e2e-key", `{"version":1,"umk_by_recovery":"`+wrap+`"}`, s), 200, `"version":2`)
	expect(t, "patch an old version", f.do(t, http.MethodPatch, "/api/v1/me/e2e-key", `{"version":1,"umk_by_recovery":"`+wrap+`"}`, s),
		409, `"reason":"e2e_key_version_mismatch"`)
	expect(t, "pending shares", f.do(t, http.MethodGet, "/api/v1/me/e2e-key/pending-shares", "", s), 200, `"requests":[]`)

	g, err := f.c.groups.CreateGroup(ctx, services.LocalActor(), services.GroupCreate{
		Name: services.Optional[string]{Set: true, Value: "Keys"}, MemberUserIDs: services.Optional[[]int64]{Set: true, Value: []int64{f.user.ID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	keys := "/api/v1/me/groups/" + strconv.FormatInt(g.ID, 10) + "/e2e-keys"
	expect(t, "group keys of a member", f.do(t, http.MethodGet, keys, "", s), 200, `"generations":[]`)
	expect(t, "group keys of an administrator", f.do(t, http.MethodGet, keys, "", admin), 403, `"reason":"not_group_member"`)
	expect(t, "files index", f.do(t, http.MethodGet, "/api/v1/files/e2e-index", "", s), 200, `"truncated":false`)
	expect(t, "files index with q", f.do(t, http.MethodGet, "/api/v1/files/e2e-index?q=a", "", s), 400, `"field":"q","rule":"not_allowed"`)
	expect(t, "received index", f.do(t, http.MethodGet, "/api/v1/received-files/e2e-index", "", s), 200, `"items":[]`)

	key := f.addKey(t, f.user, models.AllScopes...)
	bearer := []string{"Authorization", "Bearer " + key}
	expect(t, "reset without reauth", f.do(t, http.MethodDelete, "/api/v1/me/e2e-key", "", nil, bearer...), 403, "reauth_required")
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"password":"` + apiPassword + `"}`))
	expect(t, "reset", f.do(t, http.MethodDelete, "/api/v1/me/e2e-key", "", nil, append(bearer, "X-SH-Reauth", header)...), 204, "")
	expect(t, "after the reset", f.do(t, http.MethodGet, "/api/v1/me/e2e-key", "", s), 200, "null")

	// An API key without the scopes of a route is refused.
	gid := strconv.FormatInt(g.ID, 10)
	for _, op := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/me/e2e-key"},
		{http.MethodPut, "/api/v1/me/e2e-key"},
		{http.MethodPatch, "/api/v1/me/e2e-key"},
		{http.MethodDelete, "/api/v1/me/e2e-key"},
		{http.MethodGet, "/api/v1/me/e2e-key/pending-shares"},
		{http.MethodGet, "/api/v1/me/groups/" + gid + "/e2e-keys"},
		{http.MethodPost, "/api/v1/me/groups/" + gid + "/e2e-keys"},
		{http.MethodPost, "/api/v1/me/groups/" + gid + "/e2e-key-shares"},
		{http.MethodGet, "/api/v1/files/e2e-index"},
		{http.MethodGet, "/api/v1/received-files/e2e-index"},
		{http.MethodGet, "/api/v1/received-files/1/request-key"},
		{http.MethodGet, "/api/v1/file-requests/1/keys"},
		{http.MethodPost, "/api/v1/file-requests/1/keys"},
		{http.MethodGet, "/api/v1/file-requests/1/key-recipients"},
		{http.MethodPost, "/api/v1/file-requests/1/key-shares"},
	} {
		scopes := routeScopes(t, f.c, op.method, op.path)
		lacking := slices.DeleteFunc(slices.Clone(models.AllScopes), func(s string) bool { return slices.Contains(scopes, s) })
		body := ""
		if op.method != http.MethodGet && op.method != http.MethodDelete {
			body = "{}"
		}
		expect(t, "without "+strings.Join(scopes, ",")+": "+op.method+" "+op.path,
			f.do(t, op.method, op.path, body, nil, "Authorization", "Bearer "+f.addKey(t, f.user, lacking...)), 403, `"code":"insufficient_scope"`)
	}
}
