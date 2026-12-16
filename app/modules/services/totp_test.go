package services

import (
	"context"
	"encoding/base32"
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// recoveryCodeShape is the shown form of a recovery code.
var recoveryCodeShape = regexp.MustCompile(`^[a-z2-7]{5}-[a-z2-7]{5}-[a-z2-7]{5}-[a-z2-7]{5}-[a-z2-7]{6}$`)

// totpFixture runs two-factor authentication over the account fixture.
type totpFixture struct {
	*accountFixture
	totp *TOTP
}

func newTOTPFixture(t *testing.T) *totpFixture {
	t.Helper()
	f := newAccountFixture(t)
	k, err := encryption.Generate(f.clock.t)
	if err != nil {
		t.Fatal(err)
	}
	tp := NewTOTP(f.users, k, f.limits.log)
	tp.now = f.clock.now
	f.reauth.VerifyTOTP = tp.VerifyCode
	return &totpFixture{accountFixture: f, totp: tp}
}

// setupSecret decodes the base32 secret of a setup.
func setupSecret(t *testing.T, s TOTPSetup) []byte {
	t.Helper()
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s.Secret)
	if err != nil || len(secret) != security.TOTPSecretBytes {
		t.Fatalf("secret %q: %v", s.Secret, err)
	}
	return secret
}

// codeAt returns the code of secret at the fixture's clock moved by steps
// periods.
func (f *totpFixture) codeAt(secret []byte, steps int64) string {
	return security.TOTPCode(secret, security.TOTPStep(f.clock.t)+steps)
}

// enroll turns on two-factor authentication of user through a new session
// and returns its secret and recovery codes; the clock then moves to the
// next period so that a new code can be used.
func (f *totpFixture) enroll(t *testing.T, user models.User) ([]byte, []string) {
	t.Helper()
	ctx := context.Background()
	actor := f.session(t, user)
	setup, err := f.totp.Setup(ctx, actor, ReauthOnly{})
	if err != nil {
		t.Fatalf("Setup = %v", err)
	}
	if actor.User, err = models.GetUser(ctx, f.db, user.ID); err != nil {
		t.Fatal(err)
	}
	secret := setupSecret(t, setup)
	codes, _, err := f.totp.Enable(ctx, actor, TOTPEnableInput{Code: set(f.codeAt(secret, 0))})
	if err != nil {
		t.Fatalf("Enable = %v", err)
	}
	f.clock.t = f.clock.t.Add(security.TOTPPeriod)
	return secret, codes.RecoveryCodes
}

// pending logs user in with the password and returns the actor of the
// session that waits for the second factor.
func (f *totpFixture) pending(t *testing.T, email string, ip netip.Addr) *Actor {
	t.Helper()
	ctx := context.Background()
	_, sess, err := f.auth.Login(ctx, LoginInput{Email: set(email), Password: set(testPassword)}, ip, "ua")
	if err != nil || sess.State != models.SessionMFAPending {
		t.Fatalf("Login = %+v, %v", sess, err)
	}
	user, err := models.GetUser(ctx, f.db, sess.UserID)
	if err != nil {
		t.Fatal(err)
	}
	return &Actor{User: user, Session: &sess, IP: ip, UserAgent: "ua"}
}

// lastDetails returns the details of the last audit row with action.
func (f *totpFixture) lastDetails(t *testing.T, action string) string {
	t.Helper()
	rows := f.auditRows(t)
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Action == action {
			return rows[i].Details
		}
	}
	t.Fatalf("no %s in %v", action, f.actions(t))
	return ""
}

