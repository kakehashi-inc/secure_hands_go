package services

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/netip"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Rules of browser sessions.
const (
	// SessionRotateAfter is the age of a token after which the next request
	// with it replaces it.
	SessionRotateAfter = 12 * time.Hour
	// SessionPrevTokenGrace is how long the token replaced after
	// SessionRotateAfter is still accepted.
	SessionPrevTokenGrace = 60 * time.Second
	// SessionTouchInterval is the shortest interval between two records of
	// the last use (and moves of the idle deadline) of a session.
	SessionTouchInterval = 5 * time.Minute
	// SessionMFAPendingLifetime is the lifetime of a session waiting for its
	// second factor.
	SessionMFAPendingLifetime = 5 * time.Minute
	// TransientSessionIdle caps the idle lifetime of a session that is not
	// persistent: closing the browser drops only its cookie, and a browser
	// may restore the cookie or stay open.
	TransientSessionIdle = 12 * time.Hour
	// MaxUserSessions caps the sessions of a user, not counting those
	// waiting for their second factor; a login beyond it removes the least
	// recently used.
	MaxUserSessions = 50
	// MaxUserMFAPendingSessions caps the sessions of a user waiting for
	// their second factor.
	MaxUserMFAPendingSessions = 5
	// ReauthValidity is how long a re-authentication of a session covers
	// critical operations.
	ReauthValidity = 10 * time.Minute
	// sessionUserAgentRunes caps the recorded User-Agent of a session.
	sessionUserAgentRunes = 512
	// csrfSecretBytes is the size of the per-session secret of the CSRF
	// token.
	csrfSecretBytes = 32
	// csrfLabel starts the message of the CSRF token's MAC.
	csrfLabel = "csrf:"
)

// Sessions manages the browser sessions: the shs_ token of the session
// cookie (the database keeps only its SHA-256), its rotation, the idle and
// absolute deadlines, the states, the per-user caps and the CSRF token.
// Sessions are read from the database for each request; nothing is cached.
type Sessions struct {
	db       *sql.DB
	snapshot func(context.Context) *settings.Snapshot
	now      func() time.Time
	// csrfKey is the key of the purpose csrf of the current generation.
	csrfKey []byte
	// Kick, when set, receives the idle deadline of each new session (the
	// Kick of the expiry timer).
	Kick func(at int64)
	// Recompute, when set, is called after sessions were removed or a
	// deadline moved later, so that the expiry timer drops a deadline that
	// no longer exists (the Recompute of the expiry timer).
	Recompute func()
}

// recompute calls Recompute, when set.
func (s *Sessions) recompute() {
	if s != nil && s.Recompute != nil {
		s.Recompute()
	}
}

// NewSessions returns the sessions of db. The lifetimes and the recording
// of IP addresses are read from the settings returned by snapshot; the
// CSRF tokens use the purpose csrf of the current generation of keyring.
func NewSessions(db *sql.DB, keyring *encryption.Keyring, snapshot func(context.Context) *settings.Snapshot) (*Sessions, error) {
	key, err := keyring.Derive(encryption.PurposeCSRF)
	if err != nil {
		return nil, err
	}
	return &Sessions{db: db, snapshot: snapshot, now: time.Now, csrfKey: key}, nil
}

// lifetimes returns the idle and absolute lifetimes of a session: those of
// the settings, the idle one at most TransientSessionIdle unless the
// session is persistent.
func lifetimes(snap *settings.Snapshot, persistent bool) (idle, absolute int64) {
	idle, absolute = snap.Int(settings.SecuritySessionIdleHours)*3600, snap.Int(settings.SecuritySessionAbsoluteHours)*3600
	if !persistent {
		idle = min(idle, int64(TransientSessionIdle/time.Second))
	}
	return idle, absolute
}

// NewSession is a session to create when a password was verified.
type NewSession struct {
	UserID int64
	// State is the state of the new session (models.Session*).
	State string
	// Persistent keeps the login after the browser is closed.
	Persistent bool
	IP         netip.Addr
	UserAgent  string
}

