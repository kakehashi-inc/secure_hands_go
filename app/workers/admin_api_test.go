package workers

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// privacyBody is a body of the privacy operations that matches no row.
const privacyBody = `{"from":"2020-01-01T00:00:00Z","to":"2020-01-02T00:00:00Z","ip":"192.0.2.1"}`

// adminOnlyOps returns the requests of the settings, the status page, the
// statistics, the deletion and privacy operations of the logs and the
// anonymization of the deleted user with id gone, with the status of an
// administrator.
func adminOnlyOps(gone string) []tableOp {
	return []tableOp{
		{http.MethodGet, "/api/v1/settings", "", reauthNone, 200},
		{http.MethodGet, "/api/v1/settings/schema", "", reauthNone, 200},
		{http.MethodPatch, "/api/v1/settings?dry_run=true", `{"site.name":"Box"}`, reauthNone, 200},
		{http.MethodPatch, "/api/v1/settings", `{"site.name":"Box"}`, reauthBody, 200},
		{http.MethodDelete, "/api/v1/settings/logo", "", reauthHeader, 204},
		{http.MethodGet, "/api/v1/system/status", "", reauthNone, 200},
		{http.MethodGet, "/api/v1/system/stats?from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z&granularity=day", "", reauthNone, 200},
		{http.MethodDelete, "/api/v1/logs/access?before=2020-01-01T00:00:00Z", "", reauthHeader, 200},
		{http.MethodDelete, "/api/v1/logs/audit?before=2020-01-01T00:00:00Z", "", reauthHeader, 200},
		{http.MethodPost, "/api/v1/logs/access/anonymize", privacyBody, reauthBody, 200},
		{http.MethodPost, "/api/v1/logs/access/delete", privacyBody, reauthBody, 200},
		{http.MethodPost, "/api/v1/users/" + gone + "/anonymize", "", reauthHeader, 200},
	}
}

// logViewOps are the requests of the lists and exports of the logs, which
// administrators and users with logs.view may send.
var logViewOps = []tableOp{
	{http.MethodGet, "/api/v1/logs/audit", "", reauthNone, 200},
	{http.MethodGet, "/api/v1/logs/access?with_total=true", "", reauthNone, 200},
	{http.MethodGet, "/api/v1/logs/audit/export?format=csv", "", reauthNone, 200},
	{http.MethodGet, "/api/v1/logs/access/export?format=json", "", reauthNone, 200},
}

// TestAdminRoutePermissions checks who may use the routes of the settings,
// the status page, the statistics and the logs, with a session and with an
// API key that has every scope: administrators all of them, a user with
// logs.view only the lists and exports of the logs, any other user none;
// and that an API key without the scopes of a route is refused with
// insufficient_scope.
func TestAdminRoutePermissions(t *testing.T) {
	f := newAPIFixture(t)
	ctx := context.Background()
	gone := f.addUser(t, "gone@example.test", models.RoleUser)
	if _, err := f.c.db.Exec(`UPDATE users SET deleted_at = 5 WHERE id = ?`, gone.ID); err != nil {
		t.Fatal(err)
	}
	viewer := f.addUser(t, "viewer@example.test", models.RoleUser)
	in := services.PermissionsInput{Permissions: services.Optional[[]string]{Set: true, Value: []string{models.PermissionLogsView}}}
	if _, err := f.c.users.SetPermissions(ctx, services.LocalActor(), viewer.ID, in); err != nil {
		t.Fatal(err)
	}
	adminOps := adminOnlyOps(strconv.FormatInt(gone.ID, 10))

	for _, row := range []struct {
		name       string
		user       models.User
		admin, log bool
	}{
		{"admin", f.admin, true, true},
		{"logs.view", viewer, false, true},
		{"user", f.user, false, false},
	} {
		for _, auth := range []string{"session", "key"} {
			c := caller{f: f}
			if auth == "session" {
				c.session = f.newSession(t, row.user)
			} else {
				c.key = f.addKey(t, row.user, models.AllScopes...)
			}
			check := func(ops []tableOp, allowed bool) {
				for _, op := range ops {
					status, want := op.status, ""
					if !allowed {
						status, want = 403, `"code":"forbidden"`
					}
					expect(t, row.name+" by "+auth+": "+op.method+" "+op.path, c.do(t, op.method, op.path, op.body, op.reauth), status, want)
				}
			}
			check(adminOps, row.admin)
			check(logViewOps, row.log)
		}
	}

	for _, op := range slices.Concat(adminOps, logViewOps) {
		scopes := routeScopes(t, f.c, op.method, op.path)
		lacking := slices.DeleteFunc(slices.Clone(models.AllScopes), func(s string) bool { return slices.Contains(scopes, s) })
		c := caller{f: f, key: f.addKey(t, f.admin, lacking...)}
		expect(t, "without "+strings.Join(scopes, ",")+": "+op.method+" "+op.path,
			c.do(t, op.method, op.path, op.body, op.reauth), 403, `"code":"insufficient_scope"`)
	}
}

