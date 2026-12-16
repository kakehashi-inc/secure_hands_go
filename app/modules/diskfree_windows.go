//go:build windows

package modules

import "golang.org/x/sys/windows"

// FreeDiskBytes returns the number of bytes that the current user can still
// write to the volume holding path (GetDiskFreeSpaceExW).
func FreeDiskBytes(path string) (uint64, error) {
	free, _, err := DiskSpace(path)
	return free, err
}

// DiskSpace returns the number of bytes that the current user can still
// write to the volume holding path and its size (GetDiskFreeSpaceExW).
func DiskSpace(path string) (free, total uint64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var avail, size, all uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &size, &all); err != nil {
		return 0, 0, err
	}
	return avail, size, nil
}
