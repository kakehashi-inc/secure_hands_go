package mail

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeAddress(t *testing.T) {
	for in, want := range map[string]string{
		"Alice@Example.COM":    "alice@example.com",
		"  bob@example.org \t": "bob@example.org",
		"\uff41\uff4c\uff49\uff43\uff45\uff20\uff45\uff58\uff41\uff4d\uff50\uff4c\uff45\uff0e\uff43\uff4f\uff4d": "alice@example.com",
		"first.last+tag@sub.example.jp":          "first.last+tag@sub.example.jp",
		"o'neil!#$%&*=?^_`{|}~@a-b.c-d.x":        "o'neil!#$%&*=?^_`{|}~@a-b.c-d.x",
		"user@xn--r8jz45g.xn--zckzah":            "user@xn--r8jz45g.xn--zckzah",
		strings.Repeat("a", 64) + "@example.com": strings.Repeat("a", 64) + "@example.com",
	} {
		if got, err := NormalizeAddress(in); err != nil || got != want {
			t.Errorf("NormalizeAddress(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	long := strings.Repeat("a", 64) + "@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." +
		strings.Repeat("d", 63) + ".ef"
	for _, in := range []string{
		"", "plain", "a@b", "@example.com", "a@", "a@@example.com", "a@b@example.com",
		"a b@example.com", "a@exa mple.com", "\"q\"@example.com", "(c)a@example.com",
		".a@example.com", "a.@example.com", "a..b@example.com",
		strings.Repeat("a", 65) + "@example.com",
		"a@-example.com", "a@example-.com", "a@example..com", "a@example.com.",
		"a@[127.0.0.1]", "a@example.123", "a@example.invalid", "a@EXAMPLE.INVALID",
		"a@例え.jp", "ü@example.com", "a@exa_mple.com", "a@" + strings.Repeat("b", 64) + ".com",
		"a\x00@example.com", long, strings.Repeat(" ", 1025) + "a@example.com",
	} {
		if got, err := NormalizeAddress(in); !errors.Is(err, ErrInvalidAddress) {
			t.Errorf("NormalizeAddress(%q) = %q, %v, want ErrInvalidAddress", in, got, err)
		}
	}
}

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{
		"localhost":         "localhost",
		" Mail.Example.COM": "mail.example.com",
		"127.0.0.1":         "127.0.0.1",
		"::1":               "::1",
		"[::1]":             "::1",
		"2001:DB8::1":       "2001:db8::1",
		"xn--r8jz45g.jp":    "xn--r8jz45g.jp",
	} {
		if got, err := NormalizeHost(in); err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-a.com", "a-.com", "a..com", "a.com.", "a_b.com", "fe80::1%eth0",
		"例え.jp", "host:25", strings.Repeat("a", 64) + ".com", strings.Repeat("a.", 127) + "ab"} {
		if got, err := NormalizeHost(in); !errors.Is(err, ErrInvalidHost) {
			t.Errorf("NormalizeHost(%q) = %q, %v, want ErrInvalidHost", in, got, err)
		}
	}
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true,
		"127.0.0.2": false, "localhost.localdomain": false, "mail.example.com": false} {
		if IsLoopbackHost(host) != want {
			t.Errorf("IsLoopbackHost(%q) != %v", host, want)
		}
	}
}