func TestSettingsAPI(t *testing.T) {
	f := newAPIFixture(t)
	admin := f.newSession(t, f.admin)

	rec := f.do(t, http.MethodGet, "/api/v1/settings", "", admin)
	expect(t, "get", rec, 200, `"smtp.password":{"set":false}`)
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.Contains(rec.Body.String(), `"revision":`) {
		t.Fatalf("ETag %q, body %s", etag, rec.Body)
	}
	expect(t, "schema", f.do(t, http.MethodGet, "/api/v1/settings/schema", "", admin), 200,
		`{"key":"site.name","category":"branding","type":"string","default":"SecureHands","min_length":1,"max_length":64,"required":false`)

	expect(t, "invalid value", f.do(t, http.MethodPatch, "/api/v1/settings", `{"upload.parallel":"x"}`, admin), 400,
		`"field":"upload.parallel","rule":"invalid_format"`)
	expect(t, "unknown key", f.do(t, http.MethodPatch, "/api/v1/settings", `{"nope":1}`, admin), 400,
		`"field":"nope","rule":"not_allowed"`)
	expect(t, "not an object", f.do(t, http.MethodPatch, "/api/v1/settings", `[]`, admin), 400, `"code":"bad_request"`)
	expect(t, "apply without the mode", f.do(t, http.MethodPatch, "/api/v1/settings?apply_ip_mode_to_existing=true", `{"site.name":"Box"}`, admin), 400,
		`"field":"apply_ip_mode_to_existing","rule":"not_allowed"`)
	expect(t, "dry run", f.do(t, http.MethodPatch, "/api/v1/settings?dry_run=true", `{"server.port":8443}`, admin), 200,
		`{"impacts":{"received_files_to_delete":0,"uploads_to_abort":0,"requests_stopped":0,"restart_required":["server.port"]}}`)

	rec = f.do(t, http.MethodPatch, "/api/v1/settings", `{"site.name":"Box","upload.parallel":2}`, admin, "If-Match", etag)
	expect(t, "update", rec, 200, `"site.name":"Box"`)
	if rec.Header().Get("ETag") == etag || rec.Header().Get("ETag") == "" {
		t.Errorf("ETag after the update = %q", rec.Header().Get("ETag"))
	}
	if got := f.c.settings.Snapshot(context.Background()).String(settings.SiteName); got != "Box" {
		t.Errorf("the saved settings are not current: site.name = %q", got)
	}
	expect(t, "stale If-Match", f.do(t, http.MethodPatch, "/api/v1/settings", `{"site.name":"Other"}`, admin, "If-Match", etag), 412,
		`"code":"precondition_failed"`)
	expect(t, "status", f.do(t, http.MethodGet, "/api/v1/system/status", "", admin), 200, `"warnings":[`)
	expect(t, "stats without a period", f.do(t, http.MethodGet, "/api/v1/system/stats?granularity=day", "", admin), 400,
		`"field":"from","rule":"required"`)
	expect(t, "stats with a bad time", f.do(t, http.MethodGet, "/api/v1/system/stats?from=yesterday", "", admin), 400,
		`"field":"from"`)
	expect(t, "anonymize an active user", f.do(t, http.MethodPost, "/api/v1/users/"+strconv.FormatInt(f.user.ID, 10)+"/anonymize", "", admin), 409,
		`"reason":"user_not_deleted"`)
}

// TestSettingsAPIE2EOverHTTP checks that the E2E policy cannot be turned on
// while the saved public URL is not a secure connection.
func TestSettingsAPIE2EOverHTTP(t *testing.T) {
	f := newAPIFixture(t)
	if err := models.SetSetting(context.Background(), f.c.db, settings.ServerPublicURL, "http://files.example.org"); err != nil {
		t.Fatal(err)
	}
	c := caller{f: f, key: f.addKey(t, f.admin, models.ScopeSettingsWrite)}
	expect(t, "E2E over http", c.do(t, http.MethodPatch, "/api/v1/settings", `{"encryption.e2e_policy":"optional_on"}`, reauthBody), 409,
		`"reason":"e2e_requires_https"`)
}

