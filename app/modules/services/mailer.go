package services

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/settings"
)

// Kinds of mail, which the WARN line of a failed delivery names.
const (
	MailKindPasswordReset = "password_reset"
	MailKindEmailCode     = "email_code"
	MailKindNotice        = "notice"
	MailKindTest          = "test"
)

const (
	// MailConnections is how many SMTP connections may be open at once.
	MailConnections = 2
	// MailMaxPending is how many mails sent in the background may wait for
	// a connection or be sent at once; more are dropped.
	MailMaxPending = 50
	// mailFallbackLanguage is the language of the mails of a user whose
	// language is not one of the languages of the site.
	mailFallbackLanguage = "en"
)

// Names of the texts of the mails: the subject is mail.<name>.subject and
// the text mail.<name>.body of the server texts.
const (
	mailTextPasswordReset   = "passwordReset"
	mailTextEmailCode       = "emailCode"
	mailTextEmailChanged    = "emailChanged"
	mailTextPasswordChanged = "passwordChanged"
	mailTextTOTPDisabled    = "twoFactorDisabled"
	mailTextTOTPReset       = "twoFactorReset"
	mailTextTOTPLocked      = "twoFactorLocked"
	mailTextTest            = "test"
)

// Messages of the log lines of the mails.
const (
	mailFailedMessage  = "mail send failed"
	mailDroppedMessage = "mail dropped: too many pending messages"
)

// errMailNotConfigured reports a delivery while smtp.host is empty.
var errMailNotConfigured = errors.New("SMTP is not configured")

// Mail is one mail of an account operation, a notice or a test to one
// recipient: its kind, the address, the language and the time zone of its
// text, and the name and the values of its text.
type Mail struct {
	Kind     string
	To       string
	Language string
	Location *time.Location
	text     string
	params   map[string]string
}

// Mailer sends the mails of the server with the saved smtp.* settings. It
// runs nothing while idle: a mail sent at once uses the goroutine of its
// caller, and a mail sent in the background gets a goroutine of its own that
// ends with the delivery. At most MailConnections connections are open at
// once and at most MailMaxPending mails wait in the background. Nothing is
// sent again after a failure, and a stop of the server does not wait for
// the mails in progress.
type Mailer struct {
	snapshot  func(context.Context) *settings.Snapshot
	opener    settings.Opener
	publicURL string
	now       func() time.Time
	// deliver sends one message (mail.Send).
	deliver func(ctx context.Context, cfg mail.Config, from, to string, msg []byte) error
	slots   chan struct{}

	mu       sync.Mutex
	pending  int
	counters MailCounters
}

// NewMailer returns the mailer of the settings returned by snapshot; opener
// decrypts smtp.password and publicURL is the public URL of the site that
// the mails name ("" takes server.public_url of the settings).
func NewMailer(snapshot func(context.Context) *settings.Snapshot, opener settings.Opener, publicURL string) *Mailer {
	return &Mailer{
		snapshot: snapshot, opener: opener, publicURL: publicURL, now: time.Now, deliver: mail.Send,
		slots: make(chan struct{}, MailConnections),
	}
}

// MailAvailable reports whether SMTP is set up in snap (smtp.host is not
// empty).
func MailAvailable(snap *settings.Snapshot) bool {
	return snap.String(settings.SMTPHost) != ""
}

// Counters returns the deliveries since the start: the mails sent, the
// failures, and the time and the step of the last failure.
func (m *Mailer) Counters() MailCounters {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counters
}

// Send sends msg at once and returns the failure as a *mail.SendError. The
// wait for a free connection and the delivery together end at
// smtp.timeout_seconds; without a free connection by then nothing is sent
// and the step connect fails. Without SMTP it is errMailNotConfigured.
func (m *Mailer) Send(ctx context.Context, msg Mail) error {
	snap := m.snapshot(ctx)
	if !MailAvailable(snap) {
		return errMailNotConfigured
	}
	timeout := time.Duration(snap.Int(settings.SMTPTimeoutSeconds)) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case m.slots <- struct{}{}:
	case <-ctx.Done():
		err := &mail.SendError{Stage: mail.StageConnect, Message: "no free SMTP connection"}
		m.failed(msg.Kind, err)
		return err
	}
	defer func() { <-m.slots }()
	return m.send(ctx, snap, msg)
}

// Queue sends msg in the background and reports whether it was accepted:
// over MailMaxPending pending mails it is dropped with a WARN line. The
// delivery waits for a free connection without a deadline and then takes at
// most smtp.timeout_seconds. Without SMTP at the time of the delivery
// nothing is sent.
func (m *Mailer) Queue(msg Mail) bool {
	return m.background(func(ctx context.Context) {
		_ = m.sendQueued(ctx, msg)
	})
}

