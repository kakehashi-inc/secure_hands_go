package modules

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDefaultDataDir(t *testing.T) {
	root := t.TempDir()
	tmp := filepath.Join(root, "tmp")
	gocache := filepath.Join(root, "gocache")
	release := filepath.Join(root, "opt", "app")
	buildDirs := []string{tmp, gocache}

	for _, exe := range []string{
		filepath.Join(tmp, "go-build123", "b001", "exe", "secure_hands"),
		filepath.Join(gocache, "ab", "secure_hands"),
	} {
		_, err := defaultDataDir(exe, buildDirs)
		if ExitCodeOf(err) != ExitArgument || err.Error() != goRunMessage {
			t.Errorf("defaultDataDir(%s) = %v, want the go run error with exit 2", exe, err)
		}
	}

	exe := filepath.Join(release, "secure_hands")
	got, err := defaultDataDir(exe, buildDirs)
	if err != nil || got != filepath.Join(release, "data") {
		t.Errorf("defaultDataDir(%s) = %q, %v", exe, got, err)
	}
	// A sibling whose name starts like a build directory is not inside it.
	exe = filepath.Join(root, "tmp2", "secure_hands")
	if _, err := defaultDataDir(exe, buildDirs); err != nil {
		t.Errorf("defaultDataDir(%s) = %v, want no error", exe, err)
	}
}

func TestDataDirOverride(t *testing.T) {
	t.Cleanup(func() { _ = SetDataDir("") })
	// --data-dir skips the go run check (this test binary lives in a build
	// directory) and is made absolute.
	if err := SetDataDir("relative/data"); err != nil {
		t.Fatal(err)
	}
	got, err := DataDir()
	wd, _ := os.Getwd()
	if err != nil || got != filepath.Join(wd, "relative", "data") {
		t.Errorf("DataDir() = %q, %v", got, err)
	}
}

func TestRequireSetUpCreatesNothing(t *testing.T) {
	t.Cleanup(func() { _ = SetDataDir("") })
	dir := filepath.Join(t.TempDir(), "data")
	if err := SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	err := RequireSetUp()
	if ExitCodeOf(err) != ExitConfig || err.Error() != "not set up: run secure_hands setup" {
		t.Errorf("RequireSetUp() = %v", err)
	}
	if err := CheckDataDir(); ExitCodeOf(err) != ExitConfig {
		t.Errorf("CheckDataDir() on a missing directory = %v", err)
	}
	if err := CheckLocalDataDir(); ExitCodeOf(err) != ExitConfig || err.Error() != NotSetUpMessage {
		t.Errorf("CheckLocalDataDir() on a missing directory = %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the data directory was created: %v", err)
	}

	got, err := EnsureDataDir()
	if err != nil || got != dir {
		t.Fatalf("EnsureDataDir() = %q, %v", got, err)
	}
	if err := CheckDataDir(); err != nil {
		t.Errorf("CheckDataDir() after EnsureDataDir = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, DBFileName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RequireSetUp(); err != nil {
		t.Errorf("RequireSetUp() with a database = %v", err)
	}
	if err := CheckLocalDataDir(); err != nil {
		t.Errorf("CheckLocalDataDir() with a database = %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		err := CheckDataDir()
		if ExitCodeOf(err) != ExitConfig || !strings.Contains(err.Error(), "insecure permissions on "+dir+" (mode 0750)") {
			t.Errorf("CheckDataDir() on mode 0750 = %v", err)
		}
	}
}

func TestLock(t *testing.T) {
	t.Cleanup(func() { _ = SetDataDir("") })
	dir := t.TempDir()
	if err := SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, LockFileName)

	// Probing never creates the lock file.
	if locked, err := LockedByAnother(); err != nil || locked {
		t.Fatalf("LockedByAnother() without a lock file = %v, %v", locked, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the lock file was created by the probe: %v", err)
	}

	if err := Lock(); err != nil {
		t.Fatalf("Lock() = %v", err)
	}
	if !Held() {
		t.Error("Held() = false after Lock()")
	}
	if err := Lock(); err != nil {
		t.Errorf("second Lock() in the same process = %v", err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != 0 || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("lock file: %v %v", fi, err)
	}

	// Another open file stands for another process: it cannot take the lock.
	other, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := tryLockFile(other); !errors.Is(err, errLockBusy) {
		t.Errorf("tryLockFile while held = %v, want errLockBusy", err)
	}

	if err := Unlock(); err != nil {
		t.Fatalf("Unlock() = %v", err)
	}
	if Held() {
		t.Error("Held() = true after Unlock()")
	}
	if err := tryLockFile(other); err != nil {
		t.Fatalf("tryLockFile after Unlock = %v", err)
	}
	// Now the other "process" holds it.
	if locked, err := LockedByAnother(); err != nil || !locked {
		t.Errorf("LockedByAnother() = %v, %v, want true", locked, err)
	}
	err = Lock()
	if ExitCodeOf(err) != ExitConfig || err.Error() != lockBusyMessage {
		t.Errorf("Lock() while another holds it = %v", err)
	}
	if err := unlockFile(other); err != nil {
		t.Fatal(err)
	}
	if locked, err := LockedByAnother(); err != nil || locked {
		t.Errorf("LockedByAnother() after release = %v, %v", locked, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the lock file was removed: %v", err)
	}
}
