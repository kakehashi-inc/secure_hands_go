package mail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Connection security of SMTP (the values of smtp.security).
const (
	SecurityNone     = "none"
	SecuritySTARTTLS = "starttls"
	SecurityTLS      = "tls"
)

// Authentication methods of SMTP (the values of smtp.auth_method).
const (
	AuthAuto    = "auto"
	AuthPlain   = "plain"
	AuthLogin   = "login"
	AuthCRAMMD5 = "cram_md5"
)

// Steps of a delivery, which name the step that failed.
const (
	StageConnect  = "connect"
	StageTLS      = "tls"
	StageEHLO     = "ehlo"
	StageAuth     = "auth"
	StageMailFrom = "mail_from"
	StageRcptTo   = "rcpt_to"
	StageData     = "data"
)

// Default ports of each connection security.
const (
	PortNone     = 25
	PortSTARTTLS = 587
	PortTLS      = 465
)

const (
	// maxMessageRunes caps SendError.Message.
	maxMessageRunes = 200
	// maxCAFileBytes caps the CA file that is read for each delivery.
	maxCAFileBytes = 1 << 20
)

// Config is how to reach the SMTP server: the values of the smtp.*
// settings with the password in plaintext.
type Config struct {
	// Host is the normalized host name or IP address (NormalizeHost).
	Host string
	// Port is the TCP port; 0 is the default of Security.
	Port int
	// Security is SecurityNone, SecuritySTARTTLS or SecurityTLS; "" is
	// SecuritySTARTTLS.
	Security string
	// Auth sends the user name and the password with AuthMethod (AuthAuto
	// when "").
	Auth       bool
	AuthMethod string
	Username   string
	Password   string
	// TLSVerify checks the certificate of the server against the system CAs
	// and the CAs of CAFile (a PEM file, "" for none).
	TLSVerify bool
	CAFile    string
	// HeloName is the name sent with EHLO (EHLOName).
	HeloName string
	// Timeout bounds the whole delivery, from the connection to the end of
	// the data.
	Timeout time.Duration
	// Dial, when set, opens the connection instead of a net.Dialer.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// SendError reports the step of a delivery that failed, the SMTP reply code
// of the server (0 without one) and a message: the text of the reply, or of
// the error, without the password, without control characters and cut to
// 200 characters.
type SendError struct {
	Stage   string
	Code    int
	Message string
	err     error
}

// Error returns the step, the code and the message.
func (e *SendError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("mail %s failed: %d %s", e.Stage, e.Code, e.Message)
	}
	return fmt.Sprintf("mail %s failed: %s", e.Stage, e.Message)
}

// Unwrap returns the cause.
func (e *SendError) Unwrap() error {
	return e.err
}

// DefaultPort returns the port of a connection with security (25, 587 or
// 465).
func DefaultPort(security string) int {
	switch security {
	case SecurityNone:
		return PortNone
	case SecurityTLS:
		return PortTLS
	}
	return PortSTARTTLS
}

// EHLOName returns the name to send with EHLO: configured when it is not
// empty, otherwise the host of publicURL, and "localhost" without either.
// An IP address is written as an address literal ("[192.0.2.1]" or
// "[IPv6:2001:db8::1]").
func EHLOName(configured, publicURL string) string {
	name := configured
	if name == "" {
		if u, err := url.Parse(publicURL); err == nil {
			name = u.Hostname()
		}
	}
	if name == "" {
		return "localhost"
	}
	if addr, err := netip.ParseAddr(strings.Trim(name, "[]")); err == nil {
		addr = addr.WithZone("")
		if addr.Is4() || addr.Is4In6() {
			return "[" + addr.Unmap().String() + "]"
		}
		return "[IPv6:" + addr.String() + "]"
	}
	return name
}

