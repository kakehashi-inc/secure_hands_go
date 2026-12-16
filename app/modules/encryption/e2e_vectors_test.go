package encryption

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
)

// e2eVectors is the content of testdata/e2e_vectors.json.
type e2eVectors struct {
	Keys map[string]struct {
		PrivateHex string `json:"private_hex"`
		PublicHex  string `json:"public_hex"`
	} `json:"keys"`
	UserKey struct {
		UMKHex               string `json:"umk_hex"`
		Passphrase           string `json:"passphrase"`
		PassphraseNormalized string `json:"passphrase_normalized"`
		PassphraseKDF        string `json:"passphrase_kdf"`
		PassphraseKeyHex     string `json:"passphrase_key_hex"`
		RecoveryEntropyHex   string `json:"recovery_entropy_hex"`
		RecoveryKey          string `json:"recovery_key"`
		RecoveryKeyDisplay   string `json:"recovery_key_display"`
		RecoveryWrapKeyHex   string `json:"recovery_wrap_key_hex"`
		ECDH                 string `json:"ecdh"`
		Record               struct {
			PassphraseKDF      string `json:"passphrase_kdf"`
			UMKByPassphrase    string `json:"umk_by_passphrase"`
			UMKByRecovery      string `json:"umk_by_recovery"`
			ECDHPrivateWrapped string `json:"ecdh_private_wrapped"`
			ECDHPublicKey      string `json:"ecdh_public_key"`
		} `json:"record"`
	} `json:"user_key"`
	Meta []struct {
		Name       string `json:"name"`
		FileKeyHex string `json:"file_key_hex"`
		HeaderHex  string `json:"header_hex"`
		SaltHex    string `json:"salt_hex"`
		NonceHex   string `json:"nonce_hex"`
		Meta       struct {
			Name string `json:"name"`
			Type string `json:"type"`
			Size int64  `json:"size"`
		} `json:"meta"`
		JSON        string `json:"json"`
		EnvelopeHex string `json:"envelope_hex"`
	} `json:"meta"`
	Comment []struct {
		Name        string `json:"name"`
		FileKeyHex  string `json:"file_key_hex"`
		HeaderHex   string `json:"header_hex"`
		SaltHex     string `json:"salt_hex"`
		NonceHex    string `json:"nonce_hex"`
		Comment     string `json:"comment"`
		EnvelopeHex string `json:"envelope_hex"`
	} `json:"comment"`
	Wrap []struct {
		Name         string `json:"name"`
		Kind         string `json:"kind"`
		NonceHex     string `json:"nonce_hex"`
		WrapKeyHex   string `json:"wrap_key_hex"`
		AAD          string `json:"aad"`
		PlaintextHex string `json:"plaintext_hex"`
		EnvelopeHex  string `json:"envelope_hex"`
	} `json:"wrap"`
	ECDHWrap []struct {
		Name                string `json:"name"`
		Purpose             string `json:"purpose"`
		Recipient           string `json:"recipient"`
		EphemeralPrivateHex string `json:"ephemeral_private_hex"`
		EphemeralPublicHex  string `json:"ephemeral_public_hex"`
		NonceHex            string `json:"nonce_hex"`
		SharedHex           string `json:"shared_hex"`
		WrapKeyHex          string `json:"wrap_key_hex"`
		PlaintextHex        string `json:"plaintext_hex"`
		PrivateOf           string `json:"private_of"`
		EnvelopeHex         string `json:"envelope_hex"`
	} `json:"ecdh_wrap"`
	GroupChain struct {
		Generations []struct {
			GroupKeyID         int64   `json:"group_key_id"`
			Key                string  `json:"key"`
			PrevGroupKeyID     *int64  `json:"prev_group_key_id"`
			PrevPrivateWrapped *string `json:"prev_private_wrapped"`
		} `json:"generations"`
		Share           string `json:"share"`
		ShareGroupKeyID int64  `json:"share_group_key_id"`
		File            string `json:"file"`
		FileGroupKeyID  int64  `json:"file_group_key_id"`
		FileMeta        string `json:"file_meta"`
	} `json:"group_chain"`
	Invalid []struct {
		Name        string `json:"name"`
		Target      string `json:"target"`
		Mutation    string `json:"mutation"`
		ExpectError string `json:"expect_error"`
	} `json:"invalid"`
	InvalidContent []struct {
		Name        string `json:"name"`
		Section     string `json:"section"`
		FileKeyHex  string `json:"file_key_hex"`
		HeaderHex   string `json:"header_hex"`
		Purpose     string `json:"purpose"`
		Recipient   string `json:"recipient"`
		PrivateOf   string `json:"private_of"`
		EnvelopeHex string `json:"envelope_hex"`
		ExpectError string `json:"expect_error"`
	} `json:"invalid_content"`
	RecoveryInputs []struct {
		Input string `json:"input"`
		Valid bool   `json:"valid"`
	} `json:"recovery_inputs"`
	Passphrases []struct {
		Input      string `json:"input"`
		Valid      bool   `json:"valid"`
		Normalized string `json:"normalized"`
	} `json:"passphrases"`
}

