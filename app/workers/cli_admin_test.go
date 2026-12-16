package workers

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// smtpSink is an SMTP server on a loopback port that accepts every mail
// without TLS or authentication and keeps the decoded bodies by recipient.
type smtpSink struct {
	ln    net.Listener
	mu    sync.Mutex
	mails map[string][]string
}

func newSMTPSink(t *testing.T) *smtpSink {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &smtpSink{ln: ln, mails: map[string][]string{}}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

// port returns the port of the sink.
func (s *smtpSink) port() string {
	return strconv.Itoa(s.ln.Addr().(*net.TCPAddr).Port)
}

// serve runs one SMTP session.
func (s *smtpSink) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	text := textproto.NewConn(conn)
	reply := func(line string) { _ = text.PrintfLine("%s", line) }
	reply("220 sink ESMTP")
	var rcpts []string
	for {
		line, err := text.ReadLine()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			reply("250 sink")
		case "MAIL":
			rcpts = nil
			reply("250 ok")
		case "RCPT":
			if i, j := strings.Index(arg, "<"), strings.Index(arg, ">"); i >= 0 && j > i {
				rcpts = append(rcpts, strings.ToLower(arg[i+1:j]))
			}
			reply("250 ok")
		case "DATA":
			reply("354 go ahead")
			data, err := text.ReadDotBytes()
			if err != nil {
				return
			}
			s.save(rcpts, data)
			reply("250 ok")
		case "RSET", "NOOP":
			reply("250 ok")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("502 not implemented")
		}
	}
}

