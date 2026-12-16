package workers

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// Request limits of the public listener.
const (
	// fixedRequestTimeout bounds reading and writing of a request with a fixed
	// deadline, counted from its start.
	fixedRequestTimeout = 30 * time.Second
	// completionTimeout bounds the completion of an upload, which runs for
	// up to services.UploadCompleteTimeout, and the connection check of a
	// storage, which runs for up to services.StorageCheckTimeout.
	completionTimeout = 130 * time.Second
	// progressTimeout is how long a request with a progress deadline may go
	// without reading or writing.
	progressTimeout = 60 * time.Second
	// progressExtendInterval is the shortest time between two extensions of a
	// progress deadline.
	progressExtendInterval = time.Second
	// maxJSONBodyBytes caps a JSON request body.
	maxJSONBodyBytes = 1 << 20
	// maxLoggedHeaderBytes caps a request header value written to a log line.
	maxLoggedHeaderBytes = 256
)

// timeNow returns the current time; tests replace it.
var timeNow = time.Now

// deadlineRule selects the read and write deadline of a route.
type deadlineRule int

const (
	// deadlineFixed ends reading and writing fixedRequestTimeout after the
	// request started.
	deadlineFixed deadlineRule = iota
	// deadlineProgress moves the deadline to progressTimeout from now each
	// time the request body is read or the response is written, at most once
	// per progressExtendInterval.
	deadlineProgress
	// deadlineCompletion ends reading and writing completionTimeout after
	// the request started.
	deadlineCompletion
)

// bodyRule selects the request body that a route accepts.
type bodyRule int

const (
	// bodyNone: a request with a body is rejected with 400 bad_request.
	bodyNone bodyRule = iota
	// bodyJSON: Content-Type must be application/json (charset utf-8
	// allowed), otherwise 415 unsupported_media_type; the body is limited to
	// maxJSONBodyBytes.
	bodyJSON
	// bodyOctet: Content-Type must be application/octet-stream, otherwise
	// 415 unsupported_media_type; the handler limits the length.
	bodyOctet
	// bodyImage: Content-Type must be image/png or image/webp, otherwise
	// 415 unsupported_media_type; the handler limits the length.
	bodyImage
)

// requestRecord is the state of one request that the outer handler puts in
// the request context and the route handlers fill in.
type requestRecord struct {
	// route is the pattern of the matched route as registered (without the
	// base path), or "" when no route matched.
	route string
	// api is true for requests under /api.
	api bool
	w   *responseWriter
	// ip is the client IP of a request that matched a route.
	ip netip.Addr
	// actor is the authenticated user of a request to a route that
	// requires authentication; session is set when it authenticated with a
	// session.
	actor   *services.Actor
	session *services.SessionAuth
	// outcome is the file, the file request link and the event of a
	// public route for the access log.
	outcome services.PublicOutcome
}

// recordKey is the context key of the requestRecord.
type recordKey struct{}

// recordOf returns the record of r. A request that did not pass the outer
// handler gets a detached record.
func recordOf(r *http.Request) *requestRecord {
	if rec, ok := r.Context().Value(recordKey{}).(*requestRecord); ok {
		return rec
	}
	return &requestRecord{}
}

// responseWriter wraps the ResponseWriter of a request of the public
// listener. It notes whether the header was written, adds the base path to
// a Location that is a path from the application root on 3xx responses (and
// then sends those responses without a body), and moves a progress deadline
// when the response is written.
type responseWriter struct {
	http.ResponseWriter
	basePath    string
	wroteHeader bool
	// discardBody is set when the base path was added to a Location: the
	// body that http.Redirect writes links to the path without it.
	discardBody bool
	// status is the final status sent; bytes counts the body bytes sent.
	status int
	bytes  int64
	rc     *http.ResponseController
	// progress is set when the deadline moves with progress; extended is the
	// time (UnixNano) of the last move.
	progress bool
	extended atomic.Int64
}