// Create creates a session and returns its token, the session and the ids
// of the sessions of the user removed to keep the caps. A session waiting
// for its second factor lives SessionMFAPendingLifetime and counts against
// MaxUserMFAPendingSessions; any other session gets its lifetimes
// (lifetimes), counts against MaxUserSessions and is re-authenticated as of
// its creation.
func (s *Sessions) Create(ctx context.Context, n NewSession) (token string, sess models.Session, evicted []int64, err error) {
	snap := s.snapshot(ctx)
	now := s.now().Unix()
	token, hash, err := security.NewPrefixedToken(security.SessionTokenPrefix)
	if err != nil {
		return "", models.Session{}, nil, err
	}
	secret := make([]byte, csrfSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", models.Session{}, nil, err
	}
	mode := snap.String(settings.LogsIPMode)
	sess = models.Session{
		UserID: n.UserID, TokenHash: hash, State: n.State, CSRFSecret: secret,
		CreatedAt: now, RotatedAt: now, LastSeenAt: now, Persistent: n.Persistent,
		IP: RecordedIP(n.IP, mode), UserAgent: RecordedUserAgent(n.UserAgent, mode, sessionUserAgentRunes),
	}
	mfaPending := n.State == models.SessionMFAPending
	keep := MaxUserSessions - 1
	if mfaPending {
		end := now + int64(SessionMFAPendingLifetime/time.Second)
		sess.IdleExpiresAt, sess.AbsoluteExpiresAt = end, end
		keep = MaxUserMFAPendingSessions - 1
	} else {
		idle, absolute := lifetimes(snap, n.Persistent)
		sess.AbsoluteExpiresAt = now + absolute
		sess.IdleExpiresAt = min(now+idle, sess.AbsoluteExpiresAt)
		sess.ReauthAt = &now
	}
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		if evicted, err = models.TrimUserSessions(ctx, tx, n.UserID, mfaPending, keep); err != nil {
			return err
		}
		return models.InsertSession(ctx, tx, &sess)
	})
	if err != nil {
		return "", models.Session{}, nil, err
	}
	if s.Kick != nil {
		s.Kick(sess.IdleExpiresAt)
	}
	if len(evicted) > 0 {
		s.recompute()
	}
	return token, sess, evicted, nil
}

// SessionAuth is a valid session and its user.
type SessionAuth struct {
	Session models.Session
	User    models.User
	// Previous is set when the request used the previous token of the
	// session, within SessionPrevTokenGrace of its rotation.
	Previous bool
}

// Lookup returns the session of the cookie token and its user, reading
// without changing anything. A token of the wrong form (rejected before any
// hash or query), an unknown or expired token, a previous token after its
// grace and a deleted user are ErrUnauthenticated.
func (s *Sessions) Lookup(ctx context.Context, token string) (SessionAuth, error) {
	if !security.ValidPrefixedToken(security.SessionTokenPrefix, token) {
		return SessionAuth{}, ErrUnauthenticated
	}
	hash := security.TokenHash(token)
	sess, err := models.GetSessionByAnyTokenHash(ctx, s.db, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionAuth{}, ErrUnauthenticated
	}
	if err != nil {
		return SessionAuth{}, err
	}
	now := s.now().Unix()
	previous := sess.TokenHash != hash
	if previous && (sess.PrevTokenValidUntil == nil || now >= *sess.PrevTokenValidUntil) {
		return SessionAuth{}, ErrUnauthenticated
	}
	if now >= sess.IdleExpiresAt || now >= sess.AbsoluteExpiresAt {
		return SessionAuth{}, ErrUnauthenticated
	}
	user, err := models.GetUser(ctx, s.db, sess.UserID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && user.DeletedAt != nil) {
		return SessionAuth{}, ErrUnauthenticated
	}
	if err != nil {
		return SessionAuth{}, err
	}
	return SessionAuth{Session: sess, User: user, Previous: previous}, nil
}

