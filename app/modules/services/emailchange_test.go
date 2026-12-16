package services

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/mail"
)

// mailCodePattern finds the confirmation code in the text of a mail.
var mailCodePattern = regexp.MustCompile(`\b\d{6}\b`)

// codeOf returns the confirmation code in the delivered message raw.
func codeOf(t *testing.T, raw []byte) string {
	t.Helper()
	code := mailCodePattern.FindString(decode(t, raw).body)
	if code == "" {
		t.Fatal("no code in the mail")
	}
	return code
}

// wrongCode returns a six-digit code other than code.
func wrongCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestEmailChangeRequest(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	actor := f.session(t, user)
	in := EmailChangeInput{Email: set("New@Example.test")}

	if _, err := f.users.RequestEmailChange(ctx, actor, in); errCode(err) != CodeForbidden {
		t.Errorf("without SMTP = %v", err)
	}
	d, _ := withMail(t, f)
	for name, tc := range map[string]struct {
		in   EmailChangeInput
		code string
	}{
		"missing": {EmailChangeInput{}, CodeValidationFailed},
		"null":    {EmailChangeInput{Email: null[string]()}, CodeValidationFailed},
		"bad":     {EmailChangeInput{Email: set("bad")}, CodeValidationFailed},
		"same":    {EmailChangeInput{Email: set("USER@example.test")}, CodeValidationFailed},
	} {
		if _, err := f.users.RequestEmailChange(ctx, actor, tc.in); errCode(err) != tc.code {
			t.Errorf("%s = %v", name, err)
		}
	}

	// The address of another user is taken, and the request counts as a
	// code mail.
	taken := EmailChangeInput{Email: set("admin@example.test")}
	if _, err := f.users.RequestEmailChange(ctx, actor, taken); errCode(err) != CodeEmailTaken {
		t.Errorf("taken = %v", err)
	}
	if _, err := f.users.RequestEmailChange(ctx, actor, taken); errCode(err) != CodeRateLimited {
		t.Errorf("taken again within a minute = %v", err)
	}
	if len(d.messages()) != 0 {
		t.Fatal("a mail was sent")
	}
	f.clock.t = f.clock.t.Add(time.Minute)

	pending, err := f.users.RequestEmailChange(ctx, actor, in)
	if err != nil || pending.PendingEmail != "new@example.test" || !pending.ExpiresAt.Time().Equal(f.clock.t.Add(EmailCodeValidity)) {
		t.Fatalf("RequestEmailChange = %+v, %v", pending, err)
	}
	sent := d.messages()
	if len(sent) != 1 || sent[0].to != "new@example.test" {
		t.Fatalf("mails = %+v", sent)
	}
	code := codeOf(t, sent[0].raw)
	stored, err := models.GetEmailChangeRequest(ctx, f.db, user.ID)
	if err != nil || len(stored.CodeMAC) != 64 || strings.Contains(stored.CodeMAC, code) || stored.NewEmail != "new@example.test" {
		t.Errorf("stored = %+v, %v", stored, err)
	}

	// One code mail a minute.
	if _, err := f.users.RequestEmailChange(ctx, actor, in); errCode(err) != CodeRateLimited {
		t.Errorf("within a minute = %v", err)
	}

	// A mail that cannot be sent removes the change it would confirm.
	f.clock.t = f.clock.t.Add(time.Minute)
	d.err = &mail.SendError{Stage: mail.StageRcptTo, Code: 550}
	if _, err := f.users.RequestEmailChange(ctx, actor, in); !errors.Is(err, ErrMailUnavailable) {
		t.Errorf("failed mail = %v", err)
	}
	if _, err := models.GetEmailChangeRequest(ctx, f.db, user.ID); err == nil {
		t.Error("the change stays after the failed mail")
	}
	d.err = nil

	f.clock.t = f.clock.t.Add(ReauthValidity)
	if _, err := f.users.RequestEmailChange(ctx, actor, in); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("without a recent reauth = %v", err)
	}

	// The fifth code mail of the hour is the last one.
	f.clock.t = f.clock.t.Add(time.Hour)
	for i := range 6 {
		actor = f.session(t, user)
		_, err := f.users.RequestEmailChange(ctx, actor, in)
		if want := i < 5; (err == nil) != want {
			t.Errorf("request %d of the hour = %v", i+1, err)
		}
		f.clock.t = f.clock.t.Add(time.Minute)
	}
}