func TestTOTPEnrollment(t *testing.T) {
	ctx := context.Background()
	f := newTOTPFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	other := f.session(t, user)
	actor := f.session(t, user)

	setup, err := f.totp.Setup(ctx, actor, ReauthOnly{})
	if err != nil {
		t.Fatal(err)
	}
	if len(setup.Secret) != 32 || setup.ExpiresAt.Time().Unix() != f.clock.t.Add(TOTPEnrollmentValidity).Unix() ||
		setup.OTPAuthURI != "otpauth://totp/SecureHands:user%40example.test?secret="+setup.Secret+
			"&issuer=SecureHands&algorithm=SHA1&digits=6&period=30" {
		t.Errorf("Setup = %+v", setup)
	}
	stored, _ := models.GetUser(ctx, f.db, user.ID)
	if stored.TOTPEnabled || stored.TOTPPendingSecretEnc == nil || stored.RowVersion != user.RowVersion {
		t.Errorf("after Setup: %+v", stored)
	}
	// A body reauth is refused with a session.
	if _, err := f.totp.Setup(ctx, actor, ReauthOnly{Reauth: &Reauth{Password: testPassword}}); !errors.Is(err, ErrBadReauth) {
		t.Errorf("Setup with a body reauth = %v", err)
	}

	// The enrollment expires; a code then finds nothing.
	actor.User = stored
	secret := setupSecret(t, setup)
	f.clock.t = f.clock.t.Add(TOTPEnrollmentValidity)
	if _, _, err := f.totp.Enable(ctx, actor, TOTPEnableInput{Code: set(f.codeAt(secret, 0))}); errReason(err) != ReasonVerificationExpired {
		t.Errorf("Enable after expiry = %v", err)
	}

	// The site name gives the issuer, without colons.
	f.setSetting(t, settings.SiteName, "Shared: Files")
	if setup, err = f.totp.Setup(ctx, actor, ReauthOnly{}); err != nil || !strings.Contains(setup.OTPAuthURI, "/Shared%20Files:user%40example.test?") ||
		!strings.Contains(setup.OTPAuthURI, "&issuer=Shared%20Files&") {
		t.Errorf("Setup with a site name = %+v, %v", setup, err)
	}
	actor.User, _ = models.GetUser(ctx, f.db, user.ID)
	secret = setupSecret(t, setup)
	for name, c := range map[string]struct {
		in   TOTPEnableInput
		want string
	}{
		"missing":   {TOTPEnableInput{}, CodeValidationFailed},
		"null":      {TOTPEnableInput{Code: Null[string]()}, CodeValidationFailed},
		"malformed": {TOTPEnableInput{Code: set("12345")}, CodeTOTPFailed},
		"wrong":     {TOTPEnableInput{Code: set(f.codeAt(secret, 3))}, CodeTOTPFailed},
	} {
		if _, _, err := f.totp.Enable(ctx, actor, c.in); errCode(err) != c.want {
			t.Errorf("%s: Enable = %v", name, err)
		}
	}

	f.clearAudit(t)
	codes, token, err := f.totp.Enable(ctx, actor, TOTPEnableInput{Code: set(" " + f.codeAt(secret, -1) + " ")})
	if err != nil || token == "" || len(codes.RecoveryCodes) != RecoveryCodeCount {
		t.Fatalf("Enable = %v, %q, %v", codes, token, err)
	}
	for _, code := range codes.RecoveryCodes {
		if !recoveryCodeShape.MatchString(code) {
			t.Errorf("recovery code %q", code)
		}
	}
	stored, _ = models.GetUser(ctx, f.db, user.ID)
	if !stored.TOTPEnabled || stored.TOTPSecretEnc == nil || stored.TOTPPendingSecretEnc != nil ||
		*stored.TOTPLastStep != security.TOTPStep(f.clock.t)-1 || stored.RowVersion != user.RowVersion+1 {
		t.Errorf("after Enable: %+v", stored)
	}
	if n, _ := models.CountUnusedUserTOTPRecoveryCodes(ctx, f.db, user.ID); n != RecoveryCodeCount {
		t.Errorf("%d recovery codes", n)
	}
	if got := f.actions(t); len(got) != 2 || got[0] != ActionTOTPEnable || got[1] != ActionSessionRevoke ||
		f.lastDetails(t, ActionSessionRevoke) != `{"reason":"totp_change"}` {
		t.Errorf("audit = %v", got)
	}
	if ok, _ := f.sessions.Alive(ctx, other.Session.ID); ok {
		t.Error("the other session survived")
	}
	if auth, err := f.sessions.Lookup(ctx, token); err != nil || auth.Session.ID != actor.Session.ID || auth.Session.State != models.SessionActive {
		t.Errorf("the new token = %+v, %v", auth.Session, err)
	}
	if want := "INFO two-factor changed user_id=" + strconv.FormatInt(user.ID, 10) + " action=enable"; !strings.Contains(f.authLogText(t), want) {
		t.Errorf("auth.log lacks %q", want)
	}
	me, err := f.users.GetMe(ctx, actor)
	if err != nil || !me.TOTPEnabled || me.TOTPRequired || me.RecoveryCodesRemaining != RecoveryCodeCount {
		t.Errorf("GetMe = %+v, %v", me, err)
	}
	if _, err := f.totp.Setup(ctx, actor, ReauthOnly{}); errReason(err) != ReasonTOTPEnabled {
		t.Errorf("Setup when enabled = %v", err)
	}
	if _, _, err := f.totp.Enable(ctx, actor, TOTPEnableInput{Code: set("123456")}); errReason(err) != ReasonTOTPEnabled {
		t.Errorf("Enable when enabled = %v", err)
	}

	// An API key needs the body reauth; the CLI in local mode has no
	// account.
	key := f.apiKey(t, f.admin, models.ScopeMeWrite)
	if _, err := f.totp.Setup(ctx, key, ReauthOnly{}); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("Setup with a key = %v", err)
	}
	if _, err := f.totp.Setup(ctx, key, ReauthOnly{Reauth: &Reauth{Password: testPassword}}); err != nil {
		t.Errorf("Setup with a key and reauth = %v", err)
	}
	if _, err := f.totp.Setup(ctx, LocalActor(), ReauthOnly{}); !errors.Is(err, errNoAccount) {
		t.Errorf("Setup in local mode = %v", err)
	}
}