// loadE2EVectors reads testdata/e2e_vectors.json.
func loadE2EVectors(t *testing.T) e2eVectors {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/e2e_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v e2eVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Meta) == 0 || len(v.Comment) == 0 || len(v.Wrap) != 4 || len(v.ECDHWrap) < 6 || len(v.Invalid) == 0 {
		t.Fatal("the vectors are incomplete")
	}
	return v
}

// keyPair returns the vector key pair name.
func (v e2eVectors) keyPair(t *testing.T, name string) *E2EKeyPair {
	t.Helper()
	k, ok := v.Keys[name]
	if !ok {
		t.Fatalf("no key %s", name)
	}
	pair, err := E2EKeyPairOf(unhex(t, k.PrivateHex), unhex(t, k.PublicHex))
	if err != nil {
		t.Fatalf("key %s: %v", name, err)
	}
	return pair
}

// record returns the stored user key of the vectors.
func (v e2eVectors) record(t *testing.T) *E2EUserKeyRecord {
	t.Helper()
	r := v.UserKey.Record
	b64 := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return &E2EUserKeyRecord{
		PassphraseKDF:      r.PassphraseKDF,
		UMKByPassphrase:    b64(r.UMKByPassphrase),
		UMKByRecovery:      b64(r.UMKByRecovery),
		ECDHPrivateWrapped: b64(r.ECDHPrivateWrapped),
		ECDHPublicKey:      b64(r.ECDHPublicKey),
	}
}

// ecdhEnvelope returns the envelope of the ecdh_wrap vector name.
func (v e2eVectors) ecdhEnvelope(t *testing.T, name string) []byte {
	t.Helper()
	for _, e := range v.ECDHWrap {
		if e.Name == name {
			return unhex(t, e.EnvelopeHex)
		}
	}
	t.Fatalf("no ecdh_wrap %s", name)
	return nil
}

// e2eKind returns the failure kind of err, or "" for none.
func e2eKind(err error) string {
	var e E2EError
	if errors.As(err, &e) {
		return string(e)
	}
	if err != nil {
		return "other: " + err.Error()
	}
	return ""
}

func TestE2EVectorsMeta(t *testing.T) {
	v := loadE2EVectors(t)
	for _, e := range v.Meta {
		m := E2EFileMeta{Name: e.Meta.Name, Type: e.Meta.Type, Size: e.Meta.Size}
		js, err := e2eMetaJSON(m)
		if err != nil || string(js) != e.JSON {
			t.Errorf("%s: JSON %s, %v, want %s", e.Name, js, err, e.JSON)
		}
		key, header := unhex(t, e.FileKeyHex), unhex(t, e.HeaderHex)
		env, err := sealE2EPadded(e2eLabelMeta, E2EMetaSize, key, header, unhex(t, e.SaltHex), unhex(t, e.NonceHex), js)
		if err != nil || hex.EncodeToString(env) != e.EnvelopeHex || len(env) != E2EMetaEnvelopeSize {
			t.Errorf("%s: envelope differs from the vector: %v", e.Name, err)
		}
		got, err := OpenE2EFileMeta(key, header, unhex(t, e.EnvelopeHex))
		if err != nil || got != m {
			t.Errorf("%s: OpenE2EFileMeta = %+v, %v", e.Name, got, err)
		}
		if err := VerifyE2EFileKey(header, key); err != nil {
			t.Errorf("%s: VerifyE2EFileKey: %v", e.Name, err)
		}
	}
}

