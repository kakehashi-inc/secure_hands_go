package services

import (
	"log/slog"
	"net/netip"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
)

// Kinds of the lines of the auth log file.
const (
	AuthKindLogin  = "login"
	AuthKindTOTP   = "totp"
	AuthKindReauth = "reauth"
	AuthKindUnlock = "unlock"
	AuthKindAPIKey = "api_key"
	// AuthKindToken is the rate limit of unknown link tokens.
	AuthKindToken = "token"
	// AuthKindUploader is the rate limit of the upload sessions created
	// through the file request links.
	AuthKindUploader = "uploader"
	// AuthKindUploaderFiles is the rate limit of the uploader's operations
	// on the files sent through a file request link.
	AuthKindUploaderFiles = "uploader_files"
	// AuthKindPasswordReset is the rate limit of the password reset
	// requests.
	AuthKindPasswordReset = "password_reset"
)

// Messages of the lines of the auth log file.
const (
	authFailureMessage = "auth failure"
	authSuccessMessage = "auth success"
	rateLimitedMessage = "rate limited"
	twoFactorMessage   = "two-factor changed"
)

// Actions of the two-factor changed lines of the auth log file.
const (
	TwoFactorEnable  = "enable"
	TwoFactorDisable = "disable"
	TwoFactorReset   = "reset"
)

// AuthLog writes the authentication events to the auth log file as text
// lines that log-reading blockers can match: the full client IP, never a
// login ID or an email address.
type AuthLog struct {
	files *modules.LogFiles
	now   func() time.Time
	// reported limits the "rate limited" lines per IP and kind.
	reported *security.WindowLimiter
}

// NewAuthLog returns the auth log of files; nil files write nothing.
func NewAuthLog(files *modules.LogFiles) *AuthLog {
	return &AuthLog{files: files, now: time.Now, reported: security.NewWindowLimiter(security.RateLimitRecords)}
}

// Failure writes "WARN auth failure ip=<IP> kind=<kind>".
func (l *AuthLog) Failure(ip netip.Addr, kind string) {
	l.write(slog.LevelWarn, authFailureMessage, slog.String("ip", ip.String()), slog.String("kind", kind))
}

// Success writes "INFO auth success ip=<IP> kind=<kind> user_id=<ID>".
func (l *AuthLog) Success(ip netip.Addr, kind string, userID int64) {
	l.write(slog.LevelInfo, authSuccessMessage, slog.String("ip", ip.String()), slog.String("kind", kind),
		slog.Int64("user_id", userID))
}

// TwoFactorChanged writes "INFO two-factor changed user_id=<ID>
// action=<action>" (TwoFactorEnable, TwoFactorDisable or TwoFactorReset).
func (l *AuthLog) TwoFactorChanged(userID int64, action string) {
	l.write(slog.LevelInfo, twoFactorMessage, slog.Int64("user_id", userID), slog.String("action", action))
}

// RateLimited writes "WARN rate limited ip=<IP> kind=<kind>" when a limit
// starts, at most once per security.RateLimitLogInterval for the same IP and
// kind.
func (l *AuthLog) RateLimited(ip netip.Addr, kind string) {
	rule := security.WindowRule{Max: 1, Window: security.RateLimitLogInterval}
	if d, _ := l.reported.Allow(kind+" "+ip.String(), l.now(), rule); d > 0 {
		return
	}
	l.write(slog.LevelWarn, rateLimitedMessage, slog.String("ip", ip.String()), slog.String("kind", kind))
}

// write appends one line to the auth log file.
func (l *AuthLog) write(level slog.Level, msg string, attrs ...slog.Attr) {
	if l == nil || l.files == nil {
		return
	}
	l.files.WriteText(modules.LogAuth, level, msg, attrs...)
}
