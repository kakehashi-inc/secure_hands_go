package models_test

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
)

// seedFiles adds 200 users, 20 groups, 50 links, 1,000 blobs, n live files
// and n/1000 files in the deletion grace period. One file in ten is a
// received file (half of them through a link), six are owned by users, two
// by groups and one is shared; the flags and sort values are spread. User 1
// belongs to groups 1 to 3 and is a member of link 1 and, through group 2, of
// link 2.
func seedFiles(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	for i := 1; i <= 200; i++ {
		newUser(t, db, fmt.Sprintf("user%d@example.test", i), models.RoleUser)
	}
	for i := 1; i <= 20; i++ {
		newGroup(t, db, fmt.Sprintf("group%d", i))
	}
	for g := int64(1); g <= 3; g++ {
		if err := models.InsertGroupMember(ctx, db, models.GroupMember{GroupID: g, UserID: 1, AddedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 50; i++ {
		if i%2 == 0 {
			newFileRequest(t, db, 900000+i, ptr(int64(1+i%200)), nil)
		} else {
			newFileRequest(t, db, 900000+i, nil, ptr(int64(5+i%16)))
		}
	}
	if err := models.InsertFileRequestMember(ctx, db, models.FileRequestMember{FileRequestID: 1, UserID: 1, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := models.InsertFileRequestMemberGroup(ctx, db, models.FileRequestMemberGroup{FileRequestID: 2, GroupID: 2, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `
		WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM s WHERE i < 1000)
		INSERT INTO blobs (storage_backend_id, object_key, content_size, stored_size, stored_digest,
		                   digest_chunk_bytes, created_at)
		SELECT 1, printf('%032x', i), (i * 7919) % 100000000, (i * 7919) % 100000000,
		       printf('%064x', i), 65536, 1 FROM s`)
	// k = i % 10: 0 received, 1 to 6 owned by a user, 7 and 8 by a group, 9 shared.
	mustExec(t, db, `
		WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM s WHERE i < ?),
		r AS (
		    SELECT i, i % 10 AS k, 1 + i % 1000 AS blob, (i % 10 <> 0 AND i % 7 = 0) AS e2e,
		           (i % 10 <> 0 AND i % 5 = 0 AND i % 7 <> 0) AS pw, 1700000000 + i * 60 AS created
		      FROM s)
		INSERT INTO files (share_token, hotlink_token, owner_user_id, owner_group_id, shared_by_user_id,
		                   received, uploaded_by_user_id, file_request_id, blob_id, name, name_fold,
		                   content_type, type_category, size_bytes, password_hash, expires_at,
		                   downloads_remaining, download_count, last_downloaded_at, e2e_meta,
		                   created_at, updated_at, deleted_at)
		SELECT CASE WHEN k <> 0
		            THEN replace(replace(replace(replace(printf('%026d', i), '0', 'a'), '1', 'b'), '8', 'c'), '9', 'd') END,
		       CASE WHEN k <> 0 AND i % 11 = 0 AND NOT e2e AND NOT pw
		            THEN replace(replace(replace(replace(printf('h%025d', i), '0', 'a'), '1', 'b'), '8', 'c'), '9', 'd') END,
		       CASE WHEN k BETWEEN 1 AND 6 THEN 1 + (i / 10) % 200 WHEN k = 0 AND i % 40 = 10 THEN 1 + (i / 40) % 200 END,
		       CASE WHEN k IN (7, 8) THEN 1 + (i / 10) % 20 WHEN k = 0 AND i % 40 = 30 THEN 1 + (i / 40) % 20 END,
		       CASE WHEN k = 9 AND i % 3 = 0 THEN 1 + i % 200 END,
		       k = 0,
		       CASE WHEN k <> 0 THEN 1 + (i / 10) % 200 END,
		       CASE WHEN k = 0 AND i % 20 = 0 THEN 1 + (i / 20) % 50 END,
		       blob,
		       CASE WHEN e2e THEN '' ELSE printf('file %d report.pdf', i % 5000) END,
		       CASE WHEN e2e THEN '' ELSE printf('file %d report.pdf', i % 5000) END,
		       'application/pdf',
		       CASE i % 6 WHEN 0 THEN 'image' WHEN 1 THEN 'video' WHEN 2 THEN 'audio'
		                  WHEN 3 THEN 'document' WHEN 4 THEN 'archive' ELSE 'other' END,
		       (SELECT content_size FROM blobs WHERE id = blob),
		       CASE WHEN pw THEN '$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA' END,
		       CASE WHEN k <> 0 AND i % 3 <> 0 THEN created + 86400 * (1 + i % 30) END,
		       CASE WHEN k <> 0 AND i % 4 = 0 THEN 1 + i % 10 END,
		       CASE WHEN k <> 0 AND i % 4 = 1 THEN i % 13 ELSE 0 END,
		       CASE WHEN k <> 0 AND i % 4 = 1 AND i % 13 > 0 THEN created + 3600 END,
		       CASE WHEN e2e THEN x'00' END,
		       created, created,
		       CASE WHEN i % 1000 = 500 THEN created + 10 END
		  FROM r`, n+n/1000)
}

// listQuery is one statement of a file list and its arguments.
type listQuery = models.PlanQuery

// listSorts are the sort keys of the lists.
var listSorts = []string{
	models.FileSortUploaded, models.FileSortExpires, models.FileSortName, models.FileSortSize, models.FileSortDownloads,
}

// planCursor returns a cursor in the first part of the order sort.
func planCursor(sort string) *models.FileCursor {
	v := any(int64(1700003000))
	if sort == models.FileSortName {
		v = "file 2500 report.pdf"
	}
	return &models.FileCursor{Value: v, ID: 50000}
}

// listPage returns the page of 51 rows in the order of sort, after a cursor
// when after is set.
func listPage(sort string, desc, after bool) models.FilePage {
	page := models.FilePage{Sort: sort, Desc: desc, Limit: 51}
	if after {
		page.After = planCursor(sort)
	}
	return page
}

// fullScan matches a plan line that reads the files table, under its name or
// the alias f.
var fullScan = regexp.MustCompile(`^SCAN (files|f)( |$)`)

// checkPlan fails the test when the plan of q reads the files table without
// an index.
func checkPlan(t *testing.T, conn *sql.Conn, label string, q listQuery) {
	t.Helper()
	rows, err := conn.QueryContext(ctx, `EXPLAIN QUERY PLAN `+q.SQL, q.Args...)
	if err != nil {
		t.Fatalf("%s: EXPLAIN: %v", label, err)
	}
	defer rows.Close()
	var plan []string
	bad := false
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
		if fullScan.MatchString(detail) && !strings.Contains(detail, " USING ") {
			bad = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if bad {
		t.Errorf("%s reads files without an index:\n%s\n%s", label, q.SQL, strings.Join(plan, "\n"))
	}
}

// timeQuery returns the median time of 3 runs of the statements qs in
// order, reading every row, in milliseconds.
func timeQuery(t *testing.T, conn *sql.Conn, qs ...listQuery) string {
	t.Helper()
	var runs []time.Duration
	for range 3 {
		start := time.Now()
		for _, q := range qs {
			rows, err := conn.QueryContext(ctx, q.SQL, q.Args...)
			if err != nil {
				t.Fatalf("%s: %v", q.SQL, err)
			}
			for rows.Next() {
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
		}
		runs = append(runs, time.Since(start))
	}
	slices.Sort(runs)
	return fmt.Sprintf("%.1f", float64(runs[1].Microseconds())/1000)
}

// checkPlans runs checkPlan on each statement of qs.
func checkPlans(t *testing.T, conn *sql.Conn, label string, qs []listQuery) {
	t.Helper()
	if len(qs) == 0 {
		t.Errorf("%s has no statement", label)
	}
	for _, q := range qs {
		checkPlan(t, conn, label, q)
	}
}

// Conditions of the received-file lists, for user 1 in groups 1 to 3.
const (
	receivedFiles = `received = 1 AND deleted_at IS NULL`
	viewerGroups  = `(SELECT value FROM json_each(?))`
)

// listCond is a named condition of a list with its arguments.
type listCond struct {
	name, cond string
	args       []any
}

// planViewer is user 1, in groups 1 to 3.
func planViewer(unrestricted, sharedView, othersView bool) models.FileViewer {
	return models.FileViewer{UserID: 1, GroupIDs: []int64{1, 2, 3}, Unrestricted: unrestricted,
		SharedView: sharedView, OthersView: othersView}
}

// sentScope is a named view of the sent-file list.
type sentScope struct {
	name   string
	filter models.FileFilter
}

// sentScopes are the views of the sent-file list.
var sentScopes = []sentScope{
	{"mine", models.FileFilter{Viewer: planViewer(false, false, false), Scope: models.FileScopeMine}},
	{"group, one group", models.FileFilter{Viewer: models.FileViewer{UserID: 1, GroupIDs: []int64{2}},
		Scope: models.FileScopeGroup}},
	{"group, several groups", models.FileFilter{Viewer: planViewer(false, false, false), Scope: models.FileScopeGroup}},
	{"shared", models.FileFilter{Viewer: planViewer(false, true, false), Scope: models.FileScopeShared}},
	{"others", models.FileFilter{Viewer: planViewer(false, false, true), Scope: models.FileScopeOthers}},
	{"all, admin", models.FileFilter{Viewer: planViewer(true, true, true), Scope: models.FileScopeAll}},
	{"all, user", models.FileFilter{Viewer: planViewer(false, false, false), Scope: models.FileScopeAll}},
	{"all, shared.view", models.FileFilter{Viewer: planViewer(false, true, false), Scope: models.FileScopeAll}},
	{"all, others.view", models.FileFilter{Viewer: planViewer(false, false, true), Scope: models.FileScopeAll}},
}

// planNow is the time of the conditions that depend on it.
const planNow = 1700003000

func ptrBool(b bool) *bool { return &b }

// listFilter is a named condition of the list vocabulary except the
// keyword, applied to a filter.
type listFilter struct {
	name  string
	apply func(*models.FileFilter)
}

// listFilters are the conditions of the list vocabulary except the keyword.
var listFilters = []listFilter{
	{"has_expiry=true", func(f *models.FileFilter) { f.HasExpiry = ptrBool(true) }},
	{"has_expiry=false", func(f *models.FileFilter) { f.HasExpiry = ptrBool(false) }},
	{"expires_within_days=7", func(f *models.FileFilter) { f.ExpiresWithinDays = 7 }},
	{"has_password=true", func(f *models.FileFilter) { f.HasPassword = ptrBool(true) }},
	{"has_password=false", func(f *models.FileFilter) { f.HasPassword = ptrBool(false) }},
	{"has_download_limit=true", func(f *models.FileFilter) { f.HasDownloadLimit = ptrBool(true) }},
	{"has_download_limit=false", func(f *models.FileFilter) { f.HasDownloadLimit = ptrBool(false) }},
	{"remaining_lte=3", func(f *models.FileFilter) { f.RemainingLTE = 3 }},
	{"downloaded=true", func(f *models.FileFilter) { f.Downloaded = ptrBool(true) }},
	{"downloaded=false", func(f *models.FileFilter) { f.Downloaded = ptrBool(false) }},
	{"has_hotlink=true", func(f *models.FileFilter) { f.HasHotlink = ptrBool(true) }},
	{"has_hotlink=false", func(f *models.FileFilter) { f.HasHotlink = ptrBool(false) }},
	{"encryption=none", func(f *models.FileFilter) { f.Encryption = []string{models.EncryptionNone} }},
	{"encryption=server,e2e", func(f *models.FileFilter) {
		f.Encryption = []string{models.EncryptionServer, models.EncryptionE2E}
	}},
	{"owner_user_id", func(f *models.FileFilter) { f.OwnerUserID = 7 }},
	{"owner_group_id", func(f *models.FileFilter) { f.OwnerGroupID = 9 }},
	{"uploaded_by_user_id", func(f *models.FileFilter) { f.UploadedByUserID = 7 }},
	{"type=image,video", func(f *models.FileFilter) { f.Types = []string{"image", "video"} }},
	{"size_min,size_max", func(f *models.FileFilter) { f.SizeMin, f.SizeMax = ptr(int64(1000000)), ptr(int64(50000000)) }},
	{"uploaded_from,uploaded_to", func(f *models.FileFilter) {
		f.UploadedFrom, f.UploadedTo = ptr(int64(1700600000)), ptr(int64(1700686400))
	}},
	{"inactive=true", func(f *models.FileFilter) { f.Inactive = ptrBool(true) }},
	{"inactive=false", func(f *models.FileFilter) { f.Inactive = ptrBool(false) }},
}

// withFilter returns f with the condition of filter.
func withFilter(f models.FileFilter, filter listFilter) models.FileFilter {
	f.Now = planNow
	filter.apply(&f)
	return f
}

// receivedScopes are the views of the received-file list for user 1.
var receivedScopes = []listCond{
	{"all, admin", ``, nil},
	{"all, user", ` AND (file_request_id IN (SELECT id FROM file_requests WHERE deleted_at IS NULL
	                         AND (owner_user_id = ? OR owner_group_id IN ` + viewerGroups + `))
	                     OR file_request_id IN (SELECT file_request_id FROM file_request_members WHERE user_id = ?)
	                     OR file_request_id IN (SELECT file_request_id FROM file_request_member_groups
	                                             WHERE group_id IN ` + viewerGroups + `)
	                     OR (file_request_id IS NULL AND (owner_user_id = ? OR owner_group_id IN ` + viewerGroups + `)))`,
		[]any{1, "[1,2,3]", 1, "[1,2,3]", 1, "[1,2,3]"}},
	{"file_request_id", ` AND file_request_id = ?`, []any{3}},
	{"unlinked", ` AND file_request_id IS NULL`, nil},
}

// receivedByGroup returns the query of the received files whose owner group
// is 5, in the order of sort: the files of the links the group owns and the
// unlinked files the group owns.
func receivedByGroup(column string) listQuery {
	return listQuery{
		`SELECT id FROM (
		     SELECT * FROM (SELECT id, ` + column + ` AS v FROM files
		                     WHERE ` + receivedFiles + `
		                       AND file_request_id IN (SELECT id FROM file_requests WHERE owner_group_id = ?))
		     UNION ALL
		     SELECT * FROM (SELECT id, ` + column + ` AS v FROM files
		                     WHERE ` + receivedFiles + ` AND file_request_id IS NULL AND owner_group_id = ?))
		  ORDER BY v DESC, id DESC LIMIT 51`,
		[]any{5, 5},
	}
}

// TestFileListPlans checks, on 100,000 live files, that no query of the sent
// and received file lists reads the files table without an index, with and
// without the statistics of ANALYZE. With -v it logs the time of the first
// page of each scope and sort, of keyword searches and of the total.
func TestFileListPlans(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 100,000 files")
	}
	db := openDB(t)
	seedFiles(t, db, 100000)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	for _, analyzed := range []bool{false, true} {
		if analyzed {
			if _, err := conn.ExecContext(ctx, `ANALYZE`); err != nil {
				t.Fatal(err)
			}
		}
		label := func(parts ...string) string {
			if analyzed {
				parts = append(parts, "after ANALYZE")
			}
			return strings.Join(parts, ", ")
		}
		var times []string
		for _, scope := range sentScopes {
			scope.filter.Now = planNow
			row := []string{scope.name}
			for _, sort := range listSorts {
				for _, desc := range []bool{false, true} {
					for _, after := range []bool{false, true} {
						checkPlans(t, conn, label("sent", scope.name, sort, fmt.Sprint("desc ", desc),
							fmt.Sprint("cursor ", after)), models.FileListQueries(scope.filter, listPage(sort, desc, after)))
					}
					if sort == models.FileSortExpires || sort == models.FileSortName {
						page := listPage(sort, desc, false)
						page.After = &models.FileCursor{Part: 1, ID: 50000}
						checkPlans(t, conn, label("sent", scope.name, sort, fmt.Sprint("desc ", desc), "cursor in the last part"),
							models.FileListQueries(scope.filter, page))
					}
					if testing.Verbose() {
						row = append(row, timeQuery(t, conn, models.FileListQueries(scope.filter, listPage(sort, desc, false))...))
					}
				}
			}
			times = append(times, strings.Join(row, " | "))
			for _, filter := range listFilters {
				checkPlans(t, conn, label("sent", scope.name, filter.name),
					models.FileListQueries(withFilter(scope.filter, filter), listPage(models.FileSortUploaded, true, false)))
			}
		}
		admin := sentScopes[5].filter
		for _, filter := range listFilters {
			for _, sort := range listSorts {
				for _, desc := range []bool{false, true} {
					checkPlans(t, conn, label("sent, all, admin", filter.name, sort, fmt.Sprint("desc ", desc)),
						models.FileListQueries(withFilter(admin, filter), listPage(sort, desc, false)))
				}
			}
		}
		for _, scope := range receivedScopes {
			for _, sort := range []string{models.FileSortUploaded, models.FileSortName, models.FileSortSize} {
				for _, desc := range []bool{false, true} {
					checkPlans(t, conn, label("received", scope.name, sort, fmt.Sprint("desc ", desc)),
						models.PageQueries(receivedFiles+scope.cond, scope.args, listPage(sort, desc, false)))
				}
			}
		}
		for _, column := range []string{"created_at", "size_bytes"} {
			checkPlan(t, conn, label("received", "owner_group_id", column), receivedByGroup(column))
		}
		checkPlan(t, conn, label("e2e-index"), listQuery{
			SQL: `SELECT id FROM files WHERE received = 0 AND deleted_at IS NULL AND owner_user_id = ? AND e2e_meta IS NOT NULL
			  ORDER BY created_at DESC, id DESC LIMIT 5000`, Args: []any{1}})

		if testing.Verbose() {
			t.Logf("first page in ms (%s): asc | desc of uploaded, expires, name, size, downloads", label("sent"))
			for _, row := range times {
				t.Logf("  %s", row)
			}
			for _, words := range [][]string{{"report"}, {"file 42", "report"}, {"zzz"}} {
				f := admin
				f.Words = words
				t.Logf("  keyword %q: %s ms", words,
					timeQuery(t, conn, models.FileListQueries(f, listPage(models.FileSortUploaded, true, false))...))
			}
			t.Logf("  total, all, admin: %s ms",
				timeQuery(t, conn, models.FileCountQuery(admin)))
		}
	}
}
