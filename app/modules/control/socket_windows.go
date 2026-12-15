//go:build windows

package control

import (
	"errors"

	"golang.org/x/sys/windows"
)

// restrictSocket does nothing on Windows: the socket inherits the ACL of the
// data directory, which grants access only to its owner, SYSTEM and
// Administrators.
func restrictSocket(string) error {
	return nil
}

// unixSocketUnsupported reports whether err means that this Windows version
// has no AF_UNIX support.
func unixSocketUnsupported(err error) bool {
	return errors.Is(err, windows.WSAEAFNOSUPPORT)
}
