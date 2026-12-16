package workers

import (
	"errors"
	"net/http"

	"secure_hands/app/modules/services"
)

// handleVerifyTOTP serves POST /api/v1/auth/totp, the second step of the
// login: the session gets the cookie of its new token. A session that the
// wrong codes removed loses its cookie.
func (c *core) handleVerifyTOTP(w http.ResponseWriter, r *http.Request) {
	var in services.TOTPInput
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	actor := actorOf(r)
	token, err := c.totp.VerifyLogin(r.Context(), actor, in)
	if errors.Is(err, services.ErrUnauthenticated) {
		c.clearSessionCookie(w)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	sess := actor.Session
	c.setSessionCookie(w, token, sess.AbsoluteExpiresAt)
	writeAPI(w, r, http.StatusOK, services.LoginResult{State: sess.State, CSRFToken: c.sessions.CSRFToken(sess)})
}

// handleStartTOTPSetup serves POST /api/v1/me/totp/setup.
func (c *core) handleStartTOTPSetup(w http.ResponseWriter, r *http.Request) {
	var in services.ReauthOnly
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	setup, err := c.totp.Setup(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, setup, err)
}

// handleEnableTOTP serves POST /api/v1/me/totp/enable; a session gets the
// cookie of its new token.
func (c *core) handleEnableTOTP(w http.ResponseWriter, r *http.Request) {
	var in services.TOTPEnableInput
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	actor := actorOf(r)
	codes, token, err := c.totp.Enable(r.Context(), actor, in)
	if err == nil && token != "" {
		c.setSessionCookie(w, token, actor.Session.AbsoluteExpiresAt)
	}
	writeResult(w, r, http.StatusOK, codes, err)
}

// handleDisableTOTP serves POST /api/v1/me/totp/disable.
func (c *core) handleDisableTOTP(w http.ResponseWriter, r *http.Request) {
	var in services.ReauthOnly
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.totp.Disable(r.Context(), actorOf(r), in))
}

// handleRegenerateRecoveryCodes serves POST /api/v1/me/totp/recovery-codes.
func (c *core) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var in services.ReauthOnly
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	codes, err := c.totp.RegenerateRecoveryCodes(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, codes, err)
}

// handleResetUserTOTP serves POST /api/v1/users/{id}/totp-reset.
func (c *core) handleResetUserTOTP(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.totp.Reset(r.Context(), actorOf(r), id))
}
