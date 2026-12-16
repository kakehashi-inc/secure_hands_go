package services

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// resetTokenPattern finds the token of the link in a password reset mail.
var resetTokenPattern = regexp.MustCompile(`#token=(shp_[A-Za-z0-9_-]+)`)

// resetFixture runs the password resets over the files fixture with SMTP
// and password resets on.
type resetFixture struct {
	*filesFixture
	mail   *fakeDelivery
	resets *PasswordResets
}

func newResetFixture(t *testing.T) *resetFixture {
	t.Helper()
	f := newFilesFixture(t)
	d, _ := withMail(t, f.accountFixture)
	f.setSetting(t, settings.SecurityPasswordResetEnabled, "true")
	r := NewPasswordResets(f.users, f.users.Mailer, f.files)
	r.now = f.clock.now
	return &resetFixture{filesFixture: f, mail: d, resets: r}
}

// request asks for a reset link for email from ip.
func (f *resetFixture) request(email string, ip netip.Addr) error {
	return f.resets.Request(context.Background(), PasswordResetRequest{Email: set(email)}, ip, "test agent")
}

// link asks for a reset link for email and returns the token of its mail.
func (f *resetFixture) link(t *testing.T, email string) string {
	t.Helper()
	n := len(f.mail.messages())
	if err := f.request(email, testIP); err != nil {
		t.Fatal(err)
	}
	m := resetTokenPattern.FindStringSubmatch(decode(t, f.mail.wait(t, n+1)[n].raw).body)
	if m == nil {
		t.Fatal("no token in the mail")
	}
	waitIdle(t, f.users.Mailer)
	return m[1]
}

// complete completes the reset of token with password and the codes.
func (f *resetFixture) complete(token, password, totp string) error {
	in := PasswordResetComplete{Token: set(token), Password: set(password)}
	if totp != "" {
		in.TOTPCode = set(totp)
	}
	return f.resets.Complete(context.Background(), in, testIP, "test agent")
}

// check checks token.
func (f *resetFixture) check(token string) (PasswordResetCheck, error) {
	return f.resets.Check(context.Background(), PasswordResetToken{Token: set(token)}, testIP)
}

func TestPasswordResetAvailability(t *testing.T) {
	ctx := context.Background()
	f := newResetFixture(t)
	if !f.resets.Availability(ctx).Available {
		t.Error("not available")
	}
	for name, kv := range map[string][2]string{
		"disabled": {settings.SecurityPasswordResetEnabled, "false"},
		"no SMTP":  {settings.SMTPHost, ""},
	} {
		f.setSetting(t, kv[0], kv[1])
		if f.resets.Availability(ctx).Available {
			t.Errorf("%s: available", name)
		}
		if err := f.request("admin@example.test", testIP); errCode(err) != CodeForbidden {
			t.Errorf("%s: Request = %v", name, err)
		}
		if _, err := f.check("shp_x"); errCode(err) != CodeForbidden {
			t.Errorf("%s: Check = %v", name, err)
		}
		if err := f.complete("shp_x", "a brand new password", ""); errCode(err) != CodeForbidden {
			t.Errorf("%s: Complete = %v", name, err)
		}
		f.setSetting(t, settings.SecurityPasswordResetEnabled, "true")
		f.setSetting(t, settings.SMTPHost, "smtp.example.test")
	}
}

func TestPasswordResetRequest(t *testing.T) {
	ctx := context.Background()
	f := newResetFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	gone := f.addUser(t, "gone@example.test", models.RoleUser)
	if _, err := f.db.Exec(`UPDATE users SET deleted_at = 1 WHERE id = ?`, gone.ID); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]PasswordResetRequest{
		"missing": {}, "null": {Email: null[string]()}, "bad": {Email: set("bad")},
	} {
		if err := f.resets.Request(ctx, in, testIP, ""); errCode(err) != CodeValidationFailed {
			t.Errorf("%s = %v", name, err)
		}
	}

	// The answer is the same and immediate for a registered, an unknown and
	// a deleted address while the SMTP server holds the mail.
	f.mail.hold = make(chan struct{})
	for i, email := range []string{"User@Example.test", "nobody@example.test", "gone@example.test"} {
		start := time.Now()
		err := f.request(email, netip.AddrFrom4([4]byte{192, 0, 2, byte(100 + i)}))
		if elapsed := time.Since(start); err != nil || elapsed > 200*time.Millisecond {
			t.Errorf("%s = %v after %v", email, err, elapsed)
		}
	}
	close(f.mail.hold)
	waitIdle(t, f.users.Mailer)
	sent := f.mail.messages()
	if len(sent) != 1 || sent[0].to != "user@example.test" {
		t.Fatalf("mails = %+v", sent)
	}
	m := resetTokenPattern.FindStringSubmatch(decode(t, sent[0].raw).body)
	if m == nil {
		t.Fatal("no token in the mail")
	}
	token := m[1]
	stored, err := models.GetPasswordResetTokenByHash(ctx, f.db, security.TokenHash(token))
	if err != nil || stored.UserID != user.ID || stored.TokenHash == token || stored.ExpiresAt != f.clock.t.Add(PasswordResetValidity).Unix() {
		t.Errorf("stored = %+v, %v", stored, err)
	}
	rows := f.auditRows(t)
	last := rows[len(rows)-1]
	if last.Action != ActionPasswordResetAsk || last.ActorUserID != nil || last.TargetID == nil || *last.TargetID != user.ID ||
		f.lastDetailsOf(t)["mail"] != "sent" {
		t.Errorf("audit = %+v", last)
	}
	for _, row := range rows {
		if row.TargetID != nil && *row.TargetID == gone.ID {
			t.Errorf("a row for the deleted user: %+v", row)
		}
	}

	// A mail that fails is recorded, and its link stays usable.
	f.mail.err = errors.New("refused")
	if err := f.request("user@example.test", testIP); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, f.users.Mailer)
	if f.lastDetailsOf(t)["mail"] != "failed" {
		t.Errorf("details = %v", f.lastDetailsOf(t))
	}
	f.mail.err = nil
}

