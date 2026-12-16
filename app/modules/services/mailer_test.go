package services

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	netmail "net/mail"
	"strings"
	"sync"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/settings"
)

// sentMail is one message that a fakeDelivery received.
type sentMail struct {
	cfg      mail.Config
	from, to string
	raw      []byte
}

// fakeDelivery takes the deliveries of a Mailer instead of an SMTP server:
// it keeps the messages, answers err and, while hold is not nil, waits for
// hold to close or the deadline of the delivery.
type fakeDelivery struct {
	mu   sync.Mutex
	sent []sentMail
	err  error
	hold chan struct{}
}

func (d *fakeDelivery) deliver(ctx context.Context, cfg mail.Config, from, to string, msg []byte) error {
	d.mu.Lock()
	hold, err := d.hold, d.err
	d.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return &mail.SendError{Stage: mail.StageConnect, Message: ctx.Err().Error()}
		}
	}
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.sent = append(d.sent, sentMail{cfg: cfg, from: from, to: to, raw: msg})
	d.mu.Unlock()
	return nil
}

// messages returns the messages received so far.
func (d *fakeDelivery) messages() []sentMail {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]sentMail(nil), d.sent...)
}

// wait returns the messages once there are n of them, failing after five
// seconds.
func (d *fakeDelivery) wait(t *testing.T, n int) []sentMail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := d.messages()
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d messages delivered, want %d", len(got), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitIdle waits until m has no pending background mail, failing after
// five seconds.
func waitIdle(t *testing.T, m *Mailer) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.mu.Lock()
		n := m.pending
		m.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d mails still pending", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// withMail sets up SMTP for the account fixture: smtp.host and
// smtp.from_address, a keyring for the confirmation codes and a mailer on
// the clock of f whose deliveries go to the returned fakeDelivery.
func withMail(t *testing.T, f *accountFixture) (*fakeDelivery, *encryption.Keyring) {
	t.Helper()
	keyring, err := encryption.Generate(f.clock.t)
	if err != nil {
		t.Fatal(err)
	}
	f.setSetting(t, settings.SMTPHost, "smtp.example.test")
	f.setSetting(t, settings.SMTPFromAddress, "noreply@example.test")
	f.setSetting(t, settings.ServerPublicURL, "https://files.example.test")
	d := &fakeDelivery{}
	m := NewMailer(f.users.snapshot, keyring, "")
	m.now, m.deliver = f.clock.now, d.deliver
	f.users.Mailer, f.users.Keyring = m, keyring
	t.Cleanup(func() { waitIdle(t, m) })
	return d, keyring
}

// decodedMail is a delivered message with its subject and text decoded.
type decodedMail struct {
	header  netmail.Header
	subject string
	body    string
}

// decode parses a delivered message.
func decode(t *testing.T, raw []byte) decodedMail {
	t.Helper()
	msg, err := netmail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, msg.Body))
	if err != nil {
		t.Fatal(err)
	}
	return decodedMail{header: msg.Header, subject: subject, body: string(b)}
}

func TestMailerMessage(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	d, keyring := withMail(t, f)
	sealed, err := keyring.SealSetting(settings.SMTPPassword, []byte("smtp secret"))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		settings.SiteName: "Files", settings.SMTPReplyTo: "help@example.test", settings.SMTPEnvelopeFrom: "bounce@example.test",
		settings.SMTPAuth: "true", settings.SMTPUsername: "relay", settings.SMTPPassword: sealed, settings.SMTPPort: "2525",
	} {
		f.setSetting(t, k, v)
	}
	user := f.addUser(t, "user@example.test", models.RoleUser)
	user.Language, user.Timezone = "ja", "Asia/Tokyo"
	snap := f.users.snapshot(ctx)
	expires := time.Date(2026, 3, 4, 5, 6, 0, 0, time.UTC)
	if err := f.users.Mailer.Send(ctx, passwordResetMail(snap, &user, "https://files.example.test/password/reset#token=x", expires)); err != nil {
		t.Fatal(err)
	}
	got := d.messages()
	if len(got) != 1 {
		t.Fatalf("delivered %d", len(got))
	}
	cfg := got[0].cfg
	if cfg.Host != "smtp.example.test" || cfg.Port != 2525 || cfg.Username != "relay" || cfg.Password != "smtp secret" ||
		cfg.HeloName != "files.example.test" || cfg.Security != settings.SMTPSecuritySTARTTLS || !cfg.TLSVerify || cfg.Timeout <= 0 {
		t.Errorf("config = %+v", cfg)
	}
	if got[0].from != "bounce@example.test" || got[0].to != "user@example.test" {
		t.Errorf("envelope = %q -> %q", got[0].from, got[0].to)
	}
	m := decode(t, got[0].raw)
	if from := m.header.Get("From"); !strings.Contains(from, "Files") || !strings.Contains(from, "<noreply@example.test>") {
		t.Errorf("From = %q", from)
	}
	if m.header.Get("Reply-To") != "<help@example.test>" || !strings.HasPrefix(m.subject, "[Files] ") {
		t.Errorf("Reply-To = %q, Subject = %q", m.header.Get("Reply-To"), m.subject)
	}
	if date := m.header.Get("Date"); !strings.HasSuffix(date, "+0000") {
		t.Errorf("Date = %q", date)
	}
	if !strings.Contains(m.body, "2026-03-04 14:06 (UTC+09:00)") || !strings.Contains(m.body, "#token=x") ||
		!strings.Contains(m.body, "https://files.example.test") || strings.Contains(m.body, "machine") {
		t.Errorf("body = %q", m.body)
	}

	// A machine-translated language ends with the line that says so; a
	// language that the site does not have falls back to English.
	f.setSetting(t, settings.SMTPEnvelopeFrom, "")
	for lang, want := range map[string]string{"de": "maschinell", "xx": "Reset your password"} {
		user.Language = lang
		if err := f.users.Mailer.Send(ctx, passwordResetMail(snap, &user, "link", expires)); err != nil {
			t.Fatal(err)
		}
		last := d.messages()[len(d.messages())-1]
		if last.from != "noreply@example.test" {
			t.Errorf("envelope from = %q", last.from)
		}
		if m := decode(t, last.raw); !strings.Contains(m.subject+m.body, want) {
			t.Errorf("%s: %q %q", lang, m.subject, m.body)
		}
	}
	if c := f.users.Mailer.Counters(); c.Sent != 3 || c.Failed != 0 {
		t.Errorf("counters = %+v", c)
	}
}

