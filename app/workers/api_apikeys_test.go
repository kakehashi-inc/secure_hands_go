package workers

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/services"
)

func TestAPIKeysAPI(t *testing.T) {
	f := newAPIFixture(t)
	if err := models.GrantUserPermission(context.Background(), f.c.db, f.user.ID, models.PermissionAPIKeysCreate, 1); err != nil {
		t.Fatal(err)
	}
	s := f.login(t, "user@example.test")
	admin := f.login(t, "admin@example.test")

	expect(t, "unknown scope", f.do(t, http.MethodPost, "/api/v1/api-keys", `{"name":"x","scopes":["files:all"]}`, &s), 400, `"field":"scopes","rule":"invalid_format"`)
	expect(t, "reauth member by a session", f.do(t, http.MethodPost, "/api/v1/api-keys", `{"name":"x","scopes":["me:read"],"reauth":{"password":"`+apiPassword+`"}}`, &s), 400, `"code":"bad_request"`)
	rec := f.do(t, http.MethodPost, "/api/v1/api-keys", `{"name":"CI","scopes":["api_keys:read","api_keys:write","me:read"],"expires_in":864000}`, &s)
	expect(t, "create", rec, 201, `"created_via":"web"`)
	var created services.APIKeyCreated
	decode(t, rec, &created)
	path := "/api/v1/api-keys/" + strconv.FormatInt(created.ID, 10)
	if rec.Header().Get("Location") != path || rec.Header().Get("ETag") != `"1"` || !strings.HasPrefix(created.Key, created.KeyPrefix) {
		t.Errorf("create: Location %q, ETag %q, %+v", rec.Header().Get("Location"), rec.Header().Get("ETag"), created)
	}
	bearer := []string{"Authorization", "Bearer " + created.Key}

	// The key works, its use is recorded, and its answers never hold the
	// full key.
	rec = f.do(t, http.MethodGet, "/api/v1/api-keys", "", nil, bearer...)
	expect(t, "list with the key", rec, 200, `"key_prefix":"`+created.KeyPrefix+`"`)
	if strings.Contains(rec.Body.String(), created.Key) {
		t.Error("the list holds the full key")
	}
	if k, _ := models.GetAPIKey(context.Background(), f.c.db, created.ID); k.LastUsedAt == nil {
		t.Error("the use of the key was not recorded")
	}
	expect(t, "create without reauth", f.do(t, http.MethodPost, "/api/v1/api-keys", `{"name":"x","scopes":["me:read"]}`, nil, bearer...), 403, `"code":"reauth_required"`)
	expect(t, "create with a scope the key lacks", f.do(t, http.MethodPost, "/api/v1/api-keys",
		`{"name":"x","scopes":["files:read"],"reauth":{"password":"`+apiPassword+`"}}`, nil, bearer...), 403, `"scope":"files:read"`)
	expect(t, "create by the key", f.do(t, http.MethodPost, "/api/v1/api-keys",
		`{"name":"child","scopes":["me:read"],"reauth":{"password":"`+apiPassword+`"}}`, nil, bearer...), 201, `"created_via":"api"`)
	expect(t, "all by a user", f.do(t, http.MethodGet, "/api/v1/api-keys?all=true", "", &s), 403, `"code":"forbidden"`)
	expect(t, "all with a bad value", f.do(t, http.MethodGet, "/api/v1/api-keys?all=yes", "", &s), 400, `"field":"all"`)
	expect(t, "admin by user_id", f.do(t, http.MethodGet, "/api/v1/api-keys?user_id="+strconv.FormatInt(f.user.ID, 10)+"&with_total=true", "", &admin), 200, `"total":2`)
	expect(t, "get by an administrator", f.do(t, http.MethodGet, path, "", &admin), 200, `"name":"CI"`)
	expect(t, "update by an administrator", f.do(t, http.MethodPatch, path, `{"name":"x"}`, &admin), 403, `"code":"forbidden"`)

	rec = f.do(t, http.MethodPatch, path, `{"name":"Deploy","scopes":["api_keys:read","me:read"]}`, nil, append(bearer, "If-Match", `"1"`)...)
	expect(t, "narrow", rec, 200, `"scopes":["api_keys:read","me:read"]`)
	if rec.Header().Get("ETag") != `"2"` {
		t.Errorf("ETag after the update %q", rec.Header().Get("ETag"))
	}
	expect(t, "write without the scope", f.do(t, http.MethodPost, path+"/revoke", "", nil, bearer...), 403, `"scope":"api_keys:write"`)
	expect(t, "widen", f.do(t, http.MethodPatch, path, `{"scopes":["files:read"]}`, &s), 400, `"rule":"not_allowed"`)

	expect(t, "revoke", f.do(t, http.MethodPost, path+"/revoke", "", &s), 200, `"status":"revoked"`)
	expect(t, "use after the revocation", f.do(t, http.MethodGet, "/api/v1/api-keys", "", nil, bearer...), 401, `"reason":"revoked"`)
	expect(t, "delete with a stale ETag", f.do(t, http.MethodDelete, path, "", &s, "If-Match", `"2"`), 412, "precondition_failed")
	expect(t, "delete", f.do(t, http.MethodDelete, path, "", &s, "If-Match", `"3"`), 204, "")
	expect(t, "get after the deletion", f.do(t, http.MethodGet, path, "", &s), 404, "not_found")
}
