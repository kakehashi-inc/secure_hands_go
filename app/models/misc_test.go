package models_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"

	"secure_hands/app/models"
)

func TestSettings(t *testing.T) {
	db := openDB(t)
	if _, found, err := models.GetSetting(ctx, db, "site.name"); err != nil || found {
		t.Errorf("missing setting = %v, %v", found, err)
	}
	if err := models.SetSetting(ctx, db, "site.name", "Files"); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSetting(ctx, db, "site.name", "Shared files"); err != nil {
		t.Fatal(err)
	}
	if v, found, err := models.GetSetting(ctx, db, "site.name"); err != nil || !found || v != "Shared files" {
		t.Errorf("GetSetting = %q, %v, %v", v, found, err)
	}
	for _, key := range []string{"ab", "site", "Site.name", "site.name.x", ".name", "site.", "site-name.x",
		"site." + strings.Repeat("a", 60)} {
		expectCheck(t, models.SetSetting(ctx, db, key, "x"))
	}
	expectCheck(t, models.SetSetting(ctx, db, "site.name", strings.Repeat("a", 65537)))
	if list, err := models.ListSettings(ctx, db); err != nil || len(list) != 1 {
		t.Errorf("ListSettings = %+v, %v", list, err)
	}
	if err := models.DeleteSetting(ctx, db, "site.name"); err != nil {
		t.Fatal(err)
	}
}