// save keeps the body of the message data, decoded from base64, for each
// recipient.
func (s *smtpSink) save(rcpts []string, data []byte) {
	body := string(data)
	if msg, err := mail.ReadMessage(bytes.NewReader(data)); err == nil {
		raw, _ := io.ReadAll(msg.Body)
		body = string(raw)
		if strings.EqualFold(msg.Header.Get("Content-Transfer-Encoding"), "base64") {
			if dec, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(body), "")); err == nil {
				body = string(dec)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rcpts {
		s.mails[r] = append(s.mails[r], body)
	}
}

// take waits for a mail to addr (some are sent in the background) and
// returns its body, removing it.
func (s *smtpSink) take(t *testing.T, addr string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		if list := s.mails[addr]; len(list) > 0 {
			s.mails[addr] = list[1:]
			s.mu.Unlock()
			return list[0]
		}
		s.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("no mail to %s", addr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// closedPort returns a loopback port that refuses connections.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return strconv.Itoa(port)
}

// writePNG writes a PNG image of 2x2 pixels to a new file and returns its
// path.
func writePNG(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "logo.png")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// expectExit runs args and fails the test unless the command ends with
// the exit code code and, when want is not empty, an error that contains
// it.
func (r *cliRunner) expectExit(code int, want string, args ...string) {
	r.t.Helper()
	_, err := r.run(modules.OutputText, args...)
	if modules.ExitCodeOf(err) != code || (want != "" && (err == nil || !strings.Contains(err.Error(), want))) {
		r.t.Errorf("%q = %v, want exit code %d with %q", args, err, code, want)
	}
}

// mailSettings are the arguments of settings set that make the site send
// its mails to the port.
func mailSettings(port string) []string {
	return []string{"settings", "set", settings.SMTPHost + "=127.0.0.1", settings.SMTPPort + "=" + port,
		settings.SMTPSecurity + "=" + settings.SMTPSecurityNone, settings.SMTPFromAddress + "=noreply@example.test",
		settings.SMTPTimeoutSeconds + "=2", settings.SecurityPasswordResetEnabled + "=true"}
}

// noMailSettings are the arguments of settings reset that stop the mails.
var noMailSettings = []string{"settings", "reset", settings.SMTPHost, settings.SMTPPort, settings.SMTPSecurity,
	settings.SMTPFromAddress, settings.SMTPTimeoutSeconds, settings.SMTPPassword, settings.SecurityPasswordResetEnabled}

// cliAdminScenario runs the settings, log, stats and user anonymize
// commands that both modes have, after cliUserScenario deleted its user.
// It leaves the site sending its mails to sink (noMailSettings stops them);
// reauth are the re-authentication arguments of the mode.
func cliAdminScenario(t *testing.T, f *apiFixture, r *cliRunner, sink *smtpSink, reauth ...string) {
	with := func(args ...string) []string { return append(args, reauth...) }
	mode := "local"
	if r.remote {
		mode = "remote"
	}
	quiet := func(args ...string) string { return r.must(modules.OutputQuiet, args...) }

	// Reading the settings.
	r.must(modules.OutputText, "settings", "list")
	if out := quiet("settings", "list", "--category", "mail"); !strings.Contains(out, settings.SMTPHost+"\n") || strings.Contains(out, "site.name") {
		t.Errorf("%s: settings list --category mail -q = %q", mode, out)
	}
	r.expectExit(modules.ExitArgument, "Sections of --category", "settings", "list", "--category", "nope")
	if got := quiet("settings", "get", "site.name"); got != "SecureHands\n" {
		t.Errorf("%s: settings get -q = %q", mode, got)
	}
	r.expectExit(modules.ExitArgument, "unknown setting", "settings", "get", "no.such")
	var schema struct {
		Items []struct {
			Key          string `json:"key"`
			Required     bool   `json:"required"`
			RequiredWhen string `json:"required_when"`
		} `json:"items"`
	}
	r.mustJSON(&schema, "settings", "schema")
	i := slices.IndexFunc(schema.Items, func(d struct {
		Key          string `json:"key"`
		Required     bool   `json:"required"`
		RequiredWhen string `json:"required_when"`
	}) bool {
		return d.Key == settings.SMTPUsername
	})
	if i < 0 || schema.Items[i].RequiredWhen != settings.SMTPAuth+"=true" {
		t.Errorf("%s: settings schema = %+v", mode, schema)
	}
	if out := r.must(modules.OutputText, "settings", "schema"); !strings.Contains(out, "required when "+settings.SMTPAuth+"=true") {
		t.Errorf("%s: settings schema lacks the requirement:\n%s", mode, out)
	}

	// Changing the settings: a secret is never an argument, a dry run saves
	// nothing, and the changes are saved at once.
	r.expectExit(modules.ExitArgument, "--secret-file", with("settings", "set", settings.SMTPPassword+"=hunter2")...)
	if out := quiet(with("settings", "set", "site.name=Vault", "--dry-run")...); !strings.Contains(out, "requests_stopped=0\n") {
		t.Errorf("%s: settings set --dry-run -q = %q", mode, out)
	}
	if got := quiet("settings", "get", "site.name"); got != "SecureHands\n" {
		t.Errorf("%s: site.name after a dry run = %q", mode, got)
	}
	secret := writeSecret(t, "smtp secret")
	out := quiet(with(append(mailSettings(closedPort(t)), "--secret-file", settings.SMTPPassword+"="+secret)...)...)
	if !strings.Contains(out, settings.SMTPPassword+"=set\n") || !strings.Contains(out, settings.SMTPHost+"=127.0.0.1\n") {
		t.Errorf("%s: settings set -q = %q", mode, out)
	}
	if out := r.must(modules.OutputText, with("settings", "set", "site.name=Vault")...); !strings.Contains(out, "site.name: SecureHands -> Vault") {
		t.Errorf("%s: settings set printed %q", mode, out)
	}
	if out := r.must(modules.OutputText, with("settings", "set", "site.name=Vault")...); !strings.Contains(out, "No changes; nothing was saved.") {
		t.Errorf("%s: settings set without a change printed %q", mode, out)
	}
	r.must(modules.OutputText, with("settings", "reset", "site.name")...)
	if got := quiet("settings", "get", "site.name"); got != "SecureHands\n" {
		t.Errorf("%s: site.name after the reset = %q", mode, got)
	}
	r.expectExit(modules.ExitArgument, "pass -y", with("settings", "set", settings.ServerPublicURL+"=https://other.example.org")...)

	// The test mail fails on a closed port, then reaches the sink.
	if r.remote {
		if _, err := r.run(modules.OutputQuiet, with("settings", "test-mail")...); modules.ExitCodeOf(err) != modules.ExitExec ||
			!strings.Contains(err.Error(), "connect") {
			t.Errorf("%s: settings test-mail to a closed port = %v", mode, err)
		}
	} else {
		r.expectExit(modules.ExitArgument, "--to", "settings", "test-mail")
	}
	quiet(with("settings", "set", settings.SMTPPort+"="+sink.port())...)
	if got := quiet(with("settings", "test-mail", "--to", "ops@example.test")...); got != "ok\n" {
		t.Errorf("%s: settings test-mail -q = %q", mode, got)
	}
	sink.take(t, "ops@example.test")

	// The logo.
	if got := quiet(with("settings", "logo", "set", writePNG(t))...); got != "set\n" {
		t.Errorf("%s: settings logo set -q = %q", mode, got)
	}
	r.expectExit(modules.ExitArgument, ".png or .webp", with("settings", "logo", "set", writeSecret(t, "GIF89a"))...)
	if got := quiet(with("settings", "logo", "delete")...); got != "deleted\n" {
		t.Errorf("%s: settings logo delete -q = %q", mode, got)
	}

	// The logs.
	var audit struct {
		Items []struct {
			Action string `json:"action"`
		} `json:"items"`
	}
	r.mustJSON(&audit, "log", "list", "--kind", "audit", "--event", "settings.update", "--result", "success", "--all-pages")
	if len(audit.Items) < 4 || slices.ContainsFunc(audit.Items, func(e struct {
		Action string `json:"action"`
	}) bool {
		return e.Action != "settings.update"
	}) {
		t.Errorf("%s: log list --event settings.update = %+v", mode, audit)
	}
	if out := r.must(modules.OutputText, "log", "list", "--kind", "audit", "--limit", "5"); !strings.Contains(out, "TIME") || !strings.Contains(out, "settings.update") {
		t.Errorf("%s: log list printed %q", mode, out)
	}
	r.must(modules.OutputText, "log", "list", "--kind", "access", "--from", "2000-01-01")
	r.expectExit(modules.ExitArgument, "audit only", "log", "list", "--kind", "access", "--result", "success")
	dir := t.TempDir()
	path := strings.TrimSpace(quiet("log", "export", "--kind", "audit", "--format", "csv", "-o", dir))
	if raw, err := os.ReadFile(path); err != nil || filepath.Dir(path) != dir || !bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		t.Errorf("%s: log export wrote %s: %.20q, %v", mode, path, raw, err)
	}
	r.expectExit(modules.ExitArgument, "--force", "log", "export", "--kind", "audit", "--format", "csv", "-o", path)
	quiet("log", "export", "--kind", "access", "--format", "json", "-o", path, "--force")
	if raw, err := os.ReadFile(path); err != nil || !bytes.HasPrefix(raw, []byte("[")) {
		t.Errorf("%s: log export --format json wrote %.20q, %v", mode, raw, err)
	}
	r.expectExit(modules.ExitArgument, "30 days", with("log", "purge", "--kind", "access", "--before", time.Now().Format(time.DateOnly), "-y")...)
	r.expectExit(modules.ExitArgument, "pass -y", with("log", "purge", "--kind", "audit", "--before", "2000-01-01")...)
	for _, kind := range []string{"audit", "access"} {
		if got := quiet(with("log", "purge", "--kind", kind, "--before", "2000-01-01", "-y")...); got != "0\n" {
			t.Errorf("%s: log purge --kind %s -q = %q", mode, kind, got)
		}
	}

	// The request of a person about the records of an IP address.
	period := []string{"--from", "2000-01-01", "--to", "2100-01-01"}
	privacy := func(args ...string) []string { return append(append(args, period...), "--ip", "192.0.2.0/24") }
	r.expectExit(modules.ExitArgument, "--ip, --file and --request", append([]string{"log", "access", "search"}, period...)...)
	r.must(modules.OutputText, privacy("log", "access", "search")...)
	path = filepath.Join(dir, "person.csv")
	quiet(privacy("log", "access", "export", "--format", "csv", "-o", path)...)
	if _, err := os.Stat(path); err != nil {
		t.Errorf("%s: log access export: %v", mode, err)
	}
	counts := quiet(privacy("log", "access", "anonymize", "--dry-run")...)
	if !strings.Contains(counts, "access_logs=") || !strings.Contains(counts, "upload_sessions=") {
		t.Errorf("%s: log access anonymize --dry-run -q = %q", mode, counts)
	}
	if counts != "access_logs=0\naudit_logs=0\nupload_sessions=0\n" {
		r.expectExit(modules.ExitArgument, "pass -y", with(privacy("log", "access", "delete")...)...)
	}
	quiet(with(privacy("log", "access", "anonymize", "--ip-mode", "truncated", "-y")...)...)
	quiet(with(privacy("log", "access", "delete", "-y")...)...)
	if got := quiet(privacy("log", "access", "delete", "--dry-run")...); !strings.HasPrefix(got, "access_logs=0\n") {
		t.Errorf("%s: log access delete --dry-run after the deletion = %q", mode, got)
	}

	// The status and the statistics.
	text := r.must(modules.OutputText, "stats", "show")
	if !strings.Contains(text, "Log audit") || strings.Contains(text, "not running") == r.remote {
		t.Errorf("%s: stats show printed %q", mode, text)
	}
	var status struct {
		Running  bool `json:"running"`
		LogFiles *struct {
			Audit struct {
				Dropped int64 `json:"dropped"`
			} `json:"audit"`
		} `json:"log_files"`
	}
	r.mustJSON(&status, "stats", "show")
	if status.Running != r.remote || (status.LogFiles != nil) != r.remote {
		t.Errorf("%s: stats show --json = %+v", mode, status)
	}
	quiet("stats", "show")
	today := time.Now().Format(time.DateOnly)
	if out := r.must(modules.OutputText, "stats", "usage", "--from", time.Now().AddDate(0, 0, -7).Format(time.DateOnly), "--to", today,
		"--granularity", "day"); !strings.Contains(out, "START") || !strings.Contains(out, "all time") {
		t.Errorf("%s: stats usage printed %q", mode, out)
	}
	if out := quiet("stats", "usage", "--from", today, "--to", today, "--granularity", "hour"); !strings.Contains(out, "downloads=") {
		t.Errorf("%s: stats usage -q = %q", mode, out)
	}
	r.expectExit(modules.ExitArgument, "after --from", "stats", "usage", "--from", today+"T10:00:00Z", "--to", today+"T09:00:00Z", "--granularity", "day")

	// Anonymizing the user that cliUserScenario deleted.
	var deleted struct {
		Items []struct {
			ID    int64   `json:"id"`
			Email *string `json:"email"`
		} `json:"items"`
	}
	r.mustJSON(&deleted, "user", "list", "--deleted", "--all-pages")
	var id string
	for _, u := range deleted.Items {
		if u.Email != nil && *u.Email == mode+"-new@example.test" {
			id = strconv.FormatInt(u.ID, 10)
		}
	}
	if id == "" {
		t.Fatalf("%s: user list --deleted = %+v", mode, deleted)
	}
	r.expectExit(modules.ExitArgument, "pass -y", with("user", "anonymize", id)...)
	r.expectExit(modules.ExitArgument, "", with("user", "anonymize", strconv.FormatInt(f.admin.ID, 10), "-y")...)
	var anon struct {
		Email      *string `json:"email"`
		Anonymized bool    `json:"anonymized"`
	}
	r.mustJSON(&anon, with("user", "anonymize", id, "-y")...)
	if anon.Email != nil || !anon.Anonymized {
		t.Errorf("%s: user anonymize = %+v", mode, anon)
	}
}

// cliMailScenario runs the password reset and the confirmation of an email
// address change through the remote mode, with the mails of the site
// reaching sink.
func cliMailScenario(t *testing.T, f *apiFixture, rt *recordingTransport, r *cliRunner, sink *smtpSink, pw string) {
	// The password reset of a user who forgot the password: the link is
	// read from a file and works once.
	forgot := f.addUser(t, "forgot@example.test", models.RoleUser)
	if out := r.must(modules.OutputText, "password-reset", "request", "https://files.example.org", forgot.Email); !strings.Contains(out,
		"If the login ID is registered, a password reset email has been sent.") {
		t.Errorf("password-reset request printed %q", out)
	}
	link := regexp.MustCompile(`https://\S+/password/reset#token=\S+`).FindString(sink.take(t, forgot.Email))
	if link == "" {
		t.Fatal("the password reset mail has no link")
	}
	linkFile, newPassword := writeSecret(t, link), writeSecret(t, "a brand new passphrase 7")
	if got := r.must(modules.OutputQuiet, "password-reset", "complete", "--url-file", linkFile, "--password-file", newPassword); got != "reset\n" {
		t.Errorf("password-reset complete -q = %q", got)
	}
	r.expectExit(modules.ExitArgument, "", "password-reset", "complete", "--url-file", linkFile, "--password-file", newPassword)
	r.expectExit(modules.ExitArgument, "invalid link", "password-reset", "complete", "--url-file", writeSecret(t, "https://files.example.org/r/x"))
	login := f.do(t, http.MethodPost, "/api/v1/auth/login", `{"email":"forgot@example.test","password":"a brand new passphrase 7"}`, nil)
	if login.Code != http.StatusOK {
		t.Errorf("login with the new password: %d %s", login.Code, login.Body)
	}

	// The change of the email address of a user, confirmed with the code
	// of the mail to the new address.
	mover := f.addUser(t, "mover@example.test", models.RoleUser)
	mr := remoteRunner(t, rt, f.addKey(t, mover, models.ScopeMeRead, models.ScopeMeWrite))
	mr.must(modules.OutputText, "me", "email", "change", "moved@example.test", "--reauth-password-file", pw)
	code := regexp.MustCompile(`\b\d{6}\b`).FindString(sink.take(t, "moved@example.test"))
	if code == "" {
		t.Fatal("the confirmation mail has no code")
	}
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	mr.expectExit(modules.ExitArgument, "", "me", "email", "verify", "--code", wrong)
	mr.expectExit(modules.ExitArgument, "terminal", "me", "email", "verify")
	if got := mr.must(modules.OutputQuiet, "me", "email", "verify", "--code", code); got != "moved@example.test\n" {
		t.Errorf("me email verify -q = %q", got)
	}
}
