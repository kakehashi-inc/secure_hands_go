package services

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// newTestLimits returns limits on clock with the default settings (10
// failures in 15 minutes), writing the auth log of a new data directory,
// and the path of its auth.log.
func newTestLimits(t *testing.T, clock *testClock) (*AuthLimits, string) {
	t.Helper()
	dir := t.TempDir()
	files := modules.OpenLogFiles(dir, slog.DiscardHandler, modules.LogAuth)
	t.Cleanup(files.Close)
	log := NewAuthLog(files)
	log.now = clock.now
	l := NewAuthLimits(func(context.Context) *settings.Snapshot { return settings.Defaults() }, log)
	l.now = clock.now
	return l, filepath.Join(dir, "logs", "auth", "auth.log")
}

// retryAfter returns the Retry-After of a rate_limited error, and 0 for nil.
func retryAfter(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeRateLimited || se.Status() != 429 || se.Params["retry_after"] != se.RetryAfter {
		t.Fatalf("error = %v, want rate_limited", err)
	}
	return se.RetryAfter
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestLoginLimits(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	l, authLog := newTestLimits(t, clock)
	ip := netip.MustParseAddr("2001:db8:1:2::1")
	sameNet := netip.MustParseAddr("2001:db8:1:2:ffff::9")

	for i := range 9 {
		if locked := l.LoginFailed(ctx, ip, "a@example.test", AuthKindLogin); locked {
			t.Fatalf("locked after %d failures", i+1)
		}
	}
	if err := l.CheckLogin(ctx, sameNet, "b@example.test"); err != nil {
		t.Errorf("CheckLogin below the limit = %v", err)
	}
	clock.t = clock.t.Add(time.Minute)
	if locked := l.LoginFailed(ctx, ip, "a@example.test", AuthKindTOTP); !locked {
		t.Error("the tenth failure did not lock the login ID")
	}
	// The /64 network of the IP and the login ID are blocked until the
	// window, started by the first failure, ends.
	if got := retryAfter(t, l.CheckLogin(ctx, sameNet, "")); got != 14*60 {
		t.Errorf("IP blocked for %d s, want %d", got, 14*60)
	}
	if got := retryAfter(t, l.CheckLogin(ctx, netip.MustParseAddr("192.0.2.1"), "a@example.test")); got != 14*60 {
		t.Errorf("login ID blocked for %d s", got)
	}
	if err := l.CheckLogin(ctx, netip.MustParseAddr("192.0.2.1"), "b@example.test"); err != nil {
		t.Errorf("another IP and ID = %v", err)
	}

	// unblock clears the records by login ID (normalized) and by IP.
	if n := l.Unblock(control.UnblockEmail, " A@Example.TEST "); n != 1 {
		t.Errorf("Unblock(email) = %d", n)
	}
	if err := l.CheckLogin(ctx, netip.MustParseAddr("192.0.2.1"), "a@example.test"); err != nil {
		t.Errorf("CheckLogin after unblocking the ID = %v", err)
	}
	if n := l.Unblock(control.UnblockIP, sameNet.String()); n != 1 {
		t.Errorf("Unblock(ip) = %d", n)
	}
	if err := l.CheckLogin(ctx, ip, ""); err != nil {
		t.Errorf("CheckLogin after unblocking the IP = %v", err)
	}
	if n := l.Unblock(control.UnblockIP, "192.0.2.200"); n != 0 {
		t.Errorf("Unblock of an unknown IP = %d", n)
	}

	// A success clears the failures of the login ID only.
	for range 9 {
		l.LoginFailed(ctx, netip.MustParseAddr("192.0.2.2"), "c@example.test", AuthKindLogin)
	}
	l.LoginSucceeded("c@example.test")
	if locked := l.LoginFailed(ctx, netip.MustParseAddr("192.0.2.3"), "c@example.test", AuthKindLogin); locked {
		t.Error("the failures of the login ID survived a success")
	}

	log := readFile(t, authLog)
	if n := strings.Count(log, " WARN auth failure ip=2001:db8:1:2::1 kind=login\n"); n != 9 {
		t.Errorf("%d login failure lines:\n%s", n, log)
	}
	for _, want := range []string{
		" WARN auth failure ip=2001:db8:1:2::1 kind=totp\n",
		" WARN rate limited ip=2001:db8:1:2::1 kind=login\n",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("auth.log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "example.test") {
		t.Errorf("auth.log holds a login ID:\n%s", log)
	}
}

func TestAPIKeyLimits(t *testing.T) {
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	l, authLog := newTestLimits(t, clock)
	ip := netip.MustParseAddr("192.0.2.5")

	for range security.APIKeyFailureLimit - 1 {
		l.APIKeyFailed(ip)
	}
	if err := l.CheckAPIKey(ip); err != nil {
		t.Errorf("CheckAPIKey below the limit = %v", err)
	}
	l.APIKeyFailed(ip)
	if got := retryAfter(t, l.CheckAPIKey(ip)); got != 600 {
		t.Errorf("API keys blocked for %d s, want 600", got)
	}
	clock.t = clock.t.Add(security.APIKeyFailureBlock)
	if err := l.CheckAPIKey(ip); err != nil {
		t.Errorf("CheckAPIKey after the block = %v", err)
	}
	log := readFile(t, authLog)
	if n := strings.Count(log, " WARN auth failure ip=192.0.2.5 kind=api_key\n"); n != security.APIKeyFailureLimit {
		t.Errorf("%d api_key failure lines", n)
	}
	if n := strings.Count(log, " WARN rate limited ip=192.0.2.5 kind=api_key\n"); n != 1 {
		t.Errorf("%d rate limited lines:\n%s", n, log)
	}

	// The request rate of a key: a burst, then the refill.
	for i := range security.APIKeyRequestBurst {
		if err := l.TakeAPIKeyRequest(7); err != nil {
			t.Fatalf("request %d = %v", i+1, err)
		}
	}
	if got := retryAfter(t, l.TakeAPIKeyRequest(7)); got != 1 {
		t.Errorf("Retry-After of an empty bucket = %d", got)
	}
	if err := l.TakeAPIKeyRequest(8); err != nil {
		t.Errorf("another key = %v", err)
	}

	// Lookups per user.
	if err := l.TakeLookup(3, security.LookupLimit-1); err != nil {
		t.Errorf("TakeLookup below the limit = %v", err)
	}
	if err := l.TakeLookup(3, 1); err != nil {
		t.Errorf("TakeLookup at the limit = %v", err)
	}
	if got := retryAfter(t, l.TakeLookup(3, 1)); got != 60 {
		t.Errorf("lookups blocked for %d s", got)
	}
}

func TestMailLimits(t *testing.T) {
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	l, authLog := newTestLimits(t, clock)
	ip := netip.MustParseAddr("192.0.2.6")

	// Password reset requests per address, then per IP; a blocked request
	// counts nothing.
	for i := range security.PasswordResetRecipientLimit {
		if err := l.TakePasswordReset(netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}), "a@example.test"); err != nil {
			t.Fatalf("request %d = %v", i+1, err)
		}
	}
	if got := retryAfter(t, l.TakePasswordReset(ip, "a@example.test")); got != 3600 {
		t.Errorf("address blocked for %d s", got)
	}
	for i := range security.PasswordResetIPLimit {
		if err := l.TakePasswordReset(ip, "user"+strconv.Itoa(i)+"@example.test"); err != nil {
			t.Fatalf("IP request %d = %v", i+1, err)
		}
	}
	if got := retryAfter(t, l.TakePasswordReset(ip, "b@example.test")); got != 3600 {
		t.Errorf("IP blocked for %d s", got)
	}
	if !strings.Contains(readFile(t, authLog), " WARN rate limited ip=192.0.2.6 kind=password_reset\n") ||
		strings.Contains(readFile(t, authLog), "example.test") {
		t.Errorf("auth.log:\n%s", readFile(t, authLog))
	}
	if n := l.Unblock(control.UnblockEmail, "A@example.test"); n != 1 {
		t.Errorf("Unblock(email) = %d", n)
	}
	if n := l.Unblock(control.UnblockIP, ip.String()); n != 1 {
		t.Errorf("Unblock(ip) = %d", n)
	}
	if err := l.TakePasswordReset(ip, "a@example.test"); err != nil {
		t.Errorf("after unblocking = %v", err)
	}

	// Code mails: one a minute and EmailCodeHourLimit an hour.
	for i := range security.EmailCodeHourLimit {
		if err := l.TakeEmailCode(9); err != nil {
			t.Fatalf("code %d = %v", i+1, err)
		}
		if got := retryAfter(t, l.TakeEmailCode(9)); i < security.EmailCodeHourLimit-1 && got != 60 {
			t.Errorf("code %d: next in %d s", i+1, got)
		}
		clock.t = clock.t.Add(security.EmailCodeInterval)
	}
	if got := retryAfter(t, l.TakeEmailCode(9)); got != 3600-5*60 {
		t.Errorf("codes blocked for %d s", got)
	}
	if err := l.TakeEmailCode(10); err != nil {
		t.Errorf("another user = %v", err)
	}

	// Test mails per user.
	for i := range security.TestMailLimit {
		if err := l.TakeTestMail(9); err != nil {
			t.Fatalf("test mail %d = %v", i+1, err)
		}
	}
	if retryAfter(t, l.TakeTestMail(9)) == 0 {
		t.Error("test mails not blocked")
	}
}

