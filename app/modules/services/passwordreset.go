package services

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/netip"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Rules of the password resets.
const (
	// PasswordResetValidity is how long a reset link can be used.
	PasswordResetValidity = 30 * time.Minute
	// PasswordResetMaxFailures wrong second factors with one link remove
	// the link.
	PasswordResetMaxFailures = 5
)

// Values of details of the password reset audit rows.
const (
	detailMail         = "mail"
	detailSecondFactor = "second_factor"
	detailContext      = "context"
	mailSent           = "sent"
	mailFailed         = "failed"
	secondFactorNone   = "none"
	// contextPasswordReset is the details.context of auth.totp_failed for
	// a wrong second factor of a password reset.
	contextPasswordReset = "password_reset"
)

// PasswordResetRequest is the body of POST /auth/password-reset.
type PasswordResetRequest struct {
	Email Optional[string] `json:"email"`
}

// PasswordResetToken is the body of POST /auth/password-reset/check.
type PasswordResetToken struct {
	Token Optional[string] `json:"token"`
}

// PasswordResetComplete is the body of POST /auth/password-reset/complete.
type PasswordResetComplete struct {
	Token        Optional[string] `json:"token"`
	Password     Optional[string] `json:"password"`
	TOTPCode     Optional[string] `json:"totp_code"`
	RecoveryCode Optional[string] `json:"recovery_code"`
}

// PasswordResetAvailability is the answer of GET /auth/password-reset.
type PasswordResetAvailability struct {
	Available bool `json:"available"`
}

// PasswordResetCheck is the answer of POST /auth/password-reset/check:
// whether the completion needs a second factor and when the link expires.
type PasswordResetCheck struct {
	TOTPRequired bool         `json:"totp_required"`
	ExpiresAt    i18n.UTCTime `json:"expires_at"`
}

// SecondFactorVerifier checks the authenticator code, or the recovery code
// when code is "", of the user of actor, who has two-factor authentication
// enabled, records its use, and returns the kind that was used
// (SecondFactorTOTP or SecondFactorRecoveryCode).
type SecondFactorVerifier func(ctx context.Context, actor *Actor, code, recoveryCode string) (kind string, ok bool, err error)

// PasswordResets runs the password resets by mail: the request, which
// answers the same way whether or not the address is registered, the check
// of a link and the completion.
type PasswordResets struct {
	users  *Users
	mailer *Mailer
	files  *Files
	now    func() time.Time
	// VerifySecondFactor checks the second factor of users with two-factor
	// authentication enabled; while it is nil such users cannot complete a
	// reset, and nothing they send is counted.
	VerifySecondFactor SecondFactorVerifier
}

// NewPasswordResets returns the password resets of the accounts of users,
// sending their mails with mailer; files, when not nil, counts the unknown
// tokens against the limit of the public routes.
func NewPasswordResets(users *Users, mailer *Mailer, files *Files) *PasswordResets {
	return &PasswordResets{users: users, mailer: mailer, files: files, now: time.Now}
}

// PasswordResetAvailable reports whether password resets can be used under
// snap: security.password_reset_enabled is on and SMTP is set up.
func PasswordResetAvailable(snap *settings.Snapshot) bool {
	return snap.Bool(settings.SecurityPasswordResetEnabled) && MailAvailable(snap)
}

// Availability returns whether password resets can be used now.
func (p *PasswordResets) Availability(ctx context.Context) PasswordResetAvailability {
	return PasswordResetAvailability{Available: p.available(ctx)}
}

// available reports whether password resets can be used now.
func (p *PasswordResets) available(ctx context.Context) bool {
	return p.mailer != nil && PasswordResetAvailable(p.users.snapshot(ctx))
}

