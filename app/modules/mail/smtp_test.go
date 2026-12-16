package mail

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The credentials that the fake server accepts.
const (
	fakeUser     = "mailer"
	fakePassword = "s3cret-pass"
)

// fakeServer is an SMTP server on 127.0.0.1 for the tests: it offers what
// its fields say and records what the client sent.
type fakeServer struct {
	t   *testing.T
	ln  net.Listener
	cfg *tls.Config
	// implicitTLS starts TLS on accept; startTLS offers STARTTLS.
	implicitTLS bool
	startTLS    bool
	// auth are the AUTH mechanisms offered (none when empty); extensions
	// are further EHLO lines.
	auth       []string
	extensions []string
	// silent accepts connections and never answers.
	silent bool
	// echo, when not empty, starts the reply of a failed AUTH, which then
	// repeats every line that the client sent and its base64 decoded form.
	echo string

	mu       sync.Mutex
	ehlo     []string
	authUsed []string
	mailFrom []string
	rcptTo   []string
	data     [][]byte
	tlsSeen  bool
}

// newFakeServer starts a server with the certificate of cert and returns it
// after edit has set its offers.
func newFakeServer(t *testing.T, cert tls.Certificate, edit func(*fakeServer)) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{t: t, ln: ln, cfg: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
	if edit != nil {
		edit(s)
	}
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

// port returns the port of the server.
func (s *fakeServer) port() int {
	return s.ln.Addr().(*net.TCPAddr).Port
}

// serve runs one session.
func (s *fakeServer) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if s.silent {
		_, _ = io.Copy(io.Discard, conn)
		return
	}
	if s.implicitTLS {
		tc := tls.Server(conn, s.cfg)
		if tc.Handshake() != nil {
			return
		}
		conn = tc
		s.record(func() { s.tlsSeen = true })
	}
	text := textproto.NewConn(conn)
	reply := func(format string, args ...any) { _ = text.PrintfLine(format, args...) }
	reply("220 fake ESMTP")
	secure := s.implicitTLS
	for {
		line, err := text.ReadLine()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			s.record(func() { s.ehlo = append(s.ehlo, arg) })
			lines := []string{"fake"}
			if s.startTLS && !secure {
				lines = append(lines, "STARTTLS")
			}
			if len(s.auth) > 0 {
				lines = append(lines, "AUTH "+strings.Join(s.auth, " "))
			}
			lines = append(lines, s.extensions...)
			for i, l := range lines {
				sep := "-"
				if i == len(lines)-1 {
					sep = " "
				}
				reply("250%s%s", sep, l)
			}
		case "STARTTLS":
			reply("220 go ahead")
			tc := tls.Server(conn, s.cfg)
			if tc.Handshake() != nil {
				return
			}
			conn, secure = tc, true
			text = textproto.NewConn(conn)
			s.record(func() { s.tlsSeen = true })
		case "AUTH":
			mech, initial, _ := strings.Cut(arg, " ")
			s.record(func() { s.authUsed = append(s.authUsed, strings.ToUpper(mech)) })
			ok, seen := s.authenticate(text, strings.ToUpper(mech), initial)
			switch {
			case ok:
				reply("235 accepted")
			case s.echo != "":
				reply("535 %s%s", s.echo, strings.Join(seen, " "))
			default:
				reply("535 authentication failed")
			}
		case "MAIL":
			s.record(func() { s.mailFrom = append(s.mailFrom, arg) })
			reply("250 ok")
		case "RCPT":
			s.record(func() { s.rcptTo = append(s.rcptTo, arg) })
			reply("250 ok")
		case "DATA":
			reply("354 go ahead")
			b, err := io.ReadAll(text.DotReader())
			if err != nil {
				return
			}
			s.record(func() { s.data = append(s.data, b) })
			reply("250 queued")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

// authenticate runs the exchange of mechanism mech and reports whether the
// client sent fakeUser and fakePassword, with every line the client sent and
// its base64 decoded form.
func (s *fakeServer) authenticate(text *textproto.Conn, mech, initial string) (bool, []string) {
	var seen []string
	decode := func(line string) string {
		b, _ := base64.StdEncoding.DecodeString(line)
		seen = append(seen, line, string(b))
		return string(b)
	}
	read := func(prompt string) string {
		_ = text.PrintfLine("334 %s", base64.StdEncoding.EncodeToString([]byte(prompt)))
		line, _ := text.ReadLine()
		return decode(line)
	}
	switch mech {
	case "PLAIN":
		return decode(initial) == "\x00"+fakeUser+"\x00"+fakePassword, seen
	case "LOGIN":
		return read("Username:") == fakeUser && read("Password:") == fakePassword, seen
	case "CRAM-MD5":
		challenge := "<1.2@fake>"
		user, digest, _ := strings.Cut(read(challenge), " ")
		m := hmac.New(md5.New, []byte(fakePassword))
		m.Write([]byte(challenge))
		return user == fakeUser && digest == hex.EncodeToString(m.Sum(nil)), seen
	}
	return false, seen
}

// record runs fn under the lock of the server.
func (s *fakeServer) record(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

// snapshot returns a copy of what the server recorded.
func (s *fakeServer) snapshot() fakeServer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fakeServer{
		ehlo: slices.Clone(s.ehlo), authUsed: slices.Clone(s.authUsed), mailFrom: slices.Clone(s.mailFrom),
		rcptTo: slices.Clone(s.rcptTo), data: slices.Clone(s.data), tlsSeen: s.tlsSeen,
	}
}

// testCertificate returns a self-signed certificate for 127.0.0.1, ::1 and
// localhost, and the path of a CA file that holds it.
func testCertificate(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake smtp"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(certPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return cert, caFile
}

// dialTo returns a Dial that connects to the fake server whatever the host
// and records the addresses asked for.
func dialTo(s *fakeServer, asked *[]string) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if asked != nil {
			*asked = append(*asked, address)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, s.ln.Addr().String())
	}
}