func TestTOTPLogin(t *testing.T) {
	ctx := context.Background()
	f := newTOTPFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	secret, recovery := f.enroll(t, user)
	actor := f.pending(t, "user@example.test", testIP)

	for name, c := range map[string]struct {
		in   TOTPInput
		want []string
	}{
		"neither": {TOTPInput{}, []string{"code:required"}},
		"empty":   {TOTPInput{Code: set(""), RecoveryCode: set("")}, []string{"code:required"}},
		"both":    {TOTPInput{Code: set("123456"), RecoveryCode: set(recovery[0])}, []string{"recovery_code:not_allowed"}},
		"null":    {TOTPInput{Code: Null[string]()}, []string{"code:not_nullable"}},
	} {
		if _, err := f.totp.VerifyLogin(ctx, actor, c.in); strings.Join(fieldRules(err), ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: VerifyLogin = %v", name, err)
		}
	}

	// A wrong code, and the code of the enrollment used again, count.
	f.clearAudit(t)
	for _, code := range []string{"000000", f.codeAt(secret, -1)} {
		if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{Code: set(code)}); !errors.Is(err, ErrTOTPFailed) {
			t.Errorf("code %q = %v", code, err)
		}
	}
	if got := f.actions(t); len(got) != 2 || got[0] != ActionTOTPFailed || f.lastDetails(t, ActionTOTPFailed) != `{"context":"login"}` {
		t.Errorf("audit = %v", got)
	}
	if n := strings.Count(f.authLogText(t), "WARN auth failure ip=192.0.2.10 kind=totp"); n != 2 {
		t.Errorf("%d totp failure lines", n)
	}
	if stored, _ := models.GetSession(ctx, f.db, actor.Session.ID); stored.FailedAttempts != 2 {
		t.Errorf("failed_attempts = %d", stored.FailedAttempts)
	}

	// The right code completes the login.
	f.clearAudit(t)
	token, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{Code: set(f.codeAt(secret, 0))})
	if err != nil || token == "" || actor.Session.State != models.SessionActive {
		t.Fatalf("VerifyLogin = %q, %v", token, err)
	}
	stored, _ := models.GetSession(ctx, f.db, actor.Session.ID)
	if stored.FailedAttempts != 0 || stored.State != models.SessionActive {
		t.Errorf("session = %+v", stored)
	}
	if got := f.actions(t); len(got) != 1 || got[0] != ActionLogin {
		t.Errorf("audit = %v", got)
	}
	if u, _ := models.GetUser(ctx, f.db, user.ID); u.LastLoginAt == nil || *u.LastLoginAt != stored.RotatedAt {
		t.Errorf("last_login_at = %v", u.LastLoginAt)
	}
	if want := "INFO auth success ip=192.0.2.10 kind=totp user_id=" + strconv.FormatInt(user.ID, 10); !strings.Contains(f.authLogText(t), want) {
		t.Errorf("auth.log lacks %q", want)
	}
	if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{Code: set("123456")}); !errors.Is(err, errNotMFAPending) {
		t.Errorf("VerifyLogin of an active session = %v", err)
	}

	// A recovery code works once, in any case and with spaces.
	actor = f.pending(t, "user@example.test", testIP)
	f.clearAudit(t)
	input := strings.ToUpper(strings.ReplaceAll(recovery[0], "-", " "))
	if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{RecoveryCode: set(input)}); err != nil {
		t.Fatalf("recovery code = %v", err)
	}
	if got := f.actions(t); len(got) != 2 || got[0] != ActionRecoveryCodeUsed || got[1] != ActionLogin ||
		f.lastDetails(t, ActionRecoveryCodeUsed) != `{"context":"login"}` {
		t.Errorf("audit = %v", got)
	}
	actor = f.pending(t, "user@example.test", testIP)
	if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{RecoveryCode: set(recovery[0])}); !errors.Is(err, ErrTOTPFailed) {
		t.Errorf("used recovery code = %v", err)
	}
	if n, _ := models.CountUnusedUserTOTPRecoveryCodes(ctx, f.db, user.ID); n != RecoveryCodeCount-1 {
		t.Errorf("%d recovery codes left", n)
	}

	// The fifth wrong code removes the session.
	for i := 2; i < MaxMFAFailures; i++ {
		if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{Code: set("000000")}); !errors.Is(err, ErrTOTPFailed) {
			t.Fatalf("failure %d = %v", i, err)
		}
	}
	if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{Code: set("not a code")}); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("last failure = %v", err)
	}
	if ok, _ := f.sessions.Alive(ctx, actor.Session.ID); ok {
		t.Error("the session survived its failures")
	}
}

