package workers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// csrfHeader carries the CSRF token of the session on requests that change
// state.
const csrfHeader = "X-CSRF-Token"

// apiKeyAuth authenticates an API key of the right form and returns the key
// and its user. A key that cannot be used is a *services.Error with code
// unauthenticated (services.UnauthenticatedKey).
type apiKeyAuth func(ctx context.Context, key string) (models.APIKey, models.User, error)

// initAuth prepares the authentication of the public listener: the client
// IP from the trusted proxies of snap (the settings read at start), the
// auth log and the audit log in files, the rate limits, the sessions and
// their CSRF tokens from keyring, the re-authentication (recorded in the
// audit log), the login, the account operations, the two-factor
// authentication (secrets encrypted with keyring), the group operations, the
// API keys (authenticated with keyring), the settings (secrets encrypted
// with keyring), the mails (to the public URL of the start, with the SMTP
// password decrypted with keyring) and the password resets, the logs, the
// status page and the change notifications of the audited changes and of
// each new settings revision. The control command unblock clears the login
// failures and the password reset requests it holds.
func (c *core) initAuth(keyring *encryption.Keyring, snap *settings.Snapshot, files *modules.LogFiles) error {
	sessions, err := services.NewSessions(c.db, keyring, c.settings.Snapshot)
	if err != nil {
		return err
	}
	c.clientIPs = security.NewClientIPResolver(snap.Prefixes(settings.ServerTrustedProxies))
	c.authLog = services.NewAuthLog(files)
	c.limits = services.NewAuthLimits(c.settings.Snapshot, c.authLog)
	c.sessions = sessions
	c.reauth = services.NewReauthenticator(sessions, c.limits, c.authLog)
	c.events = services.NewEvents(c.db)
	audit := services.NewAudit(c.settings.Snapshot, files)
	audit.Events = c.events
	c.auth = services.NewAuth(c.db, c.settings.Snapshot, sessions, c.limits, c.authLog, audit)
	c.reauth.OnResult = c.auth.RecordReauth
	c.users = services.NewUsers(c.db, c.settings.Snapshot, sessions, c.reauth, c.limits, audit)
	c.totp = services.NewTOTP(c.users, keyring, c.authLog)
	c.reauth.VerifyTOTP = c.totp.VerifyCode
	c.groups = services.NewGroups(c.users)
	c.keys = services.NewAPIKeys(c.users, keyring)
	c.apiKeys = c.keys.Authenticate
	store, err := storage.OpenLocal(c.dataDir)
	if err != nil {
		return err
	}
	c.store = store
	c.files = services.NewFiles(c.users, store, keyring)
	c.files.AuthLog = c.authLog
	c.storages = services.NewStorage(c.files)
	c.users.UploadsAborted = c.files.RequestSweep
	c.users.ItemsChanged = c.files.Reschedule
	c.admin = services.NewSettings(c.users, keyring)
	c.admin.Saved = c.settingsSaved
	c.mailer = services.NewMailer(c.settings.Snapshot, keyring, c.startSettings[settings.ServerPublicURL])
	c.users.Mailer, c.users.Keyring = c.mailer, keyring
	c.resets = services.NewPasswordResets(c.users, c.mailer, c.files)
	c.resets.VerifySecondFactor = c.totp.VerifySecondFactor
	c.logs = services.NewLogs(c.users)
	c.statusPage = services.NewStatusPage(c.users, c.storages, c.dataDir, c.startSettings[settings.ServerPublicURL], c.startTime)
	c.statusPage.LogFiles = files
	c.statusPage.RestartPending = c.restartPending
	c.statusPage.Mail = c.mailer.Counters
	c.settings.OnChange(func() {
		c.events.Publish(context.Background(), services.Event{Kind: services.EventSettingsChanged})
	})
	c.unblock = c.limits.Unblock
	return nil
}

// actorOf returns the authenticated user of r; nil on routes without
// authentication.
func actorOf(r *http.Request) *services.Actor {
	return recordOf(r).actor
}

