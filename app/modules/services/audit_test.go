package services

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/settings"
)

func TestAuditActors(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	key := f.apiKey(t, f.admin)
	e := AuditEvent{Action: ActionUserUpdate, TargetType: TargetUser, TargetID: f.admin.ID}
	for _, actor := range []*Actor{
		nil,
		LocalActor(),
		{IP: testIP, UserAgent: "ua"},
		key,
		{User: f.admin, IP: testIP, UserAgent: strings.Repeat("u", 300)},
	} {
		if err := f.audit.Record(ctx, f.db, actor, e); err != nil {
			t.Fatalf("Record = %v", err)
		}
	}
	type row struct {
		actorType, ip, ua string
		user, apiKey      bool
	}
	var got []row
	for _, r := range f.auditRows(t) {
		g := row{actorType: r.ActorType, user: r.ActorUserID != nil, apiKey: r.APIKeyID != nil}
		if r.IP != nil {
			g.ip = *r.IP
		}
		if r.UserAgent != nil {
			g.ua = *r.UserAgent
		}
		if r.ActorUserID != nil && (*r.ActorUserID != f.admin.ID || *r.ActorName != f.admin.Email) {
			t.Errorf("actor of %+v", r)
		}
		got = append(got, g)
	}
	want := []row{
		{actorType: models.ActorSystem},
		{actorType: models.ActorCLILocal},
		{actorType: models.ActorAnonymous, ip: "192.0.2.10", ua: "ua"},
		{actorType: models.ActorAPIKey, ip: "192.0.2.10", ua: "test agent", user: true, apiKey: true},
		{actorType: models.ActorUser, ip: "192.0.2.10", ua: strings.Repeat("u", auditUserAgentRunes), user: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %+v", got)
	}

	// The IP and the User-Agent follow logs.ip_mode.
	f.clearAudit(t)
	for _, mode := range []string{settings.IPModeTruncated, settings.IPModeNone} {
		f.setSetting(t, settings.LogsIPMode, mode)
		if err := f.audit.Record(ctx, f.db, &Actor{User: f.admin, IP: testIP, UserAgent: "ua"}, e); err != nil {
			t.Fatal(err)
		}
	}
	rows := f.auditRows(t)
	if *rows[0].IP != "192.0.2.0/24" || rows[0].UserAgent == nil || rows[1].IP != nil || rows[1].UserAgent != nil {
		t.Errorf("ip modes = %+v", rows)
	}

	if err := f.audit.Record(ctx, f.db, nil, AuditEvent{Action: ActionUserUpdate, Details: map[string]any{"x": strings.Repeat("a", MaxAuditDetailsBytes)}}); err == nil {
		t.Error("oversized details were recorded")
	}
}

func TestAuditFile(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	f.clock.t = time.Unix(1_700_000_000, 0)
	actor := &Actor{User: f.admin, IP: testIP, UserAgent: "ua"}
	if err := f.audit.Record(ctx, f.db, actor, AuditEvent{
		Action: ActionUserRoleChange, TargetType: TargetUser, TargetID: 7, Details: map[string]any{"before": "user", "after": "admin"},
	}, AuditEvent{Action: ActionLoginFailed, Failure: true}); err != nil {
		t.Fatal(err)
	}
	// A transaction that fails writes no line.
	failed := errors.New("failed")
	err := f.audit.inTx(ctx, f.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionUserDelete}); err != nil {
			return err
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("inTx = %v", err)
	}

	lines := f.auditFile(t)
	rows := f.auditRows(t)
	if len(lines) != 2 || len(rows) != 2 {
		t.Fatalf("%d lines, %d rows", len(lines), len(rows))
	}
	want := map[string]any{
		"id": float64(rows[0].ID), "occurred_at": i18n.FormatRFC3339(f.clock.t, time.Local), "actor_type": "user",
		"actor_user_id": float64(f.admin.ID), "api_key_id": nil, "api_key_prefix": nil, "action": "user.role_change",
		"target_type": "user", "target_id": float64(7), "result": "success", "ip": "192.0.2.10", "user_agent": "ua",
		"details": map[string]any{"after": "admin", "before": "user"},
	}
	if !reflect.DeepEqual(lines[0], want) {
		t.Errorf("line = %v", lines[0])
	}
	if lines[1]["result"] != "failure" || lines[1]["target_type"] != nil || !reflect.DeepEqual(lines[1]["details"], map[string]any{}) {
		t.Errorf("second line = %v", lines[1])
	}
}