// testMessage returns a built message with Japanese text.
func testMessage(t *testing.T) []byte {
	t.Helper()
	raw, err := Message{
		FromName: "テスト", FromAddress: "noreply@example.org", To: "user@example.org",
		Subject: "テストメール", Body: "テストです。", Date: time.Now(),
	}.Build()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// baseConfig returns a configuration for the fake server s.
func baseConfig(s *fakeServer, security, caFile string) Config {
	return Config{
		Host: "127.0.0.1", Port: s.port(), Security: security, TLSVerify: true, CAFile: caFile,
		HeloName: "files.example.org", Timeout: 5 * time.Second,
	}
}

// sendError returns err as a *SendError, failing the test otherwise.
func sendError(t *testing.T, err error) *SendError {
	t.Helper()
	var se *SendError
	if !errors.As(err, &se) {
		t.Fatalf("error %v is not a *SendError", err)
	}
	return se
}

func TestSendSecurityAndAuth(t *testing.T) {
	cert, caFile := testCertificate(t)
	msg := testMessage(t)
	for _, c := range []struct {
		name     string
		security string
		method   string
		offers   []string
		used     string
	}{
		{"none", SecurityNone, "", nil, ""},
		{"starttls", SecuritySTARTTLS, "", nil, ""},
		{"tls", SecurityTLS, "", nil, ""},
		{"starttls plain", SecuritySTARTTLS, AuthPlain, []string{"PLAIN", "LOGIN"}, "PLAIN"},
		{"starttls login", SecuritySTARTTLS, AuthLogin, []string{"PLAIN", "LOGIN"}, "LOGIN"},
		{"tls cram-md5", SecurityTLS, AuthCRAMMD5, []string{"CRAM-MD5"}, "CRAM-MD5"},
		{"auto plain", SecurityTLS, AuthAuto, []string{"CRAM-MD5", "LOGIN", "PLAIN"}, "PLAIN"},
		{"auto login", SecuritySTARTTLS, AuthAuto, []string{"CRAM-MD5", "LOGIN"}, "LOGIN"},
		{"auto cram-md5", SecuritySTARTTLS, AuthAuto, []string{"CRAM-MD5"}, "CRAM-MD5"},
		{"loopback plain", SecurityNone, AuthPlain, []string{"PLAIN"}, "PLAIN"},
		{"loopback login", SecurityNone, AuthLogin, []string{"LOGIN"}, "LOGIN"},
		{"loopback auto", SecurityNone, AuthAuto, []string{"CRAM-MD5"}, "CRAM-MD5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newFakeServer(t, cert, func(s *fakeServer) {
				s.implicitTLS, s.startTLS, s.auth = c.security == SecurityTLS, c.security == SecuritySTARTTLS, c.offers
			})
			cfg := baseConfig(s, c.security, caFile)
			if c.used != "" {
				cfg.Auth, cfg.AuthMethod, cfg.Username, cfg.Password = true, c.method, fakeUser, fakePassword
			}
			if err := Send(context.Background(), cfg, "bounce@example.org", "user@example.org", msg); err != nil {
				t.Fatalf("Send = %v", err)
			}
			got := s.snapshot()
			if got.tlsSeen != (c.security != SecurityNone) {
				t.Errorf("TLS used = %v", got.tlsSeen)
			}
			if want := []string{c.used}; c.used != "" && !slices.Equal(got.authUsed, want) || c.used == "" && len(got.authUsed) > 0 {
				t.Errorf("AUTH %v, want %q", got.authUsed, c.used)
			}
			if !slices.Equal(got.mailFrom, []string{"FROM:<bounce@example.org>"}) ||
				!slices.Equal(got.rcptTo, []string{"TO:<user@example.org>"}) {
				t.Errorf("MAIL %v RCPT %v", got.mailFrom, got.rcptTo)
			}
			if len(got.data) != 1 || string(got.data[0]) != strings.ReplaceAll(string(msg), "\r\n", "\n") {
				t.Errorf("data %q", got.data)
			}
			if len(got.ehlo) == 0 || got.ehlo[0] != "files.example.org" {
				t.Errorf("EHLO %v", got.ehlo)
			}
		})
	}
}

