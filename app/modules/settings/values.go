package settings

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
)

const (
	// maxTrustedProxies caps the entries of server.trusted_proxies.
	maxTrustedProxies = 64
	// maxSecretBytes caps a secret value.
	maxSecretBytes = 1024
	// maxPublicURLLength caps the normalized server.public_url.
	maxPublicURLLength = 255
	// maxPublicURLSegmentLength caps one path segment of server.public_url.
	maxPublicURLSegmentLength = 64
	// maxHTTPSURLLength caps a normalized https URL of the branding settings.
	maxHTTPSURLLength = 2048
	// maxFooterLinks caps the entries of site.footer_links.
	maxFooterLinks = 5
	// maxFooterLabelLength caps the label of a footer link in characters.
	maxFooterLabelLength = 40
	// maxCAFileBytes caps the CA file that smtp.ca_file names.
	maxCAFileBytes = 1 << 20
)

// normalize returns the stored form of the value s of d, or a *valueError.
// input accepts the forms that only a change may use: a bytes value with a
// KiB, MiB, GiB or TiB suffix. Empty values are accepted where the default
// is empty (a string with MinLength 0, a url, host, email or path).
//
// Stored forms: bool is "true" or "false"; int and bytes are unsigned
// decimals without leading zeros; enum is one of Choices; cidr_list is
// comma-separated normalized prefixes; json is one compact line; url, host
// and email are normalized (host and email in lower case); a secret is the
// plaintext here and is encrypted by the caller.
func normalize(d Definition, s string, input bool) (string, error) {
	switch d.Kind {
	case KindBool:
		if s != "true" && s != "false" {
			return "", invalid("must be true or false")
		}
		return s, nil
	case KindInt, KindBytes:
		return normalizeNumber(d, s, input)
	case KindEnum:
		if !slices.Contains(d.Choices, s) {
			return "", invalid("must be one of: " + strings.Join(d.Choices, ", "))
		}
		return s, nil
	case KindIP:
		return ParseListenAddress(s)
	case KindHost:
		if strings.TrimSpace(s) == "" {
			return "", nil
		}
		h, err := mail.NormalizeHost(s)
		if err != nil {
			return "", invalid("must be a host name or an IP address")
		}
		return h, nil
	case KindEmail:
		if strings.TrimSpace(s) == "" {
			return "", nil
		}
		a, err := mail.NormalizeAddress(s)
		if err != nil {
			return "", invalid("must be an email address")
		}
		return a, nil
	case KindPath:
		return normalizePath(s)
	case KindCIDRList:
		return normalizeCIDRList(s, int(d.Max))
	case KindSecret:
		return checkSecret(d, s)
	case KindString, KindURL, KindJSON:
		if d.check == nil {
			return "", invalid("has no validation rule")
		}
		v, err := d.check(s)
		if err != nil {
			return "", err
		}
		if d.Kind == KindString {
			n := utf8.RuneCountInString(v)
			if n < d.MinLength {
				if n == 0 {
					return "", &valueError{rule: RuleRequired, message: "must not be empty"}
				}
				return "", lengthError(RuleTooShort, d.MinLength, fmt.Sprintf("must be at least %d characters", d.MinLength))
			}
			if d.MaxLength > 0 && n > d.MaxLength {
				return "", lengthError(RuleTooLong, d.MaxLength, fmt.Sprintf("must be at most %d characters", d.MaxLength))
			}
		}
		return v, nil
	}
	return "", invalid("has an unknown type")
}

// normalizeNumber checks an int or bytes value against the range and step
// of d.
func normalizeNumber(d Definition, s string, input bool) (string, error) {
	var n uint64
	var err error
	if input && d.Kind == KindBytes {
		n, err = ParseBytes(s)
	} else {
		n, err = strconv.ParseUint(s, 10, 64)
	}
	if err != nil {
		if d.Kind == KindBytes {
			return "", invalid("must be a number of bytes")
		}
		return "", invalid("must be a decimal integer")
	}
	if n < d.Min || n > d.Max {
		return "", outOfRange(fmt.Sprintf("must be from %d to %d", d.Min, d.Max))
	}
	if d.Step > 0 && n%d.Step != 0 {
		return "", outOfRange(fmt.Sprintf("must be a multiple of %d", d.Step))
	}
	return strconv.FormatUint(n, 10), nil
}

