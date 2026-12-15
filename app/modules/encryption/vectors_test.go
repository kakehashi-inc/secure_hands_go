package encryption

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// keyringVectors is the content of testdata/keyring_vectors.json.
type keyringVectors struct {
	HKDFSalt   string `json:"hkdf_salt"`
	InfoFormat string `json:"info_format"`
	Derive     []struct {
		IKMHex  string `json:"ikm_hex"`
		Purpose string `json:"purpose"`
		KeyHex  string `json:"key_hex"`
	} `json:"derive"`
	Keyring struct {
		SecretKey          string   `json:"secret_key"`
		KeyringIDBase64URL string   `json:"keyring_id_base64url"`
		KeyringIDHex       string   `json:"keyring_id_hex"`
		Current            uint32   `json:"current"`
		Generations        []uint32 `json:"generations"`
	} `json:"keyring"`
	Encrypt []struct {
		Name         string `json:"name"`
		Generation   uint32 `json:"generation"`
		Purpose      string `json:"purpose"`
		AAD          string `json:"aad"`
		NonceHex     string `json:"nonce_hex"`
		PlaintextHex string `json:"plaintext_hex"`
		SealedHex    string `json:"sealed_hex"`
		Text         string `json:"text"`
	} `json:"encrypt"`
}

// loadVectors reads testdata/keyring_vectors.json from the repository root.
func loadVectors(t *testing.T) keyringVectors {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/keyring_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v keyringVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// unhex decodes a hexadecimal test value.
func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVectorsDerive(t *testing.T) {
	v := loadVectors(t)
	if v.HKDFSalt != hkdfSalt || v.InfoFormat != "secure_hands/<purpose>/v1" {
		t.Errorf("salt %q info %q", v.HKDFSalt, v.InfoFormat)
	}
	var purposes []string
	for _, d := range v.Derive {
		got, err := DeriveKey(unhex(t, d.IKMHex), d.Purpose)
		if err != nil || !bytes.Equal(got, unhex(t, d.KeyHex)) {
			t.Errorf("DeriveKey(%s) = %x, %v, want %s", d.Purpose, got, err, d.KeyHex)
		}
		purposes = append(purposes, d.Purpose)
	}
	if !slices.Equal(purposes, Purposes) {
		t.Errorf("vector purposes %v, want every purpose %v", purposes, Purposes)
	}
}

func TestVectorsKeyring(t *testing.T) {
	v := loadVectors(t)
	k, err := Parse([]byte(v.Keyring.SecretKey))
	if err != nil {
		t.Fatal(err)
	}
	if base64.RawURLEncoding.EncodeToString(k.ID()) != v.Keyring.KeyringIDBase64URL ||
		k.IDHex() != v.Keyring.KeyringIDHex {
		t.Errorf("keyring id %x, want %s / %s", k.ID(), v.Keyring.KeyringIDBase64URL, v.Keyring.KeyringIDHex)
	}
	if k.Current() != v.Keyring.Current || !slices.Equal(k.Generations(), v.Keyring.Generations) {
		t.Errorf("current %d generations %v", k.Current(), k.Generations())
	}
	// Marshal writes the same content back.
	out, err := k.Marshal()
	if err != nil || string(out) != v.Keyring.SecretKey {
		t.Errorf("Marshal = %s, %v", out, err)
	}
}

func TestVectorsEncrypt(t *testing.T) {
	v := loadVectors(t)
	k, err := Parse([]byte(v.Keyring.SecretKey))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range v.Encrypt {
		want := unhex(t, e.SealedHex)
		got, err := k.sealWithNonce(e.Generation, e.Purpose, unhex(t, e.NonceHex), []byte(e.AAD), unhex(t, e.PlaintextHex))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: seal = %x, %v, want %x", e.Name, got, err, want)
		}
		plain, err := k.Open(e.Purpose, []byte(e.AAD), want)
		if err != nil || !bytes.Equal(plain, unhex(t, e.PlaintextHex)) {
			t.Errorf("%s: Open = %x, %v", e.Name, plain, err)
		}
		if gen, err := SealedGeneration(want); err != nil || gen != e.Generation {
			t.Errorf("%s: SealedGeneration = %d, %v", e.Name, gen, err)
		}
		if e.Text != "" {
			if EncodeText(want) != e.Text {
				t.Errorf("%s: EncodeText = %s, want %s", e.Name, EncodeText(want), e.Text)
			}
			plain, err := k.OpenText(e.Purpose, []byte(e.AAD), e.Text)
			if err != nil || !bytes.Equal(plain, unhex(t, e.PlaintextHex)) {
				t.Errorf("%s: OpenText = %x, %v", e.Name, plain, err)
			}
		}
		if e.AAD == canaryAAD && !k.canaryMatches(want) {
			t.Errorf("%s: the canary vector does not match", e.Name)
		}
	}
}