func TestSendLoopbackHosts(t *testing.T) {
	cert, _ := testCertificate(t)
	for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
		s := newFakeServer(t, cert, func(s *fakeServer) { s.auth = []string{"PLAIN"} })
		cfg := Config{Host: host, Security: SecurityNone, Auth: true, AuthMethod: AuthPlain, Username: fakeUser,
			Password: fakePassword, HeloName: "x.example.org", Timeout: 5 * time.Second, Dial: dialTo(s, nil)}
		if err := Send(context.Background(), cfg, "a@example.org", "b@example.org", testMessage(t)); err != nil {
			t.Errorf("%s: Send = %v", host, err)
		}
		if got := s.snapshot().authUsed; !slices.Equal(got, []string{"PLAIN"}) {
			t.Errorf("%s: AUTH %v", host, got)
		}
	}
}

func TestSendNoAuthWithoutTLS(t *testing.T) {
	cert, _ := testCertificate(t)
	for _, host := range []string{"mail.example.org", "127.0.0.2", "192.0.2.1"} {
		for _, method := range []string{AuthAuto, AuthPlain, AuthLogin, AuthCRAMMD5} {
			s := newFakeServer(t, cert, func(s *fakeServer) { s.auth = []string{"PLAIN", "LOGIN", "CRAM-MD5"} })
			cfg := Config{Host: host, Security: SecurityNone, Auth: true, AuthMethod: method, Username: fakeUser,
				Password: fakePassword, HeloName: "x.example.org", Timeout: 5 * time.Second, Dial: dialTo(s, nil)}
			err := Send(context.Background(), cfg, "a@example.org", "b@example.org", testMessage(t))
			if se := sendError(t, err); se.Stage != StageAuth {
				t.Errorf("%s %s: stage %s", host, method, se.Stage)
			}
			got := s.snapshot()
			if len(got.authUsed) > 0 || len(got.mailFrom) > 0 {
				t.Errorf("%s %s: server got AUTH %v MAIL %v", host, method, got.authUsed, got.mailFrom)
			}
		}
	}
}