// authenticate checks the authentication that rt requires and answers the
// request when it fails. Public routes and the routes outside the API need
// none; an API route without an auth kind is refused. A request with an
// Authorization header is authenticated by its API key only, and its
// cookies are never read; any other request by the session cookie. It
// reports whether the request may go on, with the actor in the request
// record.
func (c *core) authenticate(w http.ResponseWriter, r *http.Request, rt route, api bool) bool {
	switch {
	case rt.auth == authPublic || (rt.auth == authNone && !api):
		return true
	case rt.auth == authNone:
		writeServiceError(w, r, services.ErrUnauthenticated)
		return false
	}
	rec := recordOf(r)
	var err error
	if values, ok := r.Header["Authorization"]; ok {
		rec.actor, err = c.authenticateKey(r.Context(), values, rec)
	} else {
		rec.actor, err = c.authenticateSession(w, r, rt, rec)
	}
	if err == nil {
		err = services.LoadAccess(r.Context(), c.db, rec.actor)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return false
	}
	rec.actor.IP, rec.actor.UserAgent = rec.ip, r.UserAgent()
	return true
}

// authenticateKey authenticates the Bearer API key of the Authorization
// header values. While the IP is blocked for failed API keys every key is
// rate_limited; a header that is not one Bearer key of the right form
// (prefix, length and checksum) is unauthenticated without a database
// lookup. Unusable keys count as failures of the IP. A usable key takes a
// request from its rate limit, and its scopes are read.
func (c *core) authenticateKey(ctx context.Context, values []string, rec *requestRecord) (*services.Actor, error) {
	if err := c.limits.CheckAPIKey(rec.ip); err != nil {
		return nil, err
	}
	key, ok := bearerToken(values)
	if !ok || !security.ValidAPIKey(key) || c.apiKeys == nil {
		c.limits.APIKeyFailed(rec.ip)
		return nil, services.UnauthenticatedKey(services.ReasonKeyInvalid)
	}
	k, user, err := c.apiKeys(ctx, key)
	if err != nil {
		var se *services.Error
		if errors.As(err, &se) && se.Code == services.CodeUnauthenticated {
			c.limits.APIKeyFailed(rec.ip)
		}
		return nil, err
	}
	if err := c.limits.TakeAPIKeyRequest(k.ID); err != nil {
		return nil, err
	}
	scopes, err := models.ListAPIKeyScopes(ctx, c.db, k.ID)
	if err != nil {
		return nil, err
	}
	return &services.Actor{User: user, APIKey: &k, Scopes: scopes}, nil
}

// bearerToken returns the token of a single Authorization header value
// "Bearer <token>" (the scheme in any case).
func bearerToken(values []string) (string, bool) {
	if len(values) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return token, true
}

// authenticateSession authenticates the session cookie of r. A cookie of
// an unknown or expired session is deleted with the 401. A session waiting
// for its second factor counts as no session unless rt accepts the state
// mfa_pending.
func (c *core) authenticateSession(w http.ResponseWriter, r *http.Request, rt route, rec *requestRecord) (*services.Actor, error) {
	cookie, err := r.Cookie(c.site.sessionCookieName())
	if err != nil || cookie.Value == "" {
		return nil, services.ErrUnauthenticated
	}
	auth, err := c.sessions.Lookup(r.Context(), cookie.Value)
	if errors.Is(err, services.ErrUnauthenticated) {
		c.clearSessionCookie(w)
	}
	if err != nil {
		return nil, err
	}
	if auth.Session.State == models.SessionMFAPending && !rt.states.has(stateMFAPending) {
		return nil, services.ErrUnauthenticated
	}
	rec.session = &auth
	return &services.Actor{User: auth.User, Session: &auth.Session}, nil
}

