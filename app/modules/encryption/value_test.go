package encryption

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

// newTestKeyring returns a generated keyring.
func newTestKeyring(t *testing.T) *Keyring {
	t.Helper()
	k, err := Generate(time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpen(t *testing.T) {
	k := newTestKeyring(t)
	aad := ColumnAAD("users", "totp_secret_enc", 7)
	if string(aad) != "users/totp_secret_enc/7" {
		t.Errorf("ColumnAAD = %s", aad)
	}
	sealed, err := k.Seal(PurposeTOTP, aad, []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sealed) != SealedOverhead+len("secret") {
		t.Errorf("sealed length %d", len(sealed))
	}
	if gen, _ := SealedGeneration(sealed); gen != 1 {
		t.Errorf("generation %d", gen)
	}
	again, _ := k.Seal(PurposeTOTP, aad, []byte("secret"))
	if bytes.Equal(sealed, again) {
		t.Error("two seals of the same value are equal (nonce reused)")
	}
	if got, err := k.Open(PurposeTOTP, aad, sealed); err != nil || string(got) != "secret" {
		t.Errorf("Open = %q, %v", got, err)
	}

	// Another purpose, another AAD, an altered byte or a truncated value fail.
	if _, err := k.Open(PurposeAPIKey, aad, sealed); !errors.Is(err, ErrDecrypt) {
		t.Errorf("Open with another purpose = %v", err)
	}
	if _, err := k.Open(PurposeTOTP, ColumnAAD("users", "totp_secret_enc", 8), sealed); !errors.Is(err, ErrDecrypt) {
		t.Errorf("Open with another AAD = %v", err)
	}
	altered := bytes.Clone(sealed)
	altered[len(altered)-1] ^= 1
	if _, err := k.Open(PurposeTOTP, aad, altered); !errors.Is(err, ErrDecrypt) {
		t.Errorf("Open of an altered value = %v", err)
	}
	if _, err := k.Open(PurposeTOTP, aad, sealed[:SealedOverhead-1]); !errors.Is(err, ErrMalformed) {
		t.Errorf("Open of a short value = %v", err)
	}
	if _, err := SealedGeneration([]byte{0, 0, 1}); !errors.Is(err, ErrMalformed) {
		t.Errorf("SealedGeneration of 3 bytes = %v", err)
	}

	// A generation the keyring does not hold is reported with its number.
	other := bytes.Clone(sealed)
	other[3] = 9
	var unknown *UnknownGenerationError
	if _, err := k.Open(PurposeTOTP, aad, other); !errors.As(err, &unknown) || unknown.Generation != 9 {
		t.Errorf("Open of generation 9 = %v", err)
	}
	if _, err := k.Derive("unknown"); err == nil {
		t.Error("Derive accepted an unknown purpose")
	}
}

func TestSealText(t *testing.T) {
	k := newTestKeyring(t)
	text, err := k.SealSetting("smtp.password", []byte("pw"))
	if err != nil || !strings.HasPrefix(text, TextPrefix) || strings.ContainsAny(text[len(TextPrefix):], "+/=") {
		t.Fatalf("SealSetting = %q, %v", text, err)
	}
	if got, err := k.OpenSetting("smtp.password", text); err != nil || string(got) != "pw" {
		t.Errorf("OpenSetting = %q, %v", got, err)
	}
	if _, err := k.OpenSetting("smtp.username", text); !errors.Is(err, ErrDecrypt) {
		t.Errorf("OpenSetting under another key = %v", err)
	}
	for _, bad := range []string{"", "pw", "enc:v1:", "enc:v1:@@@@", TextPrefix + "AAAA", "enc:v2:" + text[len(TextPrefix):], text + "=", text + "\n",
		text[:len(TextPrefix)+8] + "\r\n" + text[len(TextPrefix)+8:]} {
		if _, err := DecodeText(bad); !errors.Is(err, ErrMalformed) {
			t.Errorf("DecodeText(%q) = %v", bad, err)
		}
	}
}

func TestCanary(t *testing.T) {
	k := newTestKeyring(t)
	canary, err := k.NewCanary()
	if err != nil {
		t.Fatal(err)
	}
	if !k.canaryMatches(canary) {
		t.Error("the canary of the keyring does not match it")
	}
	if newTestKeyring(t).canaryMatches(canary) {
		t.Error("the canary matched another keyring")
	}
}