func TestE2EVectorsComment(t *testing.T) {
	v := loadE2EVectors(t)
	for _, e := range v.Comment {
		key, header := unhex(t, e.FileKeyHex), unhex(t, e.HeaderHex)
		content, err := e2eCommentContent(e.Comment)
		if err != nil {
			t.Fatalf("%s: %v", e.Name, err)
		}
		env, err := sealE2EPadded(e2eLabelNote, E2ECommentSize, key, header, unhex(t, e.SaltHex), unhex(t, e.NonceHex), content)
		if err != nil || hex.EncodeToString(env) != e.EnvelopeHex || len(env) != E2ECommentEnvelopeSize {
			t.Errorf("%s: envelope differs from the vector: %v", e.Name, err)
		}
		got, err := OpenE2EComment(key, header, unhex(t, e.EnvelopeHex))
		if err != nil || got != e.Comment {
			t.Errorf("%s: OpenE2EComment = %q, %v", e.Name, got, err)
		}
	}
}

// wrapKeyOf derives the key of a wrap vector of kind from the user key of
// the vectors.
func wrapKeyOf(t *testing.T, v e2eVectors, kind E2EWrapKind) []byte {
	t.Helper()
	var key []byte
	var err error
	switch kind {
	case E2EWrapFileKey, E2EWrapECDHPrivate:
		key, err = e2eUMKKey(unhex(t, v.UserKey.UMKHex), kind)
	case E2EWrapUMKPassphrase:
		var salt []byte
		salt, err = parsePassphraseKDF(v.UserKey.PassphraseKDF)
		if err == nil {
			key, err = e2ePassphraseKey(v.UserKey.Passphrase, salt)
		}
	case E2EWrapUMKRecovery:
		var entropy []byte
		entropy, err = ParseRecoveryKey(v.UserKey.RecoveryKey)
		if err == nil {
			key, err = e2eRecoveryKey(entropy)
		}
	default:
		t.Fatalf("unknown wrap kind %s", kind)
	}
	if err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	return key
}

func TestE2EVectorsWrap(t *testing.T) {
	v := loadE2EVectors(t)
	kinds := map[E2EWrapKind]bool{}
	for _, e := range v.Wrap {
		kind := E2EWrapKind(e.Kind)
		kinds[kind] = true
		key := wrapKeyOf(t, v, kind)
		if hex.EncodeToString(key) != e.WrapKeyHex || string(kind.aad()) != e.AAD {
			t.Errorf("%s: wrap key %x and AAD %s differ from the vector", e.Name, key, kind.aad())
		}
		env, err := sealE2EWrap(key, kind, unhex(t, e.NonceHex), unhex(t, e.PlaintextHex))
		if err != nil || hex.EncodeToString(env) != e.EnvelopeHex || len(env) != E2EWrapSize {
			t.Errorf("%s: envelope differs from the vector: %v", e.Name, err)
		}
		got, err := openE2EWrap(key, kind, unhex(t, e.EnvelopeHex))
		if err != nil || hex.EncodeToString(got) != e.PlaintextHex {
			t.Errorf("%s: open = %x, %v", e.Name, got, err)
		}
	}
	if len(kinds) != 4 {
		t.Errorf("the wrap vectors cover %d kinds", len(kinds))
	}
	// The passphrase is used in NFKC.
	if n, err := NormalizeE2EPassphrase(v.UserKey.Passphrase); err != nil || n != v.UserKey.PassphraseNormalized {
		t.Errorf("NormalizeE2EPassphrase = %q, %v", n, err)
	}
	if hex.EncodeToString(wrapKeyOf(t, v, E2EWrapUMKPassphrase)) != v.UserKey.PassphraseKeyHex {
		t.Error("the passphrase key differs from the vector")
	}
}

