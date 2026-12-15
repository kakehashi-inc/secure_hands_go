package settings

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// absPath returns an absolute path for the OS of the test.
func absPath(p string) string {
	if runtime.GOOS == "windows" {
		return `C:` + filepath.FromSlash(p)
	}
	return p
}

func TestNormalizeValid(t *testing.T) {
	for _, c := range []struct{ key, in, want string }{
		{UploadAllowNoExpiry, "false", "false"},
		{UploadParallel, "4", "4"},
		{UploadParallel, "004", "4"},
		{UploadChunkBytes, "16MiB", "16777216"},
		{UploadChunkBytes, "6 MiB", "6291456"},
		{UploadMaxFileBytes, "1 GiB", "1073741824"},
		{UploadMaxFileBytes, "625GiB", "671088640000"},
		{UploadUserQuotaBytes, "1048576", "1048576"},
		{UploadMinFreeBytes, "1TiB", "1099511627776"},
		{SMTPPort, "0", "0"},
		{SiteDefaultLanguage, "pt-BR", "pt-BR"},
		{SiteDefaultTimezone, " asia/calcutta ", "Asia/Kolkata"},
		{SiteDefaultTimezone, "Etc/GMT", "UTC"},
		{SiteName, "  Café files ", "Café files"},
		{SiteName, strings.Repeat("あ", 64), strings.Repeat("あ", 64)},
		{SiteLoginNotice, "line 1\r\nline 2\rline 3\n", "line 1\nline 2\nline 3"},
		{SiteLoginNotice, "", ""},
		{SitePrivacyPolicyURL, " HTTPS://Example.COM/Privacy?x=1#a ", "https://example.com/Privacy?x=1#a"},
		{SitePrivacyPolicyURL, "https://example.com:8443/p", "https://example.com:8443/p"},
		{SitePrivacyPolicyURL, "", ""},
		{SiteFooterLinks, ` [ {"label":" Terms ","url":"https://Example.com/t"} ] `, `[{"label":"Terms","url":"https://example.com/t"}]`},
		{SiteFooterLinks, `[]`, `[]`},
		{UsersDefaultPermissions, `["others.manage","logs.view","shared.manage","logs.view"]`,
			`["shared.view","shared.manage","others.view","others.manage","logs.view"]`},
		{UsersDefaultPermissions, `[]`, `[]`},
		{ServerListenAddress, "[::]", "::"},
		{ServerListenAddress, "0.0.0.0", "0.0.0.0"},
		{ServerTrustedProxies, "", ""},
		{ServerTrustedProxies, " 10.0.0.1 , 192.168.1.77/24,::1, ::ffff:10.1.2.3/120,10.0.0.1/32",
			"10.0.0.1/32,192.168.1.0/24,::1/128,10.1.2.0/24"},
		{ServerTLSCertFile, absPath("/etc/tls/../tls/cert.pem"), absPath("/etc/tls/cert.pem")},
		{ServerTLSCertFile, "", ""},
		{SMTPHost, " Mail.Example.COM ", "mail.example.com"},
		{SMTPHost, "", ""},
		{SMTPFromAddress, "Sender@Example.COM", "sender@example.com"},
		{SMTPUsername, " user@example.com ", "user@example.com"},
		{SMTPFromName, "  Files  ", "Files"},
		{SMTPPassword, "päss word", "päss word"},
		{SecurityTOTPPolicy, "admins", "admins"},
	} {
		got, err := normalize(mustLookup(c.key), c.in, true)
		if err != nil || got != c.want {
			t.Errorf("normalize(%s, %q) = %q, %v, want %q", c.key, c.in, got, err, c.want)
		}
	}
}