func TestEmailChangeVerify(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	d, _ := withMail(t, f)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	// request starts a change of user to email a minute later and returns
	// the code of its mail.
	request := func(email string) string {
		t.Helper()
		f.clock.t = f.clock.t.Add(time.Minute)
		n := len(d.wait(t, 0))
		if _, err := f.users.RequestEmailChange(ctx, f.session(t, user), EmailChangeInput{Email: set(email)}); err != nil {
			t.Fatal(err)
		}
		return codeOf(t, d.wait(t, n+1)[n].raw)
	}
	actor := f.session(t, user)
	verify := func(code string) (Me, error) {
		return f.users.VerifyEmailChange(ctx, actor, EmailChangeVerify{Code: set(code)})
	}
	remaining := func(err error) int64 {
		var se *Error
		if !errors.As(err, &se) || se.Code != CodeVerificationFailed {
			return -1
		}
		n, _ := se.Params["remaining_attempts"].(int64)
		return n
	}

	if _, err := verify("123456"); errCode(err) != CodeStateConflict {
		t.Errorf("without a change = %v", err)
	}
	code := request("new@example.test")
	for _, bad := range []string{"12345", "1234567", "12a456", strings.Repeat("1", 40)} {
		if _, err := verify(bad); errCode(err) != CodeValidationFailed {
			t.Errorf("verify(%q) = %v", bad, err)
		}
	}
	if _, err := f.users.VerifyEmailChange(ctx, actor, EmailChangeVerify{}); errCode(err) != CodeValidationFailed {
		t.Errorf("without a code = %v", err)
	}
	if _, err := verify(wrongCode(code)); remaining(err) != EmailCodeMaxFailures-1 {
		t.Errorf("wrong code = %v", err)
	}

	// A full-width digit, spaces and hyphens are accepted.
	f.clearAudit(t)
	entered := string(rune(0xff10+int(code[0]-'0'))) + code[1:3] + " - " + code[3:]
	me, err := verify(entered)
	if err != nil || me.Email != "new@example.test" {
		t.Fatalf("verify(%q) = %+v, %v", entered, me, err)
	}
	if got := f.actions(t); len(got) != 1 || got[0] != ActionEmailChange {
		t.Errorf("audit = %v", got)
	}
	if _, err := models.GetEmailChangeRequest(ctx, f.db, user.ID); err == nil {
		t.Error("the change stays")
	}
	notices := d.wait(t, 2)
	notice := decode(t, notices[1].raw)
	if notices[1].to != "user@example.test" || !strings.Contains(notice.body, "n***@example.test") || strings.Contains(notice.body, "new@example.test") {
		t.Errorf("notice to %q: %q", notices[1].to, notice.body)
	}
	if _, err := verify(code); errCode(err) != CodeStateConflict {
		t.Errorf("verify again = %v", err)
	}

	// The fifth wrong code removes the change.
	code = request("third@example.test")
	for i := range EmailCodeMaxFailures {
		if _, err := verify(wrongCode(code)); remaining(err) != int64(EmailCodeMaxFailures-1-i) {
			t.Errorf("wrong code %d = %v", i+1, err)
		}
	}
	if _, err := verify(code); errCode(err) != CodeStateConflict {
		t.Errorf("after the last wrong code = %v", err)
	}

	// An expired code is removed.
	code = request("fourth@example.test")
	f.clock.t = f.clock.t.Add(EmailCodeValidity)
	if _, err := verify(code); errCode(err) != CodeStateConflict {
		t.Errorf("expired = %v", err)
	}
	if _, err := models.GetEmailChangeRequest(ctx, f.db, user.ID); err == nil {
		t.Error("the expired change stays")
	}
}

func TestEmailChangePending(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	actor := f.session(t, user)
	if err := models.PutEmailChangeRequest(ctx, f.db, models.EmailChangeRequest{
		UserID: user.ID, NewEmail: "pending@example.test", CodeMAC: strings.Repeat("a", 64),
		ExpiresAt: f.clock.t.Unix() + 600, CreatedAt: f.clock.t.Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	if me, _ := f.users.GetMe(ctx, actor); me.PendingEmail == nil || *me.PendingEmail != "pending@example.test" || me.PendingEmailExpiresAt == nil {
		t.Errorf("pending = %+v", me)
	}
	f.clock.t = f.clock.t.Add(10 * time.Minute)
	if me, _ := f.users.GetMe(ctx, actor); me.PendingEmail != nil {
		t.Errorf("expired pending = %v", *me.PendingEmail)
	}
	if err := f.users.CancelEmailChange(ctx, actor); err != nil {
		t.Errorf("CancelEmailChange = %v", err)
	}
	if _, err := models.GetEmailChangeRequest(ctx, f.db, user.ID); err == nil {
		t.Error("the request stays")
	}
}

func TestPasswordChangeNotice(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	d, _ := withMail(t, f)
	user := f.addUser(t, "user@example.test", models.RoleUser)
	actor := f.session(t, user)
	if _, err := f.users.ChangePassword(ctx, actor, PasswordChange{
		CurrentPassword: set(testPassword), NewPassword: set("a brand new password"),
	}); err != nil {
		t.Fatal(err)
	}
	sent := d.wait(t, 1)
	if m := decode(t, sent[0].raw); sent[0].to != "user@example.test" || !strings.Contains(m.subject, "password") {
		t.Errorf("notice to %q: %q", sent[0].to, m.subject)
	}
}
