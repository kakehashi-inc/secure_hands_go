package services

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Rules of two-factor authentication.
const (
	// TOTPEnrollmentValidity is how long the secret of an enrollment waits
	// for its first code.
	TOTPEnrollmentValidity = 5 * time.Minute
	// RecoveryCodeCount is the number of recovery codes issued at once.
	RecoveryCodeCount = 10
	// MaxMFAFailures wrong second factors remove the session that waits
	// for its second factor.
	MaxMFAFailures = 5
	// DefaultTOTPIssuer is the issuer of the otpauth URI when the site name
	// leaves none.
	DefaultTOTPIssuer = "SecureHands"
)

// Kinds of second factors: the details.second_factor of
// auth.password_reset.
const (
	SecondFactorTOTP         = "totp"
	SecondFactorRecoveryCode = "recovery_code"
)

// contextLogin is the details.context of auth.totp_failed and
// auth.recovery_code_used for the second step of a login.
const contextLogin = "login"

// Errors of the two-factor operations.
var (
	errTOTPEnabled    = StateConflict(ReasonTOTPEnabled, "two-factor authentication is already enabled", 0)
	errTOTPNotEnabled = StateConflict(ReasonTOTPNotEnabled, "two-factor authentication is not enabled", 0)
	errTOTPExpired    = StateConflict(ReasonVerificationExpired, "no two-factor enrollment is waiting for its code", 0)
	// errNotMFAPending is a second factor sent with a session that does
	// not wait for one.
	errNotMFAPending = NewError(CodeStateConflict, "the session does not wait for a second factor")
)

// TOTPSetup is the answer of POST /me/totp/setup: the secret of the
// enrollment as base32, its otpauth URI and the end of its validity.
type TOTPSetup struct {
	Secret     string       `json:"secret"`
	OTPAuthURI string       `json:"otpauth_uri"`
	ExpiresAt  i18n.UTCTime `json:"expires_at"`
}

// TOTPEnableInput is the body of POST /me/totp/enable.
type TOTPEnableInput struct {
	Code   Optional[string] `json:"code"`
	Reauth *Reauth          `json:"reauth"`
}

// ReauthOnly is the body of the critical operations that take nothing but
// the re-authentication of an API key.
type ReauthOnly struct {
	Reauth *Reauth `json:"reauth"`
}

// RecoveryCodes is the answer of the operations that issue recovery codes:
// each code once, as xxxxx-xxxxx-xxxxx-xxxxx-xxxxxx.
type RecoveryCodes struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

// TOTPInput is the body of POST /auth/totp: exactly one of code and
// recovery_code.
type TOTPInput struct {
	Code         Optional[string] `json:"code"`
	RecoveryCode Optional[string] `json:"recovery_code"`
}

// TOTP runs two-factor authentication with an authenticator app (RFC 6238):
// the enrollment, the recovery codes, the second step of the login, the
// codes of re-authentications and password resets, and the reset by an
// administrator. Without keyring and log (both nil) only Reset and ResetAll
// work.
type TOTP struct {
	users   *Users
	keyring *encryption.Keyring
	log     *AuthLog
	now     func() time.Time
}

// NewTOTP returns the two-factor authentication of the accounts of users,
// sealing the secrets with keyring (encryption.PurposeTOTP) and writing the
// changes to log.
func NewTOTP(users *Users, keyring *encryption.Keyring, log *AuthLog) *TOTP {
	return &TOTP{users: users, keyring: keyring, log: log, now: time.Now}
}

// totpIssuer returns the issuer of the otpauth URIs under snap: the site
// name without colons, or DefaultTOTPIssuer when that leaves nothing.
func totpIssuer(snap *settings.Snapshot) string {
	issuer := strings.TrimSpace(strings.ReplaceAll(snap.String(settings.SiteName), ":", ""))
	if issuer == "" {
		return DefaultTOTPIssuer
	}
	return issuer
}

// secretAAD returns the additional data of the encrypted column of the user
// with id.
func secretAAD(column string, id int64) []byte {
	return encryption.ColumnAAD(usersTable, column, id)
}

