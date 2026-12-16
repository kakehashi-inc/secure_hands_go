package security

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

// legacyVectors is the part of testdata/legacy_password_vectors.json about
// the hashes.
type legacyVectors struct {
	Format struct {
		Prefix    string `json:"prefix"`
		Version   string `json:"version"`
		Params    string `json:"params"`
		ScryptN   int    `json:"scrypt_n"`
		ScryptR   int    `json:"scrypt_r"`
		ScryptP   int    `json:"scrypt_p"`
		SaltBytes int    `json:"salt_bytes"`
		HashBytes int    `json:"hash_bytes"`
	} `json:"format"`
	Hashes []struct {
		Name          string  `json:"name"`
		Password      string  `json:"password"`
		LegacySalt    string  `json:"legacy_salt"`
		InnerSHA1Hex  string  `json:"inner_sha1_hex"`
		ScryptSaltHex string  `json:"scrypt_salt_hex"`
		Encoded       string  `json:"encoded"`
		Normalized    *string `json:"normalized"`
		RehashSaltHex *string `json:"rehash_salt_hex"`
		Rehash        *string `json:"rehash"`
	} `json:"hashes"`
	Verify []struct {
		Name       string `json:"name"`
		Encoded    string `json:"encoded"`
		LegacySalt string `json:"legacy_salt"`
		Password   string `json:"password"`
		Match      bool   `json:"match"`
	} `json:"verify"`
}

// loadLegacyVectors reads testdata/legacy_password_vectors.json from the
// repository root.
func loadLegacyVectors(t *testing.T) legacyVectors {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/legacy_password_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v legacyVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestLegacyVectorFormat(t *testing.T) {
	f := loadLegacyVectors(t).Format
	head := f.Prefix + f.Version + "$" + f.Params + "$"
	if f.Prefix != LegacyHashPrefix || head != legacyHashHead || f.ScryptN != legacyScryptN ||
		f.ScryptR != legacyScryptR || f.ScryptP != legacyScryptP || f.SaltBytes != legacySaltBytes ||
		f.HashBytes != legacyKeyBytes {
		t.Errorf("format %+v", f)
	}
}

func TestLegacyVectorHashes(t *testing.T) {
	v := loadLegacyVectors(t)
	pool := NewPasswordPool(PublicArgon2, 1, time.Second)
	ctx := context.Background()
	for _, h := range v.Hashes {
		parsed, err := parseLegacyHash(h.Encoded)
		if err != nil {
			t.Fatalf("%s: %v", h.Name, err)
		}
		if hex.EncodeToString(parsed.salt) != h.ScryptSaltHex {
			t.Errorf("%s: salt %x", h.Name, parsed.salt)
		}
		if !IsLegacyHash(h.Encoded) {
			t.Errorf("%s: not a legacy hash", h.Name)
		}
		ok, newHash, err := pool.VerifyLegacy(ctx, h.Password, h.Encoded, []byte(h.LegacySalt))
		if err != nil || !ok {
			t.Errorf("%s: VerifyLegacy = %v, %v", h.Name, ok, err)
			continue
		}
		if h.Normalized == nil {
			if newHash != "" {
				t.Errorf("%s: a password that fails normalization was hashed again: %s", h.Name, newHash)
			}
			continue
		}
		// The replacement is the download Argon2id hash of the NFKC form.
		if n, err := NormalizePassword(h.Password); err != nil || n != *h.Normalized {
			t.Errorf("%s: NormalizePassword = %q, %v, want %q", h.Name, n, err, *h.Normalized)
		}
		if !strings.HasPrefix(newHash, "$argon2id$v=19$m=19456,t=2,p=1$") {
			t.Errorf("%s: new hash %s", h.Name, newHash)
		}
		if ok, rehash, err := pool.Verify(ctx, *h.Normalized, newHash); err != nil || !ok || rehash {
			t.Errorf("%s: the new hash does not verify the NFKC form: %v %v %v", h.Name, ok, rehash, err)
		}
		salt, err := hex.DecodeString(*h.RehashSaltHex)
		if err != nil {
			t.Fatal(err)
		}
		fixed := argon2Hash{params: PublicArgon2, salt: salt, key: make([]byte, argon2KeyBytes)}
		fixed.key = fixed.derive(*h.Normalized)
		if got := fixed.encode(); got != *h.Rehash {
			t.Errorf("%s: Argon2id with the vector salt = %s, want %s", h.Name, got, *h.Rehash)
		}
	}
}

func TestLegacyVectorVerify(t *testing.T) {
	legacySaltReported.Store(true)
	t.Cleanup(func() { legacySaltReported.Store(false) })
	v := loadLegacyVectors(t)
	lease, err := NewPasswordPool(PublicArgon2, 1, time.Second).Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	for _, c := range v.Verify {
		ok, newHash := lease.VerifyLegacy(c.Password, c.Encoded, []byte(c.LegacySalt))
		if ok != c.Match || ok != (newHash != "") {
			t.Errorf("%s: VerifyLegacy = %v, %q, want %v", c.Name, ok, newHash, c.Match)
		}
	}
}

func TestLegacyRejectedWithoutSlot(t *testing.T) {
	v := loadLegacyVectors(t)
	h := v.Hashes[0]
	ctx := context.Background()
	pool := NewPasswordPool(PublicArgon2, 1, 50*time.Millisecond)
	held, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	legacySaltReported.Store(false)
	t.Cleanup(func() { legacySaltReported.Store(false) })

	mismatch := strings.Replace(h.Encoded, "ln=15", "ln=14", 1)
	for _, tc := range []struct {
		name, password, encoded string
		salt                    []byte
	}{
		{"other parameters", h.Password, mismatch, []byte(h.LegacySalt)},
		{"malformed", h.Password, h.Encoded + "$", []byte(h.LegacySalt)},
		{"too long", strings.Repeat("a", MaxPasswordInputBytes+1), h.Encoded, []byte(h.LegacySalt)},
		{"no salt", h.Password, h.Encoded, nil},
		{"no salt again", h.Password, h.Encoded, []byte{}},
	} {
		// The only slot is taken: a check that needed one would fail busy.
		ok, newHash, err := pool.VerifyLegacy(ctx, tc.password, tc.encoded, tc.salt)
		if ok || newHash != "" || err != nil {
			t.Errorf("%s: VerifyLegacy = %v, %q, %v", tc.name, ok, newHash, err)
		}
	}
	if n := strings.Count(buf.String(), "level=ERROR msg=\""+LegacySaltMissing+"\""); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, buf.String())
	}

	// A check that computes waits for the slot.
	if _, _, err := pool.VerifyLegacy(ctx, h.Password, h.Encoded, []byte(h.LegacySalt)); !errors.Is(err, ErrPasswordBusy) {
		t.Errorf("VerifyLegacy with every slot taken = %v", err)
	}
}

func TestLegacyHashIsNotArgon2(t *testing.T) {
	v := loadLegacyVectors(t)
	h := v.Hashes[0]
	pool := NewPasswordPool(PublicArgon2, 1, time.Second)
	if ok, _, err := pool.Verify(context.Background(), h.Password, h.Encoded); ok || err != nil {
		t.Errorf("Verify of a legacy hash = %v, %v", ok, err)
	}
	if IsLegacyHash(*h.Rehash) {
		t.Error("an Argon2id hash is a legacy hash")
	}
}
