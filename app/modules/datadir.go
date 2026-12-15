package modules

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"secure_hands/app/modules/security"
)

// goRunMessage is the error shown when the default data directory would be
// inside a temporary build directory.
const goRunMessage = `--data-dir is required when running via "go run" (the executable is in a temporary build directory)`

// NotSetUpMessage is the error shown when a command needs a data directory
// that has not been set up.
const NotSetUpMessage = "not set up: run " + AppName + " setup"

// runningAsRootWarning is the warning given when the process runs as root.
const runningAsRootWarning = "running as root is not recommended"

// lockBusyMessage is the error shown when another process holds the lock.
const lockBusyMessage = "the data directory is in use by another " + AppName +
	" process (server, setup, key rotate, maintenance, or migration)"

var (
	// dataDirMu guards dataDirOverride and resolvedDataDir.
	dataDirMu sync.Mutex
	// dataDirOverride is the absolute path given with --data-dir.
	dataDirOverride string
	// resolvedDataDir caches the default data directory once it is resolved.
	resolvedDataDir string
)

// SetDataDir sets the data directory given with --data-dir, converted to an
// absolute path. An empty value selects the default directory next to the
// executable.
func SetDataDir(dir string) error {
	abs := ""
	if dir != "" {
		var err error
		if abs, err = filepath.Abs(dir); err != nil {
			return NewExitErrorf(ExitArgument, "invalid --data-dir %s: %v", dir, err)
		}
	}
	dataDirMu.Lock()
	defer dataDirMu.Unlock()
	dataDirOverride = abs
	resolvedDataDir = ""
	return nil
}

// DataDir returns the absolute path of the data directory: the --data-dir
// value, or "<dir of executable>/data". When the default is used and the
// executable lies in a temporary build directory (a "go run" build), or when
// the path contains "?" or "#" (which the database connection string cannot
// carry), it returns an ExitError with ExitArgument instead.
func DataDir() (string, error) {
	dataDirMu.Lock()
	defer dataDirMu.Unlock()
	if dataDirOverride != "" {
		if err := checkDSNPath(dataDirOverride); err != nil {
			return "", err
		}
		return dataDirOverride, nil
	}
	if resolvedDataDir != "" {
		return resolvedDataDir, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", NewExitErrorf(ExitFileIO, "cannot locate the executable: %v; use --data-dir", err)
	}
	dir, err := defaultDataDir(exe, goBuildDirs())
	if err != nil {
		return "", err
	}
	if err := checkDSNPath(dir); err != nil {
		return "", err
	}
	resolvedDataDir = dir
	return dir, nil
}

// defaultDataDir returns "<dir of exe>/data", or the "go run" error when exe
// is inside one of buildDirs.
func defaultDataDir(exe string, buildDirs []string) (string, error) {
	for _, d := range buildDirs {
		if d != "" && isWithin(exe, d) {
			return "", NewExitError(ExitArgument, goRunMessage)
		}
	}
	return filepath.Join(filepath.Dir(exe), DataDirName), nil
}

// goBuildDirs returns the directories where "go run" places the executables
// it builds: the OS temporary directory, the default Go build cache and the
// build cache named by GOCACHE when it is set.
func goBuildDirs() []string {
	dirs := []string{os.TempDir()}
	if cache, err := os.UserCacheDir(); err == nil {
		dirs = append(dirs, filepath.Join(cache, "go-build"))
	}
	if gocache := os.Getenv("GOCACHE"); gocache != "" {
		dirs = append(dirs, gocache)
	}
	return dirs
}

// isWithin reports whether path is dir or lies below it, comparing both the
// given paths and their symlink-resolved forms.
func isWithin(path, dir string) bool {
	for _, p := range pathForms(path) {
		for _, d := range pathForms(dir) {
			rel, err := filepath.Rel(d, p)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

// pathForms returns the cleaned absolute form of p and, when it differs, its
// symlink-resolved form.
func pathForms(p string) []string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil
	}
	forms := []string{abs}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil && resolved != abs {
		forms = append(forms, resolved)
	}
	return forms
}

// EnsureDataDir creates the data directory, readable only by the current
// user, when it does not exist yet, and returns its path.
func EnsureDataDir() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	if err := security.MkdirPrivate(dir); err != nil {
		return "", NewExitErrorf(ExitFileIO, "failed to create data directory %s: %v; use --data-dir", dir, err)
	}
	return dir, nil
}

