//go:build windows

package i18n

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// icuTimeZoneCapacity is the size in UTF-16 code units of the buffer that
// receives the time zone name from ICU.
const icuTimeZoneCapacity = 128

// procGetDefaultTimeZone is ucal_getDefaultTimeZone of the ICU library that
// Windows ships in System32.
var procGetDefaultTimeZone = windows.NewLazySystemDLL("icu.dll").NewProc("ucal_getDefaultTimeZone")

// osTimeZoneNames returns the IANA name of the default time zone of ICU, or
// nil when the library or the function is unavailable or fails.
func osTimeZoneNames() []string {
	if err := procGetDefaultTimeZone.Find(); err != nil {
		return nil
	}
	buf := make([]uint16, icuTimeZoneCapacity)
	// UErrorCode: 0 is success, positive values are failures.
	var status int32
	r, _, _ := procGetDefaultTimeZone.Call(
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&status)))
	n := int32(r)
	if status > 0 || n <= 0 || int(n) > len(buf) {
		return nil
	}
	return []string{windows.UTF16ToString(buf[:n])}
}
