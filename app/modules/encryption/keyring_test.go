package encryption

import (
	"bytes"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"secure_hands/app/modules"
)

// keyText builds a secret.key content from members (raw JSON values).
func keyText(members map[string]string) []byte {
	var b strings.Builder
	b.WriteString("{")
	first := true
	for _, k := range []string{"format", "version", "keyring_id", "current", "keys", "extra"} {
		v, ok := members[k]
		if !ok {
			continue
		}
		if !first {
			b.WriteString(",")
		}
		first = false
		b.WriteString(`"` + k + `":` + v)
	}
	b.WriteString("}")
	return []byte(b.String())
}

var (
	testID  = base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 16))
	testKey = base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
)

// validMembers returns the members of a valid secret.key.
func validMembers() map[string]string {
	return map[string]string{
		"format":     `"secure_hands.keyring"`,
		"version":    `1`,
		"keyring_id": `"` + testID + `"`,
		"current":    `1`,
		"keys":       `[{"generation":1,"created_at":"2026-12-15T00:00:00Z","key":"` + testKey + `"}]`,
	}
}

func TestParse(t *testing.T) {
	k, err := Parse(keyText(validMembers()))
	if err != nil {
		t.Fatalf("Parse(valid) = %v", err)
	}
	if k.Current() != 1 || !bytes.Equal(k.ID(), bytes.Repeat([]byte{1}, 16)) {
		t.Errorf("parsed keyring: current %d id %x", k.Current(), k.ID())
	}

	for name, change := range map[string]func(m map[string]string){
		"unknown member":    func(m map[string]string) { m["extra"] = `1` },
		"wrong format":      func(m map[string]string) { m["format"] = `"other"` },
		"wrong version":     func(m map[string]string) { m["version"] = `2` },
		"short keyring_id":  func(m map[string]string) { m["keyring_id"] = `"AQEB"` },
		"padded keyring_id": func(m map[string]string) { m["keyring_id"] = `"` + testID + `=="` },
		"line break in keyring_id": func(m map[string]string) {
			m["keyring_id"] = `"` + testID[:8] + `\n` + testID[8:] + `"`
		},
		"current not in keys": func(m map[string]string) { m["current"] = `2` },
		"no keys":             func(m map[string]string) { m["keys"] = `[]` },
		"generation zero": func(m map[string]string) {
			m["keys"] = `[{"generation":0,"created_at":"2026-12-15T00:00:00Z","key":"` + testKey + `"}]`
		},
		"generation too large": func(m map[string]string) {
			m["keys"] = `[{"generation":2147483648,"created_at":"2026-12-15T00:00:00Z","key":"` + testKey + `"}]`
		},
		"duplicate generation": func(m map[string]string) {
			e := `{"generation":1,"created_at":"2026-12-15T00:00:00Z","key":"` + testKey + `"}`
			m["keys"] = `[` + e + `,` + e + `]`
		},
		"short key": func(m map[string]string) {
			m["keys"] = `[{"generation":1,"created_at":"2026-12-15T00:00:00Z","key":"AQID"}]`
		},
		"missing created_at": func(m map[string]string) {
			m["keys"] = `[{"generation":1,"key":"` + testKey + `"}]`
		},
		"unknown key member": func(m map[string]string) {
			m["keys"] = `[{"generation":1,"created_at":"2026-12-15T00:00:00Z","key":"` + testKey + `","x":1}]`
		},
	} {
		m := validMembers()
		change(m)
		if _, err := Parse(keyText(m)); err == nil {
			t.Errorf("Parse(%s) accepted the content", name)
		}
	}
	if _, err := Parse(append(keyText(validMembers()), []byte(" {}")...)); err == nil {
		t.Error("Parse accepted trailing data")
	}
	if _, err := Parse(append(keyText(validMembers()), []byte("\n")...)); err != nil {
		t.Errorf("Parse rejected a trailing newline: %v", err)
	}
}

func TestDeriveKey(t *testing.T) {
	ikm := bytes.Repeat([]byte{2}, 32)
	want, err := hkdf.Key(sha256.New, ikm, []byte("secure_hands/keyring/v1"), "secure_hands/control-token/v1", 32)
	if err != nil {
		t.Fatal(err)
	}
	k, err := Parse(keyText(validMembers()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := k.Derive(PurposeControlToken)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("Derive(control-token) = %x, %v, want %x", got, err, want)
	}
	other, err := k.Derive("csrf")
	if err != nil || bytes.Equal(other, got) {
		t.Errorf("different purposes derived the same key")
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	k, err := Generate(time.Date(2026, 12, 15, 1, 2, 3, 456, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Save(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(KeyPath(dir) + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("secret.key.tmp left behind: %v", err)
	}
	data, err := os.ReadFile(KeyPath(dir))
	if err != nil || !bytes.Contains(data, []byte(`"created_at": "2026-12-15T01:02:03Z"`)) {
		t.Errorf("saved content %s, %v", data, err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	a, _ := k.Derive(PurposeControlToken)
	b, _ := got.Derive(PurposeControlToken)
	if !bytes.Equal(a, b) || !bytes.Equal(k.ID(), got.ID()) {
		t.Error("the loaded keyring differs from the saved one")
	}

	// A leftover temporary file does not block the next save.
	if err := os.WriteFile(KeyPath(dir)+".tmp", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := k.Save(dir); err != nil {
		t.Errorf("Save over a leftover temporary file = %v", err)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	err := loadErr(dir)
	if modules.ExitCodeOf(err) != modules.ExitConfig ||
		err.Error() != "secret.key is missing: "+filepath.Join(dir, "secret.key")+"; restore it from your backup" {
		t.Errorf("missing: %v", err)
	}

	if err := os.WriteFile(KeyPath(dir), []byte(`{"format":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err = loadErr(dir)
	if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.HasPrefix(err.Error(), "secret.key is invalid: ") ||
		!strings.HasSuffix(err.Error(), "; restore it from your backup") {
		t.Errorf("invalid: %v", err)
	}

	if runtime.GOOS != "windows" {
		if err := os.WriteFile(KeyPath(dir), keyText(validMembers()), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(KeyPath(dir), 0o644); err != nil {
			t.Fatal(err)
		}
		err = loadErr(dir)
		if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.HasPrefix(err.Error(), "insecure permissions on ") {
			t.Errorf("loose permissions: %v", err)
		}
	}
}

// loadErr calls Load and returns only its error.
func loadErr(dir string) error {
	_, err := Load(dir)
	return err
}