func TestSendRefusals(t *testing.T) {
	cert, caFile := testCertificate(t)
	msg := testMessage(t)

	s := newFakeServer(t, cert, nil)
	err := Send(context.Background(), baseConfig(s, SecuritySTARTTLS, caFile), "a@example.org", "b@example.org", msg)
	if se := sendError(t, err); se.Stage != StageTLS || len(s.snapshot().mailFrom) > 0 {
		t.Errorf("without STARTTLS: stage %s, MAIL %v", se.Stage, s.snapshot().mailFrom)
	}

	s = newFakeServer(t, cert, func(s *fakeServer) { s.startTLS = true })
	cfg := baseConfig(s, SecuritySTARTTLS, caFile)
	cfg.Auth, cfg.Username, cfg.Password = true, fakeUser, fakePassword
	if se := sendError(t, Send(context.Background(), cfg, "a@example.org", "b@example.org", msg)); se.Stage != StageAuth {
		t.Errorf("without AUTH: stage %s", se.Stage)
	}

	s = newFakeServer(t, cert, func(s *fakeServer) { s.startTLS, s.auth = true, []string{"LOGIN"} })
	cfg = baseConfig(s, SecuritySTARTTLS, caFile)
	cfg.Auth, cfg.AuthMethod, cfg.Username, cfg.Password = true, AuthCRAMMD5, fakeUser, fakePassword
	if se := sendError(t, Send(context.Background(), cfg, "a@example.org", "b@example.org", msg)); se.Stage != StageAuth {
		t.Errorf("method not offered: stage %s", se.Stage)
	}

	s = newFakeServer(t, cert, func(s *fakeServer) { s.startTLS, s.auth = true, []string{"PLAIN"} })
	cfg = baseConfig(s, SecuritySTARTTLS, caFile)
	cfg.Auth, cfg.Username, cfg.Password = true, fakeUser, "wrong"
	se := sendError(t, Send(context.Background(), cfg, "a@example.org", "b@example.org", msg))
	if se.Stage != StageAuth || se.Code != 535 || se.Message != "authentication failed" {
		t.Errorf("wrong password: %+v", se)
	}
}

func TestSendCertificates(t *testing.T) {
	cert, caFile := testCertificate(t)
	msg := testMessage(t)
	for _, security := range []string{SecuritySTARTTLS, SecurityTLS} {
		s := newFakeServer(t, cert, func(s *fakeServer) { s.startTLS, s.implicitTLS = security == SecuritySTARTTLS, security == SecurityTLS })
		cfg := baseConfig(s, security, "")
		if se := sendError(t, Send(context.Background(), cfg, "a@example.org", "b@example.org", msg)); se.Stage != StageTLS {
			t.Errorf("%s untrusted: stage %s", security, se.Stage)
		}
		if got := s.snapshot().mailFrom; len(got) > 0 {
			t.Errorf("%s untrusted: MAIL %v", security, got)
		}
		cfg.CAFile = caFile
		if err := Send(context.Background(), cfg, "a@example.org", "b@example.org", msg); err != nil {
			t.Errorf("%s with the CA file: %v", security, err)
		}
		cfg.CAFile, cfg.TLSVerify = "", false
		if err := Send(context.Background(), cfg, "a@example.org", "b@example.org", msg); err != nil {
			t.Errorf("%s without verification: %v", security, err)
		}
		cfg.TLSVerify, cfg.Host = true, "other.example.org"
		cfg.Dial, cfg.CAFile = dialTo(s, nil), caFile
		if se := sendError(t, Send(context.Background(), cfg, "a@example.org", "b@example.org", msg)); se.Stage != StageTLS {
			t.Errorf("%s wrong name: stage %s", security, se.Stage)
		}
	}
	s := newFakeServer(t, cert, func(s *fakeServer) { s.startTLS = true })
	cfg := baseConfig(s, SecuritySTARTTLS, filepath.Join(t.TempDir(), "missing.pem"))
	if se := sendError(t, Send(context.Background(), cfg, "a@example.org", "b@example.org", msg)); se.Stage != StageTLS {
		t.Errorf("missing CA file: stage %s", se.Stage)
	}
}

func TestSendSevenBit(t *testing.T) {
	cert, _ := testCertificate(t)
	s := newFakeServer(t, cert, func(s *fakeServer) { s.extensions = []string{"8BITMIME", "SMTPUTF8"} })
	if err := Send(context.Background(), baseConfig(s, SecurityNone, ""), "a@example.org", "b@example.org", testMessage(t)); err != nil {
		t.Fatal(err)
	}
	got := s.snapshot()
	if len(got.data) != 1 {
		t.Fatalf("data %q", got.data)
	}
	for i, c := range got.data[0] {
		if c > 0x7f {
			t.Fatalf("byte %d of the data is %#x", i, c)
		}
	}
}

func TestSendDefaultPorts(t *testing.T) {
	for security, want := range map[string]string{
		SecurityNone: "mail.example.org:25", SecuritySTARTTLS: "mail.example.org:587", SecurityTLS: "mail.example.org:465",
		"": "mail.example.org:587",
	} {
		var asked []string
		cfg := Config{Host: "mail.example.org", Security: security, HeloName: "x.example.org", Timeout: time.Second,
			Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no network") }}
		inner := cfg.Dial
		cfg.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			asked = append(asked, address)
			return inner(ctx, network, address)
		}
		if se := sendError(t, Send(context.Background(), cfg, "a@example.org", "b@example.org", nil)); se.Stage != StageConnect {
			t.Errorf("%q: stage %s", security, se.Stage)
		}
		if !slices.Equal(asked, []string{want}) {
			t.Errorf("%q: dialed %v, want %s", security, asked, want)
		}
	}
}