// byteSuffixes are the binary size suffixes that ParseBytes accepts.
var byteSuffixes = []struct {
	suffix string
	unit   uint64
}{{"KiB", KiB}, {"MiB", MiB}, {"GiB", GiB}, {"TiB", TiB}}

// ParseBytes parses an unsigned decimal number of bytes, optionally followed
// (with or without one space) by KiB, MiB, GiB or TiB (powers of 1,024).
func ParseBytes(s string) (uint64, error) {
	unit := uint64(1)
	for _, u := range byteSuffixes {
		if rest, ok := strings.CutSuffix(s, u.suffix); ok {
			s, unit = strings.TrimSuffix(rest, " "), u.unit
			break
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, err
	}
	if n > ^uint64(0)/unit {
		return 0, strconv.ErrRange
	}
	return n * unit, nil
}

// ParseListenAddress validates a listen address: one IPv4 or IPv6 literal,
// 0.0.0.0 and :: included, the IPv6 form optionally in brackets, without a
// zone. It returns the address in its canonical form without brackets.
func ParseListenAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return "", invalid("not an IPv4 or IPv6 address")
	}
	return addr.String(), nil
}

// ParsePort validates a TCP port number from 1 to 65535.
func ParsePort(s string) (int, error) {
	p, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || p < 1 || p > 65535 {
		return 0, outOfRange("not a port number from 1 to 65535")
	}
	return p, nil
}

// normalizePath accepts an empty value or an absolute path, which it
// cleans.
func normalizePath(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if strings.ContainsFunc(s, unicode.IsControl) || !filepath.IsAbs(s) {
		return "", invalid("must be an absolute path")
	}
	return filepath.Clean(s), nil
}

// normalizeCIDRList parses comma-separated IP addresses and CIDR prefixes.
// A single address becomes a /32 or /128 prefix, host bits are masked,
// IPv4-mapped IPv6 forms become IPv4, duplicates are dropped keeping the
// first, and prefixes of length 0 are rejected. The result is the
// prefixes joined by commas, or "" for an empty list.
func normalizeCIDRList(s string, maxEntries int) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	var out []string
	seen := map[netip.Prefix]bool{}
	for _, part := range strings.Split(s, ",") {
		p, err := parsePrefix(strings.TrimSpace(part))
		if err != nil {
			return "", err
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p.String())
		}
	}
	if len(out) > maxEntries {
		return "", outOfRange(fmt.Sprintf("must have at most %d entries", maxEntries))
	}
	return strings.Join(out, ","), nil
}

// parsePrefix parses one entry of a cidr_list.
func parsePrefix(s string) (netip.Prefix, error) {
	var p netip.Prefix
	if strings.Contains(s, "/") {
		var err error
		p, err = netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, invalid(fmt.Sprintf("%q is not an IP address or CIDR prefix", s))
		}
	} else {
		addr, err := netip.ParseAddr(s)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, invalid(fmt.Sprintf("%q is not an IP address or CIDR prefix", s))
		}
		p = netip.PrefixFrom(addr, addr.BitLen())
	}
	if p.Addr().Is4In6() {
		if p.Bits() < 96 {
			return netip.Prefix{}, invalid(fmt.Sprintf("%q mixes IPv4 and IPv6", s))
		}
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	p = p.Masked()
	if p.Bits() == 0 {
		return netip.Prefix{}, outOfRange(fmt.Sprintf("%q would trust every address", s))
	}
	return p, nil
}

// parsePrefixes parses a stored cidr_list.
func parsePrefixes(stored string) []netip.Prefix {
	if stored == "" {
		return nil
	}
	parts := strings.Split(stored, ",")
	out := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		if p, err := netip.ParsePrefix(part); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// checkSecret checks the plaintext of a secret: valid UTF-8 without control
// characters, MinLength to MaxLength bytes.
func checkSecret(d Definition, s string) (string, error) {
	if len(s) < d.MinLength {
		return "", lengthError(RuleTooShort, d.MinLength, fmt.Sprintf("must be at least %d bytes", d.MinLength))
	}
	if len(s) > d.MaxLength {
		return "", lengthError(RuleTooLong, d.MaxLength, fmt.Sprintf("must be at most %d bytes", d.MaxLength))
	}
	if !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return "", invalid("must not contain control characters")
	}
	return s, nil
}

