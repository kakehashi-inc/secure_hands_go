package security

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// rfc6238Secret is the SHA1 seed of the test vectors of RFC 6238 appendix
// B: the ASCII digits 1 to 0 twice.
var rfc6238Secret = []byte("12345678901234567890")

func TestTOTPVectors(t *testing.T) {
	// RFC 6238 appendix B, SHA1: the time in seconds and the 8-digit code.
	for _, v := range []struct {
		unix int64
		code string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
		{20000000000, "65353130"},
	} {
		step := TOTPStep(time.Unix(v.unix, 0))
		if got := hotp(rfc6238Secret, uint64(step), 8); got != v.code {
			t.Errorf("%d: 8 digits %s, want %s", v.unix, got, v.code)
		}
		if got := TOTPCode(rfc6238Secret, step); got != v.code[2:] {
			t.Errorf("%d: %s, want %s", v.unix, got, v.code[2:])
		}
	}
}

func TestMatchTOTP(t *testing.T) {
	now := time.Unix(1111111111, 0)
	step := TOTPStep(now)
	for offset, ok := range map[int64]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
		got, matched := MatchTOTP(rfc6238Secret, TOTPCode(rfc6238Secret, step+offset), now)
		if matched != ok || (ok && got != step+offset) {
			t.Errorf("offset %d: step %d, %v", offset, got, matched)
		}
	}
	if _, ok := MatchTOTP([]byte("another secret of 20b"), TOTPCode(rfc6238Secret, step), now); ok {
		t.Error("the code of another secret matched")
	}
}

func TestNormalizeTOTPCode(t *testing.T) {
	for in, want := range map[string]string{
		"123456":                               "123456",
		" 123 456\t":                           "123456",
		"\uff11\uff12\uff13\uff14\uff15\uff16": "123456",
		"12345":                                "",
		"1234567":                              "",
		"12345a":                               "",
		"123-456":                              "",
		"":                                     "",
		strings.Repeat(" ", 70) + "123456":     "",
	} {
		got, ok := NormalizeTOTPCode(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestTOTPSecret(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil || len(secret) != TOTPSecretBytes {
		t.Fatalf("NewTOTPSecret = %x, %v", secret, err)
	}
	if text := TOTPSecretText(secret); !regexp.MustCompile(`^[A-Z2-7]{32}$`).MatchString(text) {
		t.Errorf("secret text %q", text)
	}
	if got := TOTPSecretText(rfc6238Secret); got != "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" {
		t.Errorf("RFC 6238 seed = %q", got)
	}
}

func TestOTPAuthURI(t *testing.T) {
	got := OTPAuthURI("My Files & Co", "a+b@example.test", "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ")
	want := "otpauth://totp/My%20Files%20%26%20Co:a%2Bb%40example.test?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" +
		"&issuer=My%20Files%20%26%20Co&algorithm=SHA1&digits=6&period=30"
	if got != want {
		t.Errorf("URI\n got %s\nwant %s", got, want)
	}
	if got := encodeURIComponent("\u00dcn\u00ef-_.!~*'()/?#"); got != "%C3%9Cn%C3%AF-_.!~*'()%2F%3F%23" {
		t.Errorf("encodeURIComponent = %q", got)
	}
}

func TestRecoveryCodes(t *testing.T) {
	code, err := NewRecoveryCode()
	if err != nil || !regexp.MustCompile(`^[a-z2-7]{26}$`).MatchString(code) {
		t.Fatalf("NewRecoveryCode = %q, %v", code, err)
	}
	shown := FormatRecoveryCode("abcdefghijklmnopqrstuvwxyz")
	if shown != "abcde-fghij-klmno-pqrst-uvwxyz" {
		t.Errorf("FormatRecoveryCode = %q", shown)
	}
	for in, want := range map[string]string{
		shown:                               "abcdefghijklmnopqrstuvwxyz",
		strings.ToUpper(shown):              "abcdefghijklmnopqrstuvwxyz",
		" abcde fghij\tklmno-pqrst uvwxyz ": "abcdefghijklmnopqrstuvwxyz",
		"\uff21\uff22\uff23\uff24\uff25-fghij-klmno-pqrst-uvwxyz": "abcdefghijklmnopqrstuvwxyz",
		"abcde-fghij-klmno-pqrst-uvwxy":                           "",
		"abcde-fghij-klmno-pqrst-uvwxy1":                          "",
	} {
		got, ok := NormalizeRecoveryCode(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q = %q, %v; want %q", in, got, ok, want)
		}
	}
	if h := RecoveryCodeHash("abcdefghijklmnopqrstuvwxyz"); !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(h) || h != TokenHash("abcdefghijklmnopqrstuvwxyz") {
		t.Errorf("RecoveryCodeHash = %q", h)
	}
}