func TestLogsAPI(t *testing.T) {
	f := newAPIFixture(t)
	admin := f.newSession(t, f.admin)
	ip, name := "198.51.100.7", "=cmd"
	if err := models.InsertAccessLog(context.Background(), f.c.db, &models.AccessLog{
		OccurredAt: 1_000_000, Event: models.EventFileDownload, IP: &ip, FileName: &name,
	}); err != nil {
		t.Fatal(err)
	}

	expect(t, "list", f.do(t, http.MethodGet, "/api/v1/logs/access?ip=198.51.100.0/24&with_total=true", "", admin), 200,
		`"file_name":"=cmd","request_title":null,"ip":"198.51.100.7"`)
	expect(t, "export without a format", f.do(t, http.MethodGet, "/api/v1/logs/access/export", "", admin), 400,
		`"field":"format","rule":"required"`)
	rec := f.do(t, http.MethodGet, "/api/v1/logs/access/export?format=csv&ip=198.51.100.7", "", admin)
	wantHeaders(t, "export", rec, "Content-Type", "text/csv; charset=utf-8")
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="access-logs-`) || !strings.Contains(cd, `.csv"`) {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if body := rec.Body.String(); rec.Code != 200 || !strings.HasPrefix(body, "\xef\xbb\xbf\"time\",") || !strings.Contains(body, `"'=cmd"`) {
		t.Errorf("export = %d %q", rec.Code, body)
	}
	expect(t, "purge without a date", f.do(t, http.MethodDelete, "/api/v1/logs/access", "", admin), 400,
		`"field":"before","rule":"required"`)
	expect(t, "purge of recent rows", f.do(t, http.MethodDelete, "/api/v1/logs/access?before=2099-01-01T00:00:00Z", "", admin), 400,
		`"field":"before","rule":"out_of_range"`)
	expect(t, "privacy dry run", f.do(t, http.MethodPost, "/api/v1/logs/access/delete",
		`{"from":"1970-01-01T00:00:00Z","to":"1970-02-01T00:00:00Z","ip":"198.51.100.7","dry_run":true}`, admin), 200,
		`{"matched":{"access_logs":1,"audit_logs":0,"upload_sessions":0}}`)
	expect(t, "privacy unknown member", f.do(t, http.MethodPost, "/api/v1/logs/access/delete", `{"x":1}`, admin), 400, `"code":"bad_request"`)
}

// TestLogoAPI checks the upload, the serving under the base path, the
// URL in the system configuration and in index.html, and the removal of
// the logo of the site.
func TestLogoAPI(t *testing.T) {
	f := newAPIFixture(t)
	admin := f.newSession(t, f.admin)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	logo := buf.String()

	expect(t, "gif", f.do(t, http.MethodPut, "/api/v1/settings/logo", logo, admin, "Content-Type", "image/gif"), 415, "")
	expect(t, "png as webp", f.do(t, http.MethodPut, "/api/v1/settings/logo", logo, admin, "Content-Type", "image/webp"), 400,
		`"field":"logo","rule":"invalid_format"`)
	expect(t, "too large", f.do(t, http.MethodPut, "/api/v1/settings/logo", strings.Repeat("x", modules.MaxLogoBytes+1), admin,
		"Content-Type", "image/png"), 413, `"limit":524288`)
	expect(t, "no logo", f.do(t, http.MethodGet, "/api/v1/system/config", "", admin), 200, `"logo_url":null`)
	expect(t, "put", f.do(t, http.MethodPut, "/api/v1/settings/logo", logo, admin, "Content-Type", "image/png"), 204, "")

	name, ok, err := services.LogoName(context.Background(), f.c.db)
	if err != nil || !ok {
		t.Fatalf("LogoName = %v %v", ok, err)
	}
	expect(t, "config", f.do(t, http.MethodGet, "/api/v1/system/config", "", admin), 200, `"logo_url":"/branding/`+name+`"`)
	rec := get(f.h, "/branding/"+name)
	if rec.Code != 200 || rec.Body.String() != logo {
		t.Errorf("logo = %d", rec.Code)
	}
	wantHeaders(t, "logo", rec, "Content-Type", "image/png", "Content-Security-Policy", cspLogo,
		"Cache-Control", cacheImmutable, "Cross-Origin-Resource-Policy", "same-origin", "X-Content-Type-Options", "nosniff")
	if rec := get(f.h, "/branding/logo-0000000000000000.png"); rec.Code != 404 {
		t.Errorf("other name = %d", rec.Code)
	}
	if body := get(f.h, "/files").Body.String(); !strings.Contains(body, `<meta name="sh-logo" content="/branding/`+name+`">`) {
		t.Errorf("index.html lacks the logo:\n%s", body)
	}

	expect(t, "delete", f.do(t, http.MethodDelete, "/api/v1/settings/logo", "", admin), 204, "")
	if rec := get(f.h, "/branding/"+name); rec.Code != 404 {
		t.Errorf("deleted logo = %d", rec.Code)
	}
	if body := get(f.h, "/files").Body.String(); strings.Contains(body, "sh-logo") {
		t.Error("index.html shows a deleted logo")
	}
}

// TestLogoUnderBasePath checks the URL and the serving of the logo when
// the public URL has a path.
func TestLogoUnderBasePath(t *testing.T) {
	c := newTestCore(t, "https://files.example.org/share")
	h := c.webHandler()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := models.PutSiteLogo(context.Background(), c.db, models.SiteLogo{
		ContentType: modules.LogoPNG, Data: buf.Bytes(), SHA256: strings.Repeat("ab", 32), Width: 1, Height: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	url := "/share/branding/logo-abababababababab.png"
	if body := get(h, "/share/files").Body.String(); !strings.Contains(body, `<meta name="sh-logo" content="`+url+`">`) {
		t.Errorf("index.html lacks the logo:\n%s", body)
	}
	if rec := get(h, url); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), buf.Bytes()) {
		t.Errorf("logo = %d", rec.Code)
	}
	if rec := get(h, "/branding/logo-abababababababab.png"); rec.Code == 200 {
		t.Error("the logo is served outside the base path")
	}
}