// Alive reports whether the session id still exists and has passed neither
// its idle nor its absolute deadline, reading without changing anything.
func (s *Sessions) Alive(ctx context.Context, id int64) (bool, error) {
	sess, err := models.GetSession(ctx, s.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := s.now().Unix()
	return now < sess.IdleExpiresAt && now < sess.AbsoluteExpiresAt, nil
}

// Touch records a request of the session. At most once per
// SessionTouchInterval it records the last use of the session and the user
// and moves the idle deadline (never past the absolute one). A request with
// the current token at least SessionRotateAfter after the last rotation
// replaces the token, keeping the old one valid for SessionPrevTokenGrace,
// and returns the new token; otherwise, and when another request rotated
// first, it returns "".
func (s *Sessions) Touch(ctx context.Context, auth *SessionAuth) (newToken string, err error) {
	now := s.now().Unix()
	sess := &auth.Session
	if !auth.Previous && now-sess.RotatedAt >= int64(SessionRotateAfter/time.Second) {
		token, hash, err := security.NewPrefixedToken(security.SessionTokenPrefix)
		if err != nil {
			return "", err
		}
		until := now + int64(SessionPrevTokenGrace/time.Second)
		ok, err := models.RotateSessionToken(ctx, s.db, sess.ID, sess.TokenHash, hash, &until, now)
		if err != nil {
			return "", err
		}
		if ok {
			old := sess.TokenHash
			sess.PrevTokenHash, sess.PrevTokenValidUntil = &old, &until
			sess.TokenHash, sess.RotatedAt = hash, now
			newToken = token
		}
	}
	if now-sess.LastSeenAt >= int64(SessionTouchInterval/time.Second) {
		idle, _ := lifetimes(s.snapshot(ctx), sess.Persistent)
		if err := models.TouchSession(ctx, s.db, sess.ID, now, now+idle); err != nil {
			return newToken, err
		}
		if err := models.SetUserLastSeen(ctx, s.db, sess.UserID, now); err != nil {
			return newToken, err
		}
		sess.LastSeenAt = now
		sess.IdleExpiresAt = min(now+idle, sess.AbsoluteExpiresAt)
	}
	return newToken, nil
}

// CompleteLogin turns a session whose second factor was verified into a
// session in state: it replaces the token (the old one stops working at
// once), gives it its lifetimes (lifetimes) from now, records the
// re-authentication, and removes the least recently used sessions of the
// user beyond MaxUserSessions. It returns the new token and the removed
// ids; ErrUnauthenticated when another request changed the token or
// completed the login first.
func (s *Sessions) CompleteLogin(ctx context.Context, sess *models.Session, state string) (token string, evicted []int64, err error) {
	idle, absolute := lifetimes(s.snapshot(ctx), sess.Persistent)
	now := s.now().Unix()
	token, hash, err := security.NewPrefixedToken(security.SessionTokenPrefix)
	if err != nil {
		return "", nil, err
	}
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		ok, err := models.CompleteSessionLogin(ctx, tx, sess.ID, sess.TokenHash, hash, state, now, now+idle, now+absolute)
		if err != nil {
			return err
		}
		if !ok {
			return ErrUnauthenticated
		}
		evicted, err = models.TrimUserSessions(ctx, tx, sess.UserID, false, MaxUserSessions)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	sess.TokenHash, sess.PrevTokenHash, sess.PrevTokenValidUntil = hash, nil, nil
	sess.State, sess.RotatedAt, sess.LastSeenAt, sess.ReauthAt, sess.FailedAttempts = state, now, now, &now, 0
	sess.AbsoluteExpiresAt = now + absolute
	sess.IdleExpiresAt = min(now+idle, sess.AbsoluteExpiresAt)
	s.recompute()
	return token, evicted, nil
}

// Rotate replaces the token of the session, the old one stopping at once,
// and sets its state (a change of the user's own password), through q,
// which is the transaction of the change. It returns the new token and
// updates sess; ErrUnauthenticated when another request changed the token
// first.
func (s *Sessions) Rotate(ctx context.Context, q models.Querier, sess *models.Session, state string) (string, error) {
	now := s.now().Unix()
	token, hash, err := security.NewPrefixedToken(security.SessionTokenPrefix)
	if err != nil {
		return "", err
	}
	ok, err := models.RotateSessionToken(ctx, q, sess.ID, sess.TokenHash, hash, nil, now)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrUnauthenticated
	}
	if err := models.SetSessionState(ctx, q, sess.ID, state); err != nil {
		return "", err
	}
	sess.TokenHash, sess.PrevTokenHash, sess.PrevTokenValidUntil = hash, nil, nil
	sess.State, sess.RotatedAt = state, now
	return token, nil
}

// MarkReauth records a successful re-authentication of the session.
func (s *Sessions) MarkReauth(ctx context.Context, sess *models.Session) error {
	now := s.now().Unix()
	if err := models.SetSessionReauth(ctx, s.db, sess.ID, now); err != nil {
		return err
	}
	sess.ReauthAt = &now
	return nil
}

// ReauthValid reports whether the session was re-authenticated (or logged
// in) less than ReauthValidity ago.
func (s *Sessions) ReauthValid(sess *models.Session) bool {
	if sess.ReauthAt == nil {
		return false
	}
	age := s.now().Unix() - *sess.ReauthAt
	return age >= 0 && age < int64(ReauthValidity/time.Second)
}

// CSRFToken returns the CSRF token of the session:
// base64url(HMAC-SHA256(csrf key, "csrf:" || csrf_secret)) without padding.
// It stays the same when the session token is rotated.
func (s *Sessions) CSRFToken(sess *models.Session) string {
	mac := hmac.New(sha256.New, s.csrfKey)
	mac.Write([]byte(csrfLabel))
	mac.Write(sess.CSRFSecret)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyCSRF reports, in constant time, whether token is the CSRF token of
// the session.
func (s *Sessions) VerifyCSRF(sess *models.Session, token string) bool {
	return hmac.Equal([]byte(token), []byte(s.CSRFToken(sess)))
}

// inTx runs fn in a transaction of db (BEGIN IMMEDIATE) and commits it when
// fn succeeds.
func inTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
