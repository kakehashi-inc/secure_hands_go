package workers

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/services"
)

// permissionRow is one row of the permission table: the role of a user, the
// permissions granted to the user directly and through a group the user
// belongs to, and whether the user owns a link.
type permissionRow struct {
	name     string
	role     string
	direct   []string
	group    []string
	inGroup  bool
	ownsLink bool
}

// permissionRows returns the rows of the permission table: no permission,
// each permission and the combinations of a manage permission with others,
// each granted directly and through a group; both sources together; a link
// owner; and administrators with and without a group.
func permissionRows() []permissionRow {
	grants := [][]string{nil}
	for _, p := range models.AllPermissions {
		grants = append(grants, []string{p})
	}
	grants = append(grants,
		[]string{models.PermissionSharedManage, models.PermissionOthersManage},
		[]string{models.PermissionRequestsCreate, models.PermissionSharedManage},
	)
	var rows []permissionRow
	for _, g := range grants {
		name := strings.Join(g, "+")
		if name == "" {
			name = "none"
		}
		rows = append(rows,
			permissionRow{name: "user direct " + name, role: models.RoleUser, direct: g},
			permissionRow{name: "user group " + name, role: models.RoleUser, group: g, inGroup: true},
		)
	}
	return append(rows,
		permissionRow{name: "user both sources", role: models.RoleUser, direct: []string{models.PermissionRequestsCreate},
			group: []string{models.PermissionSharedManage}, inGroup: true},
		permissionRow{name: "user link owner", role: models.RoleUser, ownsLink: true},
		permissionRow{name: "admin", role: models.RoleAdmin},
		permissionRow{name: "admin group", role: models.RoleAdmin, group: []string{models.PermissionRequestsCreate}, inGroup: true},
	)
}

