package security

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// trustedProxies returns the networks of the prefixes.
func trustedProxies(prefixes ...string) TrustedProxies {
	out := make(TrustedProxies, len(prefixes))
	for i, p := range prefixes {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

func TestClientIP(t *testing.T) {
	loopback := trustedProxies("127.0.0.1/32", "::1/128", "10.0.0.0/8")
	many := func(n int, ip string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = ip
		}
		return []string{strings.Join(out, ", ")}
	}
	for _, tc := range []struct {
		name      string
		trusted   TrustedProxies
		remote    string
		forwarded []string
		want      string
		invalid   bool
	}{
		{"direct", nil, "203.0.113.5:4321", nil, "203.0.113.5", false},
		{"direct IPv6", nil, "[2001:db8::7]:4321", nil, "2001:db8::7", false},
		{"direct IPv6 with zone", nil, "[fe80::1%eth0]:4321", nil, "fe80::1", false},
		{"direct mapped IPv4", nil, "[::ffff:203.0.113.5]:4321", nil, "203.0.113.5", false},
		{"untrusted IPv6 connection ignores the header", loopback, "[2001:db8::7]:4321", []string{"198.51.100.1"}, "2001:db8::7", false},
		{"untrusted connection ignores the header", loopback, "203.0.113.5:4321", []string{"198.51.100.1"}, "203.0.113.5", false},
		{"no proxies ignore the header", nil, "127.0.0.1:1", []string{"198.51.100.1"}, "127.0.0.1", false},
		{"proxy without header", loopback, "127.0.0.1:1", nil, "127.0.0.1", false},
		{"proxy", loopback, "127.0.0.1:1", []string{"198.51.100.1"}, "198.51.100.1", false},
		{"forged first element", loopback, "127.0.0.1:1", []string{"1.2.3.4, 198.51.100.1"}, "198.51.100.1", false},
		{"chain of trusted proxies", loopback, "127.0.0.1:1", []string{"198.51.100.1, 10.0.0.2, 10.0.0.3"}, "198.51.100.1", false},
		{"several lines in order", loopback, "127.0.0.1:1", []string{"1.2.3.4", "198.51.100.1, 10.0.0.2"}, "198.51.100.1", false},
		{"spaces", loopback, "127.0.0.1:1", []string{"  198.51.100.1  ,10.0.0.2 "}, "198.51.100.1", false},
		{"IPv6 connection", loopback, "[::1]:443", []string{"2001:db8::1"}, "2001:db8::1", false},
		{"mapped connection", loopback, "[::ffff:127.0.0.1]:443", []string{"198.51.100.1"}, "198.51.100.1", false},
		{"mapped element", loopback, "127.0.0.1:1", []string{"::ffff:198.51.100.1"}, "198.51.100.1", false},
		{"mapped trusted element", loopback, "127.0.0.1:1", []string{"198.51.100.1, ::ffff:10.0.0.9"}, "198.51.100.1", false},
		{"zone dropped", loopback, "127.0.0.1:1", []string{"fe80::1%eth0"}, "fe80::1", false},
		{"all trusted gives the leftmost", loopback, "127.0.0.1:1", []string{"10.0.0.1, 10.0.0.2"}, "10.0.0.1", false},
		{"element with port", loopback, "127.0.0.1:1", []string{"198.51.100.1:80"}, "127.0.0.1", true},
		{"bracketed element", loopback, "127.0.0.1:1", []string{"[2001:db8::1]"}, "127.0.0.1", true},
		{"unknown", loopback, "127.0.0.1:1", []string{"unknown"}, "127.0.0.1", true},
		{"empty element", loopback, "127.0.0.1:1", []string{"198.51.100.1, , 10.0.0.2"}, "127.0.0.1", true},
		{"empty line", loopback, "127.0.0.1:1", []string{""}, "127.0.0.1", true},
		{"invalid left of the client", loopback, "127.0.0.1:1", []string{"garbage, 198.51.100.1"}, "198.51.100.1", false},
		{"32 trusted elements", loopback, "127.0.0.1:1", many(32, "10.0.0.1"), "10.0.0.1", false},
		{"33 trusted elements", loopback, "127.0.0.1:1", many(33, "10.0.0.1"), "127.0.0.1", false},
		{"client at element 32", loopback, "127.0.0.1:1", []string{"198.51.100.1, " + many(31, "10.0.0.1")[0]}, "198.51.100.1", false},
		{"client at element 33", loopback, "127.0.0.1:1", []string{"198.51.100.1, " + many(32, "10.0.0.1")[0]}, "127.0.0.1", false},
		{"bare address", nil, "192.0.2.1", nil, "192.0.2.1", false},
	} {
		got, invalid := tc.trusted.ClientIP(tc.remote, tc.forwarded)
		if got.String() != tc.want || invalid != tc.invalid {
			t.Errorf("%s: %s %v, want %s %v", tc.name, got, invalid, tc.want, tc.invalid)
		}
	}
	if got, _ := loopback.ClientIP("pipe", nil); got.IsValid() {
		t.Errorf("unparsable remote address: %s", got)
	}
}

func TestClientIPResolver(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	c := NewClientIPResolver(trustedProxies("127.0.0.1/32"))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Add("X-Forwarded-For", "198.51.100.1")
	req.Header.Set("X-Real-IP", "1.1.1.1")
	req.Header.Set("Forwarded", "for=1.1.1.1")
	if got := c.ClientIP(req); got.String() != "198.51.100.1" {
		t.Errorf("ClientIP: %s", got)
	}
	req.Header.Set("X-Forwarded-For", "bad")
	for range 3 {
		if got := c.ClientIP(req); got.String() != "127.0.0.1" {
			t.Errorf("invalid header: %s", got)
		}
	}
	now = now.Add(time.Minute)
	c.ClientIP(req)
	if n := strings.Count(buf.String(), InvalidForwardedWarning); n != 2 {
		t.Errorf("%d warnings: %q", n, buf.String())
	}
}