func TestMailerFailures(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	m := NewMailer(f.users.snapshot, nil, "")
	if err := m.Send(ctx, testMail("a@example.test", "en")); !errors.Is(err, errMailNotConfigured) {
		t.Errorf("without SMTP = %v", err)
	}
	d, _ := withMail(t, f)
	m = f.users.Mailer
	d.err = &mail.SendError{Stage: mail.StageRcptTo, Code: 550, Message: "no such user"}
	err := m.Send(ctx, testMail("a@example.test", "en"))
	if mailStage(err) != mail.StageRcptTo || *mailCode(err) != 550 {
		t.Errorf("Send = %v", err)
	}
	d.err = errors.New("dial failed")
	if err := m.Send(ctx, testMail("a@example.test", "en")); mailStage(err) != mail.StageConnect || mailCode(err) != nil {
		t.Errorf("Send = %v", err)
	}
	if c := m.Counters(); c.Failed != 2 || c.Sent != 0 || c.LastFailureStep != mail.StageConnect || !c.LastFailureAt.Equal(f.clock.t) {
		t.Errorf("counters = %+v", c)
	}

	// Without a free connection by the deadline nothing is sent.
	d.err = nil
	m.slots <- struct{}{}
	m.slots <- struct{}{}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := m.Send(short, testMail("a@example.test", "en")); mailStage(err) != mail.StageConnect {
		t.Errorf("without a connection = %v", err)
	}
	<-m.slots
	<-m.slots
	if len(d.messages()) != 0 {
		t.Error("a message was delivered")
	}
}

func TestMailerPending(t *testing.T) {
	f := newAccountFixture(t)
	d, _ := withMail(t, f)
	m := f.users.Mailer
	d.hold = make(chan struct{})
	for i := range MailMaxPending {
		if !m.Queue(testMail("a@example.test", "en")) {
			t.Fatalf("mail %d dropped", i)
		}
	}
	if m.Queue(testMail("a@example.test", "en")) {
		t.Error("a mail over the limit was accepted")
	}
	close(d.hold)
	d.wait(t, MailMaxPending)
	waitIdle(t, m)
	if !m.Queue(testMail("a@example.test", "en")) {
		t.Error("a mail after the others was dropped")
	}
	d.wait(t, MailMaxPending+1)

	// Without SMTP at the time of the delivery nothing is sent.
	waitIdle(t, m)
	f.setSetting(t, settings.SMTPHost, "")
	m.Queue(testMail("a@example.test", "en"))
	waitIdle(t, m)
	if n := len(d.messages()); n != MailMaxPending+1 {
		t.Errorf("delivered %d", n)
	}
}

func TestMailHelpers(t *testing.T) {
	for in, want := range map[string]string{
		"alice@example.org": "a***@example.org", "x@example.org": "x***@example.org",
		"été@example.org": "é***@example.org", "nobody": "***",
	} {
		if got := maskAddress(in); got != want {
			t.Errorf("maskAddress(%q) = %q", in, got)
		}
	}
	if got := passwordResetLink("https://files.example.org/", "shp_x"); got != "https://files.example.org/password/reset#token=shp_x" {
		t.Errorf("passwordResetLink = %q", got)
	}
	snap := settings.Defaults()
	for tz, want := range map[string]string{"Europe/Berlin": "Europe/Berlin", "": "Asia/Tokyo", "Nowhere/City": "Asia/Tokyo"} {
		if got := mailLocation(snap, &models.User{Timezone: tz}).String(); got != want {
			t.Errorf("mailLocation(%q) = %s", tz, got)
		}
	}
}
