package settings

import (
	"bytes"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"secure_hands/app/models"
)

// fakeOpener opens the text forms of fakeSealer.
type fakeOpener struct{}

func (fakeOpener) OpenSetting(key, text string) ([]byte, error) {
	if text == fakeSealed(key) {
		return []byte("plain"), nil
	}
	return nil, errors.New("wrong key")
}

func TestDefaultsSnapshot(t *testing.T) {
	s := Defaults()
	if s.Revision() != 0 || len(s.Problems()) != 0 {
		t.Errorf("revision %d problems %v", s.Revision(), s.Problems())
	}
	// Every key answers through the accessor of its kind.
	for _, d := range All() {
		switch d.Kind {
		case KindBool:
			_ = s.Bool(d.Key)
		case KindInt, KindBytes:
			_ = s.Int(d.Key)
		case KindCIDRList:
			_ = s.Prefixes(d.Key)
		case KindSecret:
			if s.SecretSet(d.Key) || s.String(d.Key) != "" {
				t.Errorf("%s is set by default", d.Key)
			}
		default:
			if got := s.String(d.Key); got != d.Default {
				t.Errorf("%s = %q, want the default %q", d.Key, got, d.Default)
			}
		}
	}
	if s.String(ServerPublicURL) != "" || s.Int(ServerPort) != DefaultPort || s.String(ServerListenAddress) != DefaultListenAddress {
		t.Error("server defaults")
	}
	if s.Int(UploadMaxFileBytes) != 10<<30 || !s.Bool(UploadAllowNoExpiry) || s.Bool(CompatEnabled) {
		t.Error("upload and compat defaults")
	}
	if !slices.Equal(s.Prefixes(ServerTrustedProxies), []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}) {
		t.Errorf("trusted proxies %v", s.Prefixes(ServerTrustedProxies))
	}
	if !slices.Equal(s.DefaultPermissions(), []string{models.PermissionRequestsCreate, models.PermissionAPIKeysCreate}) {
		t.Errorf("default permissions %v", s.DefaultPermissions())
	}
	if len(s.FooterLinks()) != 0 {
		t.Errorf("footer links %v", s.FooterLinks())
	}
}

func TestSnapshotSealedTextWithLineBreak(t *testing.T) {
	sealed := fakeSealed(CompatLegacyPasswordSalt)
	for _, v := range []string{sealed + "\n", sealed[:12] + "\r\n" + sealed[12:]} {
		s := FromRows(1, []models.Setting{{Key: CompatLegacyPasswordSalt, Value: v}})
		if s.SecretSet(CompatLegacyPasswordSalt) || len(s.Problems()) != 1 {
			t.Errorf("%q: set %v, problems %v", v, s.SecretSet(CompatLegacyPasswordSalt), s.Problems())
		}
	}
	if s := FromRows(1, []models.Setting{{Key: CompatLegacyPasswordSalt, Value: sealed}}); !s.SecretSet(CompatLegacyPasswordSalt) {
		t.Error("a valid encrypted value is not set")
	}
}

func TestSnapshotRows(t *testing.T) {
	sealed := fakeSealed(SMTPPassword)
	s := FromRows(9, []models.Setting{
		{Key: "server.api_port", Value: "1"},
		{Key: ServerPort, Value: "70000"},
		{Key: UploadParallel, Value: "x"},
		{Key: UploadChunkBytes, Value: "16777216"},
		{Key: SMTPFromAddress, Value: "not an address"},
		{Key: SMTPPassword, Value: sealed},
		{Key: CompatLegacyPasswordSalt, Value: "plain text"},
		{Key: ServerTrustedProxies, Value: ""},
		{Key: SiteFooterLinks, Value: `[{"label":"Terms","url":"https://example.org/t"}]`},
	})
	if s.Revision() != 9 {
		t.Errorf("revision %d", s.Revision())
	}
	if s.Int(ServerPort) != DefaultPort || s.Int(UploadParallel) != 3 || s.Int(UploadChunkBytes) != 16<<20 {
		t.Errorf("port %d parallel %d chunk %d", s.Int(ServerPort), s.Int(UploadParallel), s.Int(UploadChunkBytes))
	}
	if !s.SecretSet(SMTPPassword) || s.String(SMTPPassword) != "" || s.SecretSet(CompatLegacyPasswordSalt) {
		t.Error("secret state")
	}
	if got, err := s.OpenSecret(SMTPPassword, fakeOpener{}); err != nil || string(got) != "plain" {
		t.Errorf("OpenSecret = %q, %v", got, err)
	}
	if got, err := s.OpenSecret(CompatLegacyPasswordSalt, fakeOpener{}); err != nil || got != nil {
		t.Errorf("OpenSecret of an unset secret = %q, %v", got, err)
	}
	if len(s.Prefixes(ServerTrustedProxies)) != 0 || !s.IsStored(ServerTrustedProxies) {
		t.Error("an empty trusted proxy list is a stored value")
	}
	if links := s.FooterLinks(); len(links) != 1 || links[0].Label != "Terms" {
		t.Errorf("footer links %v", links)
	}

	var msgs []string
	for _, p := range s.Problems() {
		msgs = append(msgs, p.Message())
	}
	want := []string{
		"unknown saved setting server.api_port is ignored",
		`invalid saved setting server.port="70000": must be from 1 to 65535; using the default`,
		`invalid saved setting upload.parallel="x": must be a decimal integer; using the default`,
		"invalid saved setting smtp.from_address: must be an email address; using the default",
		"invalid saved setting compat.legacy_password_salt: is not an encrypted value; using the default",
	}
	if !slices.Equal(msgs, want) {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(msgs, "\n"), strings.Join(want, "\n"))
	}
	if err := s.ServerProblem(); err == nil || err.Error() != `invalid saved setting server.port="70000": must be from 1 to 65535` {
		t.Errorf("ServerProblem = %v", err)
	}

	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	s.LogProblems(true)
	if strings.Contains(buf.String(), "server.port") || !strings.Contains(buf.String(), "upload.parallel") {
		t.Errorf("LogProblems(true) wrote %s", buf.String())
	}
}

func TestAccessorKindMismatchPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Bool of an int setting did not panic")
		}
	}()
	Defaults().Bool(UploadParallel)
}
