package workers

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// writeTestCert writes a self-signed certificate for localhost and
// 127.0.0.1 with the common name cn and its key to certFile and keyFile,
// sets the modification time of both to mtime and returns the certificate.
func writeTestCert(t *testing.T, certFile, keyFile, cn string, mtime time.Time) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},

		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), mtime)
	writeTestFile(t, keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), mtime)
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// writeTestFile writes data to name and sets its modification time.
func writeTestFile(t *testing.T, name string, data []byte, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestCertificateReload(t *testing.T) {
	logs := captureLogs(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = time.Now })

	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	mtime := time.Now().Add(-time.Hour)
	writeTestCert(t, certFile, keyFile, "one", mtime)
	c, err := loadCertificate(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	served := func() string {
		t.Helper()
		pair, err := c.get(nil)
		if err != nil || pair == nil || pair.Leaf == nil {
			t.Fatalf("get: %v", err)
		}
		return pair.Leaf.Subject.CommonName
	}
	warnings := func() int { return strings.Count(logs.String(), "WARN failed to reload TLS certificate") }

	// New files are picked up only once certCheckInterval has passed.
	writeTestCert(t, certFile, keyFile, "two", mtime.Add(time.Minute))
	now = now.Add(certCheckInterval - time.Second)
	if cn := served(); cn != "one" {
		t.Errorf("within the interval: %s", cn)
	}
	now = now.Add(time.Second)
	if cn := served(); cn != "two" || !strings.Contains(logs.String(), "INFO reloaded the TLS certificate") {
		t.Errorf("after the interval: %s, logs %q", cn, logs.String())
	}

	// A broken pair keeps the previous certificate and is reported once.
	writeTestFile(t, keyFile, []byte("broken"), mtime.Add(2*time.Minute))
	for range 3 {
		now = now.Add(certCheckInterval)
		if cn := served(); cn != "two" {
			t.Errorf("broken pair: %s", cn)
		}
	}
	if n := warnings(); n != 1 {
		t.Errorf("broken pair: %d warnings", n)
	}
	if err := c.reload(); err == nil || warnings() != 1 {
		t.Errorf("forced reload of a broken pair: %v, %d warnings", err, warnings())
	}

	// A missing file is a new failure.
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	now = now.Add(certCheckInterval)
	served()
	now = now.Add(certCheckInterval)
	if cn := served(); cn != "two" || warnings() != 2 {
		t.Errorf("missing key: %s, %d warnings", cn, warnings())
	}

	// A directory in place of a file is not loaded.
	if err := os.Mkdir(keyFile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := c.reload(); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("directory: %v", err)
	}
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}

	// A valid pair loads on a forced reload even with unchanged times.
	writeTestCert(t, certFile, keyFile, "three", mtime)
	if err := c.reload(); err != nil {
		t.Fatal(err)
	}
	if cn := served(); cn != "three" {
		t.Errorf("forced reload: %s", cn)
	}
}

func TestStartCertificate(t *testing.T) {
	_, db := newTestDataDir(t)
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	writeTestCert(t, certFile, keyFile, "start", time.Now())
	missing := filepath.Join(dir, "missing.pem")

	ctx := context.Background()
	for _, tc := range []struct {
		name, cert, key string
		code            int
		loaded          bool
	}{
		{"none", "", "", 0, false},
		{"both", certFile, keyFile, 0, true},
		{"cert only", certFile, "", modules.ExitConfig, false},
		{"key only", "", keyFile, modules.ExitConfig, false},
		{"missing", certFile, missing, modules.ExitConfig, false},
		{"swapped", keyFile, certFile, modules.ExitConfig, false},
	} {
		for key, value := range map[string]string{settings.ServerTLSCertFile: tc.cert, settings.ServerTLSKeyFile: tc.key} {
			var err error
			if value == "" {
				err = models.DeleteSetting(ctx, db, key)
			} else {
				err = models.SetSetting(ctx, db, key, value)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		snap, err := settings.Load(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		c, err := startCertificate(snap)
		if code := modules.ExitCodeOf(err); err != nil && code != tc.code || err == nil && tc.code != 0 {
			t.Errorf("%s: %v (exit code %d), want exit code %d", tc.name, err, code, tc.code)
		}
		if (c != nil) != tc.loaded {
			t.Errorf("%s: certificate %v", tc.name, c)
		}
	}
}

func TestStartCertificateKeyPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not limit access on Windows")
	}
	logs := captureLogs(t)
	_, db := newTestDataDir(t)
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	writeTestCert(t, certFile, keyFile, "start", time.Now())
	ctx := context.Background()
	if err := models.SetSetting(ctx, db, settings.ServerTLSCertFile, certFile); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSetting(ctx, db, settings.ServerTLSKeyFile, keyFile); err != nil {
		t.Fatal(err)
	}
	snap, err := settings.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	warning := " WARN " + settings.TLSKeyOpenWarning + " path=" + keyFile + "\n"
	for _, tc := range []struct {
		mode os.FileMode
		warn bool
	}{{0o600, false}, {0o644, true}, {0o640, true}} {
		if err := os.Chmod(keyFile, tc.mode); err != nil {
			t.Fatal(err)
		}
		before := logs.String()
		c, err := startCertificate(snap)
		if err != nil || c == nil {
			t.Errorf("mode %04o: %v", tc.mode, err)
		}
		if got := strings.Contains(strings.TrimPrefix(logs.String(), before), warning); got != tc.warn {
			t.Errorf("mode %04o: warning %v, want %v (logs %q)", tc.mode, got, tc.warn, logs.String())
		}
	}
}

func TestTLSServer(t *testing.T) {
	c := newTestCore(t, "https://localhost")
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	root := writeTestCert(t, certFile, keyFile, "localhost", time.Now())
	cert, err := loadCertificate(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	c.cert = cert
	srv := c.newPublicServer(log.New(io.Discard, "", 0))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() {
		_ = srv.Shutdown(context.Background())
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("ServeTLS: %v", err)
		}
	})

	pool := x509.NewCertPool()
	pool.AddCert(root)
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2: true,
	}}
	defer client.CloseIdleConnections()
	resp, err := client.Get("https://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ProtoMajor != 2 || resp.Header.Get("Strict-Transport-Security") == "" {
		t.Errorf("GET /healthz over TLS: %d %s %v", resp.StatusCode, resp.Proto, resp.Header)
	}

	// TLS 1.1 is refused.
	conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: pool, MaxVersion: tls.VersionTLS11})
	if err == nil {
		conn.Close()
		t.Error("a TLS 1.1 handshake succeeded")
	}
}