func TestTOTPLoginTriesAtOnce(t *testing.T) {
	ctx := context.Background()
	f := newTOTPFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	f.enroll(t, user)
	actor := f.pending(t, "user@example.test", testIP)

	// Wrong codes sent at the same time check no more codes than the
	// session has tries.
	const requests = 40
	errs := make([]error, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() {
			a, sess := *actor, *actor.Session
			a.Session = &sess
			_, errs[i] = f.totp.VerifyLogin(ctx, &a, TOTPInput{Code: set("000000")})
		})
	}
	wg.Wait()
	failed := 0
	for _, err := range errs {
		switch {
		case errors.Is(err, ErrTOTPFailed):
			failed++
		case !errors.Is(err, ErrUnauthenticated):
			t.Errorf("VerifyLogin = %v", err)
		}
	}
	if failed != MaxMFAFailures-1 {
		t.Errorf("%d requests were totp_failed, want %d", failed, MaxMFAFailures-1)
	}
	if n := strings.Count(f.authLogText(t), "WARN auth failure ip=192.0.2.10 kind=totp"); n != MaxMFAFailures {
		t.Errorf("%d codes were checked, want %d", n, MaxMFAFailures)
	}
	if ok, _ := f.sessions.Alive(ctx, actor.Session.ID); ok {
		t.Error("the session survived its tries")
	}
}

