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

func TestKeyRotateServerRunning(t *testing.T) {
	dir := setupLocal(t)
	f, err := os.OpenFile(filepath.Join(dir, modules.LockFileName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if _, err := runLocal(t, modules.OutputText, "key", "rotate"); modules.ExitCodeOf(err) != modules.ExitConfig ||
		err.Error() != keyRotateStoppedMessage {
		t.Errorf("key rotate while the server runs = %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, modules.BackupsDirName)); err == nil && len(entries) > 0 {
		t.Errorf("key rotate while the server runs made %s", entries[0].Name())
	}

	// maintenance backup takes no lock.
	if _, err := runLocal(t, modules.OutputQuiet, "maintenance", "backup"); err != nil {
		t.Errorf("maintenance backup while the server runs = %v", err)
	}
}
