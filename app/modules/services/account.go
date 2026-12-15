package services

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Rules of the list preferences.
const (
	// MaxListChips is the most chips of the list preferences.
	MaxListChips = 6
)

// ListChips are the chip ids the list preferences accept.
var ListChips = []string{
	"has_expiry", "has_password", "has_download_limit", "expires_within_7d", "e2e",
	"server_encrypted", "has_hotlink", "not_downloaded", "images",
}

// errNoAccount is the answer to operations on the own account by the CLI
// in local mode, which has none.
var errNoAccount = BadRequest("the CLI in local mode has no account")

// EmailChangePending is the answer of POST /me/email-change: the address
// waiting for its confirmation code and when the code expires.
type EmailChangePending struct {
	PendingEmail string       `json:"pending_email"`
	ExpiresAt    i18n.UTCTime `json:"expires_at"`
}

// GetMe returns the account of the user of actor; the CSRF token for a
// session.
func (u *Users) GetMe(ctx context.Context, actor *Actor) (Me, error) {
	if actor.Local {
		return Me{}, errNoAccount
	}
	return u.me(ctx, u.db, actor, &actor.User)
}

// me returns the account of user for actor.
func (u *Users) me(ctx context.Context, q models.Querier, actor *Actor, user *models.User) (Me, error) {
	direct, groupPerms, effective, err := permissionsOf(ctx, q, user)
	if err != nil {
		return Me{}, err
	}
	groups, err := models.ListUsersGroups(ctx, q, []int64{user.ID})
	if err != nil {
		return Me{}, err
	}
	access, err := models.HasRequestAccess(ctx, q, user.ID)
	if err != nil {
		return Me{}, err
	}
	quota, err := quotaOf(ctx, q, u.snapshot(ctx), user)
	if err != nil {
		return Me{}, err
	}
	me := Me{
		ID: user.ID, Email: user.Email, DisplayName: user.DisplayName, Role: user.Role,
		Permissions: direct, GroupPermissions: groupPerms, EffectivePermissions: effective,
		Groups: newGroupRefs(groups[user.ID]), HasRequestAccess: access, Language: user.Language,
		Timezone: user.Timezone, Theme: user.Theme, TOTPEnabled: user.TOTPEnabled,
		MustChangePassword: user.MustChangePassword, UploadLastValues: jsontext.Value(user.UploadLastValues),
		ListPreferences: jsontext.Value(user.ListPreferences), Quota: quota,
		RowVersion: user.RowVersion,
	}
	pending, err := models.GetEmailChangeRequest(ctx, q, user.ID)
	switch {
	case err == nil && pending.ExpiresAt > u.now().Unix():
		me.PendingEmail, me.PendingEmailExpiresAt = &pending.NewEmail, optionalUTCTime(&pending.ExpiresAt)
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return Me{}, err
	}
	if actor.IsSession() {
		me.CSRFToken = u.sessions.CSRFToken(actor.Session)
	}
	return me, nil
}

// UpdateMe changes the own display name, language, time zone, theme and
// list preferences; present members change and null is not allowed. The
// list preferences replace the whole value, and a body with them requires
// If-Match. Only a change of the display name is audited (user.update);
// any change notifies me.changed.
func (u *Users) UpdateMe(ctx context.Context, actor *Actor, in MeUpdate, ifMatch string) (Me, error) {
	if actor.Local {
		return Me{}, errNoAccount
	}
	errs := notNullable(
		nullMember{"display_name", in.DisplayName.Null}, nullMember{"language", in.Language.Null},
		nullMember{"timezone", in.Timezone.Null}, nullMember{"theme", in.Theme.Null},
		nullMember{"list_preferences", in.ListPreferences.Null},
	)
	name := ""
	if in.DisplayName.Present() {
		var err error
		name, err = NormalizeDisplayName(in.DisplayName.Value, "display_name")
		if err := fieldErrors(err, &errs); err != nil {
			return Me{}, err
		}
	}
	zone := checkProfile(&in.Language, &in.Timezone, &in.Theme, &errs)
	prefs := ""
	if in.ListPreferences.Present() {
		p, err := listPreferences(in.ListPreferences.Value)
		if err := fieldErrors(err, &errs); err != nil {
			return Me{}, err
		}
		prefs = p
		if ifMatch == "" {
			errs = append(errs, Field("If-Match", RuleRequired))
		}
	}
	if len(errs) > 0 {
		return Me{}, Invalid(errs...)
	}
	var out Me
	err := u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		user, err := getActiveUser(ctx, tx, actor.User.ID)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, user.RowVersion); err != nil {
			return err
		}
		renamed := name != "" && name != user.DisplayName
		changed := renamed
		for _, c := range []struct {
			to    string
			field *string
		}{
			{name, &user.DisplayName}, {in.Language.Value, &user.Language}, {zone, &user.Timezone},
			{in.Theme.Value, &user.Theme}, {prefs, &user.ListPreferences},
		} {
			if c.to != "" && c.to != *c.field {
				*c.field, changed = c.to, true
			}
		}
		if changed {
			if err := u.saveUser(ctx, tx, &user); err != nil {
				return err
			}
			audit.notify(Event{Kind: EventMeChanged, ID: user.ID})
		}
		if renamed {
			if err := audit.add(ctx, tx, actor, AuditEvent{
				Action: ActionUserUpdate, TargetType: TargetUser, TargetID: user.ID,
				Details: map[string]any{"changed": []string{"display_name"}},
			}); err != nil {
				return err
			}
		}
		actor.User = user
		out, err = u.me(ctx, tx, actor, &user)
		return err
	})
	return out, err
}

