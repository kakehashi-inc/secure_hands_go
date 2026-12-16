//go:build unix

package modules

import "golang.org/x/sys/unix"

// FreeDiskBytes returns the number of bytes that the current user can still
// write to the file system holding path (statfs Bavail times Bsize).
func FreeDiskBytes(path string) (uint64, error) {
	free, _, err := DiskSpace(path)
	return free, err
}

// DiskSpace returns the number of bytes that the current user can still
// write to the file system holding path (statfs Bavail times Bsize) and its
// size (Blocks times Bsize).
func DiskSpace(path string) (free, total uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), uint64(st.Blocks) * uint64(st.Bsize), nil
}