// Send delivers msg from the envelope sender from to the one recipient to
// through the server of cfg, within cfg.Timeout and while ctx lasts:
// connect (with TLS from the start for SecurityTLS), EHLO, STARTTLS for
// SecuritySTARTTLS (a server that does not offer it fails at the step tls;
// nothing is sent without TLS), AUTH when cfg.Auth, MAIL FROM, one RCPT TO,
// DATA and QUIT. Authentication is sent only over TLS or to a loopback host
// (IsLoopbackHost); otherwise, and when the server does not offer the
// method, the step auth fails before anything is sent. A failure is a
// *SendError whose message holds none of the forms of the password
// (passwordForms); a failure of QUIT after the data was accepted is not
// one.
func Send(ctx context.Context, cfg Config, from, to string, msg []byte) error {
	err := send(ctx, cfg, from, to, msg)
	var se *SendError
	if errors.As(err, &se) {
		cfg.redact(se)
	}
	return err
}

// redact removes the forms of the password of cfg from the message of se,
// then its control characters, and cuts it to maxMessageRunes characters.
func (cfg Config) redact(se *SendError) {
	se.Message = cleanMessage(removeAll(se.Message, cfg.passwordForms()))
}

// passwordForms returns the forms in which the password of cfg can appear in
// a reply of the server: the base64 of the AUTH PLAIN response, the base64
// of the password (the AUTH LOGIN response) and the password itself. The
// base64 forms have no padding, so that they also match the padded ones.
// Without a password there is none.
func (cfg Config) passwordForms() []string {
	if cfg.Password == "" {
		return nil
	}
	enc := base64.RawStdEncoding
	return []string{
		enc.EncodeToString([]byte("\x00" + cfg.Username + "\x00" + cfg.Password)),
		enc.EncodeToString([]byte(cfg.Password)),
		cfg.Password,
	}
}

// removeAll returns s without any of forms, removing them until none is
// left, so that removing one cannot join the pieces of another.
func removeAll(s string, forms []string) string {
	for changed := true; changed; {
		changed = false
		for _, f := range forms {
			if strings.Contains(s, f) {
				s, changed = strings.ReplaceAll(s, f, ""), true
			}
		}
	}
	return s
}

