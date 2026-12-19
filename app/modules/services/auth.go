package services

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/netip"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Auth runs the login and the logout of browser sessions and records the
// re-authentications.
type Auth struct {
	db        *sql.DB
	snapshot  func(context.Context) *settings.Snapshot
	sessions  *Sessions
	limits    *AuthLimits
	log       *AuthLog
	audit     *Audit
	passwords *security.PasswordPool
	now       func() time.Time
}

// NewAuth returns the login of db over sessions, limits, log and audit,
// verifying passwords with security.UserPasswords.
func NewAuth(db *sql.DB, snapshot func(context.Context) *settings.Snapshot, sessions *Sessions,
	limits *AuthLimits, log *AuthLog, audit *Audit) *Auth {
	return &Auth{
		db: db, snapshot: snapshot, sessions: sessions, limits: limits, log: log, audit: audit,
		passwords: security.UserPasswords, now: time.Now,
	}
}

// LoginID returns the login ID of an email address as entered: the
// normalized address, or "" for input that is not an address.
func LoginID(email string) string {
	id, err := mail.NormalizeAddress(email)
	if err != nil {
		return ""
	}
	return id
}

// Login checks the email address and the password of in from the client ip
// with User-Agent ua and creates a session, persistent when in asks to be
// remembered. It returns the token of the session cookie and the session,
// whose state is mfa_pending for a user with two-factor authentication and
// otherwise the state of the user (UserState). A missing member is validation_failed. While the IP or the
// login ID is blocked it is rate_limited before anything is verified. An
// address that is not one or not registered, and a password that cannot be
// one, are verified against the dummy hash so that every failure takes the
// same time and is the same ErrLoginFailed; each failure counts against the
// login limit. A full password pool, and a ctx that ends while waiting for
// a slot of it, are server_busy and count nothing. A right password clears
// the failed logins of the login ID only for a user without two-factor
// authentication; the second factor clears them for the others. The
// sessions that the new one pushes out are notified as session.revoked.
func (a *Auth) Login(ctx context.Context, in LoginInput, ip netip.Addr, ua string) (string, models.Session, error) {
	var missing []FieldError
	if !in.Email.Present() {
		missing = append(missing, Field("email", RuleRequired))
	}
	if !in.Password.Present() || in.Password.Value == "" {
		missing = append(missing, Field("password", RuleRequired))
	}
	if len(missing) > 0 {
		return "", models.Session{}, Invalid(missing...)
	}
	loginID := LoginID(in.Email.Value)
	if err := a.limits.CheckLogin(ctx, ip, loginID); err != nil {
		return "", models.Session{}, err
	}
	var user *models.User
	if loginID != "" {
		u, err := models.GetActiveUserByEmail(ctx, a.db, loginID)
		switch {
		case err == nil:
			user = &u
		case !errors.Is(err, sql.ErrNoRows):
			return "", models.Session{}, err
		}
	}
	ok, err := a.verify(ctx, user, in.Password.Value)
	if err != nil {
		return "", models.Session{}, err
	}
	actor := &Actor{IP: ip, UserAgent: ua}
	if !ok {
		locked := a.limits.LoginFailed(ctx, ip, loginID, AuthKindLogin)
		a.recordFailure(ctx, actor, ActionLoginFailed, user, locked)
		return "", models.Session{}, ErrLoginFailed
	}
	a.log.Success(ip, AuthKindLogin, user.ID)
	state := models.SessionMFAPending
	if !user.TOTPEnabled {
		a.limits.LoginSucceeded(loginID)
		state = UserState(a.snapshot(ctx), user)
	}
	token, sess, evicted, err := a.sessions.Create(ctx, NewSession{
		UserID: user.ID, State: state, Persistent: in.Remember.Value, IP: ip, UserAgent: ua,
	})
	if err != nil {
		return "", models.Session{}, err
	}
	if len(evicted) > 0 {
		a.audit.Notify(ctx, Event{Kind: EventSessionRevoked, Sessions: evicted})
	}
	if state == models.SessionMFAPending {
		return token, sess, nil
	}
	actor.User = *user
	err = a.audit.inTx(ctx, a.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := models.SetUserLastLogin(ctx, tx, user.ID, sess.CreatedAt); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionLogin, TargetType: TargetSession, TargetID: sess.ID})
	})
	if err != nil {
		_ = models.DeleteSession(ctx, a.db, sess.ID)
		a.sessions.recompute()
		return "", models.Session{}, err
	}
	return token, sess, nil
}

