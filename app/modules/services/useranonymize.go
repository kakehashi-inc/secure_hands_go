package services

import (
	"context"
	"database/sql"

	"secure_hands/app/models"
)

// AnonymizeUser makes the deleted user with id anonymous for an
// administrator (a critical operation that cannot be undone) and returns
// the user. In one transaction: the address becomes
// deleted-<id>@anonymized.invalid, the display name empty and the secrets
// of two-factor authentication are removed (models.AnonymizeUser); the
// recovery codes, sessions and API keys of the user are deleted; the audit
// rows of the user as actor get actor_name deleted-<id> and lose their IP
// and User-Agent; the rows of anonymous actors on the user (failed logins,
// locks and password reset requests) lose their IP and User-Agent too;
// user.anonymize is recorded. The WAL is truncated after the commit. A user
// that is not deleted is state_conflict user_not_deleted; a user that is
// already anonymous is returned as it is, and nothing is recorded.
func (u *Users) AnonymizeUser(ctx context.Context, actor *Actor, id int64) (AdminUserDetail, error) {
	if err := RequireAdmin(actor); err != nil {
		return AdminUserDetail{}, err
	}
	user, err := getUser(ctx, u.db, id)
	if err != nil {
		return AdminUserDetail{}, err
	}
	switch {
	case user.DeletedAt == nil:
		return AdminUserDetail{}, StateConflict(ReasonUserNotDeleted, "only a deleted user can be anonymized", 0)
	case user.AnonymizedAt != nil:
		return u.detail(ctx, u.db, user)
	}
	if err := u.requireReauth(ctx, actor, nil); err != nil {
		return AdminUserDetail{}, err
	}
	var sessions []int64
	changed := false
	err = u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		user, err := getUser(ctx, tx, id)
		switch {
		case err != nil:
			return err
		case user.DeletedAt == nil:
			return StateConflict(ReasonUserNotDeleted, "only a deleted user can be anonymized", 0)
		}
		if changed, err = models.AnonymizeUser(ctx, tx, id, u.now().Unix()); err != nil || !changed {
			return err
		}
		if err := models.DeleteUserTOTPRecoveryCodes(ctx, tx, id); err != nil {
			return err
		}
		if sessions, err = models.DeleteUserSessions(ctx, tx, id, 0); err != nil {
			return err
		}
		if err := models.DeleteUserAPIKeys(ctx, tx, id); err != nil {
			return err
		}
		if err := models.AnonymizeAuditLogsOfUser(ctx, tx, id); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionUserAnonymize, TargetType: TargetUser, TargetID: id})
	})
	if err != nil {
		return AdminUserDetail{}, err
	}
	if changed {
		truncateWAL(ctx, u.db, sleepCtx)
	}
	if len(sessions) > 0 {
		u.sessions.recompute()
	}
	return u.GetUser(ctx, actor, id)
}
