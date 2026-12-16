package cli

import (
	"encoding/json/jsontext"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

func TestParsePeriodTime(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		in                string
		minuteEnd, dayEnd time.Duration
		want              string
	}{
		{"2026-12-01T10:00:00Z", minuteLast, dayLast, "2026-12-01T10:00:00Z"},
		{"2026-12-01T10:00:00+09:00", 0, 0, "2026-12-01T01:00:00Z"},
		{"2026-12-01", 0, 0, "2026-11-30T15:00:00Z"},
		{"2026-12-01", 0, dayLast, "2026-12-01T14:59:59Z"},
		{"2026-12-01T10:30", 0, 0, "2026-12-01T01:30:00Z"},
		{"2026-12-01T10:30", minuteLast, dayLast, "2026-12-01T01:30:59Z"},
		{"2026-12-01", time.Minute, 24 * time.Hour, "2026-12-01T15:00:00Z"},
	} {
		got, err := parsePeriodTime("--to", tc.in, tokyo, tc.minuteEnd, tc.dayEnd)
		if err != nil || got.UTC().Format(time.RFC3339) != tc.want {
			t.Errorf("parsePeriodTime(%q) = %v, %v; want %s", tc.in, got.UTC(), err, tc.want)
		}
	}
	for _, in := range []string{"yesterday", "2026-12-01T10:00:00", "2026/12/01", ""} {
		if _, err := parsePeriodTime("--from", in, tokyo, 0, 0); modules.ExitCodeOf(err) != modules.ExitArgument ||
			!strings.Contains(err.Error(), "--from") {
			t.Errorf("parsePeriodTime(%q) = %v", in, err)
		}
	}
}

func TestLogQuery(t *testing.T) {
	asked := 0
	loc := func() (*time.Location, error) { asked++; return time.UTC, nil }
	str := func(s string) *string { return &s }
	id := func(n int64) *int64 { return &n }

	q, err := logQuery(services.LogKindAudit, &LogFilterFlags{Event: []string{"user.create,user.delete", "login"}, IP: str("192.0.2.0/24")},
		&AuditFilterFlags{Result: str("failure"), Actor: str("admin@example.test"), TargetType: str("user"), TargetID: id(4)}, loc)
	if err != nil || asked != 0 || strings.Join(q.Events, " ") != "user.create user.delete login" || q.IP != "192.0.2.0/24" ||
		q.Result != "failure" || q.ActorEmail != "admin@example.test" || q.ActorUserID != 0 || q.TargetType != "user" || q.TargetID != 4 {
		t.Errorf("audit query = %+v, %v (time zone asked %d times)", q, err, asked)
	}
	q, err = logQuery(services.LogKindAudit, &LogFilterFlags{From: str("2026-12-01"), To: str("2026-12-02")}, &AuditFilterFlags{Actor: str("7")}, loc)
	if err != nil || asked != 1 || q.ActorUserID != 7 || q.From.Format(time.RFC3339) != "2026-12-01T00:00:00Z" ||
		q.To.Format(time.RFC3339) != "2026-12-02T23:59:59Z" {
		t.Errorf("period query = %+v, %v", q, err)
	}
	q, err = logQuery(services.LogKindAccess, &LogFilterFlags{File: id(3), Request: id(5)}, &AuditFilterFlags{}, loc)
	if err != nil || q.FileID != 3 || q.FileRequestID != 5 {
		t.Errorf("access query = %+v, %v", q, err)
	}
	for name, run := range map[string]func() error{
		"audit condition on the access log": func() error {
			_, err := logQuery(services.LogKindAccess, &LogFilterFlags{}, &AuditFilterFlags{Result: str("success")}, loc)
			return err
		},
		"file 0": func() error {
			_, err := logQuery(services.LogKindAccess, &LogFilterFlags{File: id(0)}, nil, loc)
			return err
		},
		"bad date": func() error {
			_, err := logQuery(services.LogKindAudit, &LogFilterFlags{To: str("soon")}, nil, loc)
			return err
		},
		"privacy request without a person": func() error {
			_, err := (&PrivacyFlags{From: "2026-12-01", To: "2026-12-02"}).query(t.Context(), nil)
			return err
		},
	} {
		if err := run(); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestAuditRow(t *testing.T) {
	str := func(s string) *string { return &s }
	id := func(n int64) *int64 { return &n }
	at := i18n.NewUTCTime(time.Date(2026, 12, 1, 3, 4, 5, 0, time.UTC))
	for _, tc := range []struct {
		name string
		e    services.AuditLogEntry
		want string
	}{
		{"user", services.AuditLogEntry{OccurredAt: at, ActorType: models.ActorUser, ActorUserID: id(2), ActorName: str("admin@example.test"),
			Action: "user.create", TargetType: str("user"), TargetID: id(9), Result: models.ResultSuccess, IP: str("192.0.2.1"),
			Details: jsontext.Value(`{ "role": "user" }`)},
			"2026-12-01 03:04:05 +00:00|user.create|admin@example.test|192.0.2.1|user 9|{\"role\":\"user\"}"},
		{"deleted user and failure", services.AuditLogEntry{OccurredAt: at, ActorType: models.ActorUser, ActorUserID: id(3), ActorName: str("deleted-3"),
			ActorDeleted: true, Action: "auth.login", Result: models.ResultFailure, Details: jsontext.Value(`{}`)},
			"2026-12-01 03:04:05 +00:00|auth.login (failure)|(deleted) deleted-3|-|-|-"},
		{"local CLI", services.AuditLogEntry{OccurredAt: at, ActorType: models.ActorCLILocal, Action: "settings.update",
			TargetType: str("settings"), Result: models.ResultSuccess, Details: jsontext.Value(`{"os_user":"ops","keys":["site.name"]}`)},
			"2026-12-01 03:04:05 +00:00|settings.update|cli_local (ops)|-|settings|{\"os_user\":\"ops\",\"keys\":[\"site.name\"]}"},
		{"system", services.AuditLogEntry{OccurredAt: at, ActorType: models.ActorSystem, Action: "file.expire", Result: models.ResultSuccess},
			"2026-12-01 03:04:05 +00:00|file.expire|system|-|-|-"},
	} {
		if got := strings.Join(auditRow(tc.e, time.UTC), "|"); got != tc.want {
			t.Errorf("%s: auditRow =\n%s\nwant\n%s", tc.name, got, tc.want)
		}
	}
	if got := shorten(strings.Repeat("\u00e9", logCellLength+1), logCellLength); got != strings.Repeat("\u00e9", logCellLength)+"\u2026" {
		t.Errorf("shorten = %q", got)
	}
}

func TestAccessRow(t *testing.T) {
	str := func(s string) *string { return &s }
	id := func(n int64) *int64 { return &n }
	at := i18n.NewUTCTime(time.Date(2026, 12, 1, 3, 4, 5, 0, time.UTC))
	e := services.AccessLogEntry{OccurredAt: at, Event: "download", FileID: id(4), FileName: str("report.pdf"), IP: str("192.0.2.0/24"),
		UserAgent: str(strings.Repeat("a", logCellLength+5))}
	want := "2026-12-01 03:04:05 +00:00|download|4 (report.pdf)|-|192.0.2.0/24|" + strings.Repeat("a", logCellLength) + "\u2026"
	if got := strings.Join(accessRow(e, time.UTC), "|"); got != want {
		t.Errorf("accessRow = %s", got)
	}
}