// listPreferences checks the list preferences and returns the JSON that is
// stored: at most MaxListChips distinct chips of ListChips.
func listPreferences(p ListPreferences) (string, error) {
	const field = "list_preferences.chips"
	if len(p.Chips) > MaxListChips {
		return "", Invalid(FieldLimit(field, RuleTooLong, MaxListChips))
	}
	for i, chip := range p.Chips {
		if !slices.Contains(ListChips, chip) || slices.Contains(p.Chips[:i], chip) {
			return "", Invalid(Field(field, RuleInvalidFormat))
		}
	}
	raw, err := json.Marshal(p)
	return string(raw), err
}

// ChangePassword changes the own password. current_password verifies the
// user like a re-authentication (a wrong one is reauth_failed and counts
// against the login limit, kind reauth); an API key also sends reauth. The
// new password follows the password rules. must_change_password is
// cleared, and every other session of the user is removed; a session gets a
// new token, returned for its cookie, and the state that the user is in
// now. The API keys stay.
func (u *Users) ChangePassword(ctx context.Context, actor *Actor, in PasswordChange) (string, error) {
	if actor.Local {
		return "", errNoAccount
	}
	var errs []FieldError
	for _, member := range []struct {
		name  string
		value Optional[string]
	}{{"current_password", in.CurrentPassword}, {"new_password", in.NewPassword}} {
		switch {
		case member.value.Null:
			errs = append(errs, Field(member.name, RuleNotNullable))
		case !member.value.Set || member.value.Value == "":
			errs = append(errs, Field(member.name, RuleRequired))
		}
	}
	if len(errs) > 0 {
		return "", Invalid(errs...)
	}
	snap := u.snapshot(ctx)
	password, err := security.NormalizePassword(in.NewPassword.Value)
	if err == nil {
		err = security.CheckUserPassword(password, int(snap.Int(settings.SecurityPasswordMinLength)), actor.User.Email)
	}
	if err != nil {
		return "", passwordError(err, "new_password")
	}
	if actor.IsSession() {
		if in.Reauth != nil {
			return "", ErrBadReauth
		}
	} else if err := u.requireReauth(ctx, actor, in.Reauth); err != nil {
		return "", err
	}
	hash, err := u.verifyAndHash(ctx, actor, in.CurrentPassword.Value, password)
	if err != nil {
		return "", err
	}
	token := ""
	err = u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		user, err := getActiveUser(ctx, tx, actor.User.ID)
		if err != nil {
			return err
		}
		now := u.now().Unix()
		user.PasswordHash, user.MustChangePassword, user.PasswordChangedAt = hash, false, &now
		if err := u.saveUser(ctx, tx, &user); err != nil {
			return err
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionPasswordChange, TargetType: TargetUser, TargetID: user.ID}); err != nil {
			return err
		}
		var keep int64
		if actor.IsSession() {
			keep = actor.Session.ID
		}
		if _, err := revokeSessions(ctx, tx, audit, actor, user.ID, keep, RevokePasswordChange); err != nil {
			return err
		}
		actor.User = user
		if actor.IsSession() {
			token, err = u.sessions.Rotate(ctx, tx, actor.Session, UserState(snap, &user))
		}
		return err
	})
	if err != nil {
		return "", err
	}
	u.sessions.recompute()
	return token, nil
}

