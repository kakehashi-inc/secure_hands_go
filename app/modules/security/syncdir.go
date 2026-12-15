package security

import (
	"os"
	"runtime"
)

// SyncDir flushes the directory entry changes of dir to disk. Windows cannot
// sync a directory handle, so there it does nothing.
func SyncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