// Setup starts the enrollment of the own account (a critical operation): a
// new secret replaces any earlier one that waits for its code and stays
// valid for TOTPEnrollmentValidity. A user who already uses two-factor
// authentication is state_conflict (reason totp_enabled).
func (t *TOTP) Setup(ctx context.Context, actor *Actor, in ReauthOnly) (TOTPSetup, error) {
	if actor.Local {
		return TOTPSetup{}, errNoAccount
	}
	if actor.User.TOTPEnabled {
		return TOTPSetup{}, errTOTPEnabled
	}
	if err := t.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return TOTPSetup{}, err
	}
	secret, err := security.NewTOTPSecret()
	if err != nil {
		return TOTPSetup{}, err
	}
	sealed, err := t.keyring.Seal(encryption.PurposeTOTP, secretAAD(models.UserTOTPPendingSecretColumn, actor.User.ID), secret)
	if err != nil {
		return TOTPSetup{}, err
	}
	expires := t.now().Add(TOTPEnrollmentValidity).Unix()
	ok, err := models.SetUserTOTPPending(ctx, t.users.db, actor.User.ID, sealed, expires)
	if err != nil {
		return TOTPSetup{}, err
	}
	if !ok {
		return TOTPSetup{}, errTOTPEnabled
	}
	text := security.TOTPSecretText(secret)
	return TOTPSetup{
		Secret:     text,
		OTPAuthURI: security.OTPAuthURI(totpIssuer(t.users.snapshot(ctx)), actor.User.Email, text),
		ExpiresAt:  utcTime(expires),
	}, nil
}

// Enable finishes the enrollment of the own account (a critical operation)
// with a code of the secret of Setup. A missing code is validation_failed;
// a user who already uses two-factor authentication is state_conflict
// (reason totp_enabled); no secret waiting for its code, or an expired one,
// is state_conflict (reason verification_expired); a wrong code is
// totp_failed and counts nothing. In one transaction the secret becomes the
// one of the user with the time step of the code as the last one used,
// RecoveryCodeCount new recovery codes replace any earlier ones, every
// other session of the user is removed (session.revoke, reason
// totp_change) and user.totp_enable is recorded; a session gets a new
// token, returned for its cookie, and the state that the user is in now.
// The recovery codes are returned once.
func (t *TOTP) Enable(ctx context.Context, actor *Actor, in TOTPEnableInput) (RecoveryCodes, string, error) {
	if actor.Local {
		return RecoveryCodes{}, "", errNoAccount
	}
	if err := requiredText("code", in.Code); err != nil {
		return RecoveryCodes{}, "", err
	}
	user := actor.User
	if user.TOTPEnabled {
		return RecoveryCodes{}, "", errTOTPEnabled
	}
	if err := t.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return RecoveryCodes{}, "", err
	}
	now := t.now()
	if user.TOTPPendingSecretEnc == nil || user.TOTPPendingExpiresAt == nil || *user.TOTPPendingExpiresAt <= now.Unix() {
		return RecoveryCodes{}, "", errTOTPExpired
	}
	secret, err := t.keyring.Open(encryption.PurposeTOTP, secretAAD(models.UserTOTPPendingSecretColumn, user.ID), user.TOTPPendingSecretEnc)
	if err != nil {
		return RecoveryCodes{}, "", err
	}
	code, ok := security.NormalizeTOTPCode(in.Code.Value)
	if !ok {
		return RecoveryCodes{}, "", ErrTOTPFailed
	}
	step, ok := security.MatchTOTP(secret, code, now)
	if !ok {
		return RecoveryCodes{}, "", ErrTOTPFailed
	}
	sealed, err := t.keyring.Seal(encryption.PurposeTOTP, secretAAD(models.UserTOTPSecretColumn, user.ID), secret)
	if err != nil {
		return RecoveryCodes{}, "", err
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return RecoveryCodes{}, "", err
	}
	snap := t.users.snapshot(ctx)
	token := ""
	err = t.users.audit.inTx(ctx, t.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		current, err := getActiveUser(ctx, tx, user.ID)
		if err != nil {
			return err
		}
		if current.TOTPEnabled {
			return errTOTPEnabled
		}
		ok, err := models.EnableUserTOTP(ctx, tx, user.ID, user.TOTPPendingSecretEnc, sealed, step, now.Unix())
		if err != nil {
			return err
		}
		if !ok {
			return errTOTPExpired
		}
		if err := replaceRecoveryCodes(ctx, tx, user.ID, hashes, now.Unix()); err != nil {
			return err
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionTOTPEnable, TargetType: TargetUser, TargetID: user.ID}); err != nil {
			return err
		}
		if _, err := revokeSessions(ctx, tx, audit, actor, user.ID, keptSession(actor), RevokeTOTPChange); err != nil {
			return err
		}
		current.TOTPEnabled = true
		actor.User = current
		if actor.IsSession() {
			token, err = t.users.sessions.Rotate(ctx, tx, actor.Session, UserState(snap, &current))
		}
		return err
	})
	if err != nil {
		return RecoveryCodes{}, "", err
	}
	t.users.sessions.recompute()
	t.log.TwoFactorChanged(user.ID, TwoFactorEnable)
	return RecoveryCodes{RecoveryCodes: codes}, token, nil
}

