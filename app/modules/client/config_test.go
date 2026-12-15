package client

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
)

func TestConfigSaveLoadRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conf", "secure_hands", "cli.json")
	if _, err := LoadConfig(path); !errors.Is(err, ErrNoConfig) {
		t.Fatalf("LoadConfig of a missing file = %v", err)
	}
	key, err := security.NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	ca := "/etc/ca.pem"
	want := Config{Server: "https://files.example.org", APIKey: key, CAFile: &ca, AllowHTTP: true}
	if err := SaveConfig(path, &want); err != nil {
		t.Fatal(err)
	}
	if err := security.CheckPrivateFile(path); err != nil {
		t.Errorf("cli.json is not private: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("cli.json mode = %v, %v", fi.Mode(), err)
		}
	}
	got, err := LoadConfig(path)
	if err != nil || got.Server != want.Server || got.APIKey != key || got.CAFile == nil || *got.CAFile != ca || !got.AllowHTTP {
		t.Fatalf("LoadConfig = %+v, %v", got, err)
	}
	if s := got.String(); strings.Contains(s, key) || !strings.HasPrefix(s, "https://files.example.org (shk_") {
		t.Errorf("String = %q", s)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("the directory holds %d files", len(entries))
	}

	for _, content := range []string{
		`not json`,
		`{"server":"ftp://files.example.org","api_key":"` + key + `"}`,
		`{"server":"https://files.example.org","api_key":"shk_short"}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); modules.ExitCodeOf(err) != modules.ExitConfig || !strings.Contains(err.Error(), "remote login\" again") {
			t.Errorf("LoadConfig of %s = %v", content, err)
		}
	}

	if removed, err := RemoveConfig(path); err != nil || !removed {
		t.Errorf("RemoveConfig = %v, %v", removed, err)
	}
	if removed, err := RemoveConfig(path); err != nil || removed {
		t.Errorf("RemoveConfig of a missing file = %v, %v", removed, err)
	}
}
