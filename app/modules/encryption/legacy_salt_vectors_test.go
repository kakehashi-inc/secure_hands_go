package encryption

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// legacySaltVectors is the part of testdata/legacy_password_vectors.json
// about the encrypted legacy salt, with the hashes it is checked against.
type legacySaltVectors struct {
	Hashes []struct {
		Name       string `json:"name"`
		Password   string `json:"password"`
		LegacySalt string `json:"legacy_salt"`
		Encoded    string `json:"encoded"`
	} `json:"hashes"`
	SaltSetting struct {
		Key          string `json:"key"`
		Purpose      string `json:"purpose"`
		AAD          string `json:"aad"`
		SecretKey    string `json:"secret_key"`
		KeyringIDHex string `json:"keyring_id_hex"`
		Current      uint32 `json:"current"`
		SettingsKeys []struct {
			Generation uint32 `json:"generation"`
			KeyHex     string `json:"key_hex"`
		} `json:"settings_keys"`
		Plaintext string `json:"plaintext"`
		Seal      []struct {
			Name       string `json:"name"`
			Generation uint32 `json:"generation"`
			NonceHex   string `json:"nonce_hex"`
			Text       string `json:"text"`
		} `json:"seal"`
		OpenFail []struct {
			Name  string `json:"name"`
			Text  string `json:"text"`
			Error string `json:"error"`
		} `json:"open_fail"`
	} `json:"salt_setting"`
}

// loadLegacySaltVectors reads testdata/legacy_password_vectors.json from the
// repository root and parses its keyring.
func loadLegacySaltVectors(t *testing.T) (legacySaltVectors, *Keyring) {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/legacy_password_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v legacySaltVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	k, err := Parse([]byte(v.SaltSetting.SecretKey))
	if err != nil {
		t.Fatal(err)
	}
	return v, k
}

func TestLegacySaltVectorsSeal(t *testing.T) {
	v, k := loadLegacySaltVectors(t)
	s := v.SaltSetting
	if s.Key != settings.CompatLegacyPasswordSalt || s.Purpose != PurposeSettings || s.AAD != string(SettingAAD(s.Key)) {
		t.Errorf("key %s purpose %s aad %s", s.Key, s.Purpose, s.AAD)
	}
	if d, ok := settings.Lookup(s.Key); !ok || !d.Secret() || d.Access != settings.AccessInternal || !IsSecretSetting(s.Key) {
		t.Errorf("%s is not an internal secret setting: %+v", s.Key, d)
	}
	if k.IDHex() != s.KeyringIDHex || k.Current() != s.Current {
		t.Errorf("keyring %s current %d", k.IDHex(), k.Current())
	}
	for _, g := range s.SettingsKeys {
		key, err := k.purposeKey(g.Generation, PurposeSettings)
		if err != nil || !bytes.Equal(key, unhex(t, g.KeyHex)) {
			t.Errorf("settings key of generation %d = %x, %v", g.Generation, key, err)
		}
	}
	for _, e := range s.Seal {
		sealed, err := k.sealWithNonce(e.Generation, PurposeSettings, unhex(t, e.NonceHex), SettingAAD(s.Key), []byte(s.Plaintext))
		if err != nil || EncodeText(sealed) != e.Text {
			t.Errorf("%s: seal = %s, %v, want %s", e.Name, EncodeText(sealed), err, e.Text)
		}
		plain, err := k.OpenSetting(s.Key, e.Text)
		if err != nil || string(plain) != s.Plaintext {
			t.Errorf("%s: OpenSetting = %q, %v", e.Name, plain, err)
		}
	}
	// A value sealed now opens to the same salt.
	text, err := k.SealSetting(s.Key, []byte(s.Plaintext))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := k.OpenSetting(s.Key, text); err != nil || string(plain) != s.Plaintext {
		t.Errorf("OpenSetting of a new value = %q, %v", plain, err)
	}
}

func TestLegacySaltVectorsOpenFail(t *testing.T) {
	v, k := loadLegacySaltVectors(t)
	for _, e := range v.SaltSetting.OpenFail {
		_, err := k.OpenSetting(v.SaltSetting.Key, e.Text)
		var unknown *UnknownGenerationError
		var ok bool
		switch e.Error {
		case "malformed":
			ok = errors.Is(err, ErrMalformed)
		case "unknown_generation":
			ok = errors.As(err, &unknown)
		case "decrypt":
			ok = errors.Is(err, ErrDecrypt)
		default:
			t.Fatalf("%s: unknown error kind %s", e.Name, e.Error)
		}
		if !ok {
			t.Errorf("%s: OpenSetting = %v, want %s", e.Name, err, e.Error)
		}
	}
}

func TestLegacySaltSettingVerifiesHashes(t *testing.T) {
	v, k := loadLegacySaltVectors(t)
	pool := security.NewPasswordPool(security.PublicArgon2, 1, time.Second)
	for _, e := range v.SaltSetting.Seal {
		snap := settings.FromRows(1, []models.Setting{{Key: settings.CompatLegacyPasswordSalt, Value: e.Text}})
		if len(snap.Problems()) != 0 || !snap.SecretSet(settings.CompatLegacyPasswordSalt) {
			t.Fatalf("%s: problems %v", e.Name, snap.Problems())
		}
		salt, err := snap.OpenSecret(settings.CompatLegacyPasswordSalt, k)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range v.Hashes {
			if string(salt) != h.LegacySalt {
				t.Fatalf("%s: the vectors use another legacy salt", h.Name)
			}
			ok, _, err := pool.VerifyLegacy(context.Background(), h.Password, h.Encoded, salt)
			if err != nil || !ok {
				t.Errorf("%s with the salt of %s: VerifyLegacy = %v, %v", h.Name, e.Name, ok, err)
			}
		}
	}
}
