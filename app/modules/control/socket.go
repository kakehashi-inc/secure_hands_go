package control

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"

	"secure_hands/app/modules"
)

// SocketPath returns the path of the control socket in dataDir.
func SocketPath(dataDir string) string {
	return filepath.Join(dataDir, modules.ControlSocketName)
}

// CheckSocketPath returns an ExitError with ExitConfig when path is longer
// than modules.ControlSocketMaxPathBytes bytes of UTF-8. It creates nothing.
func CheckSocketPath(path string) error {
	if n := len(path); n > modules.ControlSocketMaxPathBytes {
		return modules.NewExitErrorf(modules.ExitConfig,
			"control socket path is too long (%d bytes, max %d): use a shorter --data-dir",
			n, modules.ControlSocketMaxPathBytes)
	}
	return nil
}

// RemoveStale removes a control socket left behind by a process that ended
// without closing it. Only a socket is removed; any other kind of file at
// path (regular file, directory, symbolic link) is an ExitError with
// ExitConfig and is left in place. Call it only while holding the data
// directory lock.
func RemoveStale(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot inspect %s: %v", path, err)
	}
	if fi.Mode()&fs.ModeSocket == 0 {
		return modules.NewExitErrorf(modules.ExitConfig,
			"%s exists and is not a socket: move it out of the data directory", path)
	}
	if err := os.Remove(path); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot remove the stale control socket %s: %v", path, err)
	}
	return nil
}

// Listen creates the control socket at path and returns its listener. On
// Unix the socket is restricted to mode 0600; on Windows it inherits the ACL
// of the data directory. Closing the listener removes the socket file.
func Listen(path string) (net.Listener, error) {
	ln, err := net.Listen("unix", path)
	if err != nil {
		if unixSocketUnsupported(err) {
			return nil, modules.NewExitError(modules.ExitConfig,
				"control socket requires Windows 10 version 1903 or later, or Windows Server version 1903 or later")
		}
		return nil, modules.NewExitErrorf(modules.ExitConfig, "cannot create the control socket %s: %v", path, err)
	}
	if err := restrictSocket(path); err != nil {
		_ = ln.Close()
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot restrict the control socket %s: %v", path, err)
	}
	return ln, nil
}
