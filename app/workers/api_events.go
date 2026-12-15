package workers

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"secure_hands/app/modules/services"
)

// eventPingInterval is the interval of the keep-alive comments of the event
// streams, at which the session of each stream is also checked.
var eventPingInterval = services.EventPingInterval

// sessionRevokedMessage ends a stream whose session ended.
var sessionRevokedMessage = eventMessage(services.Event{Kind: services.EventSessionRevoked})

// eventMessage returns the text/event-stream message of ev: its kind and
// its data, without an id line.
func eventMessage(ev services.Event) string {
	return "event: " + ev.Kind + "\ndata: " + ev.Data() + "\n\n"
}

// handleEvents serves GET /api/v1/events, the change notifications of a
// browser session as a text/event-stream. The stream starts with the
// reconnection delay, sends each notification as it comes and a ": ping"
// comment every eventPingInterval, before which the session is read again
// by its id: a session that ended gets session.revoked and the stream
// closes. The stream does not count as a use of the session. HEAD sends the
// headers only.
func (c *core) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		setEventStreamHeaders(w)
		w.WriteHeader(http.StatusOK)
		return
	}
	stream, err := c.events.Open(actorOf(r))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	defer stream.Close()
	setEventStreamHeaders(w)
	rc := http.NewResponseController(w)
	send := func(text string) bool {
		if _, err := io.WriteString(w, text); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: " + strconv.Itoa(services.EventRetryMillis) + "\n\n") {
		return
	}
	ticker := time.NewTicker(eventPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-stream.Done():
			if stream.Revoked() {
				send(sessionRevokedMessage)
			}
			return
		case ev := <-stream.C():
			if !send(eventMessage(ev)) {
				return
			}
		case <-ticker.C:
			alive, err := c.sessions.Alive(r.Context(), stream.SessionID())
			if err != nil {
				slog.Warn("failed to check the session of an event stream", "error", err)
			} else if !alive {
				send(sessionRevokedMessage)
				return
			}
			if !send(": ping\n\n") {
				return
			}
		}
	}
}

// setEventStreamHeaders sets the headers of an event stream: the type, no
// caching and no buffering by a reverse proxy.
func setEventStreamHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
}
