package services

import (
	"net/netip"
	"strings"
	"unicode"

	"secure_hands/app/modules/settings"
)

// Prefix lengths of the truncated recording of IP addresses.
const (
	truncatedIPv4Bits = 24
	truncatedIPv6Bits = 48
)

// RecordedIP returns the form of ip that the database keeps under the
// recording mode of logs.ip_mode: the address (full), its /24 or /48 network
// as "address/length" (truncated), or nil (none, or no valid address). An
// IPv4-mapped IPv6 address counts as IPv4.
func RecordedIP(ip netip.Addr, mode string) *string {
	ip = ip.Unmap().WithZone("")
	if !ip.IsValid() || mode == settings.IPModeNone {
		return nil
	}
	s := ip.String()
	if mode == settings.IPModeTruncated {
		bits := truncatedIPv6Bits
		if ip.Is4() {
			bits = truncatedIPv4Bits
		}
		p, err := ip.Prefix(bits)
		if err != nil {
			return nil
		}
		s = p.String()
	}
	return &s
}

// RecordedUserAgent returns the form of a User-Agent that the database
// keeps: nil when the recording mode is none or nothing is left, otherwise
// the value with invalid UTF-8 and control characters removed, cut to
// maxRunes characters.
func RecordedUserAgent(ua, mode string, maxRunes int) *string {
	if mode == settings.IPModeNone {
		return nil
	}
	ua = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, strings.ToValidUTF8(ua, ""))
	if r := []rune(ua); len(r) > maxRunes {
		ua = string(r[:maxRunes])
	}
	if ua == "" {
		return nil
	}
	return &ua
}