// RequireSetUp returns an ExitError with ExitConfig when the data directory
// has no database, without creating anything.
func RequireSetUp() error {
	dir, err := DataDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, DBFileName)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return NewExitError(ExitConfig, NotSetUpMessage)
		}
		return NewExitErrorf(ExitFileIO, "cannot access the data directory: %v", err)
	}
	return nil
}

// CheckDataDir verifies that the data directory is owned by the current user
// and that no other user can access it. A failed check is an ExitError with
// ExitConfig; nothing is changed.
func CheckDataDir() error {
	dir, err := DataDir()
	if err != nil {
		return err
	}
	if err := security.CheckPrivateDir(dir); err != nil {
		var insecure *security.InsecurePermissionsError
		if errors.As(err, &insecure) {
			return NewExitError(ExitConfig, insecure.Error())
		}
		if errors.Is(err, fs.ErrNotExist) {
			return NewExitError(ExitConfig, NotSetUpMessage)
		}
		return NewExitErrorf(ExitFileIO, "cannot access the data directory: %v", err)
	}
	return nil
}

// CheckLocalDataDir runs the checks that precede every use of a set-up data
// directory: the data directory is private to the current user (CheckDataDir)
// and has a database (RequireSetUp). It then gives the warning of
// WarnRunningAsRoot. Nothing is created or changed.
func CheckLocalDataDir() error {
	if err := CheckDataDir(); err != nil {
		return err
	}
	if err := RequireSetUp(); err != nil {
		return err
	}
	WarnRunningAsRoot()
	return nil
}

// WarnRunningAsRoot gives a warning when the process runs as root.
func WarnRunningAsRoot() {
	if security.RunningAsRoot() {
		slog.Warn(runningAsRootWarning)
	}
}

// --- Data directory lock ---

// errLockBusy is returned by tryLockFile when another open file holds the
// lock.
var errLockBusy = errors.New("lock is held by another process")

var (
	// lockMu guards lockHandle.
	lockMu sync.Mutex
	// lockHandle is the open lock file while this process holds the lock.
	lockHandle *os.File
)

// LockPath returns the path of the lock file.
func LockPath() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, LockFileName), nil
}

// Lock takes the exclusive lock on the data directory without waiting and
// keeps it until Unlock or the end of the process. It creates the lock file
// (0600, empty) when missing. Calling it again while the lock is held does
// nothing. When another process holds the lock it returns an ExitError with
// ExitConfig.
func Lock() error {
	lockMu.Lock()
	defer lockMu.Unlock()
	if lockHandle != nil {
		return nil
	}
	path, err := LockPath()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return NewExitErrorf(ExitFileIO, "cannot open the lock file: %v", err)
	}
	if err := tryLockFile(f); err != nil {
		_ = f.Close()
		if errors.Is(err, errLockBusy) {
			return NewExitError(ExitConfig, lockBusyMessage)
		}
		return NewExitErrorf(ExitFileIO, "cannot lock %s: %v", path, err)
	}
	lockHandle = f
	return nil
}

// Held reports whether this process holds the data directory lock.
func Held() bool {
	lockMu.Lock()
	defer lockMu.Unlock()
	return lockHandle != nil
}

// Unlock releases the data directory lock held by this process and closes
// the lock file. It does nothing when the lock is not held.
func Unlock() error {
	lockMu.Lock()
	defer lockMu.Unlock()
	if lockHandle == nil {
		return nil
	}
	f := lockHandle
	lockHandle = nil
	unlockErr := unlockFile(f)
	if err := f.Close(); err != nil {
		return err
	}
	return unlockErr
}

// LockedByAnother reports whether another process holds the data directory
// lock, by taking it without waiting and releasing it at once. It never
// creates the lock file: a missing file means nobody holds the lock.
func LockedByAnother() (bool, error) {
	if Held() {
		return false, nil
	}
	path, err := LockPath()
	if err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	if err := tryLockFile(f); err != nil {
		if errors.Is(err, errLockBusy) {
			return true, nil
		}
		return false, err
	}
	return false, unlockFile(f)
}