// isDisallowedRune reports whether r may not appear in a text setting: a
// control character or a bidirectional embedding, override or isolate
// control.
func isDisallowedRune(r rune) bool {
	return unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

// lineText normalizes one line of text: NFC, surrounding spaces removed, no
// control characters.
func lineText(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", invalid("must be UTF-8 text")
	}
	s = strings.TrimSpace(norm.NFC.String(s))
	if strings.ContainsFunc(s, isDisallowedRune) {
		return "", invalid("must not contain control characters")
	}
	return s, nil
}

// multilineText normalizes plain text with line breaks: NFC, line breaks
// become LF, surrounding spaces removed, no other control characters.
func multilineText(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", invalid("must be UTF-8 text")
	}
	s = strings.ReplaceAll(norm.NFC.String(s), "\r\n", "\n")
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r", "\n"))
	if strings.ContainsFunc(s, func(r rune) bool { return r != '\n' && isDisallowedRune(r) }) {
		return "", invalid("must not contain control characters other than line breaks")
	}
	return s, nil
}

// credentialText checks a user name for a server: surrounding spaces
// removed, no control characters, otherwise kept as given.
func credentialText(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return "", invalid("must not contain control characters")
	}
	return s, nil
}

// normalizeTimeZone returns the time zone candidate of s.
func normalizeTimeZone(s string) (string, error) {
	z, err := i18n.NormalizeTimeZone(s)
	if err != nil {
		return "", invalid("must be a time zone name such as Asia/Tokyo or UTC")
	}
	return z, nil
}

// normalizePublicURL checks and normalizes the public URL.
//
//   - The scheme is http or https, compared without case.
//   - The host is required: a DNS name or an IP literal (IPv6 in brackets).
//     User information, a query and a fragment are not allowed. A port is
//     1 to 65535.
//   - Every path segment is 1 to 64 characters of letters, digits and
//     "._~-"; percent encoding and the segments "." and ".." are not
//     allowed.
//   - The scheme and host are lower-cased, the default port (80 for http,
//     443 for https) and a trailing "/" are removed, and a path of only "/"
//     is dropped. The result is at most 255 characters.
func normalizePublicURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", &valueError{rule: RuleRequired, message: "must not be empty"}
	}
	bad := invalid("must be an http or https URL with a host, an optional port and a path of letters, digits and ._~-")
	if strings.ContainsAny(s, "?#%\\") || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", bad
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil {
		return "", bad
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", bad
	}
	host, err := normalizeURLHost(u)
	if err != nil {
		return "", bad
	}
	if port := u.Port(); port != "" || strings.HasSuffix(u.Host, ":") {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return "", bad
		}
		if !(scheme == "http" && p == 80) && !(scheme == "https" && p == 443) {
			host += ":" + strconv.Itoa(p)
		}
	}
	path := strings.TrimSuffix(u.Path, "/")
	if path != "" {
		for _, seg := range strings.Split(path[1:], "/") {
			if seg == "" || len(seg) > maxPublicURLSegmentLength || seg == "." || seg == ".." || !validPathSegment(seg) {
				return "", bad
			}
		}
	}
	out := scheme + "://" + host + path
	if len(out) > maxPublicURLLength {
		return "", lengthError(RuleTooLong, maxPublicURLLength,
			fmt.Sprintf("must be at most %d characters", maxPublicURLLength))
	}
	return out, nil
}

// normalizeURLHost returns the lower-cased host of u without its port: a
// DNS name, an IPv4 address, or an IPv6 address in brackets.
func normalizeURLHost(u *url.URL) (string, error) {
	hostname := u.Hostname()
	if hostname == "" {
		return "", errors.New("no host")
	}
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(hostname)
		if err != nil || !addr.Is6() || addr.Zone() != "" || addr.Is4In6() {
			return "", errors.New("bad IPv6 literal")
		}
		return "[" + addr.String() + "]", nil
	}
	h, err := mail.NormalizeHost(hostname)
	if err != nil || strings.Contains(h, ":") {
		return "", errors.New("bad host")
	}
	return h, nil
}

// validPathSegment reports whether seg consists of letters, digits and
// "._~-".
func validPathSegment(seg string) bool {
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("._~-", c) >= 0) {
			return false
		}
	}
	return true
}

// NotHTTPSWarning is the WARN for a public URL that IsSecurePublicURL
// rejects. It is logged with the attribute url.
const NotHTTPSWarning = "public URL is not HTTPS: passwords and cookies are sent unencrypted, HSTS is off, and E2E encryption is unavailable"

