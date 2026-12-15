package i18n

import (
	"errors"
	"strings"
	"sync"
)

// ErrUnknownTimeZone reports a name that is neither a candidate in Zones nor
// one of its Aliases.
var ErrUnknownTimeZone = errors.New("not a time zone name from the candidate list")

// zoneIndex maps the lower-case form of every candidate and alias to its
// candidate.
var zoneIndex = sync.OnceValue(func() map[string]string {
	index := make(map[string]string, len(Zones)+len(Aliases))
	for alias, zone := range Aliases {
		index[strings.ToLower(alias)] = zone
	}
	for _, zone := range Zones {
		index[strings.ToLower(zone)] = zone
	}
	return index
})

// NormalizeTimeZone returns the candidate in Zones for name: surrounding
// spaces are removed, the comparison ignores case, and an alias returns its
// candidate (every UTC and GMT spelling returns "UTC"). Any other name,
// including "Local", the empty string, Etc/GMT+N and Etc/GMT-N with N from 1
// to 14, and POSIX forms such as "JST-9", is ErrUnknownTimeZone.
func NormalizeTimeZone(name string) (string, error) {
	zone, ok := zoneIndex()[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return "", ErrUnknownTimeZone
	}
	return zone, nil
}