// background runs job in a goroutine of its own as one pending mail and
// reports whether it was accepted: over MailMaxPending pending mails it is
// dropped with a WARN line. job sends its mail with sendQueued.
func (m *Mailer) background(job func(ctx context.Context)) bool {
	m.mu.Lock()
	if m.pending >= MailMaxPending {
		m.mu.Unlock()
		slog.Warn(mailDroppedMessage)
		return false
	}
	m.pending++
	m.mu.Unlock()
	go func() {
		defer func() {
			m.mu.Lock()
			m.pending--
			m.mu.Unlock()
		}()
		job(context.Background())
	}()
	return true
}

// sendQueued sends msg from a goroutine of background: it waits for a free
// connection without a deadline and then takes at most
// smtp.timeout_seconds. Without SMTP nothing is sent and the answer is
// errMailNotConfigured.
func (m *Mailer) sendQueued(ctx context.Context, msg Mail) error {
	m.slots <- struct{}{}
	defer func() { <-m.slots }()
	snap := m.snapshot(ctx)
	if !MailAvailable(snap) {
		return errMailNotConfigured
	}
	timeout := time.Duration(snap.Int(settings.SMTPTimeoutSeconds)) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return m.send(ctx, snap, msg)
}

// send builds msg under snap and delivers it within ctx, counting the
// result.
func (m *Mailer) send(ctx context.Context, snap *settings.Snapshot, msg Mail) error {
	cfg, err := m.config(snap)
	if err != nil {
		se := &mail.SendError{Stage: mail.StageAuth, Message: "the SMTP password cannot be read"}
		m.failed(msg.Kind, se)
		slog.Warn("failed to read the SMTP password", "error", err)
		return se
	}
	if deadline, ok := ctx.Deadline(); ok {
		cfg.Timeout = time.Until(deadline)
	}
	raw, err := m.message(snap, msg).Build()
	if err != nil {
		se := &mail.SendError{Stage: mail.StageData, Message: err.Error()}
		m.failed(msg.Kind, se)
		return se
	}
	from := snap.String(settings.SMTPEnvelopeFrom)
	if from == "" {
		from = snap.String(settings.SMTPFromAddress)
	}
	if err := m.deliver(ctx, cfg, from, msg.To, raw); err != nil {
		var se *mail.SendError
		if !errors.As(err, &se) {
			se = &mail.SendError{Stage: mail.StageConnect, Message: err.Error()}
		}
		m.failed(msg.Kind, se)
		return se
	}
	m.mu.Lock()
	m.counters.Sent++
	m.mu.Unlock()
	return nil
}

// failed counts the failure se of a mail of kind and writes the WARN line
// (without the recipient and the text of the reply).
func (m *Mailer) failed(kind string, se *mail.SendError) {
	m.mu.Lock()
	m.counters.Failed++
	m.counters.LastFailureAt, m.counters.LastFailureStep = m.now(), se.Stage
	m.mu.Unlock()
	slog.Warn(mailFailedMessage, "kind", kind, "stage", se.Stage, "code", se.Code)
}

// config returns how to reach the SMTP server of snap.
func (m *Mailer) config(snap *settings.Snapshot) (mail.Config, error) {
	cfg := mail.Config{
		Host:       snap.String(settings.SMTPHost),
		Port:       int(snap.Int(settings.SMTPPort)),
		Security:   snap.String(settings.SMTPSecurity),
		Auth:       snap.Bool(settings.SMTPAuth),
		AuthMethod: snap.String(settings.SMTPAuthMethod),
		Username:   snap.String(settings.SMTPUsername),
		TLSVerify:  snap.Bool(settings.SMTPTLSVerify),
		CAFile:     snap.String(settings.SMTPCAFile),
		HeloName:   mail.EHLOName(snap.String(settings.SMTPHeloName), m.siteURL(snap)),
		Timeout:    time.Duration(snap.Int(settings.SMTPTimeoutSeconds)) * time.Second,
	}
	if cfg.Auth {
		password, err := snap.OpenSecret(settings.SMTPPassword, m.opener)
		if err != nil {
			return mail.Config{}, err
		}
		cfg.Password = string(password)
	}
	return cfg, nil
}

// siteURL returns the public URL of the site.
func (m *Mailer) siteURL(snap *settings.Snapshot) string {
	if m.publicURL != "" {
		return m.publicURL
	}
	return snap.String(settings.ServerPublicURL)
}

// message returns the message of msg under snap: the subject "[<site
// name>] <subject>", the text with the footer and, in a machine-translated
// language, the line that says so; the sender is smtp.from_name (the site
// name when empty) and smtp.from_address, with smtp.reply_to.
func (m *Mailer) message(snap *settings.Snapshot, msg Mail) mail.Message {
	lang := msg.Language
	if !i18n.IsLanguage(lang) {
		lang = mailFallbackLanguage
	}
	site := snap.String(settings.SiteName)
	params := maps.Clone(msg.params)
	if params == nil {
		params = map[string]string{}
	}
	params["site"], params["url"] = site, m.siteURL(snap)
	body := i18n.Text(lang, "mail."+msg.text+".body", params) + "\n\n--\n" + i18n.Text(lang, "mail.footer", params)
	if i18n.MachineTranslated(lang) {
		body += "\n" + i18n.Text(lang, "mail.machineTranslated", nil)
	}
	fromName := snap.String(settings.SMTPFromName)
	if fromName == "" {
		fromName = site
	}
	return mail.Message{
		FromName: fromName, FromAddress: snap.String(settings.SMTPFromAddress), To: msg.To,
		ReplyTo: snap.String(settings.SMTPReplyTo), Subject: "[" + site + "] " + i18n.Text(lang, "mail."+msg.text+".subject", nil),
		Body: body, Date: m.now(),
	}
}

