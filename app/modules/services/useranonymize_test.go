package services

import (
	"context"
	"strconv"
	"testing"

	"secure_hands/app/models"
)

func TestAnonymizeUser(t *testing.T) {
	f := newAccountFixture(t)
	ctx := context.Background()
	admin := f.session(t, f.admin)
	gone := f.addUser(t, "gone@example.test", models.RoleUser)
	f.session(t, gone)
	f.apiKey(t, gone)

	if _, err := f.users.AnonymizeUser(ctx, admin, gone.ID); errCode(err) != CodeStateConflict {
		t.Errorf("a user that is not deleted = %v", err)
	}
	if _, err := f.users.AnonymizeUser(ctx, admin, 9999); errCode(err) != CodeNotFound {
		t.Errorf("an unknown user = %v", err)
	}
	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if _, err := f.users.AnonymizeUser(ctx, user, gone.ID); errCode(err) != CodeForbidden {
		t.Errorf("by a user = %v", err)
	}
	if _, err := f.db.Exec(`UPDATE users SET deleted_at = 5 WHERE id = ?`, gone.ID); err != nil {
		t.Fatal(err)
	}
	f.clearAudit(t)
	ip, otherIP, name, ua, targetUser := "198.51.100.9", "198.51.100.10", gone.Email, "agent", TargetUser
	// The row of the user, an anonymous failed login on the user and one on
	// another user.
	for _, row := range []models.AuditLog{
		{ActorType: models.ActorUser, ActorUserID: &gone.ID, ActorName: &name, Action: "file.delete", Result: models.ResultSuccess, IP: &ip},
		{ActorType: models.ActorAnonymous, Action: ActionLoginFailed, TargetType: &targetUser, TargetID: &gone.ID,
			Result: models.ResultFailure, IP: &ip, UserAgent: &ua},
		{ActorType: models.ActorAnonymous, Action: ActionLoginFailed, TargetType: &targetUser, TargetID: &user.User.ID,
			Result: models.ResultFailure, IP: &otherIP, UserAgent: &ua},
	} {
		row.OccurredAt = 1
		if err := models.InsertAuditLog(ctx, f.db, &row); err != nil {
			t.Fatal(err)
		}
	}

	got, err := f.users.AnonymizeUser(ctx, admin, gone.ID)
	if err != nil {
		t.Fatalf("AnonymizeUser = %v", err)
	}
	id := strconv.FormatInt(gone.ID, 10)
	if !got.Anonymized || got.DisplayName != "" || (got.Email != nil && *got.Email != "deleted-"+id+"@anonymized.invalid") {
		t.Errorf("user = %+v", got.AdminUser)
	}
	var sessions, keys, named, withIP, others int
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM sessions WHERE user_id = ?1), (SELECT count(*) FROM api_keys WHERE user_id = ?1),
	                                (SELECT count(*) FROM audit_logs WHERE actor_user_id = ?1 AND actor_name = ?2),
	                                (SELECT count(*) FROM audit_logs WHERE ip = ?3 OR (target_id = ?1 AND actor_type = 'anonymous' AND user_agent IS NOT NULL)),
	                                (SELECT count(*) FROM audit_logs WHERE ip = ?4 AND user_agent IS NOT NULL)`,
		gone.ID, "deleted-"+id, ip, otherIP).Scan(&sessions, &keys, &named, &withIP, &others); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 || keys != 0 || named != 1 || withIP != 0 || others != 1 {
		t.Errorf("sessions %d, keys %d, renamed audit rows %d, rows with the IP %d, rows of another user %d",
			sessions, keys, named, withIP, others)
	}
	rows := f.auditRows(t)
	if len(rows) != 4 || rows[3].Action != ActionUserAnonymize || *rows[3].TargetType != TargetUser || *rows[3].TargetID != gone.ID {
		t.Fatalf("audit = %+v", rows)
	}

	// Anonymizing again changes and records nothing.
	again, err := f.users.AnonymizeUser(ctx, admin, gone.ID)
	if err != nil || !again.Anonymized || len(f.auditRows(t)) != 4 {
		t.Errorf("again = %v, audit rows %d", err, len(f.auditRows(t)))
	}
}
