package workers

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
)

func TestGroupsAPI(t *testing.T) {
	f := newAPIFixture(t)
	s := f.login(t, "admin@example.test")
	userID := strconv.FormatInt(f.user.ID, 10)

	rec := f.do(t, http.MethodPost, "/api/v1/groups", `{"name":" Editors ","description":"notes","permissions":["shared.manage"]}`, &s)
	expect(t, "create", rec, 201, `"permissions":["shared.view","shared.manage"]`)
	var created struct {
		ID int64 `json:"id"`
	}
	decode(t, rec, &created)
	id := strconv.FormatInt(created.ID, 10)
	path := "/api/v1/groups/" + id
	if rec.Header().Get("Location") != path || rec.Header().Get("ETag") != `"1"` {
		t.Errorf("create: Location %q, ETag %q", rec.Header().Get("Location"), rec.Header().Get("ETag"))
	}
	expect(t, "taken", f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"EDITORS"}`, &s), 409, `"code":"group_name_taken"`)
	expect(t, "name too long", f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"`+strings.Repeat("n", 65)+`"}`, &s), 400, `"field":"name","rule":"too_long"`)
	expect(t, "groups cannot hold groups", f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"Outer","member_group_ids":[`+id+`]}`, &s), 400, `"code":"bad_request"`)
	expect(t, "no role for groups", f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"Admins","role":"admin"}`, &s), 400, `"code":"bad_request"`)
	expect(t, "admin is no permission", f.do(t, http.MethodPut, path+"/permissions", `{"permissions":["admin"]}`, &s), 400, `"field":"permissions","rule":"invalid_format"`)

	expect(t, "list", f.do(t, http.MethodGet, "/api/v1/groups?with_total=true&q=edit", "", &s), 200, `"total":1`)
	expect(t, "long q", f.do(t, http.MethodGet, "/api/v1/groups?q="+strings.Repeat("q", 65), "", &s), 400, `"field":"q","rule":"too_long"`)
	rec = f.do(t, http.MethodGet, path, "", &s)
	expect(t, "get", rec, 200, `"e2e_key":null`)
	if rec.Header().Get("ETag") != `"1"` {
		t.Errorf("get: ETag %q", rec.Header().Get("ETag"))
	}
	expect(t, "get unknown", f.do(t, http.MethodGet, "/api/v1/groups/9999", "", &s), 404, "not_found")
	expect(t, "stale If-Match", f.do(t, http.MethodPatch, path, `{"description":"x"}`, &s, "If-Match", `"7"`), 412, "precondition_failed")
	rec = f.do(t, http.MethodPatch, path, `{"description":"changed"}`, &s, "If-Match", `"1"`)
	if rec.Code != 200 || rec.Header().Get("ETag") != `"2"` {
		t.Errorf("update: %d %q %s", rec.Code, rec.Header().Get("ETag"), rec.Body)
	}
	expect(t, "null name", f.do(t, http.MethodPatch, path, `{"name":null}`, &s), 400, `"rule":"not_nullable"`)

	expect(t, "add by email", f.do(t, http.MethodPost, path+"/members", `{"email":"USER@example.test"}`, &s), 200, `"e2e_status":"no_e2e_key"`)
	expect(t, "add a group", f.do(t, http.MethodPost, path+"/members", `{"group_id":`+id+`}`, &s), 400, `"code":"bad_request"`)
	expect(t, "add both", f.do(t, http.MethodPost, path+"/members", `{"user_id":1,"email":"admin@example.test"}`, &s), 400, `"field":"email","rule":"not_allowed"`)
	expect(t, "put member", f.do(t, http.MethodPut, path+"/members/"+strconv.FormatInt(f.admin.ID, 10), "", &s), 204, "")
	expect(t, "put unknown user", f.do(t, http.MethodPut, path+"/members/9999", "", &s), 404, "not_found")
	expect(t, "members", f.do(t, http.MethodGet, path+"/members?with_total=true", "", &s), 200, `"total":2`)

	u := f.login(t, "user@example.test")
	expect(t, "lookup by a member", f.do(t, http.MethodGet, "/api/v1/groups/lookup?name=%20editors", "", &u), 200, `"name":"Editors"`)
	expect(t, "lookup without name", f.do(t, http.MethodGet, "/api/v1/groups/lookup", "", &u), 400, `"field":"name","rule":"required"`)
	expect(t, "lookup unknown", f.do(t, http.MethodGet, "/api/v1/groups/lookup?name=nothing", "", &u), 404, "not_found")
	rec = f.do(t, http.MethodGet, "/api/v1/me/groups", "", &u)
	expect(t, "own groups", rec, 200, `"permissions":["shared.view","shared.manage"]`)
	expect(t, "own groups without addresses", rec, 200, `"members":[{"id":1,"display_name":"admin@example.test"},{"id":2,"display_name":"user@example.test"}]`)
	expect(t, "me", f.do(t, http.MethodGet, "/api/v1/me", "", &u), 200, `"group_permissions":[{"group_id":`+id+`,"permissions":["shared.view","shared.manage"]}]`)
	expect(t, "list by a user", f.do(t, http.MethodGet, "/api/v1/groups", "", &u), 403, `"code":"forbidden"`)

	expect(t, "remove e2e flag", f.do(t, http.MethodDelete, path+"/members/"+userID+"?accept_e2e_loss=false", "", &s), 400, `"field":"accept_e2e_loss"`)
	expect(t, "remove", f.do(t, http.MethodDelete, path+"/members/"+userID, "", &s), 204, "")
	expect(t, "remove again", f.do(t, http.MethodDelete, path+"/members/"+userID, "", &s), 404, "not_found")
	expect(t, "lookup after the removal", f.do(t, http.MethodGet, "/api/v1/groups/lookup?name=editors", "", &u), 403, `"code":"forbidden"`)

	expect(t, "delete bad items", f.do(t, http.MethodDelete, path+"?items=keep", "", &s), 400, `"field":"items"`)
	expect(t, "delete to itself", f.do(t, http.MethodDelete, path+"?items=transfer&to_group_id="+id, "", &s), 400, `"field":"to_group_id"`)
	expect(t, "delete e2e flag", f.do(t, http.MethodDelete, path+"?accept_e2e_loss=false", "", &s), 400, `"field":"accept_e2e_loss"`)
	expect(t, "delete", f.do(t, http.MethodDelete, path+"?items=transfer&to_user_id="+userID+"&received=delete", "", &s), 204, "")
	expect(t, "deleted list", f.do(t, http.MethodGet, "/api/v1/groups?deleted=true", "", &s), 200, `"id":`+id)
	expect(t, "get deleted", f.do(t, http.MethodGet, path, "", &s), 200, `"deleted_at":"`)
	expect(t, "patch deleted", f.do(t, http.MethodPatch, path, `{"description":"x"}`, &s), 404, "not_found")
	expect(t, "members of the deleted group", f.do(t, http.MethodGet, path+"/members", "", &s), 200, `"items":[]`)
}