// Request asks for a reset link for the login ID email from the client ip
// with User-Agent ua. Unavailable resets are forbidden (feature_disabled);
// an address that is missing or not valid is validation_failed. Within the
// rate limit of the IP and of the address (AuthLimits.TakePasswordReset) it
// answers at once, whether or not the address is registered: the search
// for the user, the new token and the mail run afterwards in the
// background (sendLink).
func (p *PasswordResets) Request(ctx context.Context, in PasswordResetRequest, ip netip.Addr, ua string) error {
	if !p.available(ctx) {
		return Forbidden(ReasonFeatureDisabled)
	}
	switch {
	case in.Email.Null:
		return Invalid(Field("email", RuleNotNullable))
	case !in.Email.Set:
		return Invalid(Field("email", RuleRequired))
	}
	email, err := mail.NormalizeAddress(in.Email.Value)
	if err != nil {
		return Invalid(Field("email", RuleInvalidFormat))
	}
	if err := p.users.limits.TakePasswordReset(ip, email); err != nil {
		return err
	}
	actor := &Actor{IP: ip, UserAgent: ua}
	p.mailer.background(func(ctx context.Context) { p.sendLink(ctx, actor, email) })
	return nil
}

// sendLink sends a reset link to the active user with the login ID email,
// if any and while resets are available: it replaces the pending reset of
// the user with a new token valid for PasswordResetValidity, sends the link
// and records auth.password_reset_request (details.mail sent or failed) by
// the anonymous actor. Nothing is sent or recorded for an address without
// an active user.
func (p *PasswordResets) sendLink(ctx context.Context, actor *Actor, email string) {
	user, err := models.GetActiveUserByEmail(ctx, p.users.db, email)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("failed to look up the user of a password reset", "error", err)
		}
		return
	}
	snap := p.users.snapshot(ctx)
	if !PasswordResetAvailable(snap) {
		return
	}
	token, hash, err := security.NewPrefixedToken(security.PasswordResetTokenPrefix)
	if err != nil {
		slog.Warn("failed to make a password reset token", "error", err)
		return
	}
	now := p.now()
	expiresAt := now.Add(PasswordResetValidity).Truncate(time.Second)
	err = models.PutPasswordResetToken(ctx, p.users.db, models.PasswordResetToken{
		UserID: user.ID, TokenHash: hash, ExpiresAt: expiresAt.Unix(), CreatedAt: now.Unix(),
	})
	if err != nil {
		slog.Warn("failed to store a password reset token", "error", err)
		return
	}
	p.users.verificationsChanged()
	link := passwordResetLink(p.mailer.siteURL(snap), token)
	result := mailSent
	if err := p.mailer.sendQueued(ctx, passwordResetMail(snap, &user, link, expiresAt)); err != nil {
		result = mailFailed
	}
	if err := p.users.audit.Record(ctx, p.users.db, actor, AuditEvent{
		Action: ActionPasswordResetAsk, TargetType: TargetUser, TargetID: user.ID, Details: map[string]any{detailMail: result},
	}); err != nil {
		slog.Warn("failed to record an audit event", "action", ActionPasswordResetAsk, "error", err)
	}
}

// Check returns whether the reset with token needs a second factor and when
// it expires, without using the token. Unavailable resets are forbidden
// (feature_disabled). A token that is malformed, unknown, expired or of a
// user that is not active is not_found and counts against the limit of
// unknown tokens of ip, which is rate_limited while it blocks.
func (p *PasswordResets) Check(ctx context.Context, in PasswordResetToken, ip netip.Addr) (PasswordResetCheck, error) {
	if !p.available(ctx) {
		return PasswordResetCheck{}, Forbidden(ReasonFeatureDisabled)
	}
	if err := requiredText("token", in.Token); err != nil {
		return PasswordResetCheck{}, err
	}
	t, user, err := p.lookup(ctx, p.users.db, in.Token.Value, ip)
	if err != nil {
		return PasswordResetCheck{}, err
	}
	return PasswordResetCheck{TOTPRequired: user.TOTPEnabled, ExpiresAt: i18n.NewUTCTime(time.Unix(t.ExpiresAt, 0))}, nil
}