// keptSession returns the id of the session of actor, which an operation on
// the own account keeps, or 0 for an API key.
func keptSession(actor *Actor) int64 {
	if actor.IsSession() {
		return actor.Session.ID
	}
	return 0
}

// newRecoveryCodes returns RecoveryCodeCount new recovery codes as shown
// and the hashes that are stored.
func newRecoveryCodes() (codes, hashes []string, err error) {
	codes = make([]string, RecoveryCodeCount)
	hashes = make([]string, RecoveryCodeCount)
	for i := range codes {
		code, err := security.NewRecoveryCode()
		if err != nil {
			return nil, nil, err
		}
		codes[i], hashes[i] = security.FormatRecoveryCode(code), security.RecoveryCodeHash(code)
	}
	return codes, hashes, nil
}

// replaceRecoveryCodes replaces the recovery codes of the user with id by
// the codes of hashes, created at at.
func replaceRecoveryCodes(ctx context.Context, q models.Querier, id int64, hashes []string, at int64) error {
	if err := models.DeleteUserTOTPRecoveryCodes(ctx, q, id); err != nil {
		return err
	}
	for _, hash := range hashes {
		if err := models.InsertUserTOTPRecoveryCode(ctx, q, &models.UserTOTPRecoveryCode{UserID: id, CodeHash: hash, CreatedAt: at}); err != nil {
			return err
		}
	}
	return nil
}

// Disable turns off two-factor authentication of the own account (a
// critical operation). A user who does not use it is state_conflict
// (reason totp_not_enabled); a user whom security.totp_policy requires to
// use it is forbidden (reason totp_required), before the
// re-authentication. In one transaction the secret, the last time step and
// the recovery codes are removed, every other session of the user is
// removed (session.revoke, reason totp_change) and user.totp_disable is
// recorded; the user is then sent a notice (Users.queueNotice).
func (t *TOTP) Disable(ctx context.Context, actor *Actor, in ReauthOnly) error {
	if actor.Local {
		return errNoAccount
	}
	user := actor.User
	if !user.TOTPEnabled {
		return errTOTPNotEnabled
	}
	if TOTPRequired(t.users.snapshot(ctx), &user) {
		return Forbidden(ReasonTOTPRequired)
	}
	if err := t.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return err
	}
	err := t.users.audit.inTx(ctx, t.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := t.clear(ctx, tx, user.ID); err != nil {
			return err
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionTOTPDisable, TargetType: TargetUser, TargetID: user.ID}); err != nil {
			return err
		}
		_, err := revokeSessions(ctx, tx, audit, actor, user.ID, keptSession(actor), RevokeTOTPChange)
		return err
	})
	if err != nil {
		return err
	}
	actor.User.TOTPEnabled = false
	t.users.sessions.recompute()
	t.log.TwoFactorChanged(user.ID, TwoFactorDisable)
	t.users.queueNotice(ctx, func(snap *settings.Snapshot) Mail {
		return totpChangedMail(snap, &user, mailTextTOTPDisabled, t.now())
	})
	return nil
}