// mailLocation returns the time zone of the dates in the mails to user: the
// time zone of the user, else site.default_timezone, else UTC.
func mailLocation(snap *settings.Snapshot, user *models.User) *time.Location {
	for _, name := range []string{user.Timezone, snap.String(settings.SiteDefaultTimezone)} {
		if name == "" {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.UTC
}

// userMail returns a mail of kind with the text name to user, in the
// language and the time zone of the user.
func userMail(snap *settings.Snapshot, user *models.User, kind, name string, params map[string]string) Mail {
	return Mail{Kind: kind, To: user.Email, Language: user.Language, Location: mailLocation(snap, user), text: name, params: params}
}

// passwordResetMail returns the mail with the password reset link to user,
// valid until expiresAt.
func passwordResetMail(snap *settings.Snapshot, user *models.User, link string, expiresAt time.Time) Mail {
	msg := userMail(snap, user, MailKindPasswordReset, mailTextPasswordReset, map[string]string{"link": link})
	msg.params["expires_at"] = i18n.MailTime(expiresAt, msg.Location)
	return msg
}

// emailCodeMail returns the mail with the confirmation code of the email
// address change of user to the new address, valid until expiresAt.
func emailCodeMail(snap *settings.Snapshot, user *models.User, newEmail, code string, expiresAt time.Time) Mail {
	msg := userMail(snap, user, MailKindEmailCode, mailTextEmailCode, map[string]string{"code": code})
	msg.To = newEmail
	msg.params["expires_at"] = i18n.MailTime(expiresAt, msg.Location)
	return msg
}

// emailChangedMail returns the notice to the previous address of user that
// the address became newEmail (masked) at changedAt.
func emailChangedMail(snap *settings.Snapshot, user *models.User, previous, newEmail string, changedAt time.Time) Mail {
	msg := userMail(snap, user, MailKindNotice, mailTextEmailChanged, map[string]string{"masked": maskAddress(newEmail)})
	msg.To = previous
	msg.params["changed_at"] = i18n.MailTime(changedAt, msg.Location)
	return msg
}

// passwordChangedMail returns the notice to user that the password changed
// at changedAt.
func passwordChangedMail(snap *settings.Snapshot, user *models.User, changedAt time.Time) Mail {
	msg := userMail(snap, user, MailKindNotice, mailTextPasswordChanged, map[string]string{})
	msg.params["changed_at"] = i18n.MailTime(changedAt, msg.Location)
	return msg
}

// totpChangedMail returns the notice to user that two-factor
// authentication was turned off (mailTextTOTPDisabled) or reset by an
// administrator (mailTextTOTPReset) at changedAt.
func totpChangedMail(snap *settings.Snapshot, user *models.User, text string, changedAt time.Time) Mail {
	msg := userMail(snap, user, MailKindNotice, text, map[string]string{})
	msg.params["changed_at"] = i18n.MailTime(changedAt, msg.Location)
	return msg
}

// totpLockedMail returns the notice to user that wrong second factors
// blocked the login ID at lockedAt.
func totpLockedMail(snap *settings.Snapshot, user *models.User, lockedAt time.Time) Mail {
	msg := userMail(snap, user, MailKindNotice, mailTextTOTPLocked, map[string]string{})
	msg.params["locked_at"] = i18n.MailTime(lockedAt, msg.Location)
	return msg
}

// testMail returns the test mail to the address to in lang.
func testMail(to, lang string) Mail {
	return Mail{Kind: MailKindTest, To: to, Language: lang, Location: time.UTC, text: mailTextTest}
}

// maskAddress returns address with its local part reduced to its first
// character and "***": "a***@example.org".
func maskAddress(address string) string {
	local, domain, ok := strings.Cut(address, "@")
	if !ok || local == "" {
		return "***"
	}
	_, size := utf8.DecodeRuneInString(local)
	return local[:size] + "***@" + domain
}

// passwordResetLink returns the link of the password reset page with token
// in its fragment, under the public URL.
func passwordResetLink(publicURL, token string) string {
	return strings.TrimRight(publicURL, "/") + "/password/reset#token=" + token
}

// mailCode returns the SMTP reply code of err for the answers, or nil.
func mailCode(err error) *int64 {
	var se *mail.SendError
	if errors.As(err, &se) && se.Code != 0 {
		code := int64(se.Code)
		return &code
	}
	return nil
}

// mailStage returns the failed step of err, connect when err is not a
// *mail.SendError.
func mailStage(err error) string {
	var se *mail.SendError
	if errors.As(err, &se) {
		return se.Stage
	}
	return mail.StageConnect
}
