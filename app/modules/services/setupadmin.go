package services

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// SetupAdmin is an administrator that setup creates, normalized and checked
// by the caller: the email address (login ID), the display name, the
// password and the language and time zone.
type SetupAdmin struct {
	Email       string
	DisplayName string
	Password    string
	Language    string
	Timezone    string
}

// CreateSetupAdmin adds admin as an active administrator through tx at the
// time at: the password is hashed, must_change_password is false (the
// administrator chose the password) and no mail is sent. user.create by the
// CLI in local mode is recorded in audit_logs through tx; no log file is
// written. An active user with the address is ErrEmailTaken.
func CreateSetupAdmin(ctx context.Context, tx *sql.Tx, admin SetupAdmin, at time.Time) (int64, error) {
	hash, err := security.UserPasswords.Hash(ctx, admin.Password)
	if err != nil {
		return 0, err
	}
	now := at.Unix()
	user := models.User{
		Email: admin.Email, DisplayName: admin.DisplayName, PasswordHash: hash, Role: models.RoleAdmin,
		Language: admin.Language, Timezone: admin.Timezone, PasswordChangedAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	switch exists, err := ActiveUserExists(ctx, tx, admin.Email); {
	case err != nil:
		return 0, err
	case exists:
		return 0, ErrEmailTaken
	}
	if err := models.InsertUser(ctx, tx, &user); err != nil {
		if models.IsUniqueViolation(err) {
			return 0, ErrEmailTaken
		}
		return 0, err
	}
	defaults := settings.Defaults()
	batch := &auditBatch{a: NewAudit(func(context.Context) *settings.Snapshot { return defaults }, nil)}
	err = batch.add(ctx, tx, LocalActor(), AuditEvent{
		Action: ActionUserCreate, TargetType: TargetUser, TargetID: user.ID,
		Details: map[string]any{"role": user.Role, "permissions": []string{}},
	})
	return user.ID, err
}

// ActiveUserExists reports whether an active user has the normalized
// address email.
func ActiveUserExists(ctx context.Context, q models.Querier, email string) (bool, error) {
	_, err := models.GetActiveUserByEmail(ctx, q, email)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	}
	return false, err
}