// authorizeRequest applies, after the body rule, the rules of an
// authenticated request and answers the request when one fails. In this
// order: the CSRF token of a session request that changes state (403
// csrf_failed); a session-only route with an API key (403
// session_required); the state of the request against rt.states (403
// password_change_required or totp_enrollment_required); the scopes of an
// API key against rt.scopes (403 insufficient_scope); the X-SH-Reauth
// header, which only API key requests to routes of reauthHeader may send
// (400 bad_request otherwise, and for a value that cannot be read). Then
// it records the use of the session, sending the new cookie when the token
// was rotated, unless rt is passive, or the use of the API key. It reports
// whether the request may go on.
func (c *core) authorizeRequest(w http.ResponseWriter, r *http.Request, rt route) bool {
	rec := recordOf(r)
	actor := rec.actor
	if actor == nil {
		return true
	}
	if err := c.checkActor(r, rt, actor); err != nil {
		writeServiceError(w, r, err)
		return false
	}
	if actor.APIKey != nil && c.keys != nil {
		if err := c.keys.Touch(r.Context(), actor.APIKey); err != nil {
			slog.Warn("failed to record the use of an API key", "route", r.Pattern, "error", err)
		}
	}
	if rec.session != nil && !rt.passive {
		token, err := c.sessions.Touch(r.Context(), rec.session)
		if token != "" {
			c.setSessionCookie(w, token, &rec.session.Session)
		}
		if err != nil {
			slog.Warn("failed to record the use of a session", "route", r.Pattern, "error", err)
		}
	}
	return true
}

// checkActor returns the first rule of authorizeRequest that the request
// of actor breaks, and records a readable X-SH-Reauth on actor.
func (c *core) checkActor(r *http.Request, rt route, actor *services.Actor) error {
	if actor.IsSession() {
		if changesState(r.Method) && !c.sessions.VerifyCSRF(actor.Session, r.Header.Get(csrfHeader)) {
			return services.ErrCSRFFailed
		}
	} else if rt.auth == authSession {
		return services.ErrSessionRequired
	}
	switch actor.State(c.settings.Snapshot(r.Context())) {
	case models.SessionPasswordChangeRequired:
		if !rt.states.has(statePasswordChange) {
			return services.ErrPasswordChangeRequired
		}
	case models.SessionTOTPEnrollmentRequired:
		if !rt.states.has(stateTOTPEnrollment) {
			return services.ErrTOTPEnrollmentRequired
		}
	}
	if len(rt.scopes) > 0 && !slices.ContainsFunc(rt.scopes, actor.HasScope) {
		return services.InsufficientScope(rt.scopes[0])
	}
	values := r.Header.Values(services.ReauthHeader)
	if len(values) == 0 {
		return nil
	}
	if actor.IsSession() || rt.reauth != reauthHeader || len(values) != 1 {
		return services.ErrBadReauth
	}
	reauth, err := services.ParseReauthHeader(values[0])
	if err != nil {
		return err
	}
	actor.HeaderReauth = reauth
	return nil
}

// changesState reports whether method changes state: POST, PUT, PATCH and
// DELETE.
func changesState(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// clearSessionCookie deletes the session cookie.
func (c *core) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, c.site.sessionCookie("", -1))
}

// setSessionCookie sends the cookie of sess holding token: kept until the
// absolute deadline for a persistent session, until the browser is closed
// for any other.
func (c *core) setSessionCookie(w http.ResponseWriter, token string, sess *models.Session) {
	maxAge := int64(0)
	if sess.Persistent {
		maxAge = max(sess.AbsoluteExpiresAt-timeNow().Unix(), 1)
	}
	http.SetCookie(w, c.site.sessionCookie(token, int(maxAge)))
}

// writeServiceError answers a request with err: the status, code, message
// and params of a *services.Error, with Retry-After when it has one; 503
// server_busy with Retry-After 1 and a WARN line for SQLITE_BUSY; and 500
// internal_error with an ERROR log line for any other error. A request
// whose context has ended (the client closed the connection or reset the
// stream) gets no answer and no log line, since no one reads them.
func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return
	}
	var se *services.Error
	if models.IsBusy(err) {
		slog.Warn("database busy", "method", r.Method, "route", r.Pattern)
		se = services.ServerBusy(1)
	} else if !errors.As(err, &se) {
		slog.Error("request failed", "method", r.Method, "route", r.Pattern, "error", err)
		writeError(w, http.StatusInternalServerError, services.CodeInternalError, "internal error")
		return
	}
	if se.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(se.RetryAfter))
	}
	params := se.Params
	if params == nil {
		params = map[string]any{}
	}
	writeJSON(w, se.Status(), control.ErrorBody{Error: control.ErrorDetail{Code: se.Code, Message: se.Message, Params: params}})
}
