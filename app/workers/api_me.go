package workers

import (
	"net/http"

	"secure_hands/app/modules/services"
)

// handleGetMe serves GET /api/v1/me with the ETag of the account.
func (c *core) handleGetMe(w http.ResponseWriter, r *http.Request) {
	me, err := c.users.GetMe(r.Context(), actorOf(r))
	c.writeMe(w, r, me, err)
}

// handleUpdateMe serves PATCH /api/v1/me.
func (c *core) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	var in services.MeUpdate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	me, err := c.users.UpdateMe(r.Context(), actorOf(r), in, ifMatch(r))
	c.writeMe(w, r, me, err)
}

// writeMe answers r with the account me and its ETag, or with err.
func (c *core) writeMe(w http.ResponseWriter, r *http.Request, me services.Me, err error) {
	if err == nil {
		setETag(w, me.RowVersion)
	}
	writeResult(w, r, http.StatusOK, me, err)
}

// handleChangeMyPassword serves POST /api/v1/me/password; a session gets
// the cookie of its new token.
func (c *core) handleChangeMyPassword(w http.ResponseWriter, r *http.Request) {
	var in services.PasswordChange
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	actor := actorOf(r)
	token, err := c.users.ChangePassword(r.Context(), actor, in)
	if err == nil && token != "" {
		c.setSessionCookie(w, token, actor.Session.AbsoluteExpiresAt)
	}
	writeNoContent(w, r, err)
}

// handleRequestEmailChange serves POST /api/v1/me/email-change.
func (c *core) handleRequestEmailChange(w http.ResponseWriter, r *http.Request) {
	var in services.EmailChangeInput
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	pending, err := c.users.RequestEmailChange(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, pending, err)
}

// handleVerifyEmailChange serves POST /api/v1/me/email-change/verify with
// the account and its new ETag.
func (c *core) handleVerifyEmailChange(w http.ResponseWriter, r *http.Request) {
	var in services.EmailChangeVerify
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	me, err := c.users.VerifyEmailChange(r.Context(), actorOf(r), in)
	c.writeMe(w, r, me, err)
}

// handleCancelEmailChange serves DELETE /api/v1/me/email-change.
func (c *core) handleCancelEmailChange(w http.ResponseWriter, r *http.Request) {
	writeNoContent(w, r, c.users.CancelEmailChange(r.Context(), actorOf(r)))
}

// handleListMySessions serves GET /api/v1/me/sessions.
func (c *core) handleListMySessions(w http.ResponseWriter, r *http.Request) {
	list, err := c.users.ListMySessions(r.Context(), actorOf(r))
	writeResult(w, r, http.StatusOK, list, err)
}

// handleRevokeMySession serves DELETE /api/v1/me/sessions/{id}.
func (c *core) handleRevokeMySession(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	current, err := c.users.RevokeMySession(r.Context(), actorOf(r), id)
	c.revoked(w, r, current, err)
}

// handleRevokeMySessions serves DELETE /api/v1/me/sessions.
func (c *core) handleRevokeMySessions(w http.ResponseWriter, r *http.Request) {
	current, err := c.users.RevokeMySessions(r.Context(), actorOf(r), false)
	c.revoked(w, r, current, err)
}

// handleRevokeOtherSessions serves POST /api/v1/me/sessions/revoke-others.
func (c *core) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	current, err := c.users.RevokeMySessions(r.Context(), actorOf(r), true)
	c.revoked(w, r, current, err)
}

// revoked answers a removal of sessions with 204, deleting the cookie when
// the session of the request was removed, or with err.
func (c *core) revoked(w http.ResponseWriter, r *http.Request, current bool, err error) {
	if err == nil && current {
		c.clearSessionCookie(w)
	}
	writeNoContent(w, r, err)
}
