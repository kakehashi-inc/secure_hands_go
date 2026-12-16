package services

import (
	"context"
	"errors"

	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/settings"
)

// ActionMailTest is the audit action of a test mail.
const ActionMailTest = "mail.test"

// TargetSettings is the target type of the audit rows on the settings.
const TargetSettings = "settings"

// MailTestInput is the body of POST /system/mail/test.
type MailTestInput struct {
	To     Optional[string] `json:"to"`
	Reauth *Reauth          `json:"reauth"`
}

// MailTestResult is the answer of POST /system/mail/test: whether the
// server accepted the mail and, when not, the step that failed, the SMTP
// reply code and the text of the reply or of the error.
type MailTestResult struct {
	OK         bool    `json:"ok"`
	FailedStep *string `json:"failed_step,omitzero"`
	SMTPCode   *int64  `json:"smtp_code,omitzero"`
	Message    *string `json:"message,omitzero"`
}

// SendTestMail sends the test mail with the saved SMTP settings (a critical
// operation) to the address to, or to the own address of the actor when to
// is missing; a local actor, which has none, must give to. The text is in
// the language of the actor (site.default_language for a local actor).
// Without SMTP it is forbidden (feature_disabled). A user may send
// security.TestMailLimit test mails per hour (rate_limited); a local actor
// is not limited. The result is recorded as mail.test (target settings; ok,
// failed_step and smtp_code, without the address). Admins only.
func (s *Settings) SendTestMail(ctx context.Context, actor *Actor, in MailTestInput) (MailTestResult, error) {
	if err := RequireAdmin(actor); err != nil {
		return MailTestResult{}, err
	}
	snap := s.users.snapshot(ctx)
	if !MailAvailable(snap) || s.users.Mailer == nil {
		return MailTestResult{}, Forbidden(ReasonFeatureDisabled)
	}
	to := actor.User.Email
	switch {
	case in.To.Null:
		return MailTestResult{}, Invalid(Field("to", RuleNotNullable))
	case in.To.Set:
		addr, err := mail.NormalizeAddress(in.To.Value)
		if err != nil {
			return MailTestResult{}, Invalid(Field("to", RuleInvalidFormat))
		}
		to = addr
	case actor.Local:
		return MailTestResult{}, Invalid(Field("to", RuleRequired))
	}
	if err := s.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return MailTestResult{}, err
	}
	if !actor.Local && s.users.limits != nil {
		if err := s.users.limits.TakeTestMail(actor.User.ID); err != nil {
			return MailTestResult{}, err
		}
	}
	lang := actor.User.Language
	if actor.Local {
		lang = snap.String(settings.SiteDefaultLanguage)
	}
	result := MailTestResult{OK: true}
	details := map[string]any{"ok": true}
	if err := s.users.Mailer.Send(ctx, testMail(to, lang)); err != nil {
		stage, code := mailStage(err), mailCode(err)
		message := err.Error()
		var se *mail.SendError
		if errors.As(err, &se) {
			message = se.Message
		}
		result = MailTestResult{FailedStep: &stage, SMTPCode: code, Message: &message}
		details = map[string]any{"ok": false, "failed_step": stage, "smtp_code": code}
	}
	err := s.audit.Record(context.WithoutCancel(ctx), s.db, actor, AuditEvent{
		Action: ActionMailTest, TargetType: TargetSettings, Details: details,
	})
	return result, err
}
