package services

import (
	"net/netip"
	"regexp"
	"strings"
	"testing"
	"time"
)

// fail2banFailRegex is the failregex of the fail2ban filter that
// Documents/運用手順.md gives for auth.log.
const fail2banFailRegex = `^.* WARN auth failure ip=<HOST> kind=`

// fail2banRegexp returns fail2banFailRegex as a Go regular expression, with
// <HOST> capturing an IPv4 or IPv6 address as fail2ban does.
func fail2banRegexp(t *testing.T) *regexp.Regexp {
	t.Helper()
	return regexp.MustCompile(strings.Replace(fail2banFailRegex, "<HOST>", `(?P<host>[0-9A-Fa-f:.]+)`, 1))
}

func TestAuthLogFail2banFilter(t *testing.T) {
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	l, authLog := newTestLimits(t, clock)
	log := l.log
	v4, v6 := netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("2001:db8::7")
	log.Failure(v4, AuthKindLogin)
	log.Failure(v6, AuthKindAPIKey)
	log.Success(v4, AuthKindLogin, 3)
	log.RateLimited(v4, AuthKindLogin)
	log.TwoFactorChanged(3, TwoFactorReset)

	re := fail2banRegexp(t)
	var hosts []string
	lines := strings.Split(strings.TrimSuffix(readFile(t, authLog), "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("auth.log has %d lines:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	for _, line := range lines {
		if m := re.FindStringSubmatch(line); m != nil {
			hosts = append(hosts, m[re.SubexpIndex("host")])
		}
	}
	if want := []string{"192.0.2.7", "2001:db8::7"}; strings.Join(hosts, " ") != strings.Join(want, " ") {
		t.Errorf("matched hosts %v, want %v in:\n%s", hosts, want, strings.Join(lines, "\n"))
	}

	doc := readFile(t, "../../../Documents/運用手順.md")
	if !strings.Contains(doc, "failregex = "+fail2banFailRegex+"\n") {
		t.Errorf("Documents/運用手順.md lacks the failregex %q", fail2banFailRegex)
	}
}
