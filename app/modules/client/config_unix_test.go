//go:build !windows

package client

import (
	"os"
	"path/filepath"
	"testing"

	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
)

func TestConfigInsecureFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cli.json")
	key, err := security.NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(path, &Config{Server: "https://files.example.org", APIKey: key}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); modules.ExitCodeOf(err) != modules.ExitConfig {
		t.Errorf("LoadConfig of a file others can read = %v", err)
	}
}
