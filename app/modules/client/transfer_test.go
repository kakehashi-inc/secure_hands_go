package client

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

func TestTransportError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	c, err := New(Options{Server: u})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Do(context.Background(), Request{Method: http.MethodGet, Path: "/x"}, nil)
	var te *TransportError
	if !errors.As(err, &te) || modules.ExitCodeOf(err) != modules.ExitExec {
		t.Errorf("a closed server = %T %v", err, err)
	}

	slow := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = slow.Do(ctx, Request{Method: http.MethodGet, Path: "/x"}, nil)
	if !errors.As(err, &te) || modules.ExitCodeOf(err) != modules.ExitTimeout {
		t.Errorf("a late answer = %T %v", err, err)
	}
}

func TestRawBodyAndStream(t *testing.T) {
	sum := sha256.Sum256([]byte("hello"))
	digest := "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":"
	c := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/base/api/v1/uploads/u1/chunks/0":
			body, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPut || r.Header.Get("Content-Type") != "application/octet-stream" ||
				r.ContentLength != 5 || string(body) != "hello" || r.Header.Get("Content-Digest") != digest {
				t.Errorf("chunk: %s %q %d %q %q", r.Method, r.Header.Get("Content-Type"), r.ContentLength, body, r.Header.Get("Content-Digest"))
			}
			w.WriteHeader(http.StatusNoContent)
		case "/base/api/v1/settings/logo":
			if ct := r.Header.Values("Content-Type"); len(ct) != 1 || ct[0] != "image/png" {
				t.Errorf("Content-Type of a raw body with its own type = %q", ct)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/base/dl/tok":
			if r.Header.Get("X-SH-Unlock") != "u" {
				t.Errorf("X-SH-Unlock = %q", r.Header.Get("X-SH-Unlock"))
			}
			if r.Header.Get("Range") == "bytes=3-" {
				w.Header().Set("Content-Range", "bytes 3-9/10")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = io.WriteString(w, "3456789")
				return
			}
			_, _ = io.WriteString(w, "0123456789")
		default:
			writeError(w, http.StatusNotFound, services.CodeNotFound, nil)
		}
	})
	ctx := context.Background()
	_, err := c.Do(ctx, Request{Method: http.MethodPut, Path: "/uploads/u1/chunks/0", Raw: strings.NewReader("hello"), RawLength: 5,
		Header: http.Header{"Content-Digest": {digest}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Do(ctx, Request{Method: http.MethodPut, Path: "/settings/logo", Raw: strings.NewReader("png"), RawLength: 3,
		Header: http.Header{"Content-Type": {"image/png"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}

	read := func(h http.Header) (*Stream, string) {
		t.Helper()
		h.Set("X-SH-Unlock", "u")
		s, err := c.Stream(ctx, Request{Method: http.MethodGet, SitePath: "/dl/tok", Header: h})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Body.Close()
		body, err := io.ReadAll(s.Body)
		if err != nil {
			t.Fatal(err)
		}
		return s, string(body)
	}
	if s, body := read(http.Header{}); s.Status != http.StatusOK || body != "0123456789" || s.ContentLength != 10 {
		t.Errorf("whole content = %d %q %d", s.Status, body, s.ContentLength)
	}
	if s, body := read(http.Header{"Range": {"bytes=3-"}}); s.Status != http.StatusPartialContent || body != "3456789" {
		t.Errorf("range = %d %q", s.Status, body)
	}
	_, err = c.Stream(ctx, Request{Method: http.MethodGet, Path: "/files/1/content"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != services.CodeNotFound {
		t.Errorf("an error answer of a stream = %v", err)
	}
}

func TestIdleTimeout(t *testing.T) {
	ctx, idle, stop := withIdleTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	for range 5 {
		time.Sleep(40 * time.Millisecond)
		idle.kick()
	}
	if ctx.Err() != nil {
		t.Fatal("the context ended although bytes moved")
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the context did not end without bytes")
	}
}

func TestExitErrorOfBusyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "busy.db")
	open := func() *sql.DB {
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(0)")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { db.Close() })
		return db
	}
	first, second := open(), open()
	if _, err := first.Exec("CREATE TABLE t (v INTEGER)"); err != nil {
		t.Fatal(err)
	}
	tx, err := first.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	_, err = second.Exec("INSERT INTO t VALUES (2)")
	if err == nil {
		t.Fatal("the second writer was not refused")
	}
	if code := modules.ExitCodeOf(ExitErrorOf(err)); code != modules.ExitTimeout || modules.ErrorCodeOf(ExitErrorOf(err)) != services.CodeServerBusy {
		t.Errorf("a busy database = exit %d (%v)", code, ExitErrorOf(err))
	}
}