// clear turns off two-factor authentication of the active user with id
// through q and removes the recovery codes; a user who does not use it is
// state_conflict (reason totp_not_enabled).
func (t *TOTP) clear(ctx context.Context, q models.Querier, id int64) error {
	ok, err := models.ClearUserTOTP(ctx, q, id, t.now().Unix())
	if err != nil {
		return err
	}
	if !ok {
		return errTOTPNotEnabled
	}
	return models.DeleteUserTOTPRecoveryCodes(ctx, q, id)
}

// RegenerateRecoveryCodes replaces the recovery codes of the own account
// (a critical operation) by RecoveryCodeCount new ones, returned once, and
// records user.recovery_codes_regenerate. A user who does not use
// two-factor authentication is state_conflict (reason totp_not_enabled).
func (t *TOTP) RegenerateRecoveryCodes(ctx context.Context, actor *Actor, in ReauthOnly) (RecoveryCodes, error) {
	if actor.Local {
		return RecoveryCodes{}, errNoAccount
	}
	user := actor.User
	if !user.TOTPEnabled {
		return RecoveryCodes{}, errTOTPNotEnabled
	}
	if err := t.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return RecoveryCodes{}, err
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return RecoveryCodes{}, err
	}
	err = t.users.audit.inTx(ctx, t.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		current, err := getActiveUser(ctx, tx, user.ID)
		if err != nil {
			return err
		}
		if !current.TOTPEnabled {
			return errTOTPNotEnabled
		}
		if err := replaceRecoveryCodes(ctx, tx, user.ID, hashes, t.now().Unix()); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionRecoveryCodesRenew, TargetType: TargetUser, TargetID: user.ID})
	})
	if err != nil {
		return RecoveryCodes{}, err
	}
	return RecoveryCodes{RecoveryCodes: codes}, nil
}

// Reset turns off two-factor authentication of the user with id for an
// administrator (a critical operation; the API key sends the
// re-authentication in the X-SH-Reauth header). An administrator cannot
// reset the own one (self_service_required); a user who does not use it is
// state_conflict (reason totp_not_enabled). In one transaction the secret,
// the last time step and the recovery codes are removed, user.totp_reset is
// recorded and every session of the user is removed (session.revoke,
// reason admin); the user is then sent a notice (Users.queueNotice). A
// local actor may reset any user.
func (t *TOTP) Reset(ctx context.Context, actor *Actor, id int64) error {
	if err := RequireAdmin(actor); err != nil {
		return err
	}
	if actor.IsSelf(id) {
		return Forbidden(ReasonSelfServiceRequired)
	}
	target, err := getActiveUser(ctx, t.users.db, id)
	if err != nil {
		return err
	}
	if !target.TOTPEnabled {
		return errTOTPNotEnabled
	}
	if err := t.users.requireReauth(ctx, actor, nil); err != nil {
		return err
	}
	err = t.users.audit.inTx(ctx, t.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		if _, err := getActiveUser(ctx, tx, id); err != nil {
			return err
		}
		return t.reset(ctx, tx, audit, actor, id)
	})
	if err != nil {
		return err
	}
	t.users.sessions.recompute()
	t.log.TwoFactorChanged(id, TwoFactorReset)
	t.users.queueNotice(ctx, func(snap *settings.Snapshot) Mail {
		return totpChangedMail(snap, &target, mailTextTOTPReset, t.now())
	})
	return nil
}

// reset turns off two-factor authentication of the user with id through
// tx, records user.totp_reset and removes every session of the user
// (session.revoke, reason admin).
func (t *TOTP) reset(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, id int64) error {
	if err := t.clear(ctx, tx, id); err != nil {
		return err
	}
	if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionUserTOTPReset, TargetType: TargetUser, TargetID: id}); err != nil {
		return err
	}
	_, err := revokeSessions(ctx, tx, audit, actor, id, 0, RevokeAdmin)
	return err
}

