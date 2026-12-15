package services

import (
	"context"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules/control"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// AuthLimits holds the rate limits of authentication in memory (lost on
// restart): failed logins per IP and per login ID, failed API key
// authentications per IP, the request rate of each API key and the user and
// group lookups per user. Each kind keeps at most security.RateLimitRecords
// records; nothing runs while the server is idle.
type AuthLimits struct {
	snapshot func(context.Context) *settings.Snapshot
	log      *AuthLog
	now      func() time.Time

	loginIPs       *security.WindowLimiter
	loginIDs       *security.WindowLimiter
	apiKeyFailures *security.WindowLimiter
	apiKeyRequests *security.TokenBuckets
	lookups        *security.WindowLimiter
}

// NewAuthLimits returns the limits; the login limit is read from the
// settings returned by snapshot, and log receives the auth log lines.
func NewAuthLimits(snapshot func(context.Context) *settings.Snapshot, log *AuthLog) *AuthLimits {
	return &AuthLimits{
		snapshot:       snapshot,
		log:            log,
		now:            time.Now,
		loginIPs:       security.NewWindowLimiter(security.RateLimitRecords),
		loginIDs:       security.NewWindowLimiter(security.RateLimitRecords),
		apiKeyFailures: security.NewWindowLimiter(security.RateLimitRecords),
		apiKeyRequests: security.NewTokenBuckets(security.RateLimitRecords, security.APIKeyRequestRate, security.APIKeyRequestBurst),
		lookups:        security.NewWindowLimiter(security.RateLimitRecords),
	}
}

// loginRule is the login limit of the current settings.
func (l *AuthLimits) loginRule(ctx context.Context) security.WindowRule {
	snap := l.snapshot(ctx)
	return security.WindowRule{
		Max:    int(snap.Int(settings.SecurityLoginMaxFailures)),
		Window: time.Duration(snap.Int(settings.SecurityLoginWindowMinutes)) * time.Minute,
	}
}

var (
	apiKeyFailureRule = security.WindowRule{
		Max: security.APIKeyFailureLimit, Window: security.APIKeyFailureWindow, Block: security.APIKeyFailureBlock,
	}
	lookupRule = security.WindowRule{Max: security.LookupLimit, Window: security.LookupWindow}
)

// CheckLogin returns a rate_limited Error when the IP or the login ID (the
// normalized email address; "" for input that is not one) is blocked. It
// runs before any password is verified.
func (l *AuthLimits) CheckLogin(ctx context.Context, ip netip.Addr, loginID string) error {
	rule, now := l.loginRule(ctx), l.now()
	wait := l.loginIPs.Blocked(security.IPKey(ip), now, rule)
	if loginID != "" {
		wait = max(wait, l.loginIDs.Blocked(loginID, now, rule))
	}
	if wait > 0 {
		return RateLimited(security.RetryAfterSeconds(wait))
	}
	return nil
}

// LoginFailed counts a failed password, second factor or re-authentication
// (kind) on the IP and on the login ID ("" counts the IP only) and writes
// the auth failure line, and the rate limited line when a limit starts.
// locked reports that the login ID became blocked.
func (l *AuthLimits) LoginFailed(ctx context.Context, ip netip.Addr, loginID, kind string) (locked bool) {
	rule, now := l.loginRule(ctx), l.now()
	l.log.Failure(ip, kind)
	started := l.loginIPs.Add(security.IPKey(ip), now, rule)
	if loginID != "" {
		locked = l.loginIDs.Add(loginID, now, rule)
	}
	if started || locked {
		l.log.RateLimited(ip, AuthKindLogin)
	}
	return locked
}

// LoginSucceeded clears the failures of the login ID; those of the IP stay
// until their window ends.
func (l *AuthLimits) LoginSucceeded(loginID string) {
	l.loginIDs.Clear(loginID)
}

// CheckAPIKey returns a rate_limited Error while API key authentication is
// blocked for the IP.
func (l *AuthLimits) CheckAPIKey(ip netip.Addr) error {
	if wait := l.apiKeyFailures.Blocked(security.IPKey(ip), l.now(), apiKeyFailureRule); wait > 0 {
		return RateLimited(security.RetryAfterSeconds(wait))
	}
	return nil
}

// APIKeyFailed counts a failed API key authentication from the IP and
// writes the auth failure line, and the rate limited line when the block
// starts.
func (l *AuthLimits) APIKeyFailed(ip netip.Addr) {
	l.log.Failure(ip, AuthKindAPIKey)
	if l.apiKeyFailures.Add(security.IPKey(ip), l.now(), apiKeyFailureRule) {
		l.log.RateLimited(ip, AuthKindAPIKey)
	}
}

// TakeAPIKeyRequest takes one request from the token bucket of the API key
// and returns a rate_limited Error (Retry-After 1) when it is empty.
func (l *AuthLimits) TakeAPIKeyRequest(keyID int64) error {
	if !l.apiKeyRequests.Take(strconv.FormatInt(keyID, 10), l.now()) {
		return RateLimited(1)
	}
	return nil
}

// TakeLookup counts n lookups of the user (user and group lookups and email
// addresses resolved for users other than administrators) and returns a
// rate_limited Error once the limit is reached.
func (l *AuthLimits) TakeLookup(userID int64, n int) error {
	key, now := strconv.FormatInt(userID, 10), l.now()
	for range n {
		if wait, _ := l.lookups.Allow(key, now, lookupRule); wait > 0 {
			return RateLimited(security.RetryAfterSeconds(wait))
		}
	}
	return nil
}

// Unblock clears the login failures of a login ID (kind email) or of an IP
// (kind ip; the /64 network of an IPv6 address) and returns how many
// records it cleared.
func (l *AuthLimits) Unblock(kind, value string) int {
	cleared := false
	switch kind {
	case control.UnblockEmail:
		id, err := mail.NormalizeAddress(value)
		if err != nil {
			id = strings.ToLower(strings.TrimSpace(value))
		}
		cleared = l.loginIDs.Clear(id)
	case control.UnblockIP:
		if ip, err := netip.ParseAddr(value); err == nil {
			cleared = l.loginIPs.Clear(security.IPKey(ip))
		}
	}
	if cleared {
		return 1
	}
	return 0
}