func TestPasswordResetRateLimits(t *testing.T) {
	f := newResetFixture(t)
	f.addUser(t, "user@example.test", models.RoleUser)
	// Three requests per address and hour, registered or not.
	for _, email := range []string{"user@example.test", "nobody@example.test"} {
		for i := range security.PasswordResetRecipientLimit + 1 {
			ip := netip.AddrFrom4([4]byte{198, 51, 100, byte(i + 1)})
			err := f.request(email, ip)
			if want := i < security.PasswordResetRecipientLimit; (err == nil) != want || (!want && errCode(err) != CodeRateLimited) {
				t.Errorf("%s request %d = %v", email, i+1, err)
			}
		}
	}
	// Ten requests per IP and hour.
	ip := netip.MustParseAddr("203.0.113.9")
	for i := range security.PasswordResetIPLimit + 1 {
		err := f.request("other"+string(rune('a'+i))+"@example.test", ip)
		if want := i < security.PasswordResetIPLimit; (err == nil) != want {
			t.Errorf("IP request %d = %v", i+1, err)
		}
	}
	if !strings.Contains(f.authLogText(t), "203.0.113.9") {
		t.Error("the auth log does not name the IP")
	}
	f.clock.t = f.clock.t.Add(security.PasswordResetWindow)
	if err := f.request("user@example.test", ip); err != nil {
		t.Errorf("after the window = %v", err)
	}
	waitIdle(t, f.users.Mailer)
}

func TestPasswordResetComplete(t *testing.T) {
	ctx := context.Background()
	f := newResetFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	f.session(t, user)
	f.session(t, user)
	token := f.link(t, "user@example.test")

	check, err := f.check(token)
	if err != nil || check.TOTPRequired || !check.ExpiresAt.Time().Equal(f.clock.t.Add(PasswordResetValidity)) {
		t.Errorf("Check = %+v, %v", check, err)
	}
	for _, bad := range []string{"shp_x", "shp_" + strings.Repeat("A", 43), "shk_" + token[4:]} {
		if _, err := f.check(bad); errCode(err) != CodeNotFound {
			t.Errorf("Check(%q) = %v", bad, err)
		}
	}
	for name, in := range map[string]PasswordResetComplete{
		"no token":    {Password: set("a brand new password")},
		"no password": {Token: set(token)},
		"short":       {Token: set(token), Password: set("short")},
		"same as id":  {Token: set(token), Password: set("user@example.test")},
		"null code":   {Token: set(token), Password: set("a brand new password"), TOTPCode: null[string]()},
		"both codes":  {Token: set(token), Password: set("a brand new password"), TOTPCode: set("123456"), RecoveryCode: set("abcd")},
	} {
		if err := f.resets.Complete(ctx, in, testIP, ""); errCode(err) != CodeValidationFailed {
			t.Errorf("%s = %v", name, err)
		}
	}

	f.clearAudit(t)
	if err := f.complete(token, "a brand new password", ""); err != nil {
		t.Fatalf("Complete = %v", err)
	}
	stored, err := models.GetUser(ctx, f.db, user.ID)
	if err != nil || stored.PasswordHash == user.PasswordHash || stored.MustChangePassword || stored.PasswordChangedAt == nil {
		t.Errorf("user = %+v, %v", stored, err)
	}
	if sessions, _ := models.ListUserSessions(ctx, f.db, user.ID); len(sessions) != 0 {
		t.Errorf("sessions = %d", len(sessions))
	}
	if got := f.actions(t); len(got) < 2 || got[0] != ActionPasswordReset || got[len(got)-1] != ActionSessionRevoke {
		t.Errorf("audit = %v", got)
	}
	notice := f.mail.wait(t, 2)[1]
	if m := decode(t, notice.raw); notice.to != "user@example.test" || !strings.Contains(m.subject, "password was changed") {
		t.Errorf("notice to %q: %q", notice.to, m.subject)
	}
	if err := f.complete(token, "another new password", ""); errCode(err) != CodeNotFound {
		t.Errorf("Complete again = %v", err)
	}

	// An expired link is unknown.
	token = f.link(t, "user@example.test")
	f.clock.t = f.clock.t.Add(PasswordResetValidity)
	if _, err := f.check(token); errCode(err) != CodeNotFound {
		t.Errorf("expired = %v", err)
	}
}

