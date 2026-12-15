package security

import (
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	// maxForwardedElements is how many elements of X-Forwarded-For, from
	// the right, are looked at.
	maxForwardedElements = 32
	// invalidForwardedWarnInterval is the shortest interval between two
	// warnings about an invalid X-Forwarded-For.
	invalidForwardedWarnInterval = time.Minute
	// InvalidForwardedWarning is the warning about an invalid
	// X-Forwarded-For sent by a trusted proxy.
	InvalidForwardedWarning = "invalid X-Forwarded-For from trusted proxy"
)

// TrustedProxies is the list of networks whose X-Forwarded-For is believed
// (the setting server.trusted_proxies, whose stored form the settings
// parse).
type TrustedProxies []netip.Prefix

// contains reports whether a is in one of the networks.
func (t TrustedProxies) contains(a netip.Addr) bool {
	for _, p := range t {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// normalizeAddr turns an IPv4-mapped IPv6 address into IPv4 and drops the
// zone.
func normalizeAddr(a netip.Addr) netip.Addr {
	return a.Unmap().WithZone("")
}

// ClientIP returns the IP of the client of a connection from remoteAddr
// ("host:port" or a bare address) that sent the X-Forwarded-For header
// lines forwarded (in the order received). invalid reports that a trusted
// proxy sent an element that is not an IP address before the client IP was
// found, in which case the connection's address is used.
//
// The header is read only when the connection comes from a trusted proxy:
// its elements are read from the right, trusted ones are skipped and the
// first untrusted one is the client. When every element is trusted the
// leftmost one is the client; when the 32 rightmost elements do not decide,
// or there is no header, the connection's address is the client.
func (t TrustedProxies) ClientIP(remoteAddr string, forwarded []string) (ip netip.Addr, invalid bool) {
	remote := parseRemoteAddr(remoteAddr)
	if !remote.IsValid() || !t.contains(remote) || len(forwarded) == 0 {
		return remote, false
	}
	elements := strings.Split(strings.Join(forwarded, ","), ",")
	var leftmost netip.Addr
	for i, seen := len(elements)-1, 0; i >= 0; i, seen = i-1, seen+1 {
		if seen == maxForwardedElements {
			return remote, false
		}
		a, err := netip.ParseAddr(strings.TrimSpace(elements[i]))
		if err != nil {
			return remote, true
		}
		a = normalizeAddr(a)
		if !t.contains(a) {
			return a, false
		}
		leftmost = a
	}
	return leftmost, false
}

// parseRemoteAddr reads the IP of http.Request.RemoteAddr; the zero Addr
// when it has none.
func parseRemoteAddr(s string) netip.Addr {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return normalizeAddr(ap.Addr())
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return normalizeAddr(a)
	}
	return netip.Addr{}
}

// ClientIPResolver finds the client IP of requests with a fixed list of
// trusted proxies and logs, at most once a minute, a trusted proxy that sent
// an invalid X-Forwarded-For.
type ClientIPResolver struct {
	trusted TrustedProxies
	now     func() time.Time

	mu       sync.Mutex
	warnedAt time.Time
}

// NewClientIPResolver returns a resolver that trusts the proxies of trusted.
func NewClientIPResolver(trusted TrustedProxies) *ClientIPResolver {
	return &ClientIPResolver{trusted: trusted, now: time.Now}
}

// ClientIP returns the client IP of r (see TrustedProxies.ClientIP). The
// other forwarding headers (X-Real-IP, Forwarded and the like) are never
// read.
func (c *ClientIPResolver) ClientIP(r *http.Request) netip.Addr {
	ip, invalid := c.trusted.ClientIP(r.RemoteAddr, r.Header.Values("X-Forwarded-For"))
	if invalid {
		c.warnInvalid()
	}
	return ip
}

// warnInvalid logs InvalidForwardedWarning unless it was logged less than
// invalidForwardedWarnInterval ago.
func (c *ClientIPResolver) warnInvalid() {
	now := c.now()
	c.mu.Lock()
	if !c.warnedAt.IsZero() && now.Sub(c.warnedAt) < invalidForwardedWarnInterval {
		c.mu.Unlock()
		return
	}
	c.warnedAt = now
	c.mu.Unlock()
	slog.Warn(InvalidForwardedWarning)
}