// Complete sets the new password of the user of token. Unavailable resets
// are forbidden (feature_disabled); a token that is malformed, unknown,
// expired, used or of a user that is not active is not_found (counted like
// Check). The password follows the password rules (validation_failed of
// password); totp_code and recovery_code are not null and not both given.
// A user with two-factor authentication must give a code or a recovery
// code: a missing one is totp_failed, and so is any code while
// VerifySecondFactor is nil, without counting. Each code takes one of the
// PasswordResetMaxFailures tries of the token before it is checked; once
// they are all taken, a code is not_found without a check, so requests sent
// at the same time check at most PasswordResetMaxFailures codes. A wrong
// one is totp_failed that counts against the login limit (kind totp) and
// records auth.totp_failed; on the last try it also removes the token.
// In one write transaction the token is removed if it has not expired
// meanwhile (of two completions with the same token only one goes on), the
// password is set and must_change_password cleared, and every session of
// the user ends, with auth.password_reset (details.second_factor) and
// session.revoke (reason password_reset) recorded by the user. The failed
// logins of the login ID are then cleared and the user gets a notice in the
// background. Nobody is signed in.
func (p *PasswordResets) Complete(ctx context.Context, in PasswordResetComplete, ip netip.Addr, ua string) error {
	if !p.available(ctx) {
		return Forbidden(ReasonFeatureDisabled)
	}
	if err := requiredText("token", in.Token); err != nil {
		return err
	}
	if err := requiredText("password", in.Password); err != nil {
		return err
	}
	if in.TOTPCode.Null || in.RecoveryCode.Null {
		return Invalid(Field("totp_code", RuleNotNullable))
	}
	if in.TOTPCode.Value != "" && in.RecoveryCode.Value != "" {
		return Invalid(Field("recovery_code", RuleNotAllowed))
	}
	t, user, err := p.lookup(ctx, p.users.db, in.Token.Value, ip)
	if err != nil {
		return err
	}
	snap := p.users.snapshot(ctx)
	password, err := security.NormalizePassword(in.Password.Value)
	if err == nil {
		err = security.CheckUserPassword(password, int(snap.Int(settings.SecurityPasswordMinLength)), user.Email)
	}
	if err != nil {
		return passwordError(err, "password")
	}
	actor := &Actor{User: user, IP: ip, UserAgent: ua}
	second := secondFactorNone
	if user.TOTPEnabled {
		if in.TOTPCode.Value == "" && in.RecoveryCode.Value == "" {
			return ErrTOTPFailed
		}
		if err := p.users.limits.CheckLogin(ctx, ip, user.Email); err != nil {
			return err
		}
		if p.VerifySecondFactor == nil {
			return ErrTOTPFailed
		}
		try, err := models.TakePasswordResetAttempt(ctx, p.users.db, t.TokenHash, PasswordResetMaxFailures)
		if err != nil {
			return err
		}
		if try == 0 {
			return ErrNotFound
		}
		kind, ok, err := p.VerifySecondFactor(ctx, actor, in.TOTPCode.Value, in.RecoveryCode.Value)
		if err != nil {
			return err
		}
		if !ok {
			p.secondFactorFailed(ctx, actor, t, try)
			return ErrTOTPFailed
		}
		second = kind
	}
	lease, err := p.users.passwords.Acquire(ctx)
	if err != nil {
		return passwordPoolError(err)
	}
	hash, err := lease.Hash(password)
	lease.Release()
	if err != nil {
		return err
	}
	now := p.now()
	err = p.users.audit.inTx(ctx, p.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		used, err := models.UsePasswordResetToken(ctx, tx, user.ID, t.TokenHash, p.now().Unix())
		if err != nil {
			return err
		}
		if !used {
			return ErrNotFound
		}
		current, err := getActiveUser(ctx, tx, user.ID)
		if err != nil {
			return err
		}
		at := now.Unix()
		current.PasswordHash, current.MustChangePassword, current.PasswordChangedAt = hash, false, &at
		if err := p.users.saveUser(ctx, tx, &current); err != nil {
			return err
		}
		user = current
		if err := audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionPasswordReset, TargetType: TargetUser, TargetID: user.ID,
			Details: map[string]any{detailSecondFactor: second},
		}); err != nil {
			return err
		}
		_, err = revokeSessions(ctx, tx, audit, actor, user.ID, 0, RevokePasswordReset)
		return err
	})
	if errors.Is(err, ErrNotFound) {
		p.missed(ip)
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	p.users.limits.LoginSucceeded(user.Email)
	p.users.sessions.recompute()
	p.users.verificationsChanged()
	if MailAvailable(snap) {
		p.mailer.Queue(passwordChangedMail(snap, &user, now))
	}
	return nil
}

