package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"mime"
	netmail "net/mail"
	"strings"
	"time"

	"secure_hands/app/modules/i18n"
)

// bodyLineLength is the length of the lines of the base64 body.
const bodyLineLength = 76

// messageIDRandomBytes is how many random bytes name a message in its
// Message-ID.
const messageIDRandomBytes = 16

// ErrHeaderValue reports a header value with a line break or another
// control character, which the message would not keep in its header.
var ErrHeaderValue = errors.New("a mail header value contains a control character")

// Message is one plain-text mail to one recipient.
type Message struct {
	// FromName is the display name of the sender; FromAddress its address.
	FromName    string
	FromAddress string
	// To is the address of the recipient, written without a display name.
	To string
	// ReplyTo, when not empty, is the address of the Reply-To header.
	ReplyTo string
	Subject string
	// Body is the text; its line breaks may be LF or CRLF.
	Body string
	// Date is the time of the Date header, written in UTC.
	Date time.Time
}

// Build returns the message as it is sent: 7-bit ASCII with CRLF line
// breaks. The headers are From, To, Reply-To (when set), Subject, Date,
// Message-ID (16 random bytes in hexadecimal at the domain of the sender),
// MIME-Version, Content-Type (text/plain in UTF-8), Content-Transfer-Encoding
// (base64) and Auto-Submitted (auto-generated). Non-ASCII text of the
// Subject and of the display name is encoded as RFC 2047 encoded words, and
// the body is base64 in lines of 76 characters. Each address must be a valid
// address (NormalizeAddress); any value with a line break or another
// control character is ErrHeaderValue, and nothing is built.
func (m Message) Build() ([]byte, error) {
	for _, v := range []string{m.FromName, m.FromAddress, m.To, m.ReplyTo, m.Subject} {
		if hasControl(v) {
			return nil, ErrHeaderValue
		}
	}
	from, err := NormalizeAddress(m.FromAddress)
	if err != nil {
		return nil, err
	}
	to, err := NormalizeAddress(m.To)
	if err != nil {
		return nil, err
	}
	replyTo := ""
	if m.ReplyTo != "" {
		if replyTo, err = NormalizeAddress(m.ReplyTo); err != nil {
			return nil, err
		}
	}
	id := make([]byte, messageIDRandomBytes)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	_, domain, _ := strings.Cut(from, "@")

	var b bytes.Buffer
	header := func(name, value string) {
		b.WriteString(name + ": " + value + "\r\n")
	}
	header("From", (&netmail.Address{Name: m.FromName, Address: from}).String())
	header("To", "<"+to+">")
	if replyTo != "" {
		header("Reply-To", "<"+replyTo+">")
	}
	header("Subject", mime.BEncoding.Encode("utf-8", m.Subject))
	header("Date", i18n.MailDateHeader(m.Date))
	header("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "base64")
	header("Auto-Submitted", "auto-generated")
	b.WriteString("\r\n")
	body := strings.ReplaceAll(strings.ReplaceAll(m.Body, "\r\n", "\n"), "\n", "\r\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	for len(encoded) > bodyLineLength {
		b.WriteString(encoded[:bodyLineLength] + "\r\n")
		encoded = encoded[bodyLineLength:]
	}
	if encoded != "" {
		b.WriteString(encoded + "\r\n")
	}
	out := b.Bytes()
	for _, c := range out {
		if c > '~' || c < ' ' && c != '\r' && c != '\n' {
			return nil, ErrHeaderValue
		}
	}
	return out, nil
}

// hasControl reports whether s contains a C0 control character (CR and LF
// included) or DEL.
func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] == 0x7f {
			return true
		}
	}
	return false
}