// newResponseWriter wraps w for a site with basePath.
func newResponseWriter(w http.ResponseWriter, basePath string) *responseWriter {
	return &responseWriter{ResponseWriter: w, basePath: basePath, rc: http.NewResponseController(w)}
}

// Unwrap returns the wrapped ResponseWriter (used by http.ResponseController).
func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// WriteHeader writes the status, adding the base path to a Location such as
// "/files" on a 3xx status. Such a response is sent without a body and
// without a Content-Type.
func (w *responseWriter) WriteHeader(code int) {
	if !w.wroteHeader && code >= 300 && code < 400 && w.basePath != "" {
		h := w.Header()
		if loc := h.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") && !strings.HasPrefix(loc, "/\\") {
			h.Set("Location", w.basePath+loc)
			h.Del("Content-Type")
			w.discardBody = true
		}
	}
	if code >= 200 && !w.wroteHeader {
		w.wroteHeader = true
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

// Write writes the body, moving a progress deadline. The body of a redirect
// whose Location got the base path is dropped.
func (w *responseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.discardBody {
		return len(b), nil
	}
	n, err := w.ResponseWriter.Write(b)
	if n > 0 {
		w.bytes += int64(n)
		w.progressed()
	}
	return n, err
}

// FlushError sends the buffered response (used by
// http.ResponseController.Flush).
func (w *responseWriter) FlushError() error {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.rc.Flush()
}

// setDeadline applies rule to the read and write deadlines of the request.
// The deadlines of the connection are set for every request, because the
// server does not reset a write deadline between requests on the same
// connection.
func (w *responseWriter) setDeadline(rule deadlineRule) {
	now := timeNow()
	switch rule {
	case deadlineFixed:
		w.progress = false
		w.setDeadlines(now.Add(fixedRequestTimeout))
	case deadlineProgress:
		w.progress = true
		w.extended.Store(now.UnixNano())
		w.setDeadlines(now.Add(progressTimeout))
	case deadlineCompletion:
		w.progress = false
		w.setDeadlines(now.Add(completionTimeout))
	}
}

// progressed moves a progress deadline to progressTimeout from now unless it
// moved less than progressExtendInterval ago.
func (w *responseWriter) progressed() {
	if !w.progress {
		return
	}
	now := timeNow()
	last := w.extended.Load()
	if now.UnixNano()-last < int64(progressExtendInterval) || !w.extended.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	w.setDeadlines(now.Add(progressTimeout))
}

// setDeadlines sets the read and write deadlines; writers without deadlines
// (tests) are left as they are.
func (w *responseWriter) setDeadlines(t time.Time) {
	_ = w.rc.SetReadDeadline(t)
	_ = w.rc.SetWriteDeadline(t)
}

// progressBody moves the progress deadline of its request when the body is
// read.
type progressBody struct {
	io.ReadCloser
	w *responseWriter
}

func (b *progressBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.w.progressed()
	}
	return n, err
}

// outer is the first handler of every request of the public listener. It
// puts a requestRecord in the context, sets the headers of every response
// (see setBaseHeaders) and a fixed deadline, turns a panic into a 500
// response and an ERROR log line with the stack, and writes the access log
// line of the request.
func (c *core) outer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := timeNow()
		rw := newResponseWriter(w, c.site.basePath)
		rec := &requestRecord{w: rw}
		r = r.WithContext(context.WithValue(r.Context(), recordKey{}, rec))
		c.site.setBaseHeaders(rw.Header())
		rw.setDeadline(deadlineFixed)
		defer c.writeAccess(r, rec, start)
		defer c.recoverPanic(rw, r, rec)
		next.ServeHTTP(rw, r)
	})
}

// accessUserAgentRunes caps the User-Agent of an access log line.
const accessUserAgentRunes = 256

