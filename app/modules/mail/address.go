// Package mail holds the rules for email addresses and mail host names.
package mail

import (
	"errors"
	"net/netip"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const (
	// maxRawAddressBytes caps an address before normalization.
	maxRawAddressBytes = 1024
	// maxAddressLength caps a normalized address.
	maxAddressLength = 254
	// maxLocalLength caps the local part of an address.
	maxLocalLength = 64
	// maxDomainLength caps a domain or host name.
	maxDomainLength = 253
	// maxLabelLength caps one label of a domain or host name.
	maxLabelLength = 63
)

var (
	// ErrInvalidAddress reports a value that is not a valid email address.
	ErrInvalidAddress = errors.New("not a valid email address")
	// ErrInvalidHost reports a value that is neither a host name nor an IP
	// address.
	ErrInvalidHost = errors.New("not a valid host name or IP address")
)

// NormalizeAddress returns the normalized form of the email address s, which
// is also the login ID. The rules, in order:
//
//   - s is at most 1,024 bytes.
//   - NFKC normalization (full-width letters, digits and the at sign become
//     ASCII), then surrounding spaces are removed.
//   - Only printable ASCII without spaces remains, with exactly one "@".
//   - The local part is a dot-atom of 1 to 64 characters (RFC 5322 atext
//     and dots, no dot at either end and no two dots in a row).
//   - The domain has two or more labels of letters, digits and hyphens, 1 to
//     63 characters each and without a hyphen at either end, is at most 253
//     characters, has no trailing dot, no address literal, a top-level label
//     that is not all digits, and a top-level label other than "invalid".
//     Internationalized domains are accepted only in their xn-- form.
//   - The result is lower-cased and at most 254 characters.
//
// No provider-specific rewriting (such as removing "+" suffixes) is done.
func NormalizeAddress(s string) (string, error) {
	if len(s) > maxRawAddressBytes {
		return "", ErrInvalidAddress
	}
	s = strings.TrimSpace(norm.NFKC.String(s))
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return "", ErrInvalidAddress
		}
	}
	local, domain, ok := strings.Cut(s, "@")
	if !ok || strings.Contains(domain, "@") || !validLocal(local) || !validMailDomain(domain) {
		return "", ErrInvalidAddress
	}
	s = strings.ToLower(s)
	if len(s) > maxAddressLength {
		return "", ErrInvalidAddress
	}
	return s, nil
}

// validLocal reports whether local is a dot-atom of 1 to 64 characters.
func validLocal(local string) bool {
	if local == "" || len(local) > maxLocalLength {
		return false
	}
	for _, atom := range strings.Split(local, ".") {
		if atom == "" {
			return false
		}
		for i := 0; i < len(atom); i++ {
			if !isAtext(atom[i]) {
				return false
			}
		}
	}
	return true
}

// isAtext reports whether c is an RFC 5322 atext character.
func isAtext(c byte) bool {
	return isAlnum(c) || strings.IndexByte("!#$%&'*+-/=?^_`{|}~", c) >= 0
}

// validMailDomain reports whether domain is acceptable in an email address.
func validMailDomain(domain string) bool {
	labels, ok := splitHostName(domain)
	if !ok || len(labels) < 2 {
		return false
	}
	top := strings.ToLower(labels[len(labels)-1])
	return !allDigits(top) && top != "invalid"
}

// NormalizeHost returns the normalized form of a mail host name or IP
// address: surrounding spaces are removed; an IPv4 or IPv6 address (the
// IPv6 form optionally in brackets, without a zone) becomes its canonical
// text; any other value must be a host name of one or more labels of
// letters, digits and hyphens (1 to 63 characters each, no hyphen at either
// end, at most 253 characters in all) and is lower-cased.
func NormalizeHost(s string) (string, error) {
	s = strings.TrimSpace(s)
	literal := s
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		literal = s[1 : len(s)-1]
	}
	if addr, err := netip.ParseAddr(literal); err == nil {
		if addr.Zone() != "" {
			return "", ErrInvalidHost
		}
		return addr.String(), nil
	}
	if _, ok := splitHostName(s); !ok {
		return "", ErrInvalidHost
	}
	return strings.ToLower(s), nil
}

// IsLoopbackHost reports whether the normalized host is literally
// "localhost", "127.0.0.1" or "::1", the hosts to which an SMTP password may
// be sent without TLS.
func IsLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// splitHostName splits name into its labels and reports whether every label
// is 1 to 63 letters, digits and hyphens without a hyphen at either end and
// the name is at most 253 characters.
func splitHostName(name string) ([]string, bool) {
	if name == "" || len(name) > maxDomainLength {
		return nil, false
	}
	labels := strings.Split(name, ".")
	for _, l := range labels {
		if l == "" || len(l) > maxLabelLength || l[0] == '-' || l[len(l)-1] == '-' {
			return nil, false
		}
		for i := 0; i < len(l); i++ {
			if !isAlnum(l[i]) && l[i] != '-' {
				return nil, false
			}
		}
	}
	return labels, true
}

// isAlnum reports whether c is an ASCII letter or digit.
func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// allDigits reports whether s consists of ASCII digits only.
func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
