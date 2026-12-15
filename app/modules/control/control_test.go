package control

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
)

func TestToken(t *testing.T) {
	k, err := encryption.Generate(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, err := Token(k)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, TokenPrefix) || len(token) != len(TokenPrefix)+43 {
		t.Errorf("Token() = %q, want %s followed by 43 characters", token, TokenPrefix)
	}
	if again, _ := Token(k); again != token {
		t.Error("Token() is not stable for the same keyring")
	}
	if !Authorized("Bearer "+token, token) {
		t.Error("Authorized rejected the correct header")
	}
	for _, h := range []string{"", token, "bearer " + token, "Bearer " + token + "x", "Bearer " + token[:len(token)-1]} {
		if Authorized(h, token) {
			t.Errorf("Authorized(%q) accepted the header", h)
		}
	}
}

// pathOfLength returns a path of exactly n bytes inside a new temporary
// directory, or skips the test when the temporary directory is too long.
func pathOfLength(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	rest := n - len(dir) - 1
	if rest < 1 {
		t.Skipf("temporary directory %s is too long", dir)
	}
	path := filepath.Join(dir, strings.Repeat("s", rest))
	if len(path) != n {
		t.Fatalf("built a path of %d bytes, want %d", len(path), n)
	}
	return path
}

func TestCheckSocketPath(t *testing.T) {
	limit := modules.ControlSocketMaxPathBytes
	if err := CheckSocketPath(strings.Repeat("a", limit)); err != nil {
		t.Errorf("CheckSocketPath at the limit = %v", err)
	}
	err := CheckSocketPath(strings.Repeat("a", limit+1))
	if modules.ExitCodeOf(err) != modules.ExitConfig ||
		err.Error() != "control socket path is too long (104 bytes, max 103): use a shorter --data-dir" {
		t.Errorf("CheckSocketPath over the limit = %v", err)
	}

	// A socket at exactly the limit can be created.
	path := pathOfLength(t, limit)
	ln, err := Listen(path)
	if err != nil {
		if runtime.GOOS == "windows" && modules.ExitCodeOf(err) == modules.ExitConfig {
			t.Skipf("AF_UNIX is not available: %v", err)
		}
		t.Fatalf("Listen at %d bytes = %v", len(path), err)
	}
	_ = ln.Close()
}

func TestListen(t *testing.T) {
	path := SocketPath(t.TempDir())
	ln, err := Listen(path)
	if err != nil {
		t.Skipf("AF_UNIX is not available: %v", err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v, want 0600", fi.Mode().Perm())
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("socket still exists after Close: %v", err)
	}
}

func TestRemoveStale(t *testing.T) {
	dir := t.TempDir()
	if err := RemoveStale(filepath.Join(dir, "missing")); err != nil {
		t.Errorf("RemoveStale on a missing path = %v", err)
	}

	// A socket left behind by a process that did not close it.
	stale := filepath.Join(dir, "stale.sock")
	ln, err := net.Listen("unix", stale)
	if err != nil {
		t.Skipf("AF_UNIX is not available: %v", err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	if err := RemoveStale(stale); err != nil {
		t.Errorf("RemoveStale on a stale socket = %v", err)
	}
	if _, err := os.Lstat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stale socket was not removed: %v", err)
	}

	regular := filepath.Join(dir, "control.sock")
	if err := os.WriteFile(regular, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{regular, sub} {
		err := RemoveStale(p)
		if modules.ExitCodeOf(err) != modules.ExitConfig || err.Error() != p+" exists and is not a socket: move it out of the data directory" {
			t.Errorf("RemoveStale(%s) = %v", p, err)
		}
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
}

// serve starts an HTTP server with h on a new control socket and returns the
// socket path.
func serve(t *testing.T, h http.Handler) string {
	t.Helper()
	path := SocketPath(t.TempDir())
	ln, err := Listen(path)
	if err != nil {
		t.Skipf("AF_UNIX is not available: %v", err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return path
}

func TestClient(t *testing.T) {
	const token = "shc_test"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		if !Authorized(r.Header.Get("Authorization"), token) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"unauthorized","params":{}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"running","pid":42}`))
	})
	mux.HandleFunc("POST /reload", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"reloaded":["settings"],"restart_required":[]}`))
	})
	mux.HandleFunc("POST /shutdown", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"stopping"}`))
	})
	mux.HandleFunc("POST /unblock", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"cleared":3}`))
	})
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(500 * time.Millisecond)
	})
	path := serve(t, mux)
	ctx := context.Background()

	c := NewClient(path, token, 2*time.Second)
	if s, err := c.Status(ctx); err != nil || s.Status != "running" || s.PID != 42 {
		t.Errorf("Status() = %+v, %v", s, err)
	}
	if r, err := c.Reload(ctx); err != nil || len(r.Reloaded) != 1 || r.RestartRequired == nil {
		t.Errorf("Reload() = %+v, %v", r, err)
	}
	if err := c.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown() = %v", err)
	}
	if n, err := c.Unblock(ctx, UnblockIP, "192.0.2.1"); err != nil || n != 3 {
		t.Errorf("Unblock() = %d, %v", n, err)
	}

	var se *StatusError
	_, err := NewClient(path, "shc_wrong", 2*time.Second).Status(ctx)
	if !errors.As(err, &se) || se.StatusCode != http.StatusUnauthorized || se.Code != "unauthorized" {
		t.Errorf("Status() with a wrong token = %v", err)
	}

	slow := NewClient(path, token, 100*time.Millisecond)
	if err := slow.do(ctx, http.MethodGet, "/slow", nil, http.StatusOK, &struct{}{}); !errors.Is(err, ErrTimeout) {
		t.Errorf("slow request = %v, want ErrTimeout", err)
	}

	missing := NewClient(SocketPath(t.TempDir()), token, time.Second)
	if _, err := missing.Status(ctx); !errors.Is(err, ErrUnreachable) {
		t.Errorf("Status() without a socket = %v, want ErrUnreachable", err)
	}
}

func TestNotify(t *testing.T) {
	ctx := context.Background()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /reload", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"reloaded":[],"restart_required":[]}`))
	})
	running := NewClient(serve(t, mux), "shc_x", time.Second)
	missing := NewClient(SocketPath(t.TempDir()), "shc_x", time.Second)
	locked := func() (bool, error) { return true, nil }
	unlocked := func() (bool, error) { return false, nil }
	failing := func() (bool, error) { return false, errors.New("cannot open the lock file") }

	if !Notify(ctx, running, locked) {
		t.Error("Notify to a running server = false")
	}
	if !Notify(ctx, missing, unlocked) {
		t.Error("Notify without a server = false")
	}
	if Notify(ctx, missing, locked) {
		t.Error("Notify to a locked but unreachable server = true")
	}
	if Notify(ctx, missing, failing) {
		t.Error("Notify with a failing lock probe = true")
	}
}
