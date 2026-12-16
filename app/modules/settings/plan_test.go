package settings

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
)

// nowForTest is the fixed time of the tests.
func nowForTest() time.Time {
	return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
}

// selfSigned writes a self-signed certificate valid until notAfter and its
// key to dir and returns their paths.
func selfSigned(t *testing.T, dir string, notAfter time.Time) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "files.example.org"},
		DNSNames:     []string{"files.example.org"},
		NotBefore:    notAfter.AddDate(-2, 0, 0),
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.ReplaceAll(notAfter.UTC().String()[:10], "-", "")
	certPath = filepath.Join(dir, "cert-"+name+".pem")
	keyPath = filepath.Join(dir, "key-"+name+".pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

// fakeSealer seals a secret as a text form whose bytes are 32 zero bytes
// followed by the key.
type fakeSealer struct{}

func (fakeSealer) SealSetting(key string, plaintext []byte) (string, error) {
	return fakeSealed(key), nil
}

// fakeSealed returns the text form that fakeSealer makes for key.
func fakeSealed(key string) string {
	return "enc:v1:" + base64.RawURLEncoding.EncodeToString(append(make([]byte, 32), key...))
}

// setUp returns a snapshot with a public URL and the given extra rows.
func setUp(rows ...models.Setting) *Snapshot {
	return FromRows(3, append([]models.Setting{{Key: ServerPublicURL, Value: "https://files.example.org"}}, rows...))
}

// prepareErr returns the FieldErrors of Prepare as "key:rule" strings.
func prepareErr(t *testing.T, base *Snapshot, changes ...Change) []string {
	t.Helper()
	_, err := Prepare(base, changes, fakeSealer{})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("Prepare(%v) = %v, want a ValidationError", changes, err)
	}
	var out []string
	for _, fe := range ve.Errors {
		out = append(out, fe.Key+":"+fe.Rule)
	}
	return out
}

func TestPrepareWrites(t *testing.T) {
	base := setUp(models.Setting{Key: UploadParallel, Value: "2"}, models.Setting{Key: SiteName, Value: "Files"})
	p, err := Prepare(base, []Change{
		{Key: UploadParallel, Value: "3"},              // equal to the default: the row is removed
		{Key: SiteName, Value: " Files "},              // unchanged after normalization
		{Key: UploadChunkBytes, Value: "16MiB"},        // new row
		{Key: HotlinkEnabled, Reset: true},             // no row, nothing to reset
		{Key: SMTPPassword, Value: "secret"},           // sealed
		{Key: SMTPReplyTo, Value: "Reply@Example.org"}, // redacted in the diff
	}, fakeSealer{})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Changed() {
		t.Fatal("the plan has no change")
	}
	var keys []string
	for _, d := range p.Diffs() {
		keys = append(keys, d.Key)
		switch d.Key {
		case UploadParallel:
			if d.Before != "2" || d.After != "3" || p.writes[d.Key] != nil {
				t.Errorf("parallel diff %+v row %v", d, p.writes[d.Key])
			}
		case UploadChunkBytes:
			if d.After != "16777216" || *p.writes[d.Key] != "16777216" {
				t.Errorf("chunk diff %+v", d)
			}
		case SMTPPassword, SMTPReplyTo:
			if !d.Redacted || d.Before != "" || d.After != "" {
				t.Errorf("%s diff is not redacted: %+v", d.Key, d)
			}
		}
	}
	if !slices.Equal(keys, []string{UploadChunkBytes, UploadParallel, SMTPPassword, SMTPReplyTo}) {
		t.Errorf("changed keys %v", keys)
	}
	if row := p.writes[SMTPPassword]; row == nil || !strings.HasPrefix(*row, "enc:v1:") || strings.Contains(*row, "secret") {
		t.Errorf("the secret is not sealed: %v", row)
	}

	// No change at all.
	p, err = Prepare(base, []Change{{Key: UploadParallel, Value: "2"}}, nil)
	if err != nil || p.Changed() {
		t.Errorf("unchanged value: changed %v, %v", p != nil && p.Changed(), err)
	}
	// A secret needs a sealer.
	if _, err := Prepare(base, []Change{{Key: SMTPPassword, Value: "x"}}, nil); err == nil {
		t.Error("a secret was accepted without a sealer")
	}
}

