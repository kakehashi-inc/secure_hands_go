package services

import (
	"context"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

func TestSendTestMail(t *testing.T) {
	ctx := context.Background()
	f := newSettingsFixture(t)
	admin := f.session(t, f.admin)
	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if _, err := f.settings.SendTestMail(ctx, admin, MailTestInput{}); errCode(err) != CodeForbidden {
		t.Errorf("without SMTP = %v", err)
	}
	d, _ := withMail(t, f.accountFixture)
	if _, err := f.settings.SendTestMail(ctx, user, MailTestInput{}); errCode(err) != CodeForbidden {
		t.Errorf("by a user = %v", err)
	}
	for name, in := range map[string]MailTestInput{"null": {To: null[string]()}, "bad": {To: set("bad")}} {
		if _, err := f.settings.SendTestMail(ctx, admin, in); errCode(err) != CodeValidationFailed {
			t.Errorf("%s = %v", name, err)
		}
	}

	f.clearAudit(t)
	res, err := f.settings.SendTestMail(ctx, admin, MailTestInput{})
	if err != nil || !res.OK || res.FailedStep != nil {
		t.Fatalf("SendTestMail = %+v, %v", res, err)
	}
	sent := d.messages()
	if len(sent) != 1 || sent[0].to != "admin@example.test" {
		t.Fatalf("mails = %+v", sent)
	}
	rows := f.auditRows(t)
	if len(rows) != 1 || rows[0].Action != ActionMailTest || rows[0].TargetType == nil || *rows[0].TargetType != TargetSettings ||
		rows[0].TargetID != nil || f.lastDetailsOf(t)["ok"] != true {
		t.Errorf("audit = %+v", rows)
	}

	d.err = &mail.SendError{Stage: mail.StageRcptTo, Code: 550, Message: "550 no such user"}
	res, err = f.settings.SendTestMail(ctx, admin, MailTestInput{To: set("Other@Example.test")})
	if err != nil || res.OK || res.FailedStep == nil || *res.FailedStep != mail.StageRcptTo || res.SMTPCode == nil || *res.SMTPCode != 550 ||
		res.Message == nil || *res.Message != "550 no such user" {
		t.Errorf("failed SendTestMail = %+v, %v", res, err)
	}
	details := f.lastDetailsOf(t)
	if details["ok"] != false || details["failed_step"] != mail.StageRcptTo || details["smtp_code"] != float64(550) || len(details) != 3 {
		t.Errorf("details = %v", details)
	}
	d.err = nil

	// An administrator may send TestMailLimit test mails an hour; the CLI
	// in local mode must name the recipient and is not limited.
	for range security.TestMailLimit - 2 {
		if _, err := f.settings.SendTestMail(ctx, admin, MailTestInput{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.settings.SendTestMail(ctx, admin, MailTestInput{}); errCode(err) != CodeRateLimited {
		t.Errorf("over the limit = %v", err)
	}
	local := LocalActor()
	if _, err := f.settings.SendTestMail(ctx, local, MailTestInput{}); errCode(err) != CodeValidationFailed {
		t.Errorf("local without to = %v", err)
	}
	f.setSetting(t, settings.SiteDefaultLanguage, "ja")
	n := len(d.messages())
	if res, err := f.settings.SendTestMail(ctx, local, MailTestInput{To: set("ops@example.test")}); err != nil || !res.OK {
		t.Errorf("local = %+v, %v", res, err)
	}
	if m := decode(t, d.messages()[n].raw); m.subject == "" || m.subject == decode(t, sent[0].raw).subject {
		t.Errorf("local subject = %q", m.subject)
	}
}
