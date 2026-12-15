package workers

import (
	"net/http"

	"secure_hands/app/modules/services"
)

// handleLogin serves POST /api/v1/auth/login: it checks the address and the
// password, sets the cookie of the new session and answers its state and
// CSRF token.
func (c *core) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in services.LoginInput
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	token, sess, err := c.auth.Login(r.Context(), in, recordOf(r).ip, r.UserAgent())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	c.setSessionCookie(w, token, sess.AbsoluteExpiresAt)
	writeAPI(w, r, http.StatusOK, services.LoginResult{State: sess.State, CSRFToken: c.sessions.CSRFToken(&sess)})
}

// handleLogout serves POST /api/v1/auth/logout: it removes the session,
// deletes the cookie and asks the browser to drop its cache.
func (c *core) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := c.auth.Logout(r.Context(), actorOf(r)); err != nil {
		writeServiceError(w, r, err)
		return
	}
	c.clearSessionCookie(w)
	w.Header().Set("Clear-Site-Data", `"cache"`)
	w.WriteHeader(http.StatusNoContent)
}

// handleReauth serves POST /api/v1/auth/reauth: the password (and code) of
// the user of the session cover critical operations for the next
// services.ReauthValidity.
func (c *core) handleReauth(w http.ResponseWriter, r *http.Request) {
	var in services.Reauth
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	if in.Password == "" {
		writeServiceError(w, r, services.Invalid(services.Field("password", services.RuleRequired)))
		return
	}
	writeNoContent(w, r, c.reauth.Verify(r.Context(), actorOf(r), &in))
}