func TestPrepareRejects(t *testing.T) {
	base := setUp()
	got := prepareErr(t, base,
		Change{Key: "server.api_port", Value: "1"},
		Change{Key: CompatLegacyPasswordSalt, Value: "x"},
		Change{Key: UploadParallel, Value: "9"},
		Change{Key: SiteName, Value: "a"},
		Change{Key: SiteName, Value: "b"},
	)
	want := []string{"server.api_port:not_allowed", "compat.legacy_password_salt:not_allowed",
		"upload.parallel:out_of_range", "site.name:not_allowed"}
	if !slices.Equal(got, want) {
		t.Errorf("errors %v, want %v", got, want)
	}

	for _, c := range []struct {
		name    string
		base    *Snapshot
		changes []Change
		want    []string
	}{
		{"no public URL", Defaults(), []Change{{Key: SiteName, Value: "x"}}, []string{"server.public_url:required"}},
		{"public URL reset", base, []Change{{Key: ServerPublicURL, Reset: true}}, []string{"server.public_url:required"}},
		{"ip retention", base, []Change{{Key: LogsIPRetentionDays, Value: "400"}}, []string{"logs.ip_retention_days:out_of_range"}},
		{"session hours", base, []Change{{Key: SecuritySessionIdleHours, Value: "720"}, {Key: SecuritySessionAbsoluteHours, Value: "700"}},
			[]string{"security.session_absolute_hours:out_of_range"}},
		{"api key days", base, []Change{{Key: SecurityAPIKeyMaxDays, Value: "30"}}, []string{"security.api_key_max_days:out_of_range"}},
		{"max expiry", base, []Change{{Key: UploadMaxExpiryDays, Value: "30"}}, []string{"upload.allow_no_expiry:not_allowed"}},
		{"max downloads", base, []Change{{Key: UploadMaxDownloads, Value: "5"}}, []string{"upload.allow_unlimited_downloads:not_allowed"}},
		{"request expiry", base, []Change{{Key: RequestsDefaultExpiryDays, Value: "0"}}, []string{"requests.default_expiry_days:not_allowed"}},
		{"request size", base, []Change{{Key: UploadMaxFileBytes, Value: "1GiB"}}, []string{"requests.max_file_bytes:out_of_range"}},
		{"tls pair", base, []Change{{Key: ServerTLSKeyFile, Value: absPath("/k.pem")}}, []string{"server.tls_cert_file:required"}},
		{"smtp from", base, []Change{{Key: SMTPHost, Value: "mail.example.org"}}, []string{"smtp.from_address:required"}},
		{"smtp auth", base, []Change{{Key: SMTPHost, Value: "mail.example.org"}, {Key: SMTPFromAddress, Value: "a@example.org"},
			{Key: SMTPAuth, Value: "true"}}, []string{"smtp.username:required", "smtp.password:required"}},
		{"smtp plain auth", base, []Change{{Key: SMTPHost, Value: "mail.example.org"}, {Key: SMTPFromAddress, Value: "a@example.org"},
			{Key: SMTPAuth, Value: "true"}, {Key: SMTPUsername, Value: "u"}, {Key: SMTPPassword, Value: "p"},
			{Key: SMTPSecurity, Value: "none"}}, []string{"smtp.auth:not_allowed"}},
		{"smtp plain auth to another loopback address", base, []Change{{Key: SMTPHost, Value: "127.0.0.2"}, {Key: SMTPFromAddress, Value: "a@example.org"},
			{Key: SMTPAuth, Value: "true"}, {Key: SMTPUsername, Value: "u"}, {Key: SMTPPassword, Value: "p"},
			{Key: SMTPSecurity, Value: "none"}}, []string{"smtp.auth:not_allowed"}},
	} {
		if got := prepareErr(t, c.base, c.changes...); !slices.Equal(got, c.want) {
			t.Errorf("%s: errors %v, want %v", c.name, got, c.want)
		}
	}

	// The rules that pass when the related settings change together.
	for name, changes := range map[string][]Change{
		"max expiry":      {{Key: UploadMaxExpiryDays, Value: "30"}, {Key: UploadAllowNoExpiry, Value: "false"}},
		"no expiry":       {{Key: RequestsDefaultExpiryDays, Value: "0"}, {Key: RequestsAllowNoExpiry, Value: "true"}},
		"smtp local":      {{Key: SMTPHost, Value: "localhost"}, {Key: SMTPFromAddress, Value: "a@example.org"}, {Key: SMTPAuth, Value: "true"}, {Key: SMTPUsername, Value: "u"}, {Key: SMTPPassword, Value: "p"}, {Key: SMTPSecurity, Value: "none"}},
		"smtp ipv6 local": {{Key: SMTPHost, Value: "::1"}, {Key: SMTPFromAddress, Value: "a@example.org"}, {Key: SMTPAuth, Value: "true"}, {Key: SMTPUsername, Value: "u"}, {Key: SMTPPassword, Value: "p"}, {Key: SMTPSecurity, Value: "none"}},
		"smtp off":        {{Key: SMTPAuth, Value: "true"}, {Key: SMTPSecurity, Value: "none"}},
		"request max":     {{Key: UploadMaxFileBytes, Value: "1GiB"}, {Key: RequestsMaxFileBytes, Value: "1GiB"}},
	} {
		if _, err := Prepare(base, changes, fakeSealer{}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPrepareE2ERequiresHTTPS(t *testing.T) {
	httpBase := FromRows(1, []models.Setting{{Key: ServerPublicURL, Value: "http://files.example.org"}})
	if _, err := Prepare(httpBase, []Change{{Key: EncryptionE2EPolicy, Value: PolicyRequired}}, nil); !errors.Is(err, ErrE2ERequiresHTTPS) {
		t.Errorf("e2e required over http = %v", err)
	}
	// Changing to disabled, keeping the current value and using a secure URL
	// are accepted.
	for _, changes := range [][]Change{
		{{Key: EncryptionE2EPolicy, Value: PolicyDisabled}},
		{{Key: EncryptionE2EPolicy, Value: PolicyOptionalOff}},
		{{Key: EncryptionE2EPolicy, Value: PolicyRequired}, {Key: ServerPublicURL, Value: "https://files.example.org"}},
		{{Key: EncryptionE2EPolicy, Value: PolicyRequired}, {Key: ServerPublicURL, Value: "http://localhost:8080"}},
	} {
		if _, err := Prepare(httpBase, changes, nil); err != nil {
			t.Errorf("Prepare(%v) = %v", changes, err)
		}
	}
	// The same change to an http public URL in the same request is refused.
	if _, err := Prepare(setUp(), []Change{{Key: EncryptionE2EPolicy, Value: PolicyOptionalOn},
		{Key: ServerPublicURL, Value: "http://files.example.org"}}, nil); !errors.Is(err, ErrE2ERequiresHTTPS) {
		t.Errorf("e2e with an http URL in the same change = %v", err)
	}
}

func TestPrepareTLSFiles(t *testing.T) {
	old := now
	now = nowForTest
	defer func() { now = old }()
	dir := t.TempDir()
	cert, key := selfSigned(t, dir, nowForTest().AddDate(0, 6, 0))
	if _, err := Prepare(setUp(), []Change{{Key: ServerTLSCertFile, Value: cert}, {Key: ServerTLSKeyFile, Value: key}}, nil); err != nil {
		t.Errorf("valid pair: %v", err)
	}
	expiredCert, expiredKey := selfSigned(t, dir, nowForTest().AddDate(0, 0, -1))
	if got := prepareErr(t, setUp(), Change{Key: ServerTLSCertFile, Value: expiredCert},
		Change{Key: ServerTLSKeyFile, Value: expiredKey}); !slices.Equal(got, []string{"server.tls_cert_file:invalid_format"}) {
		t.Errorf("expired: %v", got)
	}
	if got := prepareErr(t, setUp(), Change{Key: ServerTLSCertFile, Value: cert},
		Change{Key: ServerTLSKeyFile, Value: expiredKey}); !slices.Equal(got, []string{"server.tls_cert_file:invalid_format"}) {
		t.Errorf("mismatched pair: %v", got)
	}
	if got := prepareErr(t, setUp(), Change{Key: SMTPCAFile, Value: filepath.Join(dir, "missing.pem")}); !slices.Equal(got, []string{"smtp.ca_file:invalid_format"}) {
		t.Errorf("missing CA file: %v", got)
	}
}