// verifyAndHash checks the current password of the user of actor and hashes
// the normalized new password, both under one slot of the password pool. A
// blocked IP or login ID is rate_limited before anything is verified; a
// full pool, and a ctx that ends while waiting for a slot, are server_busy;
// a wrong password is ErrReauthFailed, counts as a failure of kind reauth
// and is recorded like a failed re-authentication.
func (u *Users) verifyAndHash(ctx context.Context, actor *Actor, current, password string) (string, error) {
	user := &actor.User
	if err := u.limits.CheckLogin(ctx, actor.IP, user.Email); err != nil {
		return "", err
	}
	normalized, normErr := security.NormalizePassword(current)
	lease, err := u.passwords.Acquire(ctx)
	if err != nil {
		return "", passwordPoolError(err)
	}
	ok := false
	if normErr == nil {
		ok, _ = lease.Verify(normalized, user.PasswordHash)
	} else {
		lease.VerifyDummy(current)
	}
	hash := ""
	if ok {
		hash, err = lease.Hash(password)
	}
	lease.Release()
	if err != nil {
		return "", err
	}
	if !ok {
		locked := u.limits.LoginFailed(ctx, actor.IP, user.Email, AuthKindReauth)
		if u.reauth.OnResult != nil {
			u.reauth.OnResult(ctx, ReauthResult{Actor: actor, Locked: locked})
		}
		return "", ErrReauthFailed
	}
	u.limits.LoginSucceeded(user.Email)
	return hash, nil
}

// RequestEmailChange starts the change of the own email address (a
// critical operation). Without SMTP (smtp.host empty) it is forbidden
// (feature_disabled) and the user asks an administrator instead. The new
// address must be another valid address (not_allowed for the current one)
// that no other active user has (email_taken). Sending the confirmation
// code by mail is not available, so a request that passes every check is
// mail_unavailable and nothing is stored.
func (u *Users) RequestEmailChange(ctx context.Context, actor *Actor, in EmailChangeInput) (EmailChangePending, error) {
	if actor.Local {
		return EmailChangePending{}, errNoAccount
	}
	if u.snapshot(ctx).String(settings.SMTPHost) == "" {
		return EmailChangePending{}, Forbidden(ReasonFeatureDisabled)
	}
	if in.Email.Null {
		return EmailChangePending{}, Invalid(Field("email", RuleNotNullable))
	}
	if !in.Email.Set {
		return EmailChangePending{}, Invalid(Field("email", RuleRequired))
	}
	email, err := mail.NormalizeAddress(in.Email.Value)
	switch {
	case err != nil:
		return EmailChangePending{}, Invalid(Field("email", RuleInvalidFormat))
	case email == actor.User.Email:
		return EmailChangePending{}, Invalid(Field("email", RuleNotAllowed))
	}
	if err := u.requireReauth(ctx, actor, in.Reauth); err != nil {
		return EmailChangePending{}, err
	}
	if _, err := models.GetActiveUserByEmail(ctx, u.db, email); err == nil {
		return EmailChangePending{}, ErrEmailTaken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return EmailChangePending{}, err
	}
	return EmailChangePending{}, ErrMailUnavailable
}

// CancelEmailChange removes the pending change of the own email address, if
// any, and notifies me.changed.
func (u *Users) CancelEmailChange(ctx context.Context, actor *Actor) error {
	if actor.Local {
		return errNoAccount
	}
	if err := models.DeleteEmailChangeRequest(ctx, u.db, actor.User.ID); err != nil {
		return err
	}
	u.audit.Notify(ctx, Event{Kind: EventMeChanged, ID: actor.User.ID})
	return nil
}

// ListMySessions returns the own sessions in use; current marks the session
// of the request.
func (u *Users) ListMySessions(ctx context.Context, actor *Actor) (SessionList, error) {
	if actor.Local {
		return SessionList{}, errNoAccount
	}
	sessions, err := models.ListUserSessions(ctx, u.db, actor.User.ID)
	if err != nil {
		return SessionList{}, err
	}
	return sessionItems(sessions, actor.Session, u.now().Unix()), nil
}

// RevokeMySession removes the own session with id (ErrNotFound for another
// id) and reports whether it was the session of the request.
func (u *Users) RevokeMySession(ctx context.Context, actor *Actor, id int64) (bool, error) {
	if actor.Local {
		return false, errNoAccount
	}
	err := u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		ok, err := models.DeleteUserSession(ctx, tx, actor.User.ID, id)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionSessionRevoke, TargetType: TargetSession, TargetID: id,
			Details: map[string]any{"reason": RevokeSelf},
		})
	})
	if err == nil {
		u.sessions.recompute()
	}
	return err == nil && actor.IsSession() && actor.Session.ID == id, err
}

// RevokeMySessions removes the own sessions, all of them or, with
// keepCurrent, all but the session of the request, and reports whether the
// session of the request was removed.
func (u *Users) RevokeMySessions(ctx context.Context, actor *Actor, keepCurrent bool) (bool, error) {
	if actor.Local {
		return false, errNoAccount
	}
	var keep int64
	if keepCurrent && actor.IsSession() {
		keep = actor.Session.ID
	}
	err := u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		_, err := revokeSessions(ctx, tx, audit, actor, actor.User.ID, keep, RevokeSelf)
		return err
	})
	if err == nil {
		u.sessions.recompute()
	}
	return err == nil && actor.IsSession() && keep == 0, err
}