func TestGroupsAPIKeys(t *testing.T) {
	f := newAPIFixture(t)
	bearer := func(key string) []string { return []string{"Authorization", "Bearer " + key} }
	writer := f.addKey(t, f.admin, models.ScopeUsersWrite)
	reader := f.addKey(t, f.admin, models.ScopeUsersRead)
	files := f.addKey(t, f.user, models.ScopeFilesRead)
	me := f.addKey(t, f.user, models.ScopeMeRead)
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"password":"` + apiPassword + `"}`))

	expect(t, "create without reauth", f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"Keys"}`, nil, bearer(writer)...), 403, "reauth_required")
	expect(t, "create with the header", f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"Keys"}`, nil, append(bearer(writer), "X-SH-Reauth", header)...), 400, `"code":"bad_request"`)
	rec := f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"Keys","member_user_ids":[`+strconv.FormatInt(f.user.ID, 10)+`],"reauth":{"password":"`+apiPassword+`"}}`, nil, bearer(writer)...)
	expect(t, "create with reauth", rec, 201, `"member_count":1`)
	var created struct {
		ID int64 `json:"id"`
	}
	decode(t, rec, &created)
	path := "/api/v1/groups/" + strconv.FormatInt(created.ID, 10)
	expect(t, "create without users:write", f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"x"}`, nil, bearer(reader)...), 403, `"scope":"users:write"`)
	expect(t, "list with users:read", f.do(t, http.MethodGet, "/api/v1/groups", "", nil, bearer(reader)...), 200, `"name":"Keys"`)
	expect(t, "list without users:read", f.do(t, http.MethodGet, "/api/v1/groups", "", nil, bearer(writer)...), 403, "insufficient_scope")
	expect(t, "update needs no reauth", f.do(t, http.MethodPatch, path, `{"description":"d"}`, nil, bearer(writer)...), 200, `"description":"d"`)
	expect(t, "lookup with files:read", f.do(t, http.MethodGet, "/api/v1/groups/lookup?name=keys", "", nil, bearer(files)...), 200, `"name":"Keys"`)
	expect(t, "lookup without its scopes", f.do(t, http.MethodGet, "/api/v1/groups/lookup?name=keys", "", nil, bearer(me)...), 403, "insufficient_scope")
	expect(t, "own groups with me:read", f.do(t, http.MethodGet, "/api/v1/me/groups", "", nil, bearer(me)...), 200, `"name":"Keys"`)
	expect(t, "own groups without me:read", f.do(t, http.MethodGet, "/api/v1/me/groups", "", nil, bearer(files)...), 403, "insufficient_scope")
	expect(t, "permissions without reauth", f.do(t, http.MethodPut, path+"/permissions", `{"permissions":[]}`, nil, bearer(writer)...), 403, "reauth_required")
	expect(t, "permissions with reauth", f.do(t, http.MethodPut, path+"/permissions", `{"permissions":["logs.view"],"reauth":{"password":"`+apiPassword+`"}}`, nil, bearer(writer)...), 200, `{"permissions":["logs.view"]}`)
	expect(t, "delete without reauth", f.do(t, http.MethodDelete, path, "", nil, bearer(writer)...), 403, "reauth_required")
	expect(t, "delete with reauth", f.do(t, http.MethodDelete, path, "", nil, append(bearer(writer), "X-SH-Reauth", header)...), 204, "")

	rows, err := models.ListAuditLogs(t.Context(), f.c.db, 10)
	if err != nil || len(rows) == 0 || rows[0].Action != "group.delete" || rows[0].ActorType != models.ActorAPIKey {
		t.Errorf("audit = %+v, %v", rows, err)
	}
}