// send runs the steps of Send.
func send(ctx context.Context, cfg Config, from, to string, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	security := cfg.Security
	if security == "" {
		security = SecuritySTARTTLS
	}
	port := cfg.Port
	if port == 0 {
		port = DefaultPort(security)
	}
	tlsConfig, err := cfg.tlsConfig()
	if err != nil {
		return stageError(StageTLS, err)
	}
	dial := cfg.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	conn, err := dial(ctx, "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(port)))
	if err != nil {
		return stageError(StageConnect, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return stageError(StageConnect, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if security == SecurityTLS {
		tc := tls.Client(conn, tlsConfig)
		if err := tc.HandshakeContext(ctx); err != nil {
			return stageError(StageTLS, err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return stageError(StageConnect, err)
	}
	defer c.Close()
	if err := c.Hello(cfg.HeloName); err != nil {
		return stageError(StageEHLO, err)
	}
	secure := security == SecurityTLS
	if security == SecuritySTARTTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return &SendError{Stage: StageTLS, Message: "the server does not offer STARTTLS"}
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return stageError(StageTLS, err)
		}
		secure = true
	}
	if cfg.Auth {
		if !secure && !IsLoopbackHost(cfg.Host) {
			return &SendError{Stage: StageAuth, Message: errUnprotectedAuth.Error()}
		}
		auth, err := cfg.auth(c)
		if err != nil {
			return &SendError{Stage: StageAuth, Message: err.Error()}
		}
		if err := c.Auth(auth); err != nil {
			return stageError(StageAuth, err)
		}
	}
	if err := c.Mail(from); err != nil {
		return stageError(StageMailFrom, err)
	}
	if err := c.Rcpt(to); err != nil {
		return stageError(StageRcptTo, err)
	}
	w, err := c.Data()
	if err != nil {
		return stageError(StageData, err)
	}
	if _, err := w.Write(msg); err != nil {
		return stageError(StageData, err)
	}
	if err := w.Close(); err != nil {
		return stageError(StageData, err)
	}
	_ = c.Quit()
	return nil
}

// tlsConfig returns the TLS settings of cfg: TLS 1.2 or later, the host as
// the server name and, unless cfg.TLSVerify is false, the system CAs with
// those of cfg.CAFile, read now.
func (cfg Config) tlsConfig() (*tls.Config, error) {
	conf := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	if !cfg.TLSVerify {
		// smtp.tls_verify is false: the administrator turned the check of
		// the certificate off for this server.
		conf.InsecureSkipVerify = true
		return conf, nil
	}
	if cfg.CAFile == "" {
		return conf, nil
	}
	f, err := os.Open(cfg.CAFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCAFileBytes+1))
	if err != nil {
		return nil, err
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if len(data) > maxCAFileBytes || !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("%s has no PEM certificate", cfg.CAFile)
	}
	conf.RootCAs = pool
	return conf, nil
}

// errUnprotectedAuth refuses to authenticate over a connection without TLS
// to a host that is not a loopback host.
var errUnprotectedAuth = errors.New("authentication without TLS is allowed only to localhost, 127.0.0.1 or ::1")

// auth returns the authentication of cfg.AuthMethod among the methods that
// the server offers; AuthAuto takes the first of PLAIN, LOGIN and CRAM-MD5
// that it offers.
func (cfg Config) auth(c *smtp.Client) (smtp.Auth, error) {
	ok, param := c.Extension("AUTH")
	if !ok {
		return nil, errors.New("the server does not offer AUTH")
	}
	offered := map[string]bool{}
	for _, m := range strings.Fields(param) {
		offered[strings.ToUpper(m)] = true
	}
	method := cfg.AuthMethod
	if method == "" || method == AuthAuto {
		for _, m := range []string{AuthPlain, AuthLogin, AuthCRAMMD5} {
			if offered[mechanism(m)] {
				method = m
				break
			}
		}
	}
	if !offered[mechanism(method)] {
		if method == "" || method == AuthAuto {
			return nil, errors.New("the server offers none of PLAIN, LOGIN and CRAM-MD5")
		}
		return nil, fmt.Errorf("the server does not offer AUTH %s", mechanism(method))
	}
	switch method {
	case AuthPlain:
		return protectedAuth{smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)}, nil
	case AuthLogin:
		return protectedAuth{&loginAuth{username: cfg.Username, password: cfg.Password}}, nil
	default:
		return protectedAuth{smtp.CRAMMD5Auth(cfg.Username, cfg.Password)}, nil
	}
}

// mechanism returns the SASL name of an authentication method.
func mechanism(method string) string {
	switch method {
	case AuthPlain:
		return "PLAIN"
	case AuthLogin:
		return "LOGIN"
	case AuthCRAMMD5:
		return "CRAM-MD5"
	}
	return ""
}

// protectedAuth starts the authentication it wraps only over TLS or to a
// loopback host.
type protectedAuth struct {
	smtp.Auth
}

// Start refuses an unprotected connection before the wrapped
// authentication starts.
func (a protectedAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !IsLoopbackHost(server.Name) {
		return "", nil, errUnprotectedAuth
	}
	return a.Auth.Start(server)
}

// loginAuth is the LOGIN authentication: the user name answers the first
// challenge and the password the second.
type loginAuth struct {
	username, password string
	step               int
}

// Start begins LOGIN without an initial response.
func (a *loginAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	a.step = 0
	return "LOGIN", nil, nil
}

// Next answers the challenges of the server.
func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.step++
	switch a.step {
	case 1:
		return []byte(a.username), nil
	case 2:
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected LOGIN challenge")
}

// stageError returns err as the failure of stage, with the code and the
// whole text of an SMTP reply.
func stageError(stage string, err error) *SendError {
	se := &SendError{Stage: stage, err: err}
	var reply *textproto.Error
	if errors.As(err, &reply) {
		se.Code, se.Message = reply.Code, reply.Msg
	} else {
		se.Message = err.Error()
	}
	return se
}

// cleanMessage returns s with control characters replaced by spaces,
// trimmed and cut to maxMessageRunes characters.
func cleanMessage(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return ' '
		}
		return r
	}, s))
	if utf8.RuneCountInString(s) > maxMessageRunes {
		s = string([]rune(s)[:maxMessageRunes])
	}
	return s
}
