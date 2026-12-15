package workers

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
)

// eventReader reads the messages of an event stream.
type eventReader struct {
	t    *testing.T
	body io.ReadCloser
	r    *bufio.Reader
}

// openEvents opens the event stream of the session s on srv.
func openEvents(t *testing.T, srv *httptest.Server, s apiSession) (*http.Response, *eventReader) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "__Host-sh_session", Value: s.token})
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp, &eventReader{t: t, body: resp.Body, r: bufio.NewReader(resp.Body)}
}

// message returns the next message (its lines up to the blank line), or ""
// at the end of the stream.
func (e *eventReader) message() string {
	e.t.Helper()
	var lines []string
	for {
		line, err := e.r.ReadString('\n')
		if err == io.EOF && line == "" && len(lines) == 0 {
			return ""
		}
		if err != nil {
			e.t.Fatalf("reading the stream: %v (read %q)", err, lines)
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			return strings.Join(lines, "\n")
		}
		lines = append(lines, line)
	}
}

// event returns the next message that is not a ping.
func (e *eventReader) event() string {
	e.t.Helper()
	for {
		if m := e.message(); m != ": ping" {
			return m
		}
	}
}

func TestEventStream(t *testing.T) {
	f := newAPIFixture(t)
	old := eventPingInterval
	eventPingInterval = 20 * time.Millisecond
	t.Cleanup(func() { eventPingInterval = old })
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	s := f.login(t, "user@example.test")
	admin := f.login(t, "admin@example.test")

	resp, events := openEvents(t, srv, s)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" ||
		resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("open: %d %q", resp.StatusCode, resp.Header)
	}
	if m := events.message(); m != "retry: 5000" {
		t.Errorf("first message %q", m)
	}
	if m := events.message(); m != ": ping" {
		t.Errorf("keep-alive %q", m)
	}
	_, adminEvents := openEvents(t, srv, admin)
	adminEvents.message()

	// The own changes, the changes of the own keys and the settings.
	expect(t, "update me", f.do(t, http.MethodPatch, "/api/v1/me", `{"theme":"dark"}`, &s), 200, "")
	if m := events.event(); m != "event: me.changed\ndata: {\"id\":"+strconv.FormatInt(f.user.ID, 10)+"}" {
		t.Errorf("after an update of the own account: %q", m)
	}
	key := f.addKey(t, f.user, models.ScopeMeRead)
	if m := events.event(); !strings.HasPrefix(m, "event: api_key.changed\ndata: {\"id\":"+strconv.FormatInt(f.keys[key], 10)+"}") {
		t.Errorf("after a new key: %q", m)
	}
	if m := adminEvents.event(); !strings.HasPrefix(m, "event: api_key.changed") {
		t.Errorf("administrator after a new key: %q", m)
	}
	rev := f.c.settings.Snapshot(t.Context()).Revision()
	if _, ok, err := models.AdvanceSettingsRevision(t.Context(), f.c.db, rev); !ok || err != nil {
		t.Fatalf("advance = %v, %v", ok, err)
	}
	if err := f.c.settings.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m := events.event(); m != "event: settings.changed\ndata: {}" {
		t.Errorf("after a new settings revision: %q", m)
	}
	if err := f.c.reloadEvents(); err != nil {
		t.Fatal(err)
	}
	if m := adminEvents.event(); m != "event: settings.changed\ndata: {}" {
		t.Errorf("administrator after a new settings revision: %q", m)
	}
	for _, e := range []*eventReader{events, adminEvents} {
		if m := e.event(); m != "event: resync\ndata: {}" {
			t.Errorf("after a reload: %q", m)
		}
	}

	// An API key and a HEAD request do not open a stream.
	expect(t, "with an API key", f.do(t, http.MethodGet, "/api/v1/events", "", nil, "Authorization", "Bearer "+key), 403, "session_required")
	rec := f.do(t, http.MethodHead, "/api/v1/events", "", &s)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Errorf("HEAD: %d %q", rec.Code, rec.Body)
	}

	// The end of the session sends session.revoked and closes the stream.
	expect(t, "logout", f.do(t, http.MethodPost, "/api/v1/auth/logout", "", &s), 204, "")
	if m := events.event(); m != "event: session.revoked\ndata: {}" {
		t.Errorf("after the logout: %q", m)
	}
	if m := events.event(); m != "" {
		t.Errorf("after session.revoked: %q", m)
	}

	// A session that ends without a notification is found by the ping.
	other := f.login(t, "user@example.test")
	_, otherEvents := openEvents(t, srv, other)
	otherEvents.message()
	if _, err := f.c.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if m := otherEvents.event(); m != "event: session.revoked\ndata: {}" {
		t.Errorf("after the session was removed: %q", m)
	}

	// The streams end when the server stops.
	f.c.events.Close()
	if m := adminEvents.event(); m != "" {
		t.Errorf("after the stop: %q", m)
	}
}