// normalized returns the permissions after a manage permission brings its
// view permission, in the order of models.AllPermissions.
func normalized(t *testing.T, perms ...[]string) []string {
	t.Helper()
	out, err := services.NormalizePermissions(slices.Concat(perms...), "permissions")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// effective returns the effective permissions of the row.
func (r permissionRow) effective(t *testing.T) []string {
	if r.role == models.RoleAdmin {
		return slices.Clone(models.AllPermissions)
	}
	return normalized(t, r.direct, r.group)
}

// canLookup reports whether the row may look up users and groups: an
// administrator, a member of a group, a holder of requests.create,
// others.view or shared.view and a link owner.
func (r permissionRow) canLookup(t *testing.T) bool {
	eff := r.effective(t)
	return r.role == models.RoleAdmin || r.inGroup || r.ownsLink ||
		slices.Contains(eff, models.PermissionRequestsCreate) || slices.Contains(eff, models.PermissionOthersView) ||
		slices.Contains(eff, models.PermissionSharedView)
}

// caller sends the requests of one user with a session or an API key that
// has every scope; for an API key, critical operations carry the
// re-authentication in the body or the X-SH-Reauth header.
type caller struct {
	f       *apiFixture
	session *apiSession
	key     string
}

// newSession creates an active session of user, re-authenticated as of now,
// without going through the login.
func (f *apiFixture) newSession(t *testing.T, user models.User) *apiSession {
	t.Helper()
	token, sess, _, err := f.c.sessions.Create(context.Background(), services.NewSession{
		UserID: user.ID, State: models.SessionActive, IP: netip.MustParseAddr("192.0.2.10"), UserAgent: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return &apiSession{token: token, csrf: f.c.sessions.CSRFToken(&sess)}
}

// do sends a request; reauth is the way a critical operation carries the
// re-authentication of an API key.
func (c caller) do(t *testing.T, method, path, body string, reauth reauthMode) *httptest.ResponseRecorder {
	t.Helper()
	if c.session != nil {
		return c.f.do(t, method, path, body, c.session)
	}
	headers := []string{"Authorization", "Bearer " + c.key}
	switch reauth {
	case reauthBody:
		member := `"reauth":{"password":"` + apiPassword + `"}`
		if body == "{}" {
			body = "{" + member + "}"
		} else {
			body = strings.TrimSuffix(body, "}") + "," + member + "}"
		}
	case reauthHeader:
		headers = append(headers, "X-SH-Reauth", base64.RawURLEncoding.EncodeToString([]byte(`{"password":"`+apiPassword+`"}`)))
	}
	return c.f.do(t, method, path, body, nil, headers...)
}

// meView is the part of GET /me that the permission table checks.
type meView struct {
	Role             string   `json:"role"`
	Permissions      []string `json:"permissions"`
	GroupPermissions []struct {
		GroupID     int64    `json:"group_id"`
		Permissions []string `json:"permissions"`
	} `json:"group_permissions"`
	EffectivePermissions []string `json:"effective_permissions"`
	Groups               []idRef  `json:"groups"`
}

// idRef is an object of the API by its id.
type idRef struct {
	ID int64 `json:"id"`
}

// TestPermissionTable checks, for every row of the permission table, with a
// session and with an API key that has every scope, the permissions GET /me
// shows by source, who may look up users and groups, and that only
// administrators manage users and groups; and that an API key without the
// scopes of a route is refused with insufficient_scope.
func TestPermissionTable(t *testing.T) {
	f := newAPIFixture(t)
	ctx := context.Background()
	local := services.LocalActor()
	target := f.addUser(t, "target@example.test", models.RoleUser)
	targetGroup, err := f.c.groups.CreateGroup(ctx, local, services.GroupCreate{Name: services.Optional[string]{Set: true, Value: "Target"}})
	if err != nil {
		t.Fatal(err)
	}
	tg := "/api/v1/groups/" + strconv.FormatInt(targetGroup.ID, 10)
	tu := strconv.FormatInt(target.ID, 10)

	for n, row := range permissionRows() {
		user := f.addUser(t, fmt.Sprintf("row%d@example.test", n), row.role)
		if len(row.direct) > 0 {
			in := services.PermissionsInput{Permissions: services.Optional[[]string]{Set: true, Value: row.direct}}
			if _, err := f.c.users.SetPermissions(ctx, local, user.ID, in); err != nil {
				t.Fatal(err)
			}
		}
		var groupID int64
		if row.inGroup {
			g, err := f.c.groups.CreateGroup(ctx, local, services.GroupCreate{
				Name:          services.Optional[string]{Set: true, Value: fmt.Sprintf("Row %d", n)},
				Permissions:   services.Optional[[]string]{Set: true, Value: row.group},
				MemberUserIDs: services.Optional[[]int64]{Set: true, Value: []int64{user.ID}},
			})
			if err != nil {
				t.Fatal(err)
			}
			groupID = g.ID
		}
		if row.ownsLink {
			link := models.FileRequest{
				RequestToken: strings.Repeat("b", 25) + string(rune('a'+n%26)), OwnerUserID: &user.ID,
				Title: "Docs", CreatedAt: 1, UpdatedAt: 1,
			}
			if err := models.InsertFileRequest(ctx, f.c.db, &link); err != nil {
				t.Fatal(err)
			}
		}
		for _, auth := range []string{"session", "key"} {
			name := row.name + " by " + auth
			c := caller{f: f}
			if auth == "session" {
				c.session = f.newSession(t, user)
			} else {
				c.key = f.addKey(t, user, models.AllScopes...)
			}

			// GET /me shows each source and the union in effect.
			rec := c.do(t, http.MethodGet, "/api/v1/me", "", reauthNone)
			var me meView
			decode(t, rec, &me)
			var wantDirect, wantGroup []string
			var wantGroups []idRef
			if row.role != models.RoleAdmin {
				wantDirect, wantGroup = normalized(t, row.direct), normalized(t, row.group)
			}
			if row.inGroup {
				wantGroups = []idRef{{ID: groupID}}
			}
			var gotGroup []string
			for _, gp := range me.GroupPermissions {
				if gp.GroupID != groupID {
					t.Errorf("%s: permissions of group %d", name, gp.GroupID)
				}
				gotGroup = append(gotGroup, gp.Permissions...)
			}
			if rec.Code != 200 || me.Role != row.role || !slices.Equal(me.Permissions, wantDirect) ||
				!slices.Equal(gotGroup, wantGroup) || !slices.Equal(me.EffectivePermissions, row.effective(t)) ||
				!slices.Equal(me.Groups, wantGroups) {
				t.Errorf("%s: me = %d %+v", name, rec.Code, me)
			}

			// Looking up users and groups.
			wantLookup, wantCode := 200, ""
			if !row.canLookup(t) {
				wantLookup, wantCode = 403, `"code":"forbidden"`
			}
			expect(t, name+": user lookup", c.do(t, http.MethodGet, "/api/v1/users/lookup?email=target@example.test", "", reauthNone), wantLookup, wantCode)
			expect(t, name+": group lookup", c.do(t, http.MethodGet, "/api/v1/groups/lookup?name=target", "", reauthNone), wantLookup, wantCode)

			// Managing users and groups is for administrators only, whatever
			// the permissions.
			doomed, err := f.c.groups.CreateGroup(ctx, local, services.GroupCreate{
				Name: services.Optional[string]{Set: true, Value: fmt.Sprintf("Doomed %d %s", n, auth)},
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, op := range adminOps(tu, tg, doomed.ID, fmt.Sprintf("Made %d %s", n, auth)) {
				status, want := op.status, ""
				if row.role != models.RoleAdmin {
					status, want = 403, `"code":"forbidden"`
				}
				expect(t, name+": "+op.method+" "+op.path, c.do(t, op.method, op.path, op.body, op.reauth), status, want)
			}
		}

		// An API key that lacks the scopes of the route is refused before
		// the role and the permissions are looked at.
		ops := append(adminOps(tu, tg, targetGroup.ID, "Unused"),
			tableOp{method: http.MethodGet, path: "/api/v1/me"},
			tableOp{method: http.MethodGet, path: "/api/v1/users/lookup?email=target@example.test"},
			tableOp{method: http.MethodGet, path: "/api/v1/groups/lookup?name=target"},
		)
		for _, op := range ops {
			scopes := routeScopes(t, f.c, op.method, op.path)
			lacking := slices.DeleteFunc(slices.Clone(models.AllScopes), func(s string) bool { return slices.Contains(scopes, s) })
			c := caller{f: f, key: f.addKey(t, user, lacking...)}
			expect(t, row.name+" without "+strings.Join(scopes, ",")+": "+op.method+" "+op.path,
				c.do(t, op.method, op.path, op.body, op.reauth), 403, `"code":"insufficient_scope"`)
		}
	}
}

// tableOp is a request of the permission table and its status for an
// administrator.
type tableOp struct {
	method, path, body string
	reauth             reauthMode
	status             int
}

// adminOps returns the operations of the administrators on the user with
// id tu and the group at path tg: the user and group management, the
// deletion of the group with doomedID and the creation of a group named
// name.
func adminOps(tu, tg string, doomedID int64, name string) []tableOp {
	return []tableOp{
		{http.MethodGet, "/api/v1/users", "", reauthNone, 200},
		{http.MethodGet, "/api/v1/users/" + tu, "", reauthNone, 200},
		{http.MethodPut, "/api/v1/users/" + tu + "/permissions", `{"permissions":[]}`, reauthBody, 200},
		{http.MethodGet, "/api/v1/groups", "", reauthNone, 200},
		{http.MethodPost, "/api/v1/groups", `{"name":"` + name + `"}`, reauthBody, 201},
		{http.MethodGet, tg, "", reauthNone, 200},
		{http.MethodPatch, tg, `{"description":"` + name + `"}`, reauthNone, 200},
		{http.MethodPut, tg + "/permissions", `{"permissions":[]}`, reauthBody, 200},
		{http.MethodGet, tg + "/members", "", reauthNone, 200},
		{http.MethodPost, tg + "/members", `{"user_id":` + tu + `}`, reauthBody, 200},
		{http.MethodPut, tg + "/members/" + tu, "", reauthHeader, 204},
		{http.MethodDelete, tg + "/members/" + tu, "", reauthHeader, 204},
		{http.MethodDelete, "/api/v1/groups/" + strconv.FormatInt(doomedID, 10), "", reauthHeader, 204},
	}
}

// routeScopes returns the API key scopes of the route of the route table
// that serves method and path.
func routeScopes(t *testing.T, c *core, method, path string) []string {
	t.Helper()
	mux := http.NewServeMux()
	scopes := map[string][]string{}
	for _, rt := range c.routes() {
		if isAPIPattern(rt.pattern) {
			mux.Handle(rt.pattern, http.NotFoundHandler())
			scopes[rt.pattern] = rt.scopes
		}
	}
	_, pattern := mux.Handler(httptest.NewRequest(method, path, nil))
	if len(scopes[pattern]) == 0 {
		t.Fatalf("no scopes for %s %s (%q)", method, path, pattern)
	}
	return scopes[pattern]
}

// TestPermissionChangesApplyAtOnce checks that a change of the permissions
// of a group, of a membership, of the direct permissions or of the role
// applies to the next request of the sessions and API keys of the user,
// which stay valid.
func TestPermissionChangesApplyAtOnce(t *testing.T) {
	f := newAPIFixture(t)
	admin := f.newSession(t, f.admin)
	userID := strconv.FormatInt(f.user.ID, 10)
	callers := map[string]caller{
		"session": {f: f, session: f.newSession(t, f.user)},
		"key":     {f: f, key: f.addKey(t, f.user, models.AllScopes...)},
	}
	check := func(what string, lookup int, effective string) {
		t.Helper()
		for auth, c := range callers {
			want := `"display_name":"admin@example.test"`
			if lookup != 200 {
				want = `"code":"forbidden"`
			}
			expect(t, what+" by "+auth+": lookup", c.do(t, http.MethodGet, "/api/v1/users/lookup?email=admin@example.test", "", reauthNone), lookup, want)
			expect(t, what+" by "+auth+": me", c.do(t, http.MethodGet, "/api/v1/me", "", reauthNone), 200, `"effective_permissions":`+effective)
		}
	}

	check("without a right", 403, `[]`)
	rec := f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"Editors","permissions":["requests.create"],"member_user_ids":[`+userID+`]}`, admin)
	expect(t, "create", rec, 201, "")
	var g idRef
	decode(t, rec, &g)
	path := "/api/v1/groups/" + strconv.FormatInt(g.ID, 10)
	check("through the group", 200, `["requests.create"]`)

	expect(t, "group permissions", f.do(t, http.MethodPut, path+"/permissions", `{"permissions":["others.manage"]}`, admin), 200, "")
	check("after the group permissions change", 200, `["others.view","others.manage"]`)
	expect(t, "group permissions removed", f.do(t, http.MethodPut, path+"/permissions", `{"permissions":[]}`, admin), 200, "")
	check("as a member without permissions", 200, `[]`)
	expect(t, "membership removed", f.do(t, http.MethodDelete, path+"/members/"+userID, "", admin), 204, "")
	check("after the removal", 403, `[]`)
	expect(t, "direct permission", f.do(t, http.MethodPut, "/api/v1/users/"+userID+"/permissions", `{"permissions":["shared.view"]}`, admin), 200, "")
	check("with a direct permission", 200, `["shared.view"]`)
	expect(t, "added again", f.do(t, http.MethodPut, path+"/members/"+userID, "", admin), 204, "")
	expect(t, "group deleted", f.do(t, http.MethodDelete, path, "", admin), 204, "")
	check("after the deletion of the group", 200, `["shared.view"]`)

	key, err := models.GetAPIKey(context.Background(), f.c.db, f.keys[callers["key"].key])
	if err != nil || key.RevokedAt != nil {
		t.Errorf("API key after the changes = %+v, %v", key, err)
	}

	// An administrator demoted by another loses the rights at the next
	// request.
	second := f.addUser(t, "second@example.test", models.RoleAdmin)
	other := f.newSession(t, second)
	expect(t, "list as an administrator", f.do(t, http.MethodGet, "/api/v1/groups", "", other), 200, "")
	expect(t, "demote", f.do(t, http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(second.ID, 10), `{"role":"user"}`, admin), 200, `"role":"user"`)
	expect(t, "list after the demotion", f.do(t, http.MethodGet, "/api/v1/groups", "", other), 403, `"code":"forbidden"`)
	expect(t, "create after the demotion", f.do(t, http.MethodPost, "/api/v1/groups", `{"name":"Late"}`, other), 403, `"code":"forbidden"`)
}