// IsSecurePublicURL reports whether the public URL is a secure connection
// for browsers: https, or http with the host localhost, a name under
// .localhost, an address in 127.0.0.0/8 or [::1].
func IsSecurePublicURL(publicURL string) bool {
	u, err := url.Parse(publicURL)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.Host != ""
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return true
		}
		addr, err := netip.ParseAddr(host)
		return err == nil && (addr == netip.IPv6Loopback() || addr.Is4() && addr.As4()[0] == 127)
	}
	return false
}

// normalizeHTTPSURL accepts an empty value or an https URL with a host and
// without user information. The scheme and host are lower-cased and the
// result is at most 2,048 characters.
func normalizeHTTPSURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	bad := invalid("must be an https URL with a host")
	if strings.ContainsFunc(s, unicode.IsControl) {
		return "", bad
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil || !strings.EqualFold(u.Scheme, "https") {
		return "", bad
	}
	host, err := normalizeURLHost(u)
	if err != nil {
		return "", bad
	}
	if port := u.Port(); port != "" || strings.HasSuffix(u.Host, ":") {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return "", bad
		}
		host += ":" + strconv.Itoa(p)
	}
	u.Scheme, u.Host = "https", host
	out := u.String()
	if len(out) > maxHTTPSURLLength {
		return "", lengthError(RuleTooLong, maxHTTPSURLLength,
			fmt.Sprintf("must be at most %d characters", maxHTTPSURLLength))
	}
	return out, nil
}

// FooterLink is one entry of site.footer_links.
type FooterLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// normalizeFooterLinks checks a JSON array of 0 to 5 footer links, each with
// a label of 1 to 40 characters and an https URL, and returns it compact.
func normalizeFooterLinks(s string) (string, error) {
	var links []FooterLink
	if err := decodeStrict(s, &links); err != nil || links == nil {
		return "", invalid(`must be a JSON array of {"label": ..., "url": ...}`)
	}
	if len(links) > maxFooterLinks {
		return "", outOfRange(fmt.Sprintf("must have at most %d links", maxFooterLinks))
	}
	for i := range links {
		label, err := lineText(links[i].Label)
		if err != nil {
			return "", err
		}
		n := utf8.RuneCountInString(label)
		if n < 1 || n > maxFooterLabelLength {
			return "", outOfRange(fmt.Sprintf("link %d: the label must be 1 to %d characters", i+1, maxFooterLabelLength))
		}
		u, err := normalizeHTTPSURL(links[i].URL)
		if err != nil || u == "" {
			return "", invalid(fmt.Sprintf("link %d: the url must be an https URL with a host", i+1))
		}
		links[i] = FooterLink{Label: label, URL: u}
	}
	return encodeCompact(links)
}

// normalizePermissions checks a JSON array of permission names. A manage
// permission adds the view permission of the same area; the result has no
// duplicates and follows the order of models.AllPermissions.
func normalizePermissions(s string) (string, error) {
	var names []string
	if err := decodeStrict(s, &names); err != nil || names == nil {
		return "", invalid("must be a JSON array of permission names")
	}
	set := map[string]bool{}
	for _, n := range names {
		if !slices.Contains(models.AllPermissions, n) {
			return "", invalid(fmt.Sprintf("%q is not a permission; use: %s", n, strings.Join(models.AllPermissions, ", ")))
		}
		set[n] = true
	}
	if set[models.PermissionSharedManage] {
		set[models.PermissionSharedView] = true
	}
	if set[models.PermissionOthersManage] {
		set[models.PermissionOthersView] = true
	}
	out := []string{}
	for _, p := range models.AllPermissions {
		if set[p] {
			out = append(out, p)
		}
	}
	return encodeCompact(out)
}

// decodeStrict decodes one JSON value into v, rejecting unknown object
// members and trailing data.
func decodeStrict(s string, v any) error {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

// encodeCompact returns v as one line of JSON without HTML escaping.
func encodeCompact(v any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// checkCAFile reads the CA file named by a saved smtp.ca_file and requires at
// least one PEM certificate in it.
func checkCAFile(path string) error {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return invalid(fmt.Sprintf("cannot read %s: %v", path, err))
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCAFileBytes+1))
	if err != nil {
		return invalid(fmt.Sprintf("cannot read %s: %v", path, err))
	}
	if len(data) > maxCAFileBytes || !x509.NewCertPool().AppendCertsFromPEM(data) {
		return invalid(fmt.Sprintf("%s has no PEM certificate", path))
	}
	return nil
}
