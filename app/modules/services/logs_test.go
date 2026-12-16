package services

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
)

// logsFixture runs the log operations over the account fixture, with a
// user who has logs.view.
type logsFixture struct {
	*accountFixture
	logs   *Logs
	viewer models.User
}

func newLogsFixture(t *testing.T) *logsFixture {
	t.Helper()
	f := newAccountFixture(t)
	logs := NewLogs(f.users)
	logs.now = f.clock.now
	viewer := f.addUser(t, "viewer@example.test", models.RoleUser)
	if _, err := NewGroups(f.users).CreateGroup(context.Background(), LocalActor(), GroupCreate{
		Name: set("Auditors"), Permissions: set([]string{models.PermissionLogsView}), MemberUserIDs: set([]int64{viewer.ID}),
	}); err != nil {
		t.Fatal(err)
	}
	return &logsFixture{accountFixture: f, logs: logs, viewer: viewer}
}

// addAccess adds an access_logs row at occurredAt with ip ("" for none) and
// returns its id.
func (f *logsFixture) addAccess(t *testing.T, occurredAt int64, ip string, fileID int64, name string) int64 {
	t.Helper()
	l := models.AccessLog{OccurredAt: occurredAt, Event: models.EventFileDownload}
	if ip != "" {
		ua := "agent"
		l.IP, l.UserAgent = &ip, &ua
	}
	if fileID != 0 {
		l.FileID = &fileID
	}
	if name != "" {
		l.FileName = &name
	}
	if err := models.InsertAccessLog(context.Background(), f.db, &l); err != nil {
		t.Fatal(err)
	}
	return l.ID
}

// addAuditIP adds an audit_logs row of the system at occurredAt with ip.
func (f *logsFixture) addAuditIP(t *testing.T, occurredAt int64, ip string) {
	t.Helper()
	if err := models.InsertAuditLog(context.Background(), f.db, &models.AuditLog{
		OccurredAt: occurredAt, ActorType: models.ActorSystem, Action: "file.purge", Result: models.ResultSuccess, IP: &ip,
	}); err != nil {
		t.Fatal(err)
	}
}