func TestPasswordResetCompleteOnce(t *testing.T) {
	f := newResetFixture(t)
	f.addUser(t, "user@example.test", models.RoleUser)
	token := f.link(t, "user@example.test")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { errs[i] = f.complete(token, "a brand new password", "") })
	}
	wg.Wait()
	ok, missing := 0, 0
	for _, err := range errs {
		switch errCode(err) {
		case "":
			ok++
		case CodeNotFound:
			missing++
		}
	}
	if ok != 1 || missing != 1 {
		t.Errorf("results = %v", errs)
	}
}

func TestPasswordResetSecondFactor(t *testing.T) {
	ctx := context.Background()
	f := newResetFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	if _, err := f.db.Exec(`UPDATE users SET totp_enabled = 1, totp_secret_enc = x'00' WHERE id = ?`, user.ID); err != nil {
		t.Fatal(err)
	}
	token := f.link(t, "user@example.test")
	if check, err := f.check(token); err != nil || !check.TOTPRequired {
		t.Errorf("Check = %+v, %v", check, err)
	}

	// Without a code, and with any code while nothing verifies codes, the
	// reset fails and nothing is counted.
	f.clearAudit(t)
	for _, code := range []string{"", "123456", "123456", "123456", "123456", "123456"} {
		if err := f.complete(token, "a brand new password", code); !errors.Is(err, ErrTOTPFailed) {
			t.Errorf("code %q = %v", code, err)
		}
	}
	stored, err := models.GetPasswordResetTokenByHash(ctx, f.db, security.TokenHash(token))
	if err != nil || stored.FailedAttempts != 0 {
		t.Errorf("token = %+v, %v", stored, err)
	}
	if len(f.auditRows(t)) != 0 || strings.Contains(f.authLogText(t), "auth failure") {
		t.Error("a code was counted without a verifier")
	}

	// A wrong code counts, and the last one removes the token.
	f.resets.VerifySecondFactor = func(_ context.Context, a *Actor, code, recovery string) (string, bool, error) {
		return "totp", a.User.ID == user.ID && code == "654321" && recovery == "", nil
	}
	for i := range PasswordResetMaxFailures {
		if err := f.complete(token, "a brand new password", "123456"); !errors.Is(err, ErrTOTPFailed) {
			t.Errorf("wrong code %d = %v", i+1, err)
		}
	}
	if got := f.actions(t); len(got) != PasswordResetMaxFailures || got[0] != ActionTOTPFailed || f.lastDetailsOf(t)["context"] != "password_reset" {
		t.Errorf("audit = %v", got)
	}
	if !strings.Contains(f.authLogText(t), "auth failure ip=192.0.2.10 kind=totp") {
		t.Error("no auth failure of kind totp")
	}
	if _, err := f.check(token); errCode(err) != CodeNotFound {
		t.Errorf("after the last wrong code = %v", err)
	}
	if stored, _ := models.GetUser(ctx, f.db, user.ID); stored.PasswordHash != user.PasswordHash {
		t.Error("the password changed")
	}

	// The right code completes the reset.
	token = f.link(t, "user@example.test")
	f.clearAudit(t)
	if err := f.complete(token, "a brand new password", "654321"); err != nil {
		t.Fatalf("right code = %v", err)
	}
	if got := f.actions(t); len(got) == 0 || got[0] != ActionPasswordReset {
		t.Errorf("audit = %v", got)
	}
	rows := f.auditRows(t)
	if len(rows) == 0 || !strings.Contains(rows[0].Details, `"second_factor":"totp"`) {
		t.Errorf("details = %+v", rows)
	}
}