func TestNormalizeInvalid(t *testing.T) {
	for _, c := range []struct{ key, in, rule string }{
		{UploadAllowNoExpiry, "TRUE", RuleInvalidFormat},
		{UploadAllowNoExpiry, "1", RuleInvalidFormat},
		{UploadParallel, "5", RuleOutOfRange},
		{UploadParallel, "0", RuleOutOfRange},
		{UploadParallel, "-1", RuleInvalidFormat},
		{UploadParallel, "2.5", RuleInvalidFormat},
		{UploadParallel, "3MiB", RuleInvalidFormat},
		{UploadChunkBytes, "4MiB", RuleOutOfRange},
		{UploadChunkBytes, "5242881", RuleOutOfRange},
		{UploadChunkBytes, "8 mib", RuleInvalidFormat},
		{UploadMaxFileBytes, "626GiB", RuleOutOfRange},
		{UploadMaxFileBytes, "99999999999999999999", RuleInvalidFormat},
		{UploadMaxFileBytes, "18014398509481984TiB", RuleInvalidFormat},
		{SiteDefaultLanguage, "pt-br", RuleInvalidFormat},
		{SiteDefaultLanguage, "zh", RuleInvalidFormat},
		{SiteDefaultTimezone, "Etc/GMT+9", RuleInvalidFormat},
		{SiteDefaultTimezone, "Local", RuleInvalidFormat},
		{SiteName, "", RuleRequired},
		{SiteName, "   ", RuleRequired},
		{SiteName, strings.Repeat("a", 65), RuleTooLong},
		{SiteName, "a\tb", RuleInvalidFormat},
		{SiteName, "a\u202eb", RuleInvalidFormat},
		{SiteLoginNotice, strings.Repeat("a", 1001), RuleTooLong},
		{SiteLoginNotice, "a\tb", RuleInvalidFormat},
		{SitePrivacyPolicyURL, "http://example.com/p", RuleInvalidFormat},
		{SitePrivacyPolicyURL, "https://user@example.com/p", RuleInvalidFormat},
		{SitePrivacyPolicyURL, "https:///p", RuleInvalidFormat},
		{SitePrivacyPolicyURL, "javascript:alert(1)", RuleInvalidFormat},
		{SitePrivacyPolicyURL, "https://example.com/" + strings.Repeat("a", 2048), RuleTooLong},
		{SiteFooterLinks, `{}`, RuleInvalidFormat},
		{SiteFooterLinks, `null`, RuleInvalidFormat},
		{SiteFooterLinks, `[{"label":"a","url":"https://a.example","x":1}]`, RuleInvalidFormat},
		{SiteFooterLinks, `[{"label":"","url":"https://a.example"}]`, RuleOutOfRange},
		{SiteFooterLinks, `[{"label":"a","url":"http://a.example"}]`, RuleInvalidFormat},
		{SiteFooterLinks, `[] []`, RuleInvalidFormat},
		{SiteFooterLinks, `[` + strings.Repeat(`{"label":"a","url":"https://a.example"},`, 5) +
			`{"label":"a","url":"https://a.example"}]`, RuleOutOfRange},
		{UsersDefaultPermissions, `["admin"]`, RuleInvalidFormat},
		{UsersDefaultPermissions, `"logs.view"`, RuleInvalidFormat},
		{ServerListenAddress, "example.com", RuleInvalidFormat},
		{ServerListenAddress, "fe80::1%eth0", RuleInvalidFormat},
		{ServerPort, "70000", RuleOutOfRange},
		{ServerTrustedProxies, "0.0.0.0/0", RuleOutOfRange},
		{ServerTrustedProxies, "::/0", RuleOutOfRange},
		{ServerTrustedProxies, "10.0.0.1,,10.0.0.2", RuleInvalidFormat},
		{ServerTrustedProxies, "10.0.0.1:80", RuleInvalidFormat},
		{ServerTrustedProxies, "[::1]", RuleInvalidFormat},
		{ServerTrustedProxies, "unknown", RuleInvalidFormat},
		{ServerTLSCertFile, "relative/cert.pem", RuleInvalidFormat},
		{SMTPHost, "mail_host", RuleInvalidFormat},
		{SMTPFromAddress, "not-an-address", RuleInvalidFormat},
		{SMTPUsername, "a\nb", RuleInvalidFormat},
		{SMTPUsername, strings.Repeat("a", 255), RuleTooLong},
		{SMTPFromName, strings.Repeat("a", 101), RuleTooLong},
		{SMTPPassword, "", RuleTooShort},
		{SMTPPassword, strings.Repeat("a", 1025), RuleTooLong},
		{SMTPPassword, "a\x00b", RuleInvalidFormat},
		{SMTPTimeoutSeconds, "21", RuleOutOfRange},
		{SecurityTOTPPolicy, "Admins", RuleInvalidFormat},
	} {
		_, err := normalize(mustLookup(c.key), c.in, true)
		var ve *valueError
		if !errors.As(err, &ve) || ve.rule != c.rule {
			t.Errorf("normalize(%s, %.40q) = %v, want rule %s", c.key, c.in, err, c.rule)
		}
	}
	// A stored bytes value never carries a suffix.
	if _, err := normalize(mustLookup(UploadChunkBytes), "8MiB", false); err == nil {
		t.Error("a stored value with a suffix was accepted")
	}
	// More than 64 trusted proxies are rejected.
	var many []string
	for i := range 65 {
		many = append(many, "10.0."+strconv.Itoa(i)+".1")
	}
	if _, err := normalize(mustLookup(ServerTrustedProxies), strings.Join(many, ","), true); err == nil {
		t.Error("65 trusted proxies were accepted")
	}
}

func TestNormalizePublicURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://files.example.org":                             "https://files.example.org",
		"HTTPS://Files.Example.ORG:443/":                        "https://files.example.org",
		"http://example.org:80/share/":                          "http://example.org/share",
		"http://example.org:8080/a/b.c_d~e-f":                   "http://example.org:8080/a/b.c_d~e-f",
		"https://192.0.2.1:8443":                                "https://192.0.2.1:8443",
		"https://[2001:DB8::1]/x":                               "https://[2001:db8::1]/x",
		"http://localhost:8080":                                 "http://localhost:8080",
		" https://xn--r8jz45g.jp/Files ":                        "https://xn--r8jz45g.jp/Files",
		"https://example.org/" + "a":                            "https://example.org/a",
		"https://example.org/" + strings.Repeat("s", 64) + "/b": "https://example.org/" + strings.Repeat("s", 64) + "/b",
	} {
		if got, err := normalizePublicURL(in); err != nil || got != want {
			t.Errorf("normalizePublicURL(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "example.org", "ftp://example.org", "https://", "https://user:pw@example.org",
		"https://example.org/?q=1", "https://example.org/#f", "https://example.org/a%20b",
		"https://example.org/a//b", "https://example.org/./a", "https://example.org/a/..",
		"https://example.org/a b", "https://example.org:0", "https://example.org:65536", "https://example.org:",
		"https://exa_mple.org", "https://[fe80::1%25eth0]", "https://::1", "https://example.org/é",
		"https://example.org/a+b", "https://example.org/" + strings.Repeat("a", 240),
		"https://example.org/" + strings.Repeat("s", 65) + "/b",
	} {
		if got, err := normalizePublicURL(in); err == nil {
			t.Errorf("normalizePublicURL(%q) = %q, want an error", in, got)
		}
	}
}

func TestIsSecurePublicURL(t *testing.T) {
	for u, want := range map[string]bool{
		"https://example.org":      true,
		"http://localhost:8080":    true,
		"http://files.localhost":   true,
		"http://127.0.0.1":         true,
		"http://127.10.0.1:8080/a": true,
		"http://[::1]:8080":        true,
		"http://example.org":       false,
		"http://192.168.0.10":      false,
		"http://localhost.example": false,
		"":                         false,
	} {
		if got := IsSecurePublicURL(u); got != want {
			t.Errorf("IsSecurePublicURL(%q) = %v, want %v", u, got, want)
		}
	}
}

func TestParseHelpers(t *testing.T) {
	if n, err := ParseBytes("3 KiB"); err != nil || n != 3072 {
		t.Errorf("ParseBytes = %d, %v", n, err)
	}
	for in, want := range map[string]string{"127.0.0.1": "127.0.0.1", " [::1] ": "::1", "::": "::"} {
		if got, err := ParseListenAddress(in); err != nil || got != want {
			t.Errorf("ParseListenAddress(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "localhost", "1.2.3", "[::1", "127.0.0.1:80"} {
		if _, err := ParseListenAddress(in); err == nil {
			t.Errorf("ParseListenAddress(%q) accepted", in)
		}
	}
	for in, want := range map[string]int{"1": 1, " 8080 ": 8080, "65535": 65535} {
		if got, err := ParsePort(in); err != nil || got != want {
			t.Errorf("ParsePort(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"0", "65536", "-1", "http", ""} {
		if _, err := ParsePort(in); err == nil {
			t.Errorf("ParsePort(%q) accepted", in)
		}
	}
}

func TestCheckCAFile(t *testing.T) {
	dir := t.TempDir()
	certPEM, _ := selfSigned(t, dir, nowForTest().AddDate(1, 0, 0))
	if err := checkCAFile(certPEM); err != nil {
		t.Errorf("checkCAFile(certificate) = %v", err)
	}
	other := filepath.Join(dir, "other.txt")
	if err := os.WriteFile(other, []byte("no certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{other, filepath.Join(dir, "missing.pem")} {
		if err := checkCAFile(p); err == nil {
			t.Errorf("checkCAFile(%s) accepted", p)
		}
	}
}
