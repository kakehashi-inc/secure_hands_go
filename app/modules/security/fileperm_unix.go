//go:build unix

package security

import (
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// SetUmask sets the process umask to 0077 so that every file the process
// creates is 0600 and every directory 0700.
func SetUmask() {
	syscall.Umask(0o077)
}

// MkdirPrivate creates the directory path, and any missing parents, readable
// only by the current user. An existing directory is left unchanged; its
// permissions are verified by CheckPrivateDir.
func MkdirPrivate(path string) error {
	return os.MkdirAll(path, 0o700)
}

// CheckPrivateDir verifies that the directory path is owned by the current
// user and grants no access to the group or to other users.
func CheckPrivateDir(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return &fs.PathError{Op: "check", Path: path, Err: syscall.ENOTDIR}
	}
	return checkOwnerAndMode(path, fi, "700")
}

// CheckPrivateFile verifies that path is a regular file (not a symbolic link)
// owned by the current user that grants no access to the group or to other
// users.
func CheckPrivateFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return &InsecurePermissionsError{Path: path, Detail: "symbolic link", Fix: "replace it with a regular file"}
	}
	if !fi.Mode().IsRegular() {
		return &InsecurePermissionsError{Path: path, Detail: "not a regular file", Fix: "replace it with a regular file"}
	}
	return checkOwnerAndMode(path, fi, "600")
}

// checkOwnerAndMode reports an InsecurePermissionsError when fi is not owned
// by the effective user or its mode grants any group or other bits. wantMode
// is the octal mode suggested in the fix.
func checkOwnerAndMode(path string, fi fs.FileInfo, wantMode string) error {
	euid := os.Geteuid()
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != euid {
		return &InsecurePermissionsError{
			Path:   path,
			Detail: fmt.Sprintf("owner uid %d", st.Uid),
			Fix:    fmt.Sprintf(`run "chown %d %s" or run as its owner`, euid, shellQuote(path)),
		}
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return &InsecurePermissionsError{
			Path:   path,
			Detail: fmt.Sprintf("mode %04o", perm),
			Fix:    fmt.Sprintf(`run "chmod %s %s"`, wantMode, shellQuote(path)),
		}
	}
	return nil
}

// GrantsOthersAccess reports whether the file at path, after following
// symbolic links, grants any access to its group or to other users
// (mode & 0o077 != 0).
func GrantsOthersAccess(path string) (bool, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	return fi.Mode().Perm()&0o077 != 0, nil
}

// RunningAsRoot reports whether the process runs with the root user's
// privileges.
func RunningAsRoot() bool {
	return os.Geteuid() == 0
}

// shellQuote returns s unchanged when it consists only of characters that
// need no quoting in a POSIX shell, and wrapped in single quotes otherwise.
func shellQuote(s string) string {
	safe := s != ""
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-+:@%,", r)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
