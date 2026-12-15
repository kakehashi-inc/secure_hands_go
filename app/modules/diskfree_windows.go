//go:build windows

package modules

import "golang.org/x/sys/windows"

// FreeDiskBytes returns the number of bytes that the current user can still
// write to the volume holding path (GetDiskFreeSpaceExW).
func FreeDiskBytes(path string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return 0, err
	}
	return avail, nil
}