// accessIPs returns the IPs of the access_logs rows by id ("-" for none).
func (f *logsFixture) accessIPs(t *testing.T) map[int64]string {
	t.Helper()
	rows, err := f.db.Query(`SELECT id, coalesce(ip, '-') FROM access_logs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var ip string
		if err := rows.Scan(&id, &ip); err != nil {
			t.Fatal(err)
		}
		out[id] = ip
	}
	return out
}

// export writes the export of kind in format under q by actor.
func (f *logsFixture) export(t *testing.T, actor *Actor, kind, format string, q LogQuery) (*LogExport, string) {
	t.Helper()
	e, err := f.logs.Export(context.Background(), actor, kind, format, q)
	if err != nil {
		t.Fatalf("Export = %v", err)
	}
	var buf bytes.Buffer
	if err := e.WriteTo(context.Background(), &buf); err != nil {
		t.Fatalf("WriteTo = %v", err)
	}
	return e, buf.String()
}

func TestCSVField(t *testing.T) {
	for in, want := range map[string]string{
		"":         `""`,
		"plain":    `"plain"`,
		`a"b`:      `"a""b"`,
		"a=b":      `"a=b"`,
		"=1+2":     `"'=1+2"`,
		"+1":       `"'+1"`,
		"-1":       `"'-1"`,
		"@SUM(A1)": `"'@SUM(A1)"`,
		"\tx":      "\"'\tx\"",
		"\rx":      "\"'\rx\"",
	} {
		if got := csvField(in); got != want {
			t.Errorf("csvField(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestParseIPFilter(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.10":           "192.0.2.10/32",
		"192.0.2.77/24":        "192.0.2.0/24",
		"::ffff:192.0.2.1":     "192.0.2.1/32",
		"::ffff:192.0.2.0/120": "192.0.2.0/24",
		"2001:db8::1":          "2001:db8::1/128",
		"2001:db8:1:2::/48":    "2001:db8:1::/48",
		"fe80::1%eth0":         "",
		"::ffff:0.0.0.0/80":    "",
		"example.org":          "",
	} {
		p, ok := ParseIPFilter(in)
		if got := p.String(); (want == "" && ok) || (want != "" && got != want) {
			t.Errorf("ParseIPFilter(%s) = %s %v, want %q", in, got, ok, want)
		}
	}
}

func TestListLogs(t *testing.T) {
	f := newLogsFixture(t)
	ctx := context.Background()
	admin := f.session(t, f.admin)
	viewer := f.session(t, f.viewer)
	now := f.clock.t.Unix()
	full := f.addAccess(t, now-300, "198.51.100.7", 1, "a.txt")
	truncated := f.addAccess(t, now-200, "198.51.100.0/24", 2, "b.txt")
	other := f.addAccess(t, now-100, "203.0.113.1", 1, "c.txt")

	ids := func(p AccessLogPage) []int64 {
		var out []int64
		for _, it := range p.Items {
			out = append(out, it.ID)
		}
		return out
	}
	page, err := f.logs.ListAccess(ctx, viewer, LogPageQuery{Limit: 2, WithTotal: true})
	if err != nil || !slices.Equal(ids(page), []int64{other, truncated}) || page.NextCursor == nil || *page.Total != 3 {
		t.Fatalf("first page = %v %v", ids(page), err)
	}
	next, err := f.logs.ListAccess(ctx, viewer, LogPageQuery{Limit: 2, Cursor: *page.NextCursor})
	if err != nil || !slices.Equal(ids(next), []int64{full}) || next.NextCursor != nil || next.Total != nil {
		t.Errorf("second page = %v %v", ids(next), err)
	}
	if _, err := f.logs.ListAccess(ctx, viewer, LogPageQuery{Limit: 2, Cursor: *page.NextCursor, LogQuery: LogQuery{FileID: 1}}); errCode(err) == "" {
		t.Error("a cursor of other conditions is accepted")
	}
	// A full IP matches the rows truncated to a network that holds it.
	byIP, err := f.logs.ListAccess(ctx, admin, LogPageQuery{Limit: 10, LogQuery: LogQuery{IP: "198.51.100.7"}})
	if err != nil || !slices.Equal(ids(byIP), []int64{truncated, full}) {
		t.Errorf("by IP = %v %v", ids(byIP), err)
	}
	from, to := time.Unix(now-250, 0), time.Unix(now-100, 0)
	byTime, err := f.logs.ListAccess(ctx, admin, LogPageQuery{Limit: 10, LogQuery: LogQuery{From: &from, To: &to, FileID: 1}})
	if err != nil || !slices.Equal(ids(byTime), []int64{other}) {
		t.Errorf("by time and file = %v %v", ids(byTime), err)
	}

	for _, c := range []struct {
		q    LogQuery
		want []string
	}{
		{LogQuery{Result: "success"}, []string{"result:not_allowed"}},
		{LogQuery{IP: "nope"}, []string{"ip:invalid_format"}},
		{LogQuery{Events: []string{"File.Download"}}, []string{"event:invalid_format"}},
		{LogQuery{From: &to, To: &from}, []string{"to:out_of_range"}},
	} {
		if _, err := f.logs.ListAccess(ctx, admin, LogPageQuery{Limit: 10, LogQuery: c.q}); !reflect.DeepEqual(fieldRules(err), c.want) {
			t.Errorf("ListAccess(%+v) = %v, want %v", c.q, err, c.want)
		}
	}

	// The audit log: the actor by address, and deleted actors.
	gone := f.addUser(t, "gone@example.test", models.RoleUser)
	f.clearAudit(t)
	name := gone.Email
	if err := models.InsertAuditLog(ctx, f.db, &models.AuditLog{
		OccurredAt: now, ActorType: models.ActorUser, ActorUserID: &gone.ID, ActorName: &name, Action: "file.delete",
		Result: models.ResultSuccess,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE users SET deleted_at = 5 WHERE id = ?`, gone.ID); err != nil {
		t.Fatal(err)
	}
	audit, err := f.logs.ListAudit(ctx, viewer, LogPageQuery{Limit: 10, LogQuery: LogQuery{ActorUserID: gone.ID}})
	if err != nil || len(audit.Items) != 1 || !audit.Items[0].ActorDeleted {
		t.Fatalf("ListAudit = %+v %v", audit.Items, err)
	}
	if _, err := f.logs.ListAudit(ctx, viewer, LogPageQuery{Limit: 10, LogQuery: LogQuery{ActorEmail: "nobody@example.test"}}); errCode(err) != CodeNotFound {
		t.Errorf("unknown address = %v", err)
	}
	own, err := f.logs.ListAudit(ctx, viewer, LogPageQuery{Limit: 10, LogQuery: LogQuery{ActorEmail: "Viewer@example.test"}})
	if err != nil || len(own.Items) != 0 {
		t.Errorf("own address = %+v %v", own.Items, err)
	}
	if _, err := f.logs.ListAudit(ctx, admin, LogPageQuery{Limit: 10, LogQuery: LogQuery{ActorUserID: 1, ActorEmail: "a@example.test"}}); errCode(err) != CodeValidationFailed {
		t.Errorf("both actor conditions = %v", err)
	}

	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if _, err := f.logs.ListAccess(ctx, user, LogPageQuery{Limit: 10}); errCode(err) != CodeForbidden {
		t.Errorf("ListAccess by a user = %v", err)
	}
	if _, err := f.logs.ListAudit(ctx, user, LogPageQuery{Limit: 10}); errCode(err) != CodeForbidden {
		t.Errorf("ListAudit by a user = %v", err)
	}
	if _, err := f.logs.Export(ctx, user, LogKindAudit, LogFormatCSV, LogQuery{}); errCode(err) != CodeForbidden {
		t.Errorf("Export by a user = %v", err)
	}
}

func TestExportLogs(t *testing.T) {
	f := newLogsFixture(t)
	ctx := context.Background()
	viewer := f.session(t, f.viewer)
	now := f.clock.t.Unix()
	f.addAccess(t, now-100, "198.51.100.7", 4, `=HYPERLINK("x")`)
	f.addAccess(t, now-50, "", 0, "")
	f.clearAudit(t)

	e, csv := f.export(t, viewer, LogKindAccess, LogFormatCSV, LogQuery{IP: "198.51.100.0/24"})
	if e.FileName() != "access-logs-19700112-134640.csv" || e.ContentType() != "text/csv; charset=utf-8" {
		t.Errorf("file %s %s", e.FileName(), e.ContentType())
	}
	want := "\ufeff" + `"time","event","file_id","file_name","file_request_id","request_title","ip","user_agent"` + "\r\n" +
		`"1970-01-12T13:45:00+00:00","file.download","4","'=HYPERLINK(""x"")","","","198.51.100.7","agent"` + "\r\n"
	if csv != want {
		t.Errorf("CSV =\n%q\nwant\n%q", csv, want)
	}
	d := f.lastDetailsOf(t)
	if !reflect.DeepEqual(d, map[string]any{
		"kind": "access", "format": "csv", "count": 1.0, "conditions": map[string]any{"ip": "ip filter: set"},
	}) {
		t.Errorf("details = %v", d)
	}
	if strings.Contains(f.auditRows(t)[0].Details, "198.51.100") {
		t.Error("the details hold the IP")
	}

	e, out := f.export(t, viewer, LogKindAccess, LogFormatJSON, LogQuery{})
	if e.ContentType() != "application/json; charset=utf-8" || !strings.HasPrefix(out, `[{"time":"1970-01-12T13:45:50+00:00","event":"file.download","file_id":null,`) {
		t.Errorf("JSON = %s", out)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 2 || rows[1]["file_id"] != 4.0 || rows[0]["ip"] != nil {
		t.Errorf("JSON rows = %v %v", rows, err)
	}

	_, audit := f.export(t, viewer, LogKindAudit, LogFormatCSV, LogQuery{Events: []string{ActionLogsExport}})
	lines := strings.Split(strings.TrimSuffix(audit, "\r\n"), "\r\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "\ufeff\"time\",\"actor_type\",\"actor\",\"actor_deleted\"") ||
		!strings.Contains(lines[1], `"user","viewer@example.test","false","","logs.export","success"`) {
		t.Errorf("audit CSV = %q", lines)
	}

	// The rows are read in pages and the export is bounded.
	if _, err := f.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
	                        INSERT INTO access_logs (occurred_at, event) SELECT i, 'file.download' FROM n`, MaxLogExportRows); err != nil {
		t.Fatal(err)
	}
	from, to := time.Unix(1, 0), time.Unix(2500, 0)
	_, paged := f.export(t, viewer, LogKindAccess, LogFormatCSV, LogQuery{From: &from, To: &to})
	if n := strings.Count(paged, "\r\n"); n != 2501 {
		t.Errorf("paged export has %d lines", n)
	}
	if _, err := f.logs.Export(ctx, viewer, LogKindAccess, LogFormatCSV, LogQuery{}); !reflect.DeepEqual(fieldRules(err), []string{"from:out_of_range"}) {
		t.Errorf("over the limit = %v", err)
	}
	if _, err := f.logs.Export(ctx, viewer, "app", "xml", LogQuery{}); !reflect.DeepEqual(fieldRules(err), []string{"kind:invalid_format", "format:invalid_format"}) {
		t.Errorf("kind and format = %v", err)
	}
}

func TestPurgeLogs(t *testing.T) {
	f := newLogsFixture(t)
	ctx := context.Background()
	admin := f.session(t, f.admin)
	now := f.clock.t
	f.clearAudit(t)
	addLogRows(t, f.db, now.Unix()-40*secondsPerDay)
	addLogRows(t, f.db, now.Unix()-10*secondsPerDay)

	if _, err := f.logs.Purge(ctx, admin, LogKindAccess, now.AddDate(0, 0, -20)); !reflect.DeepEqual(fieldRules(err), []string{"before:out_of_range"}) {
		t.Errorf("20 days = %v", err)
	}
	if _, err := f.logs.Purge(ctx, f.session(t, f.viewer), LogKindAccess, now.AddDate(0, 0, -30)); errCode(err) != CodeForbidden {
		t.Errorf("Purge by a viewer = %v", err)
	}
	if _, err := f.logs.Purge(ctx, admin, "app", now.AddDate(0, 0, -30)); !reflect.DeepEqual(fieldRules(err), []string{"kind:invalid_format"}) {
		t.Errorf("kind = %v", err)
	}
	got, err := f.logs.Purge(ctx, admin, LogKindAccess, now.AddDate(0, 0, -30))
	if err != nil || got.Deleted != 1 {
		t.Fatalf("Purge = %+v %v", got, err)
	}
	var left int
	if err := f.db.QueryRow(`SELECT count(*) FROM access_logs`).Scan(&left); err != nil || left != 1 {
		t.Errorf("access rows left = %d %v", left, err)
	}
	d := f.lastDetailsOf(t)
	if d["kind"] != "access" || d["count"] != 1.0 || d["before"] != i18n.NewUTCTime(now.AddDate(0, 0, -30)).String() {
		t.Errorf("details = %v", d)
	}
	got, err = f.logs.Purge(ctx, admin, LogKindAudit, now.AddDate(0, 0, -30))
	if err != nil || got.Deleted != 1 {
		t.Errorf("Purge of the audit log = %+v %v", got, err)
	}
	if acts := f.actions(t); !slices.Equal(acts, []string{"file.purge", ActionLogsDelete, ActionLogsDelete}) {
		t.Errorf("actions = %v", acts)
	}
}

func TestPrivacyRequests(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	logs := NewLogs(f.users)
	logs.now = f.clock.now
	lf := &logsFixture{accountFixture: f.accountFixture, logs: logs}
	owner := f.session(t, f.addCreator(t, "owner@example.test"))
	link := f.createLink(t, owner, FileRequestCreate{})
	req := visitor(link, "", "")
	req.IP = netip.MustParseAddr("203.0.113.5")
	f.send(t, req, "a.txt", "aaa")
	f.clock.t = f.clock.t.Add(time.Hour)
	admin := f.session(t, f.admin)
	now := f.clock.t.Unix()
	inside := lf.addAccess(t, now-100, "203.0.113.5", 7, "x")
	net := lf.addAccess(t, now-100, "203.0.113.0/24", 0, "")
	stranger := lf.addAccess(t, now-100, "198.51.100.1", 7, "")
	outside := lf.addAccess(t, now-10*secondsPerDay, "203.0.113.5", 0, "")
	f.clearAudit(t)
	lf.addAuditIP(t, now-100, "203.0.113.5")

	count := func(query string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := f.db.QueryRow(query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	from, to := i18n.NewUTCTime(time.Unix(now-secondsPerDay, 0)), i18n.NewUTCTime(time.Unix(now, 0))
	in := PrivacyRequest{From: &from, To: &to, IP: "203.0.113.5", IPMode: "truncated", DryRun: true}
	fullAccess := count(`SELECT count(*) FROM access_logs WHERE ip = '203.0.113.5' AND occurred_at >= ?`, now-secondsPerDay)
	got, err := logs.AnonymizeAccess(ctx, admin, in)
	want := PrivacyMatched{AccessLogs: fullAccess, AuditLogs: 1, UploadSessions: 1}
	if err != nil || got.Matched != want || fullAccess < 1 {
		t.Fatalf("dry run = %+v %v, want %+v", got.Matched, err, want)
	}
	if len(f.actions(t)) != 1 {
		t.Error("a dry run recorded an audit row")
	}

	in.DryRun = false
	if got, err = logs.AnonymizeAccess(ctx, admin, in); err != nil || got.Matched != want {
		t.Fatalf("AnonymizeAccess = %+v %v", got.Matched, err)
	}
	ips := lf.accessIPs(t)
	if ips[inside] != "203.0.113.0/24" || ips[net] != "203.0.113.0/24" || ips[stranger] != "198.51.100.1" || ips[outside] != "203.0.113.5" {
		t.Errorf("IPs = %v", ips)
	}
	if n := count(`SELECT count(*) FROM upload_sessions WHERE uploader_ip = '203.0.113.0/24'`); n != 1 {
		t.Errorf("uploader IPs truncated = %d", n)
	}
	d := lf.lastDetailsOf(t)
	if d["operation"] != "anonymize" || d["ip_mode"] != "truncated" || d["conditions"].(map[string]any)["ip"] != "ip filter: set" {
		t.Errorf("details = %v", d)
	}
	if strings.Contains(f.auditRows(t)[1].Details, "203.0.113") {
		t.Error("the details hold the IP")
	}

	// The deletion covers the truncated rows of the network.
	in = PrivacyRequest{From: &from, To: &to, IP: "203.0.113.5"}
	matching := count(`SELECT count(*) FROM access_logs WHERE ip = '203.0.113.0/24' AND occurred_at >= ?`, now-secondsPerDay)
	got, err = logs.DeleteAccess(ctx, admin, in)
	if err != nil || got.Matched.AccessLogs != matching || got.Matched.AuditLogs != 1 || got.Matched.UploadSessions != 1 {
		t.Fatalf("DeleteAccess = %+v %v", got.Matched, err)
	}
	ips = lf.accessIPs(t)
	if _, ok := ips[inside]; ok || ips[stranger] != "198.51.100.1" || ips[outside] != "203.0.113.5" {
		t.Errorf("rows left = %v", ips)
	}
	if n := count(`SELECT count(*) FROM audit_logs WHERE ip LIKE '203.0.113.%'`); n != 0 {
		t.Errorf("audit rows with the IP = %d", n)
	}
	if d := lf.lastDetailsOf(t); d["operation"] != "delete" || d["ip_mode"] != "none" {
		t.Errorf("details = %v", d)
	}

	// A file alone selects access rows only.
	byFile, err := logs.DeleteAccess(ctx, admin, PrivacyRequest{From: &from, To: &to, FileID: 7, DryRun: true})
	if err != nil || byFile.Matched != (PrivacyMatched{AccessLogs: 1}) {
		t.Errorf("by file = %+v %v", byFile.Matched, err)
	}

	for _, c := range []struct {
		in   PrivacyRequest
		want []string
	}{
		{PrivacyRequest{}, []string{"from:required", "to:required", "ip:required"}},
		{PrivacyRequest{From: &to, To: &from, IP: "nope", IPMode: "full"}, []string{"to:out_of_range", "ip_mode:invalid_format", "ip:invalid_format"}},
		{PrivacyRequest{From: &from, To: &to, FileRequestID: -1}, []string{"file_request_id:invalid_format"}},
	} {
		if _, err := logs.AnonymizeAccess(ctx, admin, c.in); !reflect.DeepEqual(fieldRules(err), c.want) {
			t.Errorf("AnonymizeAccess(%+v) = %v, want %v", c.in, err, c.want)
		}
	}
	if _, err := logs.AnonymizeAccess(ctx, owner, PrivacyRequest{From: &from, To: &to, FileID: 7, DryRun: true}); errCode(err) != CodeForbidden {
		t.Errorf("by a user = %v", err)
	}
	if _, err := logs.DeleteAccess(ctx, owner, PrivacyRequest{From: &from, To: &to, FileID: 7, DryRun: true}); errCode(err) != CodeForbidden {
		t.Errorf("by a user = %v", err)
	}
}
