package mail

import (
	"encoding/base64"
	"errors"
	"mime"
	"strings"
	"testing"
	"time"
)

// parsedMessage splits a built message into its headers and its decoded
// body.
func parsedMessage(t *testing.T, raw []byte) (map[string]string, string) {
	t.Helper()
	text := string(raw)
	if strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") || strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\r") {
		t.Fatalf("message has a line break other than CRLF:\n%q", text)
	}
	head, body, ok := strings.Cut(text, "\r\n\r\n")
	if !ok {
		t.Fatalf("message has no blank line:\n%q", text)
	}
	headers := map[string]string{}
	for _, line := range strings.Split(head, "\r\n") {
		name, value, ok := strings.Cut(line, ": ")
		if !ok {
			t.Fatalf("header line %q", line)
		}
		headers[name] = value
	}
	for _, line := range strings.Split(strings.TrimSuffix(body, "\r\n"), "\r\n") {
		if len(line) > bodyLineLength {
			t.Errorf("body line of %d characters", len(line))
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(body, "\r\n", ""))
	if err != nil {
		t.Fatalf("body is not base64: %v", err)
	}
	return headers, string(decoded)
}

func TestMessageBuild(t *testing.T) {
	date := time.Date(2026, 12, 14, 15, 30, 0, 0, time.FixedZone("JST", 9*3600))
	m := Message{
		FromName: "ファイル共有", FromAddress: "NoReply@Example.org", To: "user@example.org",
		Subject: "[ファイル共有] パスワードの再設定", Body: "1 行目\n2 行目\r\n" + strings.Repeat("あ", 80), Date: date,
	}
	raw, err := m.Build()
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range raw {
		if c > '~' {
			t.Fatalf("byte %d is %#x, not 7-bit ASCII", i, c)
		}
	}
	headers, body := parsedMessage(t, raw)
	dec := new(mime.WordDecoder)
	from, err := dec.DecodeHeader(headers["From"])
	if err != nil || from != `ファイル共有 <noreply@example.org>` {
		t.Errorf("From = %q (%q, %v)", headers["From"], from, err)
	}
	if subject, err := dec.DecodeHeader(headers["Subject"]); err != nil || subject != m.Subject {
		t.Errorf("Subject = %q (%q, %v)", headers["Subject"], subject, err)
	}
	want := map[string]string{
		"To": "<user@example.org>", "Date": "Mon, 14 Dec 2026 06:30:00 +0000", "MIME-Version": "1.0",
		"Content-Type": "text/plain; charset=utf-8", "Content-Transfer-Encoding": "base64",
		"Auto-Submitted": "auto-generated",
	}
	for name, value := range want {
		if headers[name] != value {
			t.Errorf("%s = %q, want %q", name, headers[name], value)
		}
	}
	if _, ok := headers["Reply-To"]; ok {
		t.Error("Reply-To is present without ReplyTo")
	}
	id := headers["Message-ID"]
	if len(id) != len("<>@example.org")+32 || !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, "@example.org>") {
		t.Errorf("Message-ID = %q", id)
	}
	if want := "1 行目\r\n2 行目\r\n" + strings.Repeat("あ", 80); body != want {
		t.Errorf("body = %q, want %q", body, want)
	}

	m.ReplyTo, m.FromName = "Help@Example.org", "Files"
	raw, err = m.Build()
	if err != nil {
		t.Fatal(err)
	}
	headers, _ = parsedMessage(t, raw)
	if headers["Reply-To"] != "<help@example.org>" || headers["From"] != `"Files" <noreply@example.org>` {
		t.Errorf("Reply-To = %q, From = %q", headers["Reply-To"], headers["From"])
	}
}

func TestMessageBuildRejectsControlCharacters(t *testing.T) {
	base := Message{FromName: "Files", FromAddress: "noreply@example.org", To: "user@example.org", Subject: "Test", Date: time.Now()}
	for name, edit := range map[string]func(*Message){
		"subject CR LF": func(m *Message) { m.Subject = "Test\r\nBcc: other@example.org" },
		"subject LF":    func(m *Message) { m.Subject = "Test\nX: y" },
		"name":          func(m *Message) { m.FromName = "Files\r\n" },
		"to":            func(m *Message) { m.To = "user@example.org\r\nBcc: other@example.org" },
		"reply-to":      func(m *Message) { m.ReplyTo = "a@example.org\n" },
		"from":          func(m *Message) { m.FromAddress = "noreply@example.org\x00" },
	} {
		m := base
		edit(&m)
		if raw, err := m.Build(); !errors.Is(err, ErrHeaderValue) {
			t.Errorf("%s: Build = %q, %v; want ErrHeaderValue", name, raw, err)
		}
	}
	m := base
	m.To = "not an address"
	if _, err := m.Build(); !errors.Is(err, ErrInvalidAddress) {
		t.Errorf("invalid To: %v", err)
	}
}