// ResetAll turns off, for a local actor only, two-factor authentication of
// every active user who uses it as Reset does, without notices, in one
// transaction that also removes every enrollment waiting for its code, and
// returns how many users it reset.
func (t *TOTP) ResetAll(ctx context.Context, actor *Actor) (int, error) {
	if !actor.Local {
		return 0, ErrForbidden
	}
	var n int
	err := t.users.audit.inTx(ctx, t.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		ids, err := models.ListActiveTOTPUserIDs(ctx, tx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := t.reset(ctx, tx, audit, actor, id); err != nil {
				return err
			}
		}
		if _, err := models.ClearAllUserTOTPPending(ctx, tx); err != nil {
			return err
		}
		n = len(ids)
		return nil
	})
	if err == nil {
		t.users.sessions.recompute()
	}
	return n, err
}

// openSecret returns the secret of user, who uses two-factor
// authentication.
func (t *TOTP) openSecret(user *models.User) ([]byte, error) {
	return t.keyring.Open(encryption.PurposeTOTP, secretAAD(models.UserTOTPSecretColumn, user.ID), user.TOTPSecretEnc)
}

// VerifyCode checks code against the authenticator app of user, who uses
// two-factor authentication, and records its time step so that the same
// code is not accepted again. Input that cannot be a code is wrong.
func (t *TOTP) VerifyCode(ctx context.Context, user *models.User, code string) (bool, error) {
	normalized, ok := security.NormalizeTOTPCode(code)
	if !ok || !user.TOTPEnabled {
		return false, nil
	}
	secret, err := t.openSecret(user)
	if err != nil {
		return false, err
	}
	step, ok := security.MatchTOTP(secret, normalized, t.now())
	if !ok {
		return false, nil
	}
	return models.UseUserTOTPStep(ctx, t.users.db, user.ID, step)
}

// useRecoveryCode checks the recovery code input of the user of actor and,
// in one transaction, marks it as used and records auth.recovery_code_used
// (details.context ctxName). Input that cannot be a recovery code is wrong.
func (t *TOTP) useRecoveryCode(ctx context.Context, actor *Actor, input, ctxName string) (bool, error) {
	code, ok := security.NormalizeRecoveryCode(input)
	if !ok {
		return false, nil
	}
	used := false
	err := t.users.audit.inTx(ctx, t.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		var err error
		used, err = models.UseUserTOTPRecoveryCode(ctx, tx, actor.User.ID, security.RecoveryCodeHash(code), t.now().Unix())
		if err != nil || !used {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionRecoveryCodeUsed, TargetType: TargetUser, TargetID: actor.User.ID,
			Details: map[string]any{detailContext: ctxName},
		})
	})
	return used, err
}

// verifySecondFactor checks the code of the authenticator app, or the
// recovery code when code is "", of the user of actor and records its use
// (VerifyCode, useRecoveryCode with ctxName). It returns the kind that was
// used.
func (t *TOTP) verifySecondFactor(ctx context.Context, actor *Actor, code, recoveryCode, ctxName string) (string, bool, error) {
	if code != "" {
		ok, err := t.VerifyCode(ctx, &actor.User, code)
		return SecondFactorTOTP, ok, err
	}
	ok, err := t.useRecoveryCode(ctx, actor, recoveryCode, ctxName)
	return SecondFactorRecoveryCode, ok, err
}

// VerifySecondFactor checks the second factor of a password reset by the
// user of actor (verifySecondFactor, context password_reset).
func (t *TOTP) VerifySecondFactor(ctx context.Context, actor *Actor, code, recoveryCode string) (string, bool, error) {
	return t.verifySecondFactor(ctx, actor, code, recoveryCode, contextPasswordReset)
}