// lookup returns the pending reset of token and its active user through q;
// anything else is ErrNotFound, counted against the limit of unknown tokens
// of ip, which is rate_limited while it blocks.
func (p *PasswordResets) lookup(ctx context.Context, q models.Querier, token string, ip netip.Addr) (models.PasswordResetToken, models.User, error) {
	if p.files != nil {
		if err := p.files.checkMisses(ip); err != nil {
			return models.PasswordResetToken{}, models.User{}, err
		}
	}
	if !security.ValidPrefixedToken(security.PasswordResetTokenPrefix, token) {
		p.missed(ip)
		return models.PasswordResetToken{}, models.User{}, ErrNotFound
	}
	t, err := models.GetPasswordResetTokenByHash(ctx, q, security.TokenHash(token))
	if err == nil && t.ExpiresAt <= p.now().Unix() {
		err = sql.ErrNoRows
	}
	var user models.User
	if err == nil {
		user, err = getActiveUser(ctx, q, t.UserID)
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrNotFound) {
		p.missed(ip)
		return models.PasswordResetToken{}, models.User{}, ErrNotFound
	}
	return t, user, err
}

// missed counts an unknown token from ip.
func (p *PasswordResets) missed(ip netip.Addr) {
	if p.files != nil {
		p.files.missed(ip)
	}
}

// secondFactorFailed counts a wrong second factor on the try-th try of the
// reset t: against the login limit of the IP and the login ID of actor
// (kind totp), with the notice of the lock to the user when it blocked the
// login ID, and as auth.totp_failed (context password_reset). The last try
// removes the token.
func (p *PasswordResets) secondFactorFailed(ctx context.Context, actor *Actor, t models.PasswordResetToken, try int64) {
	if p.users.limits.LoginFailed(ctx, actor.IP, actor.User.Email, AuthKindTOTP) {
		p.users.lockNotice(ctx, &actor.User)
	}
	if try >= PasswordResetMaxFailures {
		if _, err := models.DeletePasswordResetTokenByHash(ctx, p.users.db, t.TokenHash); err != nil {
			slog.Warn("failed to remove a password reset after its last wrong second factor", "error", err)
		} else {
			p.users.verificationsChanged()
		}
	}
	if err := p.users.audit.Record(ctx, p.users.db, actor, AuditEvent{
		Action: ActionTOTPFailed, TargetType: TargetUser, TargetID: actor.User.ID, Failure: true,
		Details: map[string]any{detailContext: contextPasswordReset},
	}); err != nil {
		slog.Warn("failed to record an audit event", "action", ActionTOTPFailed, "error", err)
	}
}

// requiredText returns validation_failed of field when the member is null
// (not_nullable), missing or empty (required).
func requiredText(field string, v Optional[string]) error {
	switch {
	case v.Null:
		return Invalid(Field(field, RuleNotNullable))
	case !v.Set || v.Value == "":
		return Invalid(Field(field, RuleRequired))
	}
	return nil
}