func TestSystemState(t *testing.T) {
	db := openDB(t)
	s, err := models.GetSystemState(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if s.SettingsRevision != 0 || s.KeyringID != nil || s.SetupCompletedAt != nil {
		t.Errorf("initial state = %+v", s)
	}
	for want := int64(1); want <= 2; want++ {
		if got, ok, err := models.AdvanceSettingsRevision(ctx, db, want-1); err != nil || !ok || got != want {
			t.Errorf("AdvanceSettingsRevision(%d) = %d, %v, %v, want %d", want-1, got, ok, err, want)
		}
	}
	if got, ok, err := models.AdvanceSettingsRevision(ctx, db, 1); err != nil || ok || got != 0 {
		t.Errorf("AdvanceSettingsRevision from a stale revision = %d, %v, %v", got, ok, err)
	}
	if got, err := models.GetSettingsRevision(ctx, db); err != nil || got != 2 {
		t.Errorf("GetSettingsRevision = %d, %v", got, err)
	}
	// Setup needs a keyring.
	expectCheck(t, models.SetSetupCompleted(ctx, db, 5))
	expectCheck(t, models.SetKeyring(ctx, db, "ABC", []byte{1}))
	if err := models.SetKeyring(ctx, db, hex32(7), []byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSetupCompleted(ctx, db, 5); err != nil {
		t.Fatal(err)
	}
	s, err = models.GetSystemState(ctx, db)
	if err != nil || *s.KeyringID != hex32(7) || *s.SetupCompletedAt != 5 {
		t.Errorf("state = %+v, %v", s, err)
	}
	_, err = db.ExecContext(ctx, `DELETE FROM system_state`)
	expectReason(t, err, models.ReasonSystemStateUndeletable)
	_, err = db.ExecContext(ctx, `INSERT INTO system_state (id) VALUES (2)`)
	expectCheck(t, err)
}

func TestSiteLogo(t *testing.T) {
	db := openDB(t)
	if _, err := models.GetSiteLogo(ctx, db); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("no logo = %v", err)
	}
	logo := models.SiteLogo{ContentType: "image/png", Data: []byte{1, 2}, SHA256: hex64(1), Width: 10, Height: 20, UpdatedAt: 1}
	if err := models.PutSiteLogo(ctx, db, logo); err != nil {
		t.Fatal(err)
	}
	logo.ContentType, logo.Width = "image/webp", 30
	if err := models.PutSiteLogo(ctx, db, logo); err != nil {
		t.Fatal(err)
	}
	if got, err := models.GetSiteLogo(ctx, db); err != nil || got.ContentType != "image/webp" || got.Width != 30 {
		t.Errorf("GetSiteLogo = %+v, %v", got, err)
	}
	bad := logo
	bad.ContentType = "image/svg+xml"
	expectCheck(t, models.PutSiteLogo(ctx, db, bad))
	bad = logo
	bad.Data = make([]byte, 524289)
	expectCheck(t, models.PutSiteLogo(ctx, db, bad))
	bad = logo
	bad.Width = 4097
	expectCheck(t, models.PutSiteLogo(ctx, db, bad))
	if err := models.DeleteSiteLogo(ctx, db); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyLinks(t *testing.T) {
	db := openDB(t)
	owner := newUser(t, db, "owner@example.test", models.RoleUser)
	file := newFile(t, db, 1, newBlob(t, db, 1, 10), 10, owner)
	link := models.LegacyLink{Kind: models.LegacyLinkDownload, LegacyID: "Ab_9.~-x", FileID: &file, ImportedAt: 1}
	if err := models.InsertLegacyLink(ctx, db, link); err != nil {
		t.Fatal(err)
	}
	// The ID is case-sensitive.
	lower := link
	lower.LegacyID = "ab_9.~-x"
	if err := models.InsertLegacyLink(ctx, db, lower); err != nil {
		t.Errorf("an ID differing only in case = %v", err)
	}
	if _, err := models.GetLegacyLink(ctx, db, models.LegacyLinkDownload, "AB_9.~-X"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("lookup with other case = %v", err)
	}
	for _, id := range []string{"", ".", "..", "a/b", "a b", "a%2e", strings.Repeat("a", 129)} {
		bad := link
		bad.LegacyID = id
		if err := models.InsertLegacyLink(ctx, db, bad); !models.IsCheckViolation(err) {
			t.Errorf("legacy ID %q = %v, want a CHECK constraint failure", id, err)
		}
	}
	// ValidLegacyID accepts exactly the IDs that the CHECK constraint
	// accepts.
	for i, id := range []string{"a", strings.Repeat("Z", 128), strings.Repeat("b", 129), ".", "..", "...", ".a",
		"a..b", "~-_.", "a/b", "a\\b", "a%41", "\u00e9t\u00e9", "a\x00", " a", "A+B", ""} {
		row := models.LegacyLink{Kind: models.LegacyLinkHotlink, LegacyID: id, FileID: &file, ImportedAt: int64(i)}
		err := models.InsertLegacyLink(ctx, db, row)
		if valid := models.ValidLegacyID(id); valid != (err == nil) || !valid && !models.IsCheckViolation(err) {
			t.Errorf("legacy ID %q: ValidLegacyID %v, insert %v", id, valid, err)
		}
	}
	links, err := models.ListLegacyLinks(ctx, db, models.LegacyLinkDownload)
	if err != nil || len(links) != 2 || links[0].LegacyID != "Ab_9.~-x" || links[1].LegacyID != "ab_9.~-x" ||
		links[0].Kind != models.LegacyLinkDownload || *links[0].FileID != file || links[0].ImportedAt != 1 {
		t.Errorf("download links = %+v, %v", links, err)
	}
	all, err := models.ListLegacyLinks(ctx, db, "")
	if err != nil || len(all) != 2+6 || all[0].Kind != models.LegacyLinkDownload || all[2].Kind != models.LegacyLinkHotlink {
		t.Errorf("all links = %+v, %v", all, err)
	}
	if err := models.ClearLegacyLinks(ctx, db, file, models.LegacyLinkHotlink); err != nil {
		t.Fatal(err)
	}
	counts, err := models.CountLegacyLinks(ctx, db)
	if err != nil || counts[models.LegacyLinkDownload] != (models.LegacyLinkCount{Total: 2}) ||
		counts[models.LegacyLinkHotlink] != (models.LegacyLinkCount{Total: 6, Detached: 6}) {
		t.Errorf("counts = %+v, %v", counts, err)
	}

	// Removing the file keeps the link, which then points nowhere.
	if err := models.DeleteFile(ctx, db, file); err != nil {
		t.Fatal(err)
	}
	got, err := models.GetLegacyLink(ctx, db, models.LegacyLinkDownload, "Ab_9.~-x")
	if err != nil || got.FileID != nil {
		t.Errorf("link after removing the file = %+v, %v", got, err)
	}
}

func TestSavedFilters(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	f := models.SavedFilter{UserID: u, Name: "Images", Query: "type=image&q=a%20b", CreatedAt: 1, UpdatedAt: 1}
	if err := models.InsertSavedFilter(ctx, db, &f); err != nil {
		t.Fatal(err)
	}
	dup := f
	if err := models.InsertSavedFilter(ctx, db, &dup); !models.IsUniqueViolation(err) {
		t.Errorf("a second filter with the same name = %v", err)
	}
	for name, bad := range map[string]models.SavedFilter{
		"non-ASCII query":  {UserID: u, Name: "A", Query: "q=\u3042", CreatedAt: 1, UpdatedAt: 1},
		"control in query": {UserID: u, Name: "B", Query: "q=\t", CreatedAt: 1, UpdatedAt: 1},
		"empty name":       {UserID: u, Name: "", Query: "", CreatedAt: 1, UpdatedAt: 1},
	} {
		if err := models.InsertSavedFilter(ctx, db, &bad); !models.IsCheckViolation(err) {
			t.Errorf("%s: InsertSavedFilter = %v, want a CHECK constraint failure", name, err)
		}
	}
	if list, err := models.ListSavedFilters(ctx, db, u); err != nil || len(list) != 1 || list[0].VocabVersion != 1 {
		t.Errorf("ListSavedFilters = %+v, %v", list, err)
	}
	if err := models.DeleteUserSavedFilters(ctx, db, u); err != nil {
		t.Fatal(err)
	}
	if err := models.DeleteSavedFilter(ctx, db, f.ID); err != nil {
		t.Fatal(err)
	}
}

func TestAuditAndAccessLogs(t *testing.T) {
	db := openDB(t)
	ok := models.AuditLog{OccurredAt: 1, ActorType: models.ActorUser, ActorUserID: ptr(int64(5)),
		ActorName: ptr("a@example.test"), Action: "file.delete", TargetType: ptr("file"), TargetID: ptr(int64(9)),
		Result: models.ResultSuccess, IP: ptr("192.0.2.1"), UserAgent: ptr("agent")}
	if err := models.InsertAuditLog(ctx, db, &ok); err != nil {
		t.Fatal(err)
	}
	if list, err := models.ListAuditLogs(ctx, db, 10); err != nil || len(list) != 1 || list[0].Details != "{}" {
		t.Errorf("ListAuditLogs = %+v, %v", list, err)
	}
	bad := map[string]func(l *models.AuditLog){
		"target id without type":    func(l *models.AuditLog) { l.TargetType = nil },
		"user agent without ip":     func(l *models.AuditLog) { l.IP = nil },
		"actor id without name":     func(l *models.AuditLog) { l.ActorName = nil },
		"anonymous with user":       func(l *models.AuditLog) { l.ActorType = models.ActorAnonymous },
		"key id without prefix":     func(l *models.AuditLog) { l.APIKeyID = ptr(int64(1)) },
		"invalid key prefix":        func(l *models.AuditLog) { l.APIKeyID, l.APIKeyPrefix = ptr(int64(1)), ptr("abcdefghijkl") },
		"action with upper case":    func(l *models.AuditLog) { l.Action = "File.delete" },
		"unknown target type":       func(l *models.AuditLog) { l.TargetType = ptr("folder") },
		"details over 8192 bytes":   func(l *models.AuditLog) { l.Details = `{"a":"` + strings.Repeat("a", 8190) + `"}` },
		"unknown result":            func(l *models.AuditLog) { l.Result = "partial" },
		"user agent over 256 chars": func(l *models.AuditLog) { l.UserAgent = ptr(strings.Repeat("a", 257)) },
	}
	for name, mutate := range bad {
		l := ok
		mutate(&l)
		if err := models.InsertAuditLog(ctx, db, &l); !models.IsCheckViolation(err) {
			t.Errorf("%s: InsertAuditLog = %v, want a CHECK constraint failure", name, err)
		}
	}

	access := models.AccessLog{OccurredAt: 1, Event: models.EventFileDownload, FileID: ptr(int64(3)),
		FileName: ptr("report.pdf"), IP: ptr("2001:db8::1")}
	if err := models.InsertAccessLog(ctx, db, &access); err != nil {
		t.Fatal(err)
	}
	if list, err := models.ListAccessLogs(ctx, db, 10); err != nil || len(list) != 1 || *list[0].FileName != "report.pdf" {
		t.Errorf("ListAccessLogs = %+v, %v", list, err)
	}
	for name, mutate := range map[string]func(l *models.AccessLog){
		"event with space":          func(l *models.AccessLog) { l.Event = "file download" },
		"file name over 255 bytes":  func(l *models.AccessLog) { l.FileName = ptr(strings.Repeat("\u3042", 86)) },
		"title over 200 characters": func(l *models.AccessLog) { l.RequestTitle = ptr(strings.Repeat("a", 201)) },
		"user agent without ip":     func(l *models.AccessLog) { l.IP, l.UserAgent = nil, ptr("agent") },
	} {
		l := access
		mutate(&l)
		if err := models.InsertAccessLog(ctx, db, &l); !models.IsCheckViolation(err) {
			t.Errorf("%s: InsertAccessLog = %v, want a CHECK constraint failure", name, err)
		}
	}
}

func TestLogRetention(t *testing.T) {
	db := openDB(t)
	for name, fn := range map[string]func(context.Context, models.Querier) (*int64, error){
		"OldestAccessLogAt": models.OldestAccessLogAt, "OldestAccessLogIPAt": models.OldestAccessLogIPAt,
		"OldestAuditLogAt": models.OldestAuditLogAt, "OldestAuditLogIPAt": models.OldestAuditLogIPAt,
	} {
		if at, err := fn(ctx, db); err != nil || at != nil {
			t.Errorf("%s of an empty table = %v, %v", name, at, err)
		}
	}
	for i := int64(1); i <= 5; i++ {
		access := models.AccessLog{OccurredAt: 100 * i, Event: models.EventFileDownload, IP: ptr("192.0.2.1"), UserAgent: ptr("agent")}
		audit := models.AuditLog{OccurredAt: 100 * i, ActorType: models.ActorSystem, Action: "file.purge",
			Result: models.ResultSuccess, IP: ptr("192.0.2.1"), UserAgent: ptr("agent")}
		if err := models.InsertAccessLog(ctx, db, &access); err != nil {
			t.Fatal(err)
		}
		if err := models.InsertAuditLog(ctx, db, &audit); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []struct {
		name   string
		oldest func(context.Context, models.Querier) (*int64, error)
		oldIP  func(context.Context, models.Querier) (*int64, error)
		clear  func(context.Context, models.Querier, int64, int) (int64, error)
		delete func(context.Context, models.Querier, int64, int) (int64, error)
	}{
		{"access_logs", models.OldestAccessLogAt, models.OldestAccessLogIPAt, models.ClearAccessLogIPs, models.DeleteAccessLogs},
		{"audit_logs", models.OldestAuditLogAt, models.OldestAuditLogIPAt, models.ClearAuditLogIPs, models.DeleteAuditLogs},
	} {
		// The cutoff includes its own second; the limit takes the oldest rows.
		if n, err := table.clear(ctx, db, 300, 2); err != nil || n != 2 {
			t.Errorf("%s: clear = %d, %v", table.name, n, err)
		}
		if at, err := table.oldIP(ctx, db); err != nil || at == nil || *at != 300 {
			t.Errorf("%s: oldest with an IP = %v, %v", table.name, at, err)
		}
		if n := count(t, db, `SELECT count(*) FROM `+table.name+` WHERE ip IS NULL AND user_agent IS NULL`); n != 2 {
			t.Errorf("%s: %d rows without IP", table.name, n)
		}
		if n, err := table.delete(ctx, db, 400, 1000); err != nil || n != 4 {
			t.Errorf("%s: delete = %d, %v", table.name, n, err)
		}
		if at, err := table.oldest(ctx, db); err != nil || at == nil || *at != 500 {
			t.Errorf("%s: oldest = %v, %v", table.name, at, err)
		}
		// The earliest rows are read from the occurred_at indexes, not sorted.
		for _, where := range []string{"", " WHERE ip IS NOT NULL"} {
			rows, err := db.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT occurred_at FROM `+table.name+where+` ORDER BY occurred_at LIMIT 1`)
			if err != nil {
				t.Fatal(err)
			}
			var plan []string
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			rows.Close()
			if p := strings.Join(plan, "; "); !strings.Contains(p, "INDEX idx_"+table.name+"_") || strings.Contains(p, "TEMP B-TREE") {
				t.Errorf("%s%s: plan %q", table.name, where, p)
			}
		}
	}
}

func TestUsageStats(t *testing.T) {
	db := openDB(t)
	for _, s := range []models.UsageStat{
		{BucketStart: 900, Downloads: 1, BytesSent: 10},
		{BucketStart: 900, Downloads: 2, BytesSent: 5, Uploads: 1, BytesReceived: 7, RequestUploads: 1},
		{BucketStart: 1800, Uploads: 1},
	} {
		if err := models.AddUsageStat(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	list, err := models.ListUsageStats(ctx, db, 0, 1800)
	if err != nil {
		t.Fatal(err)
	}
	want := models.UsageStat{BucketStart: 900, Downloads: 3, BytesSent: 15, Uploads: 1, BytesReceived: 7, RequestUploads: 1}
	if len(list) != 1 || list[0] != want {
		t.Errorf("ListUsageStats = %+v, want [%+v]", list, want)
	}
	expectCheck(t, models.AddUsageStat(ctx, db, models.UsageStat{BucketStart: 901}))
	expectCheck(t, models.AddUsageStat(ctx, db, models.UsageStat{BucketStart: -900}))
	expectCheck(t, models.AddUsageStat(ctx, db, models.UsageStat{BucketStart: 2700, Downloads: -1}))
}

func TestEveryTableHasModelFile(t *testing.T) {
	db := openDB(t)
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table'
	                                   AND name NOT IN ('goose_db_version', 'sqlite_sequence')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	uncountable := map[string]bool{"system_state": true, "site_logo": true, "storage_garbage": true}
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		file := table
		if !uncountable[table] {
			file = strings.TrimSuffix(table, "s")
		}
		if _, err := os.Stat(file + ".go"); err != nil {
			t.Errorf("table %s has no model file: %v", table, err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
