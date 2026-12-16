package encryption

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// e2eHeader returns a new end-to-end layer header for fileKey.
func e2eHeader(t *testing.T, fileKey []byte) []byte {
	t.Helper()
	h, err := NewSHC1Header(fileKey, LayerE2E, SHC1ChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	return h.Bytes()
}

// flipEach checks that open fails with every single byte of env changed:
// the version byte as unsupported_format, any other byte as open_failed.
func flipEach(t *testing.T, name string, env []byte, open func([]byte) error) {
	t.Helper()
	for i := range env {
		changed := bytes.Clone(env)
		changed[i] ^= 0x01
		want := "open_failed"
		if i == 0 {
			want = "unsupported_format"
		}
		if got := e2eKind(open(changed)); got != want {
			t.Fatalf("%s: byte %d changed: %s, want %s", name, i, got, want)
		}
	}
	for _, n := range []int{0, len(env) - 1, len(env) + 1} {
		resized := make([]byte, n)
		copy(resized, env)
		if got := e2eKind(open(resized)); got != "unsupported_format" {
			t.Fatalf("%s: %d bytes: %s", name, n, got)
		}
	}
}

func TestE2EUserKeyLifecycle(t *testing.T) {
	const passphrase = "four words make a passphrase"
	u, rec, recovery, err := NewE2EUserKey(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	if len(u.UMK) != E2EUMKSize || len(rec.UMKByPassphrase) != E2EWrapSize || len(rec.UMKByRecovery) != E2EWrapSize ||
		len(rec.ECDHPrivateWrapped) != E2EWrapSize || !bytes.Equal(rec.ECDHPublicKey, u.KeyPair.PublicKey()) {
		t.Fatalf("record sizes: %d %d %d %d", len(rec.UMKByPassphrase), len(rec.UMKByRecovery),
			len(rec.ECDHPrivateWrapped), len(rec.ECDHPublicKey))
	}
	if !strings.HasPrefix(recovery, RecoveryKeyPrefix) || len(recovery) != len(RecoveryKeyPrefix)+32 {
		t.Fatalf("recovery key %q", recovery)
	}
	same := func(name string, got *E2EUserKey, err error) {
		t.Helper()
		if err != nil || !bytes.Equal(got.UMK, u.UMK) || !bytes.Equal(got.KeyPair.PrivateScalar(), u.KeyPair.PrivateScalar()) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	got, err := UnlockE2EWithPassphrase(rec, passphrase)
	same("passphrase", got, err)
	got, err = UnlockE2EWithRecoveryKey(rec, strings.ToUpper(DisplayRecoveryKey(recovery)))
	same("recovery key", got, err)

	// A new passphrase replaces the old one; the recovery key stays.
	kdf, wrapped, err := got.WrapPassphrase("another passphrase of mine")
	if err != nil || kdf == rec.PassphraseKDF {
		t.Fatalf("WrapPassphrase: %v (same salt: %v)", err, kdf == rec.PassphraseKDF)
	}
	changed := *rec
	changed.PassphraseKDF, changed.UMKByPassphrase = kdf, wrapped
	got, err = UnlockE2EWithPassphrase(&changed, "another passphrase of mine")
	same("new passphrase", got, err)
	if _, err := UnlockE2EWithPassphrase(&changed, passphrase); e2eKind(err) != "open_failed" {
		t.Errorf("old passphrase: %v", err)
	}
	got, err = UnlockE2EWithRecoveryKey(&changed, recovery)
	same("recovery key after the change", got, err)

	// A new recovery key ends the old one.
	recovery2, byRecovery, err := u.NewRecoveryKey()
	if err != nil || recovery2 == recovery {
		t.Fatalf("NewRecoveryKey: %v", err)
	}
	changed.UMKByRecovery = byRecovery
	got, err = UnlockE2EWithRecoveryKey(&changed, recovery2)
	same("new recovery key", got, err)
	if _, err := UnlockE2EWithRecoveryKey(&changed, recovery); e2eKind(err) != "open_failed" {
		t.Errorf("old recovery key: %v", err)
	}

	// Passphrases outside the limits, and stored parameters that are not
	// the supported ones.
	for _, p := range []string{"short", strings.Repeat("x", E2EPassphraseMax+1), "\xff" + strings.Repeat("x", 12)} {
		if _, _, _, err := NewE2EUserKey(p); e2eKind(err) != "invalid_passphrase" {
			t.Errorf("NewE2EUserKey(%q): %v", p, err)
		}
	}
	for _, kdf := range []string{
		`{"alg":"pbkdf2-hmac-sha256","iterations":100000,"salt":"AAAAAAAAAAAAAAAAAAAAAA"}`,
		`{"alg":"pbkdf2-hmac-sha1","iterations":600000,"salt":"AAAAAAAAAAAAAAAAAAAAAA"}`,
		`{"alg":"pbkdf2-hmac-sha256","iterations":600000,"salt":"AAAA"}`,
		`{"alg":"pbkdf2-hmac-sha256","iterations":600000,"salt":"AAAAAAAAAAAAAAAAAAAAAA","x":1}`,
		`{"alg":"pbkdf2-hmac-sha256","iterations":"600000","salt":"AAAAAAAAAAAAAAAAAAAAAA"}`,
		`[]`,
	} {
		bad := *rec
		bad.PassphraseKDF = kdf
		if _, err := UnlockE2EWithPassphrase(&bad, passphrase); e2eKind(err) != "unsupported_format" {
			t.Errorf("passphrase_kdf %s: %v", kdf, err)
		}
	}

	// File keys wrapped with the UMK.
	fileKey, err := NewE2EFileKey()
	if err != nil {
		t.Fatal(err)
	}
	env, err := u.WrapFileKey(fileKey)
	if err != nil || len(env) != E2EWrapSize {
		t.Fatalf("WrapFileKey: %v", err)
	}
	if back, err := u.UnwrapFileKey(env); err != nil || !bytes.Equal(back, fileKey) {
		t.Fatalf("UnwrapFileKey: %v", err)
	}
	flipEach(t, "owner envelope", env, func(b []byte) error {
		_, err := u.UnwrapFileKey(b)
		return err
	})
	other, _, _, err := NewE2EUserKey(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.UnwrapFileKey(env); e2eKind(err) != "open_failed" {
		t.Errorf("another UMK: %v", err)
	}
	// The private key envelope does not open as a file key envelope.
	if _, err := u.UnwrapFileKey(rec.ECDHPrivateWrapped); e2eKind(err) != "open_failed" {
		t.Errorf("private key envelope as a file key: %v", err)
	}
}

func TestE2EECDHEnvelope(t *testing.T) {
	recipient, err := NewE2EKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := NewE2EFileKey()
	if err != nil {
		t.Fatal(err)
	}
	env, err := SealE2EForPublicKey(E2EPurposeGroupFileKey, recipient.PublicKey(), secret)
	if err != nil || len(env) != E2EECDHWrapSize {
		t.Fatalf("SealE2EForPublicKey: %v", err)
	}
	if got, err := recipient.Open(E2EPurposeGroupFileKey, env); err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("Open: %v", err)
	}
	// Each envelope has its own ephemeral key and nonce.
	env2, err := SealE2EForPublicKey(E2EPurposeGroupFileKey, recipient.PublicKey(), secret)
	if err != nil || bytes.Equal(env[1:78], env2[1:78]) {
		t.Fatalf("second envelope: %v", err)
	}
	flipEach(t, "ECDH envelope", env, func(b []byte) error {
		_, err := recipient.Open(E2EPurposeGroupFileKey, b)
		return err
	})
	for _, p := range []E2EPurpose{E2EPurposeRequestFileKey, E2EPurposeGroupKeyShare, E2EPurposeGroupKeyChain} {
		if _, err := recipient.Open(p, env); e2eKind(err) != "open_failed" {
			t.Errorf("as %s: %v", p, err)
		}
	}
	other, err := NewE2EKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(E2EPurposeGroupFileKey, env); e2eKind(err) != "open_failed" {
		t.Errorf("another key pair: %v", err)
	}
	// Public keys that are not uncompressed P-256 points.
	pub := recipient.PublicKey()
	compressed := append([]byte{0x02 | pub[64]&1}, pub[1:33]...)
	offCurve := bytes.Clone(pub)
	offCurve[64] ^= 0x01
	for name, b := range map[string][]byte{
		"empty": nil, "short": pub[:64], "compressed": compressed, "off the curve": offCurve,
		"zero point": append([]byte{0x04}, make([]byte, 64)...),
	} {
		if _, err := SealE2EForPublicKey(E2EPurposeGroupFileKey, b, secret); e2eKind(err) != "invalid_public_key" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := SealE2EForPublicKey(E2EPurposeGroupFileKey, pub, secret[:31]); e2eKind(err) != "invalid_content" {
		t.Errorf("31-byte secret: %v", err)
	}
	// A private scalar in an envelope must belong to the given public key.
	shared, err := other.SealFor(E2EPurposeRequestKeyShare, recipient.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := recipient.OpenKeyPair(E2EPurposeRequestKeyShare, shared, other.PublicKey()); err != nil ||
		!bytes.Equal(got.PrivateScalar(), other.PrivateScalar()) {
		t.Errorf("OpenKeyPair: %v", err)
	}
	if _, err := recipient.OpenKeyPair(E2EPurposeRequestKeyShare, shared, recipient.PublicKey()); e2eKind(err) != "key_mismatch" {
		t.Errorf("OpenKeyPair with another public key: %v", err)
	}
	if _, err := E2EKeyPairOf(other.PrivateScalar(), offCurve); e2eKind(err) != "invalid_public_key" {
		t.Errorf("E2EKeyPairOf off the curve: %v", err)
	}
}

func TestE2EGroupGenerations(t *testing.T) {
	first, wrapped, err := NewE2EGroupGeneration(nil)
	if err != nil || wrapped != nil {
		t.Fatalf("first generation: %v", err)
	}
	gens := []E2EGroupGeneration{{ID: 10, PublicKey: first.PublicKey()}}
	pairs := []*E2EKeyPair{first}
	for id := int64(11); id <= 13; id++ {
		next, wrapped, err := NewE2EGroupGeneration(pairs[len(pairs)-1])
		if err != nil || len(wrapped) != E2EECDHWrapSize {
			t.Fatalf("generation %d: %v", id, err)
		}
		gens = append([]E2EGroupGeneration{{ID: id, PublicKey: next.PublicKey(), PrevID: id - 1, PrevPrivateWrapped: wrapped}}, gens...)
		pairs = append(pairs, next)
	}
	got, err := UnwrapE2EGroupGenerations(gens, 13, pairs[3])
	if err != nil || len(got) != 4 {
		t.Fatalf("walk: %d pairs, %v", len(got), err)
	}
	for i, p := range pairs {
		if !bytes.Equal(got[int64(10+i)].PrivateScalar(), p.PrivateScalar()) {
			t.Errorf("generation %d differs", 10+i)
		}
	}
	// From the middle, only the earlier generations open.
	if got, err := UnwrapE2EGroupGenerations(gens, 12, pairs[2]); err != nil || len(got) != 3 || got[13] != nil {
		t.Errorf("walk from 12: %d pairs, %v", len(got), err)
	}
	// A changed link stops the walk with the pairs opened before it.
	broken := append([]E2EGroupGeneration(nil), gens...)
	broken[1].PrevPrivateWrapped = bytes.Clone(broken[1].PrevPrivateWrapped)
	broken[1].PrevPrivateWrapped[100] ^= 0x01
	if got, err := UnwrapE2EGroupGenerations(broken, 13, pairs[3]); e2eKind(err) != "open_failed" || len(got) != 2 {
		t.Errorf("broken link: %d pairs, %v", len(got), err)
	}
	// A link wrapped for another generation does not open.
	swapped := append([]E2EGroupGeneration(nil), gens...)
	swapped[0].PrevPrivateWrapped = gens[1].PrevPrivateWrapped
	if _, err := UnwrapE2EGroupGenerations(swapped, 13, pairs[3]); e2eKind(err) != "open_failed" {
		t.Errorf("link of another generation: %v", err)
	}
	// A generation that is not listed ends the walk; a loop ends too.
	if got, err := UnwrapE2EGroupGenerations(gens[:2], 13, pairs[3]); err != nil || len(got) != 2 {
		t.Errorf("missing generation: %d pairs, %v", len(got), err)
	}
	loop := []E2EGroupGeneration{gens[0], {ID: 12, PublicKey: pairs[2].PublicKey(), PrevID: 13, PrevPrivateWrapped: gens[0].PrevPrivateWrapped}}
	if got, _ := UnwrapE2EGroupGenerations(loop, 13, pairs[3]); len(got) > 2 {
		t.Errorf("loop: %d pairs", len(got))
	}
	if _, err := UnwrapE2EGroupGenerations(gens, 13, pairs[2]); e2eKind(err) != "key_mismatch" {
		t.Errorf("wrong starting key: %v", err)
	}
}

func TestE2EMetaAndComment(t *testing.T) {
	fileKey, err := NewE2EFileKey()
	if err != nil {
		t.Fatal(err)
	}
	header := e2eHeader(t, fileKey)
	m := E2EFileMeta{Name: strings.Repeat("\u3042", 85), Type: "text/plain", Size: E2EMaxSize}
	env, err := SealE2EFileMeta(fileKey, header, m)
	if err != nil || len(env) != E2EMetaEnvelopeSize {
		t.Fatalf("SealE2EFileMeta: %v", err)
	}
	if got, err := OpenE2EFileMeta(fileKey, header, env); err != nil || got != m {
		t.Fatalf("OpenE2EFileMeta = %+v, %v", got, err)
	}
	flipEach(t, "metadata envelope", env, func(b []byte) error {
		_, err := OpenE2EFileMeta(fileKey, header, b)
		return err
	})
	// The envelope belongs to the header of its content.
	if _, err := OpenE2EFileMeta(fileKey, e2eHeader(t, fileKey), env); e2eKind(err) != "open_failed" {
		t.Errorf("another header: %v", err)
	}
	for name, bad := range map[string]E2EFileMeta{
		"too_long":        {Name: strings.Repeat("n", E2EMaxNameBytes+1)},
		"invalid_content": {Name: "a\xffb"},
	} {
		if _, err := SealE2EFileMeta(fileKey, header, bad); e2eKind(err) != name {
			t.Errorf("name %q: %v", bad.Name, err)
		}
	}
	for _, size := range []int64{-1, E2EMaxSize + 1} {
		if _, err := SealE2EFileMeta(fileKey, header, E2EFileMeta{Name: "a", Size: size}); e2eKind(err) != "invalid_content" {
			t.Errorf("size %d: %v", size, err)
		}
	}
	// The largest name and type escape to more than 1,024 bytes of JSON.
	quoted := E2EFileMeta{Name: strings.Repeat("\x01", E2EMaxNameBytes), Type: strings.Repeat("\"", E2EMaxTypeBytes)}
	if _, err := SealE2EFileMeta(fileKey, header, quoted); e2eKind(err) != "too_long" {
		t.Errorf("escaped JSON: %v", err)
	}

	long := strings.Repeat("\U00020BB7", E2EMaxCommentLength)
	for _, c := range []string{"", "line\nline", long} {
		env, err := SealE2EComment(fileKey, header, c)
		if err != nil || len(env) != E2ECommentEnvelopeSize {
			t.Fatalf("SealE2EComment(%d bytes): %v", len(c), err)
		}
		if got, err := OpenE2EComment(fileKey, header, env); err != nil || got != c {
			t.Errorf("OpenE2EComment(%d bytes): %v", len(c), err)
		}
	}
	if _, err := SealE2EComment(fileKey, header, long+"x"); e2eKind(err) != "too_long" {
		t.Errorf("1,001 characters: %v", err)
	}
	if _, err := SealE2EComment(fileKey, header, "a\x00b"); e2eKind(err) != "invalid_content" {
		t.Errorf("U+0000: %v", err)
	}
	// A metadata envelope is not a comment envelope.
	if _, err := OpenE2EComment(fileKey, header, env); e2eKind(err) != "unsupported_format" {
		t.Errorf("metadata as comment: %v", err)
	}
}

func TestE2ELinkKeyAndHeader(t *testing.T) {
	fileKey, err := NewE2EFileKey()
	if err != nil {
		t.Fatal(err)
	}
	s := EncodeLinkKey(fileKey)
	if got, err := ParseLinkKey(s); len(s) != 43 || err != nil || !bytes.Equal(got, fileKey) {
		t.Fatalf("ParseLinkKey(%s) = %x, %v", s, got, err)
	}
	// The last character carries 2 unused bits that must be 0.
	last := strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_", s[42])
	nonCanonical := s[:42] + string("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"[last^1])
	for _, bad := range []string{"", s[:42], s + "A", s + "=", strings.ReplaceAll(s, s[:1], "+"), nonCanonical} {
		if _, err := ParseLinkKey(bad); !errors.Is(err, ErrE2EInvalidLinkKey) {
			t.Errorf("ParseLinkKey(%q): %v", bad, err)
		}
	}
	header := e2eHeader(t, fileKey)
	if err := VerifyE2EFileKey(header, fileKey); err != nil {
		t.Errorf("VerifyE2EFileKey: %v", err)
	}
	other, _ := NewE2EFileKey()
	if err := VerifyE2EFileKey(header, other); !errors.Is(err, ErrWrongKey) {
		t.Errorf("another key: %v", err)
	}
	server, err := NewSHC1Header(fileKey, LayerServer, SHC1ChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyE2EFileKey(server.Bytes(), fileKey); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("server layer header: %v", err)
	}
}