func TestPasswordResetTriesAtOnce(t *testing.T) {
	ctx := context.Background()
	f := newResetFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	if _, err := f.db.Exec(`UPDATE users SET totp_enabled = 1, totp_secret_enc = x'00' WHERE id = ?`, user.ID); err != nil {
		t.Fatal(err)
	}
	token := f.link(t, "user@example.test")
	var checked atomic.Int32
	f.resets.VerifySecondFactor = func(context.Context, *Actor, string, string) (string, bool, error) {
		checked.Add(1)
		time.Sleep(10 * time.Millisecond)
		return "totp", false, nil
	}

	// Wrong codes sent at the same time check no more codes than the
	// token has tries, and the last try removes the token.
	const requests = 40
	errs := make([]error, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() {
			errs[i] = f.complete(token, "a brand new password", "123456")
		})
	}
	wg.Wait()
	if n := checked.Load(); n != PasswordResetMaxFailures {
		t.Errorf("%d codes were checked, want %d", n, PasswordResetMaxFailures)
	}
	failed := 0
	for _, err := range errs {
		switch {
		case errors.Is(err, ErrTOTPFailed):
			failed++
		case errCode(err) != CodeNotFound && errCode(err) != CodeRateLimited:
			t.Errorf("Complete = %v", err)
		}
	}
	if failed != PasswordResetMaxFailures {
		t.Errorf("%d requests were totp_failed, want %d", failed, PasswordResetMaxFailures)
	}
	if _, err := models.GetPasswordResetTokenByHash(ctx, f.db, security.TokenHash(token)); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("token after its tries = %v", err)
	}
}

func TestPasswordResetExpiresWhileCompleting(t *testing.T) {
	f := newResetFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	if _, err := f.db.Exec(`UPDATE users SET totp_enabled = 1, totp_secret_enc = x'00' WHERE id = ?`, user.ID); err != nil {
		t.Fatal(err)
	}
	token := f.link(t, "user@example.test")
	// The link expires after it was looked up and before it is used.
	f.resets.VerifySecondFactor = func(context.Context, *Actor, string, string) (string, bool, error) {
		f.clock.t = f.clock.t.Add(PasswordResetValidity)
		return "totp", true, nil
	}
	if err := f.complete(token, "a brand new password", "654321"); errCode(err) != CodeNotFound {
		t.Errorf("Complete = %v", err)
	}
	if stored, _ := models.GetUser(context.Background(), f.db, user.ID); stored.PasswordHash != user.PasswordHash {
		t.Error("the password changed")
	}
}

func TestPasswordResetEndsWithAccountChanges(t *testing.T) {
	ctx := context.Background()
	f := newResetFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	changed := 0
	f.users.VerificationsChanged = func() { changed++ }
	email := "user@example.test"
	for _, c := range []struct {
		name   string
		change func() error
	}{
		{"own password", func() error {
			_, err := f.users.ChangePassword(ctx, f.session(t, user), PasswordChange{
				CurrentPassword: set(testPassword), NewPassword: set("a brand new password")})
			return err
		}},
		{"reissued password", func() error {
			_, err := f.users.ReissuePassword(ctx, f.session(t, f.admin), user.ID, PasswordReissue{Password: set("a fresh long password")})
			return err
		}},
		{"address by an administrator", func() error {
			email = "moved@example.test"
			_, err := f.users.UpdateUser(ctx, f.session(t, f.admin), user.ID, UserUpdate{Email: set(email)}, "*")
			return err
		}},
		{"own address", func() error {
			actor := f.session(t, user)
			n := len(f.mail.messages())
			if _, err := f.users.RequestEmailChange(ctx, actor, EmailChangeInput{Email: set("own@example.test")}); err != nil {
				return err
			}
			code := codeOf(t, f.mail.wait(t, n+1)[n].raw)
			email = "own@example.test"
			_, err := f.users.VerifyEmailChange(ctx, actor, EmailChangeVerify{Code: set(code)})
			return err
		}},
	} {
		name, change := c.name, c.change
		f.clock.t = f.clock.t.Add(security.PasswordResetWindow)
		token := f.link(t, email)
		before := changed
		if err := change(); err != nil {
			t.Fatalf("%s = %v", name, err)
		}
		waitIdle(t, f.users.Mailer)
		if _, err := f.check(token); errCode(err) != CodeNotFound {
			t.Errorf("%s: Check = %v", name, err)
		}
		if err := f.complete(token, "another new password", ""); errCode(err) != CodeNotFound {
			t.Errorf("%s: Complete = %v", name, err)
		}
		if changed == before {
			t.Errorf("%s: the expiry was not told", name)
		}
	}
}

func TestPasswordResetTokenMisses(t *testing.T) {
	f := newResetFixture(t)
	for i := range tokenMissRule.Max {
		if _, err := f.check("shp_unknown"); errCode(err) != CodeNotFound {
			t.Fatalf("miss %d = %v", i+1, err)
		}
	}
	if _, err := f.check("shp_unknown"); errCode(err) != CodeRateLimited {
		t.Errorf("after the misses = %v", err)
	}
	if err := f.complete("shp_unknown", "a brand new password", ""); errCode(err) != CodeRateLimited {
		t.Errorf("Complete after the misses = %v", err)
	}
}