func TestAuthLogRateLimitedLines(t *testing.T) {
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	dir := t.TempDir()
	files := modules.OpenLogFiles(dir, slog.DiscardHandler, modules.LogAuth)
	t.Cleanup(files.Close)
	log := NewAuthLog(files)
	log.now = clock.now
	ip := netip.MustParseAddr("192.0.2.1")
	log.RateLimited(ip, AuthKindLogin)
	log.RateLimited(ip, AuthKindLogin)
	log.RateLimited(ip, AuthKindAPIKey)
	clock.t = clock.t.Add(security.RateLimitLogInterval)
	log.RateLimited(ip, AuthKindLogin)
	log.Success(ip, AuthKindLogin, 42)
	got := readFile(t, filepath.Join(dir, "logs", "auth", "auth.log"))
	if n := strings.Count(got, "WARN rate limited ip=192.0.2.1 kind=login\n"); n != 2 {
		t.Errorf("%d rate limited lines for login:\n%s", n, got)
	}
	if !strings.Contains(got, "WARN rate limited ip=192.0.2.1 kind=api_key\n") ||
		!strings.Contains(got, "INFO auth success ip=192.0.2.1 kind=login user_id=42\n") {
		t.Errorf("auth.log:\n%s", got)
	}

	// Without log files nothing is written.
	NewAuthLog(nil).Failure(ip, AuthKindLogin)
}