// verify checks password against the hash of user under one slot of the
// password pool, or runs the dummy verification when there is no user or
// the password cannot be one. A full pool, and a ctx that ends while
// waiting for a slot, are server_busy. A right password whose hash has
// other parameters than the pool is hashed again under the same slot and
// stored; a failure to store it only logs a WARN.
func (a *Auth) verify(ctx context.Context, user *models.User, password string) (bool, error) {
	normalized, normErr := security.NormalizePassword(password)
	lease, err := a.passwords.Acquire(ctx)
	if err != nil {
		return false, passwordPoolError(err)
	}
	if user == nil || normErr != nil {
		lease.VerifyDummy(password)
		lease.Release()
		return false, nil
	}
	ok, rehash := lease.Verify(normalized, user.PasswordHash)
	newHash := ""
	if ok && rehash {
		newHash, err = lease.Hash(normalized)
	}
	lease.Release()
	if err != nil || !ok {
		return false, err
	}
	if newHash != "" {
		if _, err := models.ReplaceUserPasswordHash(ctx, a.db, user.ID, user.PasswordHash, newHash); err != nil {
			slog.Warn("failed to store the password hashed with the current parameters", "user_id", user.ID, "error", err)
		} else {
			user.PasswordHash = newHash
		}
	}
	return true, nil
}

// recordFailure records a failed login (action) of the anonymous actor
// against user (nil when the address is not registered) and, when the
// failure blocked the login ID, auth.account_locked. A failure to record
// only logs a WARN.
func (a *Auth) recordFailure(ctx context.Context, actor *Actor, action string, user *models.User, locked bool) {
	target := AuditEvent{}
	if user != nil {
		target = AuditEvent{TargetType: TargetUser, TargetID: user.ID}
	}
	events := []AuditEvent{{Action: action, TargetType: target.TargetType, TargetID: target.TargetID, Failure: true}}
	if locked {
		events = append(events, AuditEvent{Action: ActionAccountLocked, TargetType: target.TargetType, TargetID: target.TargetID})
	}
	if err := a.audit.Record(ctx, a.db, actor, events...); err != nil {
		slog.Warn("failed to record an audit event", "action", action, "error", err)
	}
}

// Logout removes the session of actor and records auth.logout.
func (a *Auth) Logout(ctx context.Context, actor *Actor) error {
	err := a.audit.inTx(ctx, a.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := models.DeleteSession(ctx, tx, actor.Session.ID); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionLogout, TargetType: TargetSession, TargetID: actor.Session.ID})
	})
	if err == nil {
		a.sessions.recompute()
	}
	return err
}

// RecordReauth records a verified re-authentication: auth.reauth or
// auth.reauth_failed by its actor (for a session, with the session as the
// target) and, when the failure blocked the login ID, auth.account_locked
// against the user. A failure to record only logs a WARN.
func (a *Auth) RecordReauth(ctx context.Context, r ReauthResult) {
	e := AuditEvent{Action: ActionReauth}
	if r.Actor.IsSession() {
		e.TargetType, e.TargetID = TargetSession, r.Actor.Session.ID
	}
	if !r.OK {
		e.Action, e.Failure = ActionReauthFailed, true
	}
	if err := a.audit.Record(ctx, a.db, r.Actor, e); err != nil {
		slog.Warn("failed to record an audit event", "action", e.Action, "error", err)
	}
	if r.Locked {
		anonymous := &Actor{IP: r.Actor.IP, UserAgent: r.Actor.UserAgent}
		locked := AuditEvent{Action: ActionAccountLocked, TargetType: TargetUser, TargetID: r.Actor.User.ID}
		if err := a.audit.Record(ctx, a.db, anonymous, locked); err != nil {
			slog.Warn("failed to record an audit event", "action", locked.Action, "error", err)
		}
	}
}