func TestE2EVectorsECDH(t *testing.T) {
	v := loadE2EVectors(t)
	purposes := map[E2EPurpose]bool{}
	for _, e := range v.ECDHWrap {
		purpose := E2EPurpose(e.Purpose)
		purposes[purpose] = true
		recipient := v.keyPair(t, e.Recipient)
		eph, err := ecdh.P256().NewPrivateKey(unhex(t, e.EphemeralPrivateHex))
		if err != nil || hex.EncodeToString(eph.PublicKey().Bytes()) != e.EphemeralPublicHex {
			t.Fatalf("%s: ephemeral key: %v", e.Name, err)
		}
		pub, err := ParseE2EPublicKey(recipient.PublicKey())
		if err != nil {
			t.Fatal(err)
		}
		sharedX, err := eph.ECDH(pub)
		if err != nil || hex.EncodeToString(sharedX) != e.SharedHex {
			t.Errorf("%s: shared value %x, %v", e.Name, sharedX, err)
		}
		key, err := e2eECDHKey(purpose, sharedX, eph.PublicKey().Bytes(), recipient.PublicKey())
		if err != nil || hex.EncodeToString(key) != e.WrapKeyHex {
			t.Errorf("%s: wrap key %x, %v", e.Name, key, err)
		}
		env, err := sealE2EForPublicKey(purpose, recipient.PublicKey(), eph, unhex(t, e.NonceHex), unhex(t, e.PlaintextHex))
		if err != nil || hex.EncodeToString(env) != e.EnvelopeHex || len(env) != E2EECDHWrapSize {
			t.Errorf("%s: envelope differs from the vector: %v", e.Name, err)
		}
		got, err := recipient.Open(purpose, unhex(t, e.EnvelopeHex))
		if err != nil || hex.EncodeToString(got) != e.PlaintextHex {
			t.Errorf("%s: Open = %x, %v", e.Name, got, err)
		}
		if e.PrivateOf != "" {
			want := v.keyPair(t, e.PrivateOf)
			pair, err := recipient.OpenKeyPair(purpose, unhex(t, e.EnvelopeHex), want.PublicKey())
			if err != nil || !bytes.Equal(pair.PrivateScalar(), want.PrivateScalar()) {
				t.Errorf("%s: OpenKeyPair: %v", e.Name, err)
			}
		}
	}
	if len(purposes) != 6 {
		t.Errorf("the ECDH vectors cover %d purposes", len(purposes))
	}
}

func TestE2EVectorsUserKey(t *testing.T) {
	v := loadE2EVectors(t)
	rec := v.record(t)
	want := v.keyPair(t, v.UserKey.ECDH)
	check := func(name string, u *E2EUserKey, err error) {
		t.Helper()
		if err != nil || hex.EncodeToString(u.UMK) != v.UserKey.UMKHex ||
			!bytes.Equal(u.KeyPair.PrivateScalar(), want.PrivateScalar()) {
			t.Errorf("%s: %v", name, err)
		}
	}
	u, err := UnlockE2EWithPassphrase(rec, v.UserKey.Passphrase)
	check("passphrase", u, err)
	u, err = UnlockE2EWithPassphrase(rec, v.UserKey.PassphraseNormalized)
	check("normalized passphrase", u, err)
	u, err = UnlockE2EWithRecoveryKey(rec, v.UserKey.RecoveryKeyDisplay)
	check("recovery key", u, err)
	if FormatRecoveryKey(unhex(t, v.UserKey.RecoveryEntropyHex)) != v.UserKey.RecoveryKey ||
		DisplayRecoveryKey(v.UserKey.RecoveryKey) != v.UserKey.RecoveryKeyDisplay {
		t.Errorf("recovery key forms differ: %s", DisplayRecoveryKey(FormatRecoveryKey(unhex(t, v.UserKey.RecoveryEntropyHex))))
	}
	if salt, err := parsePassphraseKDF(v.UserKey.PassphraseKDF); err != nil || marshalPassphraseKDF(salt) != v.UserKey.PassphraseKDF {
		t.Errorf("passphrase_kdf written as %s, %v", marshalPassphraseKDF(salt), err)
	}
	if _, err := UnlockE2EWithPassphrase(rec, v.UserKey.Passphrase+"x"); e2eKind(err) != "open_failed" {
		t.Errorf("wrong passphrase: %v", err)
	}
	// A stored public key that is not the one of the private key.
	other := *rec
	other.ECDHPublicKey = v.keyPair(t, "link").PublicKey()
	if _, err := UnlockE2EWithRecoveryKey(&other, v.UserKey.RecoveryKey); e2eKind(err) != "key_mismatch" {
		t.Errorf("replaced public key: %v", err)
	}
}