func TestTOTPLoginLimit(t *testing.T) {
	ctx := context.Background()
	f := newTOTPFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	secret, _ := f.enroll(t, user)

	// Wrong codes count against the login ID even when the password is
	// given again from other addresses.
	f.clearAudit(t)
	for i := range 10 {
		actor := f.pending(t, "user@example.test", netip.AddrFrom4([4]byte{198, 51, 100, byte(i + 1)}))
		if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{Code: set("000000")}); !errors.Is(err, ErrTOTPFailed) {
			t.Fatalf("failure %d = %v", i+1, err)
		}
	}
	if got := f.actions(t); got[len(got)-1] != ActionAccountLocked {
		t.Errorf("audit = %v", got)
	}
	if _, _, err := f.auth.Login(ctx, LoginInput{Email: set("user@example.test"), Password: set(testPassword)},
		netip.MustParseAddr("203.0.113.1"), "ua"); errCode(err) != CodeRateLimited {
		t.Errorf("Login after the lock = %v", err)
	}
	f.limits.LoginSucceeded("user@example.test")
	actor := f.pending(t, "user@example.test", netip.MustParseAddr("203.0.113.2"))
	if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{Code: set(f.codeAt(secret, 0))}); err != nil {
		t.Errorf("VerifyLogin after unlock = %v", err)
	}
}

func TestTOTPNotices(t *testing.T) {
	ctx := context.Background()
	f := newTOTPFixture(t)
	mails, _ := withMail(t, f.accountFixture)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	f.enroll(t, user)
	expectNotice := func(n int, subject string) {
		t.Helper()
		got := mails.wait(t, n)
		if m := decode(t, got[n-1].raw); got[n-1].to != "user@example.test" || !strings.Contains(m.subject, subject) {
			t.Errorf("mail %d to %q: %q", n, got[n-1].to, m.subject)
		}
	}

	// The wrong code that blocks the login ID is told to the user once.
	for i := range 10 {
		actor := f.pending(t, "user@example.test", netip.AddrFrom4([4]byte{198, 51, 100, byte(i + 1)}))
		if _, err := f.totp.VerifyLogin(ctx, actor, TOTPInput{Code: set("000000")}); !errors.Is(err, ErrTOTPFailed) {
			t.Fatalf("failure %d = %v", i+1, err)
		}
	}
	expectNotice(1, "Logins were stopped after wrong codes")
	f.limits.LoginSucceeded("user@example.test")

	// Turning it off and the reset by an administrator are told too.
	if err := f.totp.Disable(ctx, f.session(t, user), ReauthOnly{}); err != nil {
		t.Fatalf("Disable = %v", err)
	}
	expectNotice(2, "Two-factor authentication was turned off")
	f.enroll(t, user)
	if err := f.totp.Reset(ctx, f.session(t, f.admin), user.ID); err != nil {
		t.Fatalf("Reset = %v", err)
	}
	expectNotice(3, "Two-factor authentication was reset")
	waitIdle(t, f.users.Mailer)
	if got := mails.messages(); len(got) != 3 {
		t.Errorf("%d mails, want 3", len(got))
	}
}

