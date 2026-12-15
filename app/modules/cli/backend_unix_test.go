//go:build unix

package cli

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"

	"golang.org/x/sys/unix"
)

func TestNotifyServer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := modules.SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = modules.SetDataDir("") })
	k, err := encryption.Generate(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Save(dir); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(modules.NewLogHandler(&logs, &logs, modules.OutputText)))
	t.Cleanup(func() { slog.SetDefault(old) })

	// No server: nothing is printed.
	LocalBackend{}.NotifyServer()
	if logs.Len() != 0 {
		t.Errorf("NotifyServer without a server printed %q", logs.String())
	}

	// A process holds the lock but its control socket is unreachable.
	f, err := os.OpenFile(filepath.Join(dir, modules.LockFileName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	LocalBackend{}.NotifyServer()
	if !strings.Contains(logs.String(), " WARN the running server was not notified; ") {
		t.Errorf("NotifyServer with an unreachable server printed %q", logs.String())
	}
}
