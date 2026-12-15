package i18n

// DetectOSTimeZone returns the time zone candidate of Zones that the OS
// names. The names of osTimeZoneNames are tried in order and the first that
// NormalizeTimeZone accepts is returned; names outside the candidates (for
// example "Etc/Unknown") are skipped. ok is false when none is accepted.
func DetectOSTimeZone() (zone string, ok bool) {
	return firstTimeZone(osTimeZoneNames())
}

// firstTimeZone returns the candidate of the first name that
// NormalizeTimeZone accepts.
func firstTimeZone(names []string) (zone string, ok bool) {
	for _, name := range names {
		if name == "" {
			continue
		}
		if z, err := NormalizeTimeZone(name); err == nil {
			return z, true
		}
	}
	return "", false
}
