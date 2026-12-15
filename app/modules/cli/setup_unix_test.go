//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

func TestSetupServerRunning(t *testing.T) {
	dir, _ := setupTest(t)
	env, _, _ := newEnv(modules.OutputText)
	if err := runSetup(t, env, "--public-url", "https://files.example.org", "--exposure", "direct", "--no-admin"); err != nil {
		t.Fatal(err)
	}

	// Another process holds the lock of the data directory.
	f, err := os.OpenFile(filepath.Join(dir, modules.LockFileName), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := runSetup(t, env, "--port", "18081"); modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != serverRunningMessage {
		t.Errorf("setup while the server runs = %v", err)
	}
	checkSettings(t, dir, map[string]string{settings.ServerPort: "8080"})
}
