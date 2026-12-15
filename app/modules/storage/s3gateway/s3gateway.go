//go:build s3integration

// Package s3gateway starts versitygw, an S3 compatible server, in the tests
// built with the tag s3integration; the flag -versitygw-dir gives the
// directory of its executable.
package s3gateway

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"flag"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// versitygwDir is the directory of the versitygw executable (make test-s3
// installs it into .tools).
var versitygwDir = flag.String("versitygw-dir", "", "directory of the versitygw executable")

// The credentials of the root user of versitygw.
const (
	AccessKey = "integration-access"
	Secret    = "integration-secret-key"
)

// Start starts versitygw with a POSIX backend in a temporary directory that
// has the bucket "bkt", on a free port of 127.0.0.1, with TLS when cert and
// key are given, and returns its endpoint. The gateway stops at the end of
// the test.
func Start(t *testing.T, cert, key string) string {
	t.Helper()
	if *versitygwDir == "" {
		t.Fatal("give -versitygw-dir (make test-s3 does)")
	}
	exe := filepath.Join(*versitygwDir, "versitygw")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "bkt"), 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	args := []string{"--port", addr, "--access", AccessKey, "--secret", Secret, "--quiet"}
	scheme := "http"
	if cert != "" {
		args, scheme = append(args, "--cert", cert, "--key", key), "https"
	}
	cmd := exec.Command(exe, append(args, "posix", root)...)
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("versitygw output:\n%s", logs.String())
		}
	})
	for deadline := time.Now().Add(15 * time.Second); ; {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("versitygw does not listen on %s: %v\n%s", addr, err, logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	return scheme + "://" + addr
}

// Certificate writes a self-signed certificate of 127.0.0.1 and its key, and
// returns their paths; the certificate is its own CA.
func Certificate(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}
