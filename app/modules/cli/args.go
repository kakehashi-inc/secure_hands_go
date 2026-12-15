package cli

import (
	"math"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules/settings"
)

// parseSize reads a size argument: a number of bytes, or a number with KiB,
// MiB, GiB or TiB (powers of 1,024), such as 10MiB or 2GiB.
func parseSize(flag, s string) (int64, error) {
	n, err := settings.ParseBytes(s)
	if err != nil || n > math.MaxInt64 {
		return 0, argumentErrorf("invalid %s %q: give a number of bytes, or a number with KiB, MiB, GiB or TiB", flag, s)
	}
	return int64(n), nil
}

// parseDuration reads a duration argument: an integer of 1 or more followed
// by d (24 hours), h or m. units lists the suffixes the argument accepts.
func parseDuration(flag, s, units string) (time.Duration, error) {
	bad := argumentErrorf("invalid %s %q: give an integer followed by %s", flag, s, unitNames(units))
	if len(s) < 2 || !strings.ContainsRune(units, rune(s[len(s)-1])) {
		return 0, bad
	}
	n, err := strconv.ParseInt(s[:len(s)-1], 10, 64)
	if err != nil || n < 1 || strings.Trim(s[:len(s)-1], "0123456789") != "" {
		return 0, bad
	}
	unit := map[byte]time.Duration{'d': 24 * time.Hour, 'h': time.Hour, 'm': time.Minute}[s[len(s)-1]]
	if n > int64(math.MaxInt64/unit) {
		return 0, bad
	}
	return time.Duration(n) * unit, nil
}

// unitNames names the duration suffixes of units for a message.
func unitNames(units string) string {
	names := map[rune]string{'d': "d (days)", 'h': "h (hours)", 'm': "m (minutes)"}
	var parts []string
	for _, u := range units {
		parts = append(parts, names[u])
	}
	return strings.Join(parts, ", ")
}

// parseExpiry reads a date-time argument of an expiration: RFC 3339 with
// an offset, YYYY-MM-DDTHH:MM in loc, or YYYY-MM-DD, the end of that day
// (23:59:59) in loc.
func parseExpiry(flag, s string, loc *time.Location) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04", s, loc); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		return time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 0, loc), nil
	}
	return time.Time{}, argumentErrorf("invalid %s %q: give RFC 3339 (2026-12-31T23:59:00+09:00), YYYY-MM-DD or YYYY-MM-DDTHH:MM", flag, s)
}

// splitList reads repeated and comma-separated values into one list
// without empty items.
func splitList(values []string) []string {
	var out []string
	for _, v := range values {
		for _, item := range strings.Split(v, ",") {
			if item = strings.TrimSpace(item); item != "" {
				out = append(out, item)
			}
		}
	}
	return out
}