func TestRecordedIP(t *testing.T) {
	for _, tc := range []struct {
		ip, mode string
		want     string // "" for nil
	}{
		{"192.0.2.77", settings.IPModeFull, "192.0.2.77"},
		{"192.0.2.77", settings.IPModeTruncated, "192.0.2.0/24"},
		{"::ffff:192.0.2.77", settings.IPModeTruncated, "192.0.2.0/24"},
		{"2001:db8:aa:bb::1", settings.IPModeFull, "2001:db8:aa:bb::1"},
		{"2001:db8:aa:bb::1", settings.IPModeTruncated, "2001:db8:aa::/48"},
		{"fe80::1%eth0", settings.IPModeFull, "fe80::1"},
		{"192.0.2.77", settings.IPModeNone, ""},
	} {
		got := RecordedIP(netip.MustParseAddr(tc.ip), tc.mode)
		if (got == nil) != (tc.want == "") || (got != nil && *got != tc.want) {
			t.Errorf("RecordedIP(%s, %s) = %v, want %q", tc.ip, tc.mode, got, tc.want)
		}
	}
	if RecordedIP(netip.Addr{}, settings.IPModeFull) != nil {
		t.Error("an invalid address was recorded")
	}
	if got := RecordedUserAgent("a\x00b\xffc\u00e9d", settings.IPModeFull, 3); got == nil || *got != "abc" {
		t.Errorf("RecordedUserAgent = %v", got)
	}
	if RecordedUserAgent("agent", settings.IPModeNone, 10) != nil || RecordedUserAgent("\x01", settings.IPModeFull, 10) != nil {
		t.Error("RecordedUserAgent kept a value it should drop")
	}
}
