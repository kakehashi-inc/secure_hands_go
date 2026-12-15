//go:build unix

package control

import "os"

// restrictSocket sets the mode of the socket file at path to 0600.
func restrictSocket(path string) error {
	return os.Chmod(path, 0o600)
}

// unixSocketUnsupported reports false: every supported Unix has AF_UNIX.
func unixSocketUnsupported(error) bool {
	return false
}