// TestE2EVectorsWalk opens the request and group envelopes of the vectors
// from the stored user key alone.
func TestE2EVectorsWalk(t *testing.T) {
	v := loadE2EVectors(t)
	u, err := UnlockE2EWithPassphrase(v.record(t), v.UserKey.Passphrase)
	if err != nil {
		t.Fatal(err)
	}
	metaOf := func(vector string) (fileKey, header, envelope []byte, name string) {
		for _, m := range v.Meta {
			if m.Name == vector {
				return unhex(t, m.FileKeyHex), unhex(t, m.HeaderHex), unhex(t, m.EnvelopeHex), m.Meta.Name
			}
		}
		t.Fatalf("no meta %s", vector)
		return nil, nil, nil, ""
	}
	// A link: its private key shared with the user opens a file key.
	link, err := u.KeyPair.OpenKeyPair(E2EPurposeRequestKeyShare, v.ecdhEnvelope(t, "request_key_share"), v.keyPair(t, "link").PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	fileKey, err := link.Open(E2EPurposeRequestFileKey, v.ecdhEnvelope(t, "request_file_key"))
	if want, header, env, name := metaOf("short"); err != nil || !bytes.Equal(fileKey, want) {
		t.Fatalf("request file key: %v", err)
	} else if m, err := OpenE2EFileMeta(fileKey, header, env); err != nil || m.Name != name {
		t.Errorf("request file meta: %+v, %v", m, err)
	}
	// A group: the share of the newest generation, two links of the chain,
	// and a file key wrapped for the oldest generation.
	gc := v.GroupChain
	var gens []E2EGroupGeneration
	for _, g := range gc.Generations {
		gen := E2EGroupGeneration{ID: g.GroupKeyID, PublicKey: v.keyPair(t, g.Key).PublicKey()}
		if g.PrevGroupKeyID != nil {
			gen.PrevID = *g.PrevGroupKeyID
			gen.PrevPrivateWrapped = v.ecdhEnvelope(t, *g.PrevPrivateWrapped)
		}
		gens = append(gens, gen)
	}
	newest, err := u.KeyPair.OpenKeyPair(E2EPurposeGroupKeyShare, v.ecdhEnvelope(t, gc.Share), gens[0].PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pairs, err := UnwrapE2EGroupGenerations(gens, gc.ShareGroupKeyID, newest)
	if err != nil || len(pairs) != len(gens) {
		t.Fatalf("UnwrapE2EGroupGenerations = %d pairs, %v", len(pairs), err)
	}
	for _, g := range gc.Generations {
		if !bytes.Equal(pairs[g.GroupKeyID].PrivateScalar(), v.keyPair(t, g.Key).PrivateScalar()) {
			t.Errorf("generation %d differs", g.GroupKeyID)
		}
	}
	fileKey, err = pairs[gc.FileGroupKeyID].Open(E2EPurposeGroupFileKey, v.ecdhEnvelope(t, gc.File))
	if want, header, env, name := metaOf(gc.FileMeta); err != nil || !bytes.Equal(fileKey, want) {
		t.Fatalf("group file key: %v", err)
	} else if m, err := OpenE2EFileMeta(fileKey, header, env); err != nil || m.Name != name {
		t.Errorf("group file meta: %+v, %v", m, err)
	}
	// The link private key shared with the newest group generation.
	link2, err := newest.OpenKeyPair(E2EPurposeRequestKeyGroupShare, v.ecdhEnvelope(t, "request_key_group_share"), link.PublicKey())
	if err != nil || !bytes.Equal(link2.PrivateScalar(), link.PrivateScalar()) {
		t.Errorf("group share of the link key: %v", err)
	}
	// The walk from a key of another generation is refused.
	if _, err := UnwrapE2EGroupGenerations(gens, gc.ShareGroupKeyID, pairs[gc.FileGroupKeyID]); e2eKind(err) != "key_mismatch" {
		t.Errorf("walk from the wrong key: %v", err)
	}
}

func TestE2EVectorsInvalid(t *testing.T) {
	v := loadE2EVectors(t)
	find := func(section, name string) (fileKey, header, wrapKey []byte, kind, purpose, recipient, env string) {
		switch section {
		case "meta":
			for _, e := range v.Meta {
				if e.Name == name {
					return unhex(t, e.FileKeyHex), unhex(t, e.HeaderHex), nil, "", "", "", e.EnvelopeHex
				}
			}
		case "comment":
			for _, e := range v.Comment {
				if e.Name == name {
					return unhex(t, e.FileKeyHex), unhex(t, e.HeaderHex), nil, "", "", "", e.EnvelopeHex
				}
			}
		case "wrap":
			for _, e := range v.Wrap {
				if e.Name == name {
					return nil, nil, unhex(t, e.WrapKeyHex), e.Kind, "", "", e.EnvelopeHex
				}
			}
		case "ecdh_wrap":
			for _, e := range v.ECDHWrap {
				if e.Name == name {
					return nil, nil, nil, "", e.Purpose, e.Recipient, e.EnvelopeHex
				}
			}
		}
		t.Fatalf("no %s/%s", section, name)
		return
	}
	atoi := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, e := range v.Invalid {
		section, name, _ := strings.Cut(e.Target, "/")
		fileKey, header, wrapKey, kind, purpose, recipient, envHex := find(section, name)
		env := unhex(t, envHex)
		op, arg, _ := strings.Cut(e.Mutation, ":")
		switch op {
		case "flip":
			env[atoi(arg)] ^= 0x01
		case "truncate":
			env = env[:atoi(arg)]
		case "append":
			env = append(env, unhex(t, arg)...)
		case "version":
			env[0] = unhex(t, arg)[0]
		case "wrong_key":
			if fileKey != nil {
				fileKey[0] ^= 0x01
			}
			if wrapKey != nil {
				wrapKey[0] ^= 0x01
			}
		case "header_flip":
			header[atoi(arg)] ^= 0x01
		case "as":
			kind, purpose = arg, arg
			if arg == "comment" {
				section = "comment"
			}
			if strings.HasPrefix(arg, "umk-") {
				wrapKey = wrapKeyOf(t, v, E2EWrapKind(arg))
			}
		case "recipient":
			recipient = arg
		case "private_of":
		default:
			t.Fatalf("%s: unknown mutation %s", e.Name, e.Mutation)
		}
		var err error
		switch section {
		case "meta":
			_, err = OpenE2EFileMeta(fileKey, header, env)
		case "comment":
			_, err = OpenE2EComment(fileKey, header, env)
		case "wrap":
			_, err = openE2EWrap(wrapKey, E2EWrapKind(kind), env)
		case "ecdh_wrap":
			pair := v.keyPair(t, recipient)
			if op == "private_of" {
				_, err = pair.OpenKeyPair(E2EPurpose(purpose), env, v.keyPair(t, arg).PublicKey())
			} else {
				_, err = pair.Open(E2EPurpose(purpose), env)
			}
		}
		if got := e2eKind(err); got != e.ExpectError {
			t.Errorf("%s (%s): %s, want %s", e.Name, e.Mutation, got, e.ExpectError)
		}
	}
	for _, e := range v.InvalidContent {
		env := unhex(t, e.EnvelopeHex)
		var err error
		switch e.Section {
		case "meta":
			_, err = OpenE2EFileMeta(unhex(t, e.FileKeyHex), unhex(t, e.HeaderHex), env)
		case "comment":
			_, err = OpenE2EComment(unhex(t, e.FileKeyHex), unhex(t, e.HeaderHex), env)
		case "ecdh_wrap":
			_, err = v.keyPair(t, e.Recipient).OpenKeyPair(E2EPurpose(e.Purpose), env, v.keyPair(t, e.PrivateOf).PublicKey())
		default:
			t.Fatalf("%s: unknown section %s", e.Name, e.Section)
		}
		if got := e2eKind(err); got != e.ExpectError {
			t.Errorf("%s: %s, want %s", e.Name, got, e.ExpectError)
		}
	}
}

func TestE2EVectorsInputs(t *testing.T) {
	v := loadE2EVectors(t)
	entropy := unhex(t, v.UserKey.RecoveryEntropyHex)
	for _, e := range v.RecoveryInputs {
		got, err := ParseRecoveryKey(e.Input)
		if e.Valid && (err != nil || !bytes.Equal(got, entropy)) {
			t.Errorf("recovery key %q: %x, %v", e.Input, got, err)
		}
		if !e.Valid && e2eKind(err) != "invalid_recovery_key" {
			t.Errorf("recovery key %q: %v, want invalid_recovery_key", e.Input, err)
		}
	}
	for _, e := range v.Passphrases {
		got, err := NormalizeE2EPassphrase(e.Input)
		if e.Valid && (err != nil || got != e.Normalized) {
			t.Errorf("passphrase %q: %q, %v", e.Input, got, err)
		}
		if !e.Valid && e2eKind(err) != "invalid_passphrase" {
			t.Errorf("passphrase %q: %v, want invalid_passphrase", e.Input, err)
		}
	}
}