func TestSendTimeout(t *testing.T) {
	cert, _ := testCertificate(t)
	s := newFakeServer(t, cert, func(s *fakeServer) { s.silent = true })
	cfg := baseConfig(s, SecurityNone, "")
	cfg.Timeout = time.Second
	start := time.Now()
	err := Send(context.Background(), cfg, "a@example.org", "b@example.org", testMessage(t))
	elapsed := time.Since(start)
	if se := sendError(t, err); se.Stage != StageConnect && se.Stage != StageEHLO {
		t.Errorf("stage %s", se.Stage)
	}
	if elapsed < 900*time.Millisecond || elapsed > 2*time.Second {
		t.Errorf("gave up after %v; want about 1s", elapsed)
	}
}

func TestSendErrorMessage(t *testing.T) {
	se := stageError(StageRcptTo, &textproto.Error{Code: 550, Msg: "no such user\x1b[31m" + strings.Repeat("x", 300)})
	Config{}.redact(se)
	if se.Code != 550 || strings.ContainsRune(se.Message, 0x1b) || len([]rune(se.Message)) != maxMessageRunes {
		t.Errorf("%+v", se)
	}
	if !strings.HasPrefix(se.Message, "no such user [31m") {
		t.Errorf("message %q", se.Message)
	}

	// A password across the end of the message, and one that a removal
	// would join again, leave no piece of it.
	cfg := Config{Username: fakeUser, Password: "s3cret-pass"}
	for _, msg := range []string{
		strings.Repeat("x", maxMessageRunes-4) + "s3cret-pass and more",
		"s3cs3cret-passret-pass",
	} {
		se := stageError(StageAuth, &textproto.Error{Code: 535, Msg: msg})
		cfg.redact(se)
		if strings.Contains(se.Message, "s3c") {
			t.Errorf("message %q holds a piece of the password", se.Message)
		}
	}

	// The password is in no form in the message when the server repeats
	// what the client sent.
	cert, caFile := testCertificate(t)
	for _, method := range []string{AuthPlain, AuthLogin} {
		s := newFakeServer(t, cert, func(s *fakeServer) {
			s.startTLS, s.auth, s.echo = true, []string{mechanism(method)}, strings.Repeat("x", 150)+" "
		})
		cfg := baseConfig(s, SecuritySTARTTLS, caFile)
		cfg.Auth, cfg.AuthMethod, cfg.Username, cfg.Password = true, method, fakeUser, "failed-password"
		se := sendError(t, Send(context.Background(), cfg, "a@example.org", "b@example.org", nil))
		for _, form := range []string{
			"failed", base64.StdEncoding.EncodeToString([]byte("failed-password"))[:8],
			base64.StdEncoding.EncodeToString([]byte("\x00" + fakeUser + "\x00failed-password"))[8:16],
		} {
			if strings.Contains(se.Message, form) {
				t.Errorf("%s: message %q holds %q", method, se.Message, form)
			}
		}
		if se.Code != 535 || !strings.HasPrefix(se.Message, "xxx") {
			t.Errorf("%s: %+v", method, se)
		}
	}
}

func TestEHLOName(t *testing.T) {
	for _, c := range []struct{ configured, url, want string }{
		{"mx.example.org", "https://files.example.org", "mx.example.org"},
		{"", "https://files.example.org/share", "files.example.org"},
		{"", "http://192.0.2.10:8080", "[192.0.2.10]"},
		{"", "https://[2001:db8::1]", "[IPv6:2001:db8::1]"},
		{"192.0.2.5", "", "[192.0.2.5]"},
		{"2001:db8::5", "", "[IPv6:2001:db8::5]"},
		{"", "", "localhost"},
	} {
		if got := EHLOName(c.configured, c.url); got != c.want {
			t.Errorf("EHLOName(%q, %q) = %q, want %q", c.configured, c.url, got, c.want)
		}
	}
	if fmt.Sprint(DefaultPort(SecurityNone), DefaultPort(SecuritySTARTTLS), DefaultPort(SecurityTLS)) != "25 587 465" {
		t.Error("default ports")
	}
}