func TestTOTPVerifiers(t *testing.T) {
	ctx := context.Background()
	f := newTOTPFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	secret, recovery := f.enroll(t, user)
	stored, _ := models.GetUser(ctx, f.db, user.ID)

	code := f.codeAt(secret, 1)
	for _, c := range []struct {
		code string
		want bool
	}{{"12345", false}, {f.codeAt(secret, 2), false}, {code, true}, {code, false}, {f.codeAt(secret, 0), false}} {
		if ok, err := f.totp.VerifyCode(ctx, &stored, c.code); err != nil || ok != c.want {
			t.Errorf("VerifyCode(%q) = %v, %v", c.code, ok, err)
		}
	}

	// Re-authentication takes a code but not a recovery code.
	actor := f.apiKey(t, stored, models.ScopeMeWrite)
	f.clock.t = f.clock.t.Add(2 * security.TOTPPeriod)
	if err := f.reauth.Verify(ctx, actor, &Reauth{Password: testPassword, TOTPCode: recovery[0]}); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("reauth with a recovery code = %v", err)
	}
	if err := f.reauth.Verify(ctx, actor, &Reauth{Password: testPassword, TOTPCode: f.codeAt(secret, 0)}); err != nil {
		t.Errorf("reauth with a code = %v", err)
	}

	f.clearAudit(t)
	kind, ok, err := f.totp.VerifySecondFactor(ctx, actor, "", recovery[1])
	if err != nil || !ok || kind != SecondFactorRecoveryCode || f.lastDetails(t, ActionRecoveryCodeUsed) != `{"context":"password_reset"}` {
		t.Errorf("VerifySecondFactor = %q %v %v", kind, ok, err)
	}
	if kind, ok, err := f.totp.VerifySecondFactor(ctx, actor, "000000", ""); err != nil || ok || kind != SecondFactorTOTP {
		t.Errorf("VerifySecondFactor with a wrong code = %q %v %v", kind, ok, err)
	}
}

func TestTOTPDisableAndRegenerate(t *testing.T) {
	ctx := context.Background()
	f := newTOTPFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	_, recovery := f.enroll(t, user)
	actor := f.session(t, user)
	other := f.session(t, user)

	f.clearAudit(t)
	codes, err := f.totp.RegenerateRecoveryCodes(ctx, actor, ReauthOnly{})
	if err != nil || len(codes.RecoveryCodes) != RecoveryCodeCount || codes.RecoveryCodes[0] == recovery[0] {
		t.Fatalf("RegenerateRecoveryCodes = %v, %v", codes, err)
	}
	if ok, _ := f.totp.useRecoveryCode(ctx, actor, recovery[0], contextLogin); ok {
		t.Error("an old recovery code still works")
	}
	if ok, _ := f.totp.useRecoveryCode(ctx, actor, codes.RecoveryCodes[0], contextLogin); !ok {
		t.Error("a new recovery code does not work")
	}
	if got := f.actions(t); len(got) != 2 || got[0] != ActionRecoveryCodesRenew {
		t.Errorf("audit = %v", got)
	}

	// The policy keeps the users that it covers from turning it off.
	f.setSetting(t, settings.SecurityTOTPPolicy, settings.TOTPAll)
	if err := f.totp.Disable(ctx, actor, ReauthOnly{}); errReason(err) != ReasonTOTPRequired {
		t.Errorf("Disable under the policy all = %v", err)
	}
	if me, _ := f.users.GetMe(ctx, actor); !me.TOTPRequired {
		t.Error("GetMe does not report the policy")
	}
	f.setSetting(t, settings.SecurityTOTPPolicy, settings.TOTPAdmins)
	f.clearAudit(t)
	if err := f.totp.Disable(ctx, actor, ReauthOnly{}); err != nil {
		t.Fatalf("Disable = %v", err)
	}
	stored, _ := models.GetUser(ctx, f.db, user.ID)
	if stored.TOTPEnabled || stored.TOTPSecretEnc != nil || stored.TOTPLastStep != nil {
		t.Errorf("after Disable: %+v", stored)
	}
	if n, _ := models.CountUnusedUserTOTPRecoveryCodes(ctx, f.db, user.ID); n != 0 {
		t.Errorf("%d recovery codes left", n)
	}
	if got := f.actions(t); len(got) != 3 || got[0] != ActionTOTPDisable || f.lastDetails(t, ActionSessionRevoke) != `{"reason":"totp_change"}` {
		t.Errorf("audit = %v", got)
	}
	if ok, _ := f.sessions.Alive(ctx, other.Session.ID); ok {
		t.Error("the other session survived")
	}
	if ok, _ := f.sessions.Alive(ctx, actor.Session.ID); !ok {
		t.Error("the current session was removed")
	}
	if !strings.Contains(f.authLogText(t), "action=disable") {
		t.Error("no disable line")
	}
	if err := f.totp.Disable(ctx, actor, ReauthOnly{}); errReason(err) != ReasonTOTPNotEnabled {
		t.Errorf("Disable again = %v", err)
	}
	if _, err := f.totp.RegenerateRecoveryCodes(ctx, actor, ReauthOnly{}); errReason(err) != ReasonTOTPNotEnabled {
		t.Errorf("RegenerateRecoveryCodes when off = %v", err)
	}
}