// accessLine is a line of the access log file. Route is the registered
// pattern of the matched route (null when none matched); the path and the
// query of the request are never written.
type accessLine struct {
	Time          string  `json:"time"`
	IP            *string `json:"ip"`
	Method        string  `json:"method"`
	Route         *string `json:"route"`
	Status        int     `json:"status"`
	Bytes         int64   `json:"bytes"`
	DurationMS    int64   `json:"duration_ms"`
	UserAgent     *string `json:"user_agent"`
	Event         *string `json:"event"`
	FileID        *int64  `json:"file_id"`
	FileRequestID *int64  `json:"file_request_id"`
}

// writeAccess appends the line of the request r, which started at start,
// to the access log file. The IP and the User-Agent follow logs.ip_mode.
func (c *core) writeAccess(r *http.Request, rec *requestRecord, start time.Time) {
	if !c.logFiles.Writes(modules.LogAccess) {
		return
	}
	ip := rec.ip
	if !ip.IsValid() && c.clientIPs != nil {
		ip = c.clientIPs.ClientIP(r)
	}
	mode := settings.IPModeFull
	if c.settings != nil {
		mode = c.settings.Snapshot(context.WithoutCancel(r.Context())).String(settings.LogsIPMode)
	}
	line := accessLine{
		Time:       i18n.FormatRFC3339(start, time.Local),
		IP:         services.RecordedIP(ip, mode),
		Method:     r.Method,
		Status:     rec.w.status,
		Bytes:      rec.w.bytes,
		DurationMS: timeNow().Sub(start).Milliseconds(),
		UserAgent:  services.RecordedUserAgent(r.UserAgent(), mode, accessUserAgentRunes),
	}
	if line.Status == 0 {
		line.Status = http.StatusOK
	}
	if rec.route != "" {
		line.Route = &rec.route
	}
	if rec.outcome.Event != "" {
		line.Event = &rec.outcome.Event
	}
	if rec.outcome.FileRequestID != 0 {
		line.FileRequestID = &rec.outcome.FileRequestID
	}
	if rec.outcome.FileID != 0 {
		line.FileID = &rec.outcome.FileID
	}
	b, err := json.Marshal(line)
	if err != nil {
		return
	}
	c.logFiles.Write(modules.LogAccess, append(b, '\n'))
}

// recoverPanic handles a panic of a handler: it logs the route (never the
// path, which may hold a token) and the stack, and answers 500, as JSON
// internal_error for the API and as text otherwise. When the response has
// already started, the connection is closed instead.
func (c *core) recoverPanic(w *responseWriter, r *http.Request, rec *requestRecord) {
	v := recover()
	if v == nil {
		return
	}
	if v == http.ErrAbortHandler {
		panic(v)
	}
	slog.Error("panic while serving a request", "method", r.Method, "route", rec.route,
		"panic", fmt.Sprint(v), "stack", string(debug.Stack()))
	if w.wroteHeader {
		panic(http.ErrAbortHandler)
	}
	h := w.Header()
	clear(h)
	c.site.setBaseHeaders(h)
	if rec.api {
		writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

// stripBasePath passes requests under the base path to next with the base
// path removed. GET and HEAD of the base path itself are redirected (308) to
// the base path with a trailing "/"; every other request outside the base
// path is a text 404.
func (s site) stripBasePath(next http.Handler) http.Handler {
	if s.basePath == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, s.basePath)
		if ok && rest == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			// The response writer adds the base path to this Location and
			// drops the body.
			target := "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusPermanentRedirect)
			return
		}
		if !ok || !strings.HasPrefix(rest, "/") {
			http.NotFound(w, r)
			return
		}
		u := *r.URL
		u.Path = rest
		if u.RawPath != "" {
			raw, ok := strings.CutPrefix(u.RawPath, s.basePath)
			if !ok || !strings.HasPrefix(raw, "/") {
				http.NotFound(w, r)
				return
			}
			u.RawPath = raw
		}
		r2 := new(http.Request)
		*r2 = *r
		r2.URL = &u
		next.ServeHTTP(w, r2)
	})
}

