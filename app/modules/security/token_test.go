package security

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// tokenVectors is the content of testdata/token_vectors.json.
type tokenVectors struct {
	LinkTokens []struct {
		InputHex string `json:"input_hex"`
		Token    string `json:"token"`
	} `json:"link_tokens"`
	PrefixedTokens []struct {
		Prefix   string `json:"prefix"`
		InputHex string `json:"input_hex"`
		Token    string `json:"token"`
		SHA256   string `json:"sha256"`
	} `json:"prefixed_tokens"`
	APIKeys []struct {
		RandomHex string `json:"random_hex"`
		Key       string `json:"key"`
	} `json:"api_keys"`
}

func loadTokenVectors(t *testing.T) tokenVectors {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/token_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v tokenVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.LinkTokens) == 0 || len(v.PrefixedTokens) == 0 || len(v.APIKeys) == 0 {
		t.Fatal("token_vectors.json lacks vectors")
	}
	return v
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTokenVectors(t *testing.T) {
	v := loadTokenVectors(t)
	for _, tc := range v.LinkTokens {
		if got := linkTokenFrom(mustHex(t, tc.InputHex)); got != tc.Token {
			t.Errorf("link token of %s: %q, want %q", tc.InputHex, got, tc.Token)
		}
		if got, ok := ParseLinkToken(strings.ToUpper(tc.Token)); !ok || got != tc.Token {
			t.Errorf("ParseLinkToken(upper %q) = %q %v", tc.Token, got, ok)
		}
	}
	prefixes := map[string]bool{}
	for _, tc := range v.PrefixedTokens {
		prefixes[tc.Prefix] = true
		got := prefixedTokenFrom(tc.Prefix, mustHex(t, tc.InputHex))
		if got != tc.Token || TokenHash(got) != tc.SHA256 {
			t.Errorf("token of %s%s: %q %s, want %q %s", tc.Prefix, tc.InputHex, got, TokenHash(got), tc.Token, tc.SHA256)
		}
		if !ValidPrefixedToken(tc.Prefix, tc.Token) {
			t.Errorf("ValidPrefixedToken(%q) is false", tc.Token)
		}
	}
	for _, p := range []string{SessionTokenPrefix, UploadTokenPrefix, UploaderTokenPrefix, PasswordResetTokenPrefix} {
		if !prefixes[p] {
			t.Errorf("no vector for the prefix %s", p)
		}
	}
	for _, tc := range v.APIKeys {
		random := mustHex(t, tc.RandomHex)
		r := bytes.NewReader(random)
		got, err := apiKeyFrom(r)
		if err != nil || got != tc.Key {
			t.Errorf("API key of %s: %q %v, want %q", tc.RandomHex, got, err, tc.Key)
		}
		if r.Len() != 0 {
			t.Errorf("API key of %s left %d bytes unread", tc.RandomHex, r.Len())
		}
		if !ValidAPIKey(tc.Key) {
			t.Errorf("ValidAPIKey(%q) is false", tc.Key)
		}
		if _, err := apiKeyFrom(bytes.NewReader(random[:len(random)-1])); err == nil {
			t.Errorf("API key of %s without its last byte succeeded", tc.RandomHex)
		}
	}
}

func TestNewTokens(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		link, err := NewLinkToken()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := ParseLinkToken(link); !ok || seen[link] {
			t.Errorf("NewLinkToken: %q", link)
		}
		seen[link] = true
		tok, hash, err := NewPrefixedToken(SessionTokenPrefix)
		if err != nil {
			t.Fatal(err)
		}
		if !ValidPrefixedToken(SessionTokenPrefix, tok) || TokenHash(tok) != hash || seen[tok] {
			t.Errorf("NewPrefixedToken: %q %q", tok, hash)
		}
		seen[tok] = true
		key, err := NewAPIKey()
		if err != nil {
			t.Fatal(err)
		}
		if !ValidAPIKey(key) || !regexp.MustCompile(`^`+APIKeyPattern+`$`).MatchString(key) || seen[key] {
			t.Errorf("NewAPIKey: %q", key)
		}
		seen[key] = true
		if got := ShownAPIKey(key); got != key[:12] || !strings.HasPrefix(got, "shk_") {
			t.Errorf("ShownAPIKey: %q", got)
		}
	}
}

func TestTokenFormats(t *testing.T) {
	session, _, err := NewPrefixedToken(SessionTokenPrefix)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		token string
		ok    bool
	}{
		{"valid", session, true},
		{"other prefix", PasswordResetTokenPrefix + session[4:], false},
		{"short", session[:len(session)-1], false},
		{"long", session + "A", false},
		{"padding", session[:len(session)-1] + "=", false},
		{"standard alphabet", session[:10] + "+" + session[11:], false},
		// The last character of 32 bytes carries 2 bits that must be zero.
		{"non-canonical end", session[:len(session)-1] + "B", false},
		{"empty", "", false},
	} {
		if got := ValidPrefixedToken(SessionTokenPrefix, tc.token); got != tc.ok {
			t.Errorf("%s: ValidPrefixedToken(%q) = %v", tc.name, tc.token, got)
		}
	}

	key, err := NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	flip := func(s string, i int) string {
		c := s[i]
		if c == 'a' {
			c = 'b'
		} else {
			c = 'a'
		}
		return s[:i] + string(c) + s[i+1:]
	}
	for _, tc := range []struct {
		name string
		key  string
		ok   bool
	}{
		{"valid", key, true},
		{"changed random part", flip(key, 10), false},
		{"changed checksum", flip(key, len(key)-1), false},
		{"other prefix", "shx_" + key[4:], false},
		{"short", key[:len(key)-1], false},
		{"symbol", key[:10] + "-" + key[11:], false},
		{"lower-case prefix only", "shk_", false},
	} {
		if got := ValidAPIKey(tc.key); got != tc.ok {
			t.Errorf("%s: ValidAPIKey(%q) = %v", tc.name, tc.key, got)
		}
	}

	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"abcdefghijklmnopqrstuvwxyz", "abcdefghijklmnopqrstuvwxyz", true},
		{"ABCDEFGHIJKLMNOPQRSTUVWX27", "abcdefghijklmnopqrstuvwx27", true},
		{"abcdefghijklmnopqrstuvwxy1", "", false},
		{"abcdefghijklmnopqrstuvwxy8", "", false},
		{"abcdefghijklmnopqrstuvwxy", "", false},
		{"abcdefghijklmnopqrstuvwxyz2", "", false},
		{"abcdefghijklmnopqrstuvwxy\u00e9", "", false},
	} {
		if got, ok := ParseLinkToken(tc.in); got != tc.want || ok != tc.ok {
			t.Errorf("ParseLinkToken(%q) = %q %v", tc.in, got, ok)
		}
	}
}

func TestRandomString(t *testing.T) {
	// 57 letters: bytes from 228 up are skipped.
	in := []byte{228, 0, 255, 56, 57, 227}
	got, err := randomString(bytes.NewReader(in), generatedPasswordAlphabet, 4)
	if err != nil || got != "A9A9" {
		t.Errorf("randomString: %q %v", got, err)
	}
	pw, err := GeneratePassword(GeneratedPasswordLength)
	if err != nil || len(pw) != GeneratedPasswordLength || strings.Trim(pw, generatedPasswordAlphabet) != "" {
		t.Errorf("GeneratePassword: %q %v", pw, err)
	}
}
