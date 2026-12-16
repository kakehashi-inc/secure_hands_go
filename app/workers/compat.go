package workers

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"secure_hands/app/modules/services"
)

// Bodies of the plain text answers of the forwarding routes of imported
// links.
const (
	// legacyNotFoundBody is the body of the common 404, the same for every
	// request that does not forward.
	legacyNotFoundBody = "Not Found\n"
	// legacyLimitedBody is the body of the 429 while the IP is blocked.
	legacyLimitedBody = "Too Many Requests\n"
)

// legacyPathHandler answers a forwarding route whose path carries the ID
// (the wildcard id) for target.
func (c *core) legacyPathHandler(target services.LegacyTarget) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c.forwardLegacyLink(w, r, target, r.PathValue("id"))
	}
}

// legacyQueryHandler answers a forwarding route whose ID is the first value
// of the query parameter id (none or empty does not forward) for target.
func (c *core) legacyQueryHandler(target services.LegacyTarget) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := ""
		if values := r.URL.Query()["id"]; len(values) > 0 {
			id = values[0]
		}
		c.forwardLegacyLink(w, r, target, id)
	}
}

// handleLegacyOther answers the paths of the reserved prefixes that carry
// no ID in a form the forwarding routes accept: like an ID that names no
// link.
func (c *core) handleLegacyOther(w http.ResponseWriter, r *http.Request) {
	c.forwardLegacyLink(w, r, services.LegacyToPage, "")
}

// forwardLegacyLink answers the imported link with id for target: 302 to
// the absolute URL of the route it forwards to, with an empty body and
// Cache-Control no-store; the common 404 when it does not forward; 429 while
// the IP is blocked for unknown tokens. The query and the rest of the path
// are not passed on.
func (c *core) forwardLegacyLink(w http.ResponseWriter, r *http.Request, target services.LegacyTarget, id string) {
	location, err := c.files.ResolveLegacyLink(r.Context(), target, id, recordOf(r).ip)
	var se *services.Error
	switch {
	case err == nil:
		h := w.Header()
		h.Set("Location", location)
		h.Set("Cache-Control", cacheNoStore)
		h.Set("Content-Length", "0")
		w.WriteHeader(http.StatusFound)
	case errors.Is(err, services.ErrNotFound):
		writePlainText(w, r, http.StatusNotFound, legacyNotFoundBody)
	case errors.As(err, &se) && se.Code == services.CodeRateLimited:
		w.Header().Set("Retry-After", strconv.Itoa(se.RetryAfter))
		writePlainText(w, r, http.StatusTooManyRequests, legacyLimitedBody)
	default:
		writeServiceError(w, r, err)
	}
}

// writePlainText answers with status and the plain text body, which a HEAD
// request does not get: Content-Type text/plain in UTF-8, the length of the
// body and Cache-Control no-store.
func writePlainText(w http.ResponseWriter, r *http.Request, status int, body string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Cache-Control", cacheNoStore)
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}