// wrapRoute returns the handler registered for rt. Before rt.handler runs,
// it records the route pattern and the client IP, applies the deadline
// rule, and checks, in this order, the cross-origin protection (methods
// other than GET, HEAD and OPTIONS), the authentication of rt.auth, the
// body rule, and the rules of the authenticated request (see
// authorizeRequest).
func (c *core) wrapRoute(rt route) http.Handler {
	api := isAPIPattern(rt.pattern)
	checked := c.crossOrigin.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.authenticate(w, r, rt, api) && c.checkBody(w, r, rt.body, api) && c.authorizeRequest(w, r, rt) {
			rt.handler(w, r)
		}
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recordOf(r)
		rec.route = r.Pattern
		rec.ip = c.clientIPs.ClientIP(r)
		if rec.w != nil {
			rec.w.setDeadline(rt.deadline)
			if rt.deadline == deadlineProgress && r.Body != nil && r.Body != http.NoBody {
				r.Body = &progressBody{ReadCloser: r.Body, w: rec.w}
			}
		}
		checked.ServeHTTP(w, r)
	})
}

// checkBody applies rule to the request body and answers the request when
// it fails: 400 bad_request for a body where none is accepted, 415
// unsupported_media_type for a wrong Content-Type. It reports whether the
// request may go on.
func (c *core) checkBody(w http.ResponseWriter, r *http.Request, rule bodyRule, api bool) bool {
	switch rule {
	case bodyNone:
		if hasBody(r) {
			writeFailure(w, api, http.StatusBadRequest, "bad_request", "request body is not allowed")
			return false
		}
	case bodyJSON:
		if !isMediaType(r.Header.Get("Content-Type"), "application/json", true) {
			writeFailure(w, api, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
			return false
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	case bodyOctet:
		if !isMediaType(r.Header.Get("Content-Type"), "application/octet-stream", false) {
			writeFailure(w, api, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/octet-stream")
			return false
		}
	case bodyImage:
		ct := r.Header.Get("Content-Type")
		if !isMediaType(ct, modules.LogoPNG, false) && !isMediaType(ct, modules.LogoWebP, false) {
			writeFailure(w, api, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be image/png or image/webp")
			return false
		}
	}
	return true
}

// hasBody reports whether r carries a body. A body of unknown length is
// probed by reading one byte, which the route does not need.
func hasBody(r *http.Request) bool {
	switch {
	case r.ContentLength > 0:
		return true
	case r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0:
		return false
	}
	var b [1]byte
	n, err := io.ReadFull(r.Body, b[:])
	return n > 0 || err != io.EOF
}

// isMediaType reports whether the Content-Type value is the media type want
// without parameters, or, when utf8 is set, with only "charset=utf-8".
func isMediaType(value, want string, utf8 bool) bool {
	mt, params, err := mime.ParseMediaType(value)
	if err != nil || mt != want {
		return false
	}
	for name, v := range params {
		if !utf8 || name != "charset" || !strings.EqualFold(v, "utf-8") {
			return false
		}
	}
	return true
}

// writeFailure answers a rejected request: the JSON error for the API and a
// text message otherwise.
func writeFailure(w http.ResponseWriter, api bool, status int, code, message string) {
	if api {
		writeError(w, status, code, message)
		return
	}
	http.Error(w, message, status)
}

// denyCrossOrigin answers a request that the cross-origin protection
// rejects with 403 cross_origin_rejected and logs a WARN with the route
// pattern, the method, Origin and Sec-Fetch-Site.
func denyCrossOrigin(w http.ResponseWriter, r *http.Request) {
	slog.Warn("cross-origin request rejected", "route", r.Pattern, "method", r.Method,
		"origin", clip(r.Header.Get("Origin")), "sec_fetch_site", clip(r.Header.Get("Sec-Fetch-Site")))
	writeError(w, http.StatusForbidden, "cross_origin_rejected", "Cross-origin request rejected")
}

// clip shortens a request header value for a log line to
// maxLoggedHeaderBytes.
func clip(s string) string {
	if len(s) > maxLoggedHeaderBytes {
		return s[:maxLoggedHeaderBytes]
	}
	return s
}
