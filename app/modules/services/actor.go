package services

import (
	"net/netip"
	"slices"

	"secure_hands/app/models"
	"secure_hands/app/modules/settings"
)

// Actor is who runs an operation: the authenticated user of a request and
// how the request authenticated (a browser session or an API key), or the
// CLI in local mode. The user and the session are read from the database
// for each request.
type Actor struct {
	User models.User
	// Session is the browser session; nil for an API key.
	Session *models.Session
	// APIKey is the API key; nil for a session.
	APIKey *models.APIKey
	// Scopes are the scopes of the API key; nil for a session.
	Scopes []string
	// Local is set for the CLI in local mode: there is no user, the actor
	// has every right of an administrator and never re-authenticates.
	Local bool
	// Permissions are the effective permissions of the user (all of them
	// for an administrator) and GroupIDs the ids of the groups the user
	// belongs to (LoadAccess).
	Permissions []string
	GroupIDs    []int64
	// IP is the client IP of the request and UserAgent its User-Agent.
	IP        netip.Addr
	UserAgent string
	// HeaderReauth is the re-authentication sent in the X-SH-Reauth header
	// of an API key request; nil without one.
	HeaderReauth *Reauth
}

// LocalActor returns the actor of the CLI in local mode.
func LocalActor() *Actor {
	return &Actor{Local: true}
}

// IsSession reports whether the request authenticated with a session.
func (a *Actor) IsSession() bool {
	return a.Session != nil
}

// IsAdmin reports whether the actor has the rights of an administrator: the
// CLI in local mode or a user with the role admin.
func (a *Actor) IsAdmin() bool {
	return a.Local || a.User.Role == models.RoleAdmin
}

// Has reports whether the actor holds the effective permission perm.
func (a *Actor) Has(perm string) bool {
	return a.Local || slices.Contains(a.Permissions, perm)
}

// HasScope reports whether the request may use scope: always for a session
// and the CLI in local mode, and for an API key when the key has it.
func (a *Actor) HasScope(scope string) bool {
	return a.APIKey == nil || slices.Contains(a.Scopes, scope)
}

// IsSelf reports whether the user with id is the user of the actor.
func (a *Actor) IsSelf(id int64) bool {
	return !a.Local && a.User.ID == id
}

// State returns the state of the request: mfa_pending for a session
// waiting for its second factor, and otherwise the state that UserState
// gives the user as read for the request, so that a change of
// security.totp_policy, of the role or of the two-factor authentication of
// the user applies to its sessions and API keys at their next request.
func (a *Actor) State(snap *settings.Snapshot) string {
	if a.Session != nil && a.Session.State == models.SessionMFAPending {
		return a.Session.State
	}
	return UserState(snap, &a.User)
}

// UserState returns the state that a user who proved the password (and the
// second factor, when enabled) is in: password_change_required while the
// user must change the password, then totp_enrollment_required while the
// policy security.totp_policy requires two-factor authentication of the
// user and it is not enabled, and active otherwise.
func UserState(snap *settings.Snapshot, user *models.User) string {
	if user.MustChangePassword {
		return models.SessionPasswordChangeRequired
	}
	if !user.TOTPEnabled && TOTPRequired(snap, user) {
		return models.SessionTOTPEnrollmentRequired
	}
	return models.SessionActive
}

// TOTPRequired reports whether the policy security.totp_policy requires
// two-factor authentication of user: all users, administrators only, or
// nobody.
func TOTPRequired(snap *settings.Snapshot, user *models.User) bool {
	switch snap.String(settings.SecurityTOTPPolicy) {
	case settings.TOTPAll:
		return true
	case settings.TOTPAdmins:
		return user.Role == models.RoleAdmin
	}
	return false
}
