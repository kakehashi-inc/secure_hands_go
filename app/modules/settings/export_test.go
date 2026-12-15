package settings

import "time"

// SetNow makes f the clock of the package until restore runs.
func SetNow(f func() time.Time) (restore func()) {
	old := now
	now = f
	return func() { now = old }
}