// VerifyLogin finishes the login of a session that waits for its second
// factor (otherwise state_conflict) with a code of the authenticator app
// or a recovery code, exactly one of which is given (validation_failed of
// code when neither is, of recovery_code when both are). While the IP or
// the login ID is blocked it is rate_limited before anything is verified.
//
// Each try takes one of the MaxMFAFailures tries of the session before
// the code is checked; once they are all taken, a try is unauthenticated
// without a check, so requests sent at the same time check at most
// MaxMFAFailures codes. A wrong code or recovery code, or input that
// cannot be one, counts against the login limit (kind totp) and records
// auth.totp_failed (details context login); when the failure blocked the
// login ID, it also records auth.account_locked and sends the user the
// notice of the lock. It is totp_failed, and on the last try of the
// session it removes the session and is unauthenticated.
//
// A right one clears the failed logins of the login ID, writes the auth
// success line (kind totp), gives the session a new token, returned for its
// cookie, and the state that the user is in now (Sessions.CompleteLogin,
// which updates actor.Session), notifies the sessions it pushed out, and
// records the login like Auth.Login does.
func (t *TOTP) VerifyLogin(ctx context.Context, actor *Actor, in TOTPInput) (string, error) {
	if !actor.IsSession() || actor.Session.State != models.SessionMFAPending {
		return "", errNotMFAPending
	}
	if errs := notNullable(nullMember{"code", in.Code.Null}, nullMember{"recovery_code", in.RecoveryCode.Null}); len(errs) > 0 {
		return "", Invalid(errs...)
	}
	code, recoveryCode := in.Code.Value, in.RecoveryCode.Value
	switch {
	case code == "" && recoveryCode == "":
		return "", Invalid(Field("code", RuleRequired))
	case code != "" && recoveryCode != "":
		return "", Invalid(Field("recovery_code", RuleNotAllowed))
	}
	user := actor.User
	if err := t.users.limits.CheckLogin(ctx, actor.IP, user.Email); err != nil {
		return "", err
	}
	try, err := models.TakeSessionAttempt(ctx, t.users.db, actor.Session.ID, MaxMFAFailures)
	if err != nil {
		return "", err
	}
	if try == 0 {
		return "", ErrUnauthenticated
	}
	_, ok, err := t.verifySecondFactor(ctx, actor, code, recoveryCode, contextLogin)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", t.loginFailed(ctx, actor, try)
	}
	t.users.limits.LoginSucceeded(user.Email)
	t.log.Success(actor.IP, AuthKindTOTP, user.ID)
	sess := actor.Session
	token, evicted, err := t.users.sessions.CompleteLogin(ctx, sess, UserState(t.users.snapshot(ctx), &user))
	if err != nil {
		return "", err
	}
	if len(evicted) > 0 {
		t.users.audit.Notify(ctx, Event{Kind: EventSessionRevoked, Sessions: evicted})
	}
	err = t.users.audit.inTx(ctx, t.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := models.SetUserLastLogin(ctx, tx, user.ID, sess.RotatedAt); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionLogin, TargetType: TargetSession, TargetID: sess.ID})
	})
	if err != nil {
		_ = models.DeleteSession(ctx, t.users.db, sess.ID)
		t.users.sessions.recompute()
		return "", err
	}
	return token, nil
}

// loginFailed counts a wrong second factor on the try-th try of the login
// of actor and returns the error of the request: ErrTOTPFailed, or
// ErrUnauthenticated on the last try, which removes the session. A failure
// to record or to remove only logs a WARN.
func (t *TOTP) loginFailed(ctx context.Context, actor *Actor, try int64) error {
	user := &actor.User
	locked := t.users.limits.LoginFailed(ctx, actor.IP, user.Email, AuthKindTOTP)
	if err := t.users.audit.Record(ctx, t.users.db, actor, AuditEvent{
		Action: ActionTOTPFailed, TargetType: TargetUser, TargetID: user.ID, Failure: true,
		Details: map[string]any{detailContext: contextLogin},
	}); err != nil {
		slog.Warn("failed to record an audit event", "action", ActionTOTPFailed, "error", err)
	}
	if locked {
		anonymous := &Actor{IP: actor.IP, UserAgent: actor.UserAgent}
		if err := t.users.audit.Record(ctx, t.users.db, anonymous,
			AuditEvent{Action: ActionAccountLocked, TargetType: TargetUser, TargetID: user.ID}); err != nil {
			slog.Warn("failed to record an audit event", "action", ActionAccountLocked, "error", err)
		}
		t.users.lockNotice(ctx, user)
	}
	if try < MaxMFAFailures {
		return ErrTOTPFailed
	}
	if _, err := models.DeletePendingSession(ctx, t.users.db, actor.Session.ID); err != nil {
		slog.Warn("failed to remove a session after its last wrong second factor", "error", err)
	}
	t.users.sessions.recompute()
	return ErrUnauthenticated
}
