package workers

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// certCheckInterval is the shortest time between two checks of the modification
// times of the certificate and key files during handshakes.
const certCheckInterval = time.Minute

// fileTimes are the modification times of the certificate file and the key
// file.
type fileTimes [2]time.Time

// certificate serves the TLS certificate and key of the public listener and
// loads them again when their files change. The files are checked during a
// handshake at most once per certCheckInterval, and on POST /reload. A pair
// that fails to load leaves the previous certificate in use and is reported
// by one WARN until the files change again.
type certificate struct {
	certFile, keyFile string

	mu      sync.Mutex
	current *tls.Certificate
	// loaded are the times of the files of current.
	loaded fileTimes
	// failed are the times of the files that last failed to load (zero when
	// they could not be read); hasFailed is false after a successful load.
	failed    fileTimes
	hasFailed bool
	checked   time.Time
}

// startCertificate loads the TLS certificate of the public listener when
// server.tls_cert_file and server.tls_key_file are set, and returns nil when
// both are empty. Only one of them set, or files that do not load, is an
// ExitError with ExitConfig. A key file that other users can access gives a
// warning and the start goes on.
func startCertificate(snap *settings.Snapshot) (*certificate, error) {
	certFile, keyFile := snap.String(settings.ServerTLSCertFile), snap.String(settings.ServerTLSKeyFile)
	switch {
	case certFile == "" && keyFile == "":
		return nil, nil
	case certFile == "" || keyFile == "":
		return nil, modules.NewExitError(modules.ExitConfig,
			"server.tls_cert_file and server.tls_key_file must both be set or both be empty")
	}
	c, err := loadCertificate(certFile, keyFile)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to load the TLS certificate and key: %v", err)
	}
	settings.WarnOpenTLSKey(keyFile)
	return c, nil
}

// loadCertificate loads the certificate and key files of the public
// listener.
func loadCertificate(certFile, keyFile string) (*certificate, error) {
	c := &certificate{certFile: certFile, keyFile: keyFile}
	times, err := c.stat()
	if err != nil {
		return nil, err
	}
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	c.current, c.loaded, c.checked = &pair, times, timeNow()
	return c, nil
}

// get returns the certificate for a handshake (tls.Config.GetCertificate),
// first loading the files again when they changed and certCheckInterval has
// passed since the last check.
func (c *certificate) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := timeNow(); now.Sub(c.checked) >= certCheckInterval {
		c.checked = now
		_ = c.refresh(false)
	}
	return c.current, nil
}

// reload loads the files again whether or not they changed (POST /reload).
// On failure the previous certificate stays in use and the error is
// returned.
func (c *certificate) reload() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checked = timeNow()
	return c.refresh(true)
}

// refresh loads the files when force is set or their times differ from the
// loaded pair and from the pair that last failed. c.mu must be held.
func (c *certificate) refresh(force bool) error {
	times, err := c.stat()
	if err == nil {
		if !force && (times == c.loaded || c.hasFailed && times == c.failed) {
			return nil
		}
		var pair tls.Certificate
		if pair, err = tls.LoadX509KeyPair(c.certFile, c.keyFile); err == nil {
			c.current, c.loaded, c.hasFailed = &pair, times, false
			slog.Info("reloaded the TLS certificate")
			return nil
		}
	}
	if !c.hasFailed || times != c.failed {
		slog.Warn("failed to reload TLS certificate; keeping the previous one", "error", err)
	}
	c.failed, c.hasFailed = times, true
	return fmt.Errorf("failed to reload the TLS certificate: %w", err)
}

// stat returns the modification times of the two files.
func (c *certificate) stat() (fileTimes, error) {
	var times fileTimes
	for i, name := range []string{c.certFile, c.keyFile} {
		fi, err := os.Stat(name)
		if err != nil {
			return fileTimes{}, err
		}
		if !fi.Mode().IsRegular() {
			return fileTimes{}, errors.New(name + " is not a regular file")
		}
		times[i] = fi.ModTime()
	}
	return times, nil
}

// tlsConfig returns the TLS configuration of the public listener: TLS 1.2 or
// later with the cipher suites and curves of Go, and the certificate of c.
func (c *certificate) tlsConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: c.get}
}
