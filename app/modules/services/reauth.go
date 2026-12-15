package services

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"log/slog"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
)

// Re-authentication sent with API key requests.
const (
	// ReauthHeader carries the re-authentication of API key requests to
	// critical operations without a JSON body.
	ReauthHeader = "X-SH-Reauth"
	// MaxReauthHeaderBytes caps the value of ReauthHeader.
	MaxReauthHeaderBytes = 2048
)

// Reauth is a re-authentication: the password of the user and, when the
// user has two-factor authentication enabled, a code of the authenticator
// app (recovery codes are not accepted). It is the member reauth of JSON
// bodies and the decoded value of ReauthHeader.
type Reauth struct {
	Password string `json:"password"`
	TOTPCode string `json:"totp_code,omitempty"`
}

// ErrBadReauth is a ReauthHeader value that cannot be read, a header or a
// body member reauth where the operation does not take one, and a body
// member reauth sent with a session.
var ErrBadReauth = NewError(CodeBadRequest, "invalid re-authentication")

// ParseReauthHeader reads a value of ReauthHeader: unpadded base64url of
// the JSON object {password, totp_code?}, at most MaxReauthHeaderBytes.
// Unknown or duplicate members, other types and invalid UTF-8 are
// ErrBadReauth.
func ParseReauthHeader(value string) (*Reauth, error) {
	if value == "" || len(value) > MaxReauthHeaderBytes {
		return nil, ErrBadReauth
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil {
		return nil, ErrBadReauth
	}
	var r Reauth
	if err := json.Unmarshal(raw, &r, json.RejectUnknownMembers(true)); err != nil {
		return nil, ErrBadReauth
	}
	return &r, nil
}

// TOTPVerifier checks code against the authenticator app of user, who has
// two-factor authentication enabled, and records its use.
type TOTPVerifier func(ctx context.Context, user *models.User, code string) (bool, error)

// ReauthResult is a verified re-authentication, given to the observer of
// the Reauthenticator.
type ReauthResult struct {
	Actor *Actor
	// OK reports that the password (and code) were right.
	OK bool
	// Locked reports that the failure blocked the login ID of the user.
	Locked bool
}

// Reauthenticator enforces the re-authentication of critical operations.
// A session is covered for ReauthValidity after its login or its last
// POST /api/v1/auth/reauth; an API key request carries a Reauth itself. A
// verification counts against the login limit (kind reauth) like a login.
type Reauthenticator struct {
	sessions  *Sessions
	limits    *AuthLimits
	log       *AuthLog
	passwords *security.PasswordPool
	// VerifyTOTP checks the codes of users with two-factor authentication
	// enabled; while it is nil such users cannot re-authenticate.
	VerifyTOTP TOTPVerifier
	// OnResult, when set, receives every verified re-authentication.
	OnResult func(ctx context.Context, r ReauthResult)
}

// NewReauthenticator returns the re-authentication over sessions, limits
// and log, verifying passwords with security.UserPasswords.
func NewReauthenticator(sessions *Sessions, limits *AuthLimits, log *AuthLog) *Reauthenticator {
	return &Reauthenticator{sessions: sessions, limits: limits, log: log, passwords: security.UserPasswords}
}

// Require returns nil when the request of actor may run a critical
// operation. given is the body member reauth of the request (nil without
// one). A session needs a re-authentication younger than ReauthValidity
// (ErrReauthRequired) and must not send given (ErrBadReauth). An API key
// request needs given or the ReauthHeader of the request
// (ErrReauthRequired), which is verified as by Verify.
func (a *Reauthenticator) Require(ctx context.Context, actor *Actor, given *Reauth) error {
	if actor.IsSession() {
		if given != nil {
			return ErrBadReauth
		}
		if !a.sessions.ReauthValid(actor.Session) {
			return ErrReauthRequired
		}
		return nil
	}
	if given == nil {
		given = actor.HeaderReauth
	}
	if given == nil {
		return ErrReauthRequired
	}
	return a.Verify(ctx, actor, given)
}

// Verify checks the password and code of r for the user of actor and, for
// a session, records the re-authentication on it. A blocked IP or user is
// rate_limited before anything is verified; a wrong password or code is
// ErrReauthFailed and counts as a failure (kind reauth); a full password
// pool, and a ctx that ends while waiting for a slot of it, are server_busy
// and count nothing.
func (a *Reauthenticator) Verify(ctx context.Context, actor *Actor, r *Reauth) error {
	user := &actor.User
	if err := a.limits.CheckLogin(ctx, actor.IP, user.Email); err != nil {
		return err
	}
	ok, err := a.check(ctx, user, r)
	if err != nil {
		return err
	}
	if !ok {
		locked := a.limits.LoginFailed(ctx, actor.IP, user.Email, AuthKindReauth)
		a.report(ctx, ReauthResult{Actor: actor, Locked: locked})
		return ErrReauthFailed
	}
	a.limits.LoginSucceeded(user.Email)
	a.log.Success(actor.IP, AuthKindReauth, user.ID)
	if actor.IsSession() {
		if err := a.sessions.MarkReauth(ctx, actor.Session); err != nil {
			return err
		}
	}
	a.report(ctx, ReauthResult{Actor: actor, OK: true})
	return nil
}

// check reports whether the password and code of r are right for user. A
// full password pool, and a ctx that ends while waiting for a slot, are
// server_busy. A right password whose hash uses other parameters than the
// pool is hashed again under the same slot and stored once the code is
// right too; a failure to store it only logs a WARN.
func (a *Reauthenticator) check(ctx context.Context, user *models.User, r *Reauth) (bool, error) {
	password, err := security.NormalizePassword(r.Password)
	if err != nil {
		return false, nil
	}
	lease, err := a.passwords.Acquire(ctx)
	if err != nil {
		return false, passwordPoolError(err)
	}
	ok, rehash := lease.Verify(password, user.PasswordHash)
	newHash := ""
	if ok && rehash {
		newHash, err = lease.Hash(password)
	}
	lease.Release()
	if err != nil || !ok {
		return false, err
	}
	if user.TOTPEnabled {
		if a.VerifyTOTP == nil || r.TOTPCode == "" {
			return false, nil
		}
		if ok, err := a.VerifyTOTP(ctx, user, r.TOTPCode); err != nil || !ok {
			return false, err
		}
	}
	if newHash != "" {
		if _, err := models.ReplaceUserPasswordHash(ctx, a.sessions.db, user.ID, user.PasswordHash, newHash); err != nil {
			slog.Warn("failed to store the password hashed with the current parameters", "user_id", user.ID, "error", err)
		} else {
			user.PasswordHash = newHash
		}
	}
	return true, nil
}

// report gives r to OnResult when it is set.
func (a *Reauthenticator) report(ctx context.Context, r ReauthResult) {
	if a.OnResult != nil {
		a.OnResult(ctx, r)
	}
}
