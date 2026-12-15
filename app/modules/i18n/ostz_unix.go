//go:build unix

package i18n

import (
	"os"
	"strings"
)

// Files that name the time zone of the OS.
const (
	localtimePath = "/etc/localtime"
	timezonePath  = "/etc/timezone"
)

// osTimeZoneNames returns the time zone names that the OS gives, in the
// order they are tried (see unixTimeZoneNames).
func osTimeZoneNames() []string {
	return unixTimeZoneNames(os.LookupEnv, os.Readlink, os.ReadFile)
}

// unixTimeZoneNames returns, in this order, the name in the environment
// variable TZ (see tzEnvName), the name in the target of the symbolic link
// /etc/localtime (see zoneinfoName) and the first line of /etc/timezone.
// A source that is missing or unreadable gives no name.
func unixTimeZoneNames(lookupEnv func(string) (string, bool), readlink func(string) (string, error),
	readFile func(string) ([]byte, error)) []string {
	var names []string
	if tz, ok := lookupEnv("TZ"); ok {
		names = append(names, tzEnvName(tz))
	}
	if target, err := readlink(localtimePath); err == nil {
		names = append(names, zoneinfoName(target))
	}
	if data, err := readFile(timezonePath); err == nil {
		line, _, _ := strings.Cut(string(data), "\n")
		names = append(names, strings.TrimSpace(line))
	}
	return names
}

// tzEnvName returns the time zone name of a TZ value: "UTC" for the empty
// value, and otherwise the value without a leading ":", where a value that
// starts with "/" is a file path converted with zoneinfoName.
func tzEnvName(tz string) string {
	if tz == "" {
		return "UTC"
	}
	tz = strings.TrimPrefix(tz, ":")
	if strings.HasPrefix(tz, "/") {
		return zoneinfoName(tz)
	}
	return tz
}

// zoneinfoName returns the part of a time zone file path after its last
// "zoneinfo/", without a leading "posix/" or "right/". It returns "" when the
// path has no "zoneinfo/".
func zoneinfoName(path string) string {
	_, name, ok := cutLast(path, "zoneinfo/")
	if !ok {
		return ""
	}
	for _, dir := range []string{"posix/", "right/"} {
		if rest, ok := strings.CutPrefix(name, dir); ok {
			return rest
		}
	}
	return name
}

// cutLast slices s around the last instance of sep.
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}