func TestTOTPReset(t *testing.T) {
	ctx := context.Background()
	f := newTOTPFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	second := f.addUser(t, "second@example.test", models.RoleUser)
	f.enroll(t, user)
	f.enroll(t, f.admin)
	userSession := f.session(t, user)
	admin := f.session(t, f.admin)

	if err := f.totp.Reset(ctx, admin, f.admin.ID); errReason(err) != ReasonSelfServiceRequired {
		t.Errorf("Reset of the own account = %v", err)
	}
	if err := f.totp.Reset(ctx, userSession, f.admin.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("Reset by a user = %v", err)
	}
	if err := f.totp.Reset(ctx, admin, second.ID); errReason(err) != ReasonTOTPNotEnabled {
		t.Errorf("Reset of a user without it = %v", err)
	}
	if err := f.totp.Reset(ctx, admin, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("Reset of an unknown user = %v", err)
	}
	key := f.apiKey(t, f.admin, models.ScopeUsersWrite)
	if err := f.totp.Reset(ctx, key, user.ID); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("Reset with a key and no reauth = %v", err)
	}

	f.clearAudit(t)
	if err := f.totp.Reset(ctx, admin, user.ID); err != nil {
		t.Fatalf("Reset = %v", err)
	}
	if stored, _ := models.GetUser(ctx, f.db, user.ID); stored.TOTPEnabled || stored.TOTPSecretEnc != nil {
		t.Errorf("after Reset: %+v", stored)
	}
	if got := f.actions(t); len(got) < 2 || got[0] != ActionUserTOTPReset || f.lastDetails(t, ActionSessionRevoke) != `{"reason":"admin"}` {
		t.Errorf("audit = %v", got)
	}
	if ok, _ := f.sessions.Alive(ctx, userSession.Session.ID); ok {
		t.Error("a session of the user survived")
	}
	if want := "action=reset"; !strings.Contains(f.authLogText(t), want) {
		t.Errorf("auth.log lacks %q", want)
	}

	// Under the policy the user must enroll again at the next request.
	f.setSetting(t, settings.SecurityTOTPPolicy, settings.TOTPAll)
	stored, _ := models.GetUser(ctx, f.db, user.ID)
	if got := (&Actor{User: stored}).State(f.users.snapshot(ctx)); got != models.SessionTOTPEnrollmentRequired {
		t.Errorf("state = %q", got)
	}

	// Everyone at once, for the CLI in local mode only.
	if _, err := f.totp.ResetAll(ctx, admin); !errors.Is(err, ErrForbidden) {
		t.Errorf("ResetAll remotely = %v", err)
	}
	if _, err := f.totp.Setup(ctx, f.session(t, second), ReauthOnly{}); err != nil {
		t.Fatal(err)
	}
	local := NewTOTP(f.users, nil, nil)
	if n, err := local.ResetAll(ctx, LocalActor()); err != nil || n != 1 {
		t.Errorf("ResetAll = %d, %v", n, err)
	}
	if stored, _ := models.GetUser(ctx, f.db, second.ID); stored.TOTPPendingSecretEnc != nil {
		t.Error("an enrollment survived ResetAll")
	}
	if stored, _ := models.GetUser(ctx, f.db, f.admin.ID); stored.TOTPEnabled {
		t.Error("the administrator still uses two-factor authentication")
	}
	if n, err := local.ResetAll(ctx, LocalActor()); err != nil || n != 0 {
		t.Errorf("ResetAll again = %d, %v", n, err)
	}
	if err := local.Reset(ctx, LocalActor(), user.ID); errReason(err) != ReasonTOTPNotEnabled {
		t.Errorf("local Reset = %v", err)
	}
}
