package workers

import (
	"net/http"
	"strings"
)

// route is one entry of the route table.
type route struct {
	// pattern is the ServeMux pattern "METHOD /path" without the base path.
	// A GET pattern also serves HEAD.
	pattern  string
	handler  http.HandlerFunc
	body     bodyRule
	deadline deadlineRule
}

// routes is the route table of the public listener: every route of the web
// interface, the API, the public pages and the embedded files. Patterns
// under /api/ go to the API ServeMux and the others to the page ServeMux.
func (c *core) routes() []route {
	return []route{
		{pattern: "GET /healthz", handler: c.handleHealthz},
		{pattern: "GET /robots.txt", handler: c.handleRobots},
		{pattern: "GET /manifest.webmanifest", handler: c.handleManifest},
		{pattern: "GET /legal/LICENSE.txt", handler: c.handleLegal, deadline: deadlineProgress},
		{pattern: "GET /legal/NOTICE.txt", handler: c.handleLegal, deadline: deadlineProgress},
		{pattern: "GET /legal/THIRD_PARTY_LICENSES.txt", handler: c.handleLegal, deadline: deadlineProgress},
		{pattern: "GET /favicon.ico", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /assets/", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /icons/", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /boot/", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /_sw/", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /{$}", handler: c.handleIndex, deadline: deadlineProgress},
		{pattern: "GET /", handler: c.handleFallback, deadline: deadlineProgress},
	}
}

// isAPIPattern reports whether the path of a route pattern is under /api/.
func isAPIPattern(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	return strings.HasPrefix(path, "/api/")
}

// webHandler returns the handler of the public listener for the route table.
func (c *core) webHandler() http.Handler {
	return c.buildHandler(c.routes())
}

// buildHandler builds the handler of the public listener for routes. After
// the base path is removed, /api and the paths under /api/ go to the API
// ServeMux and every other path to the page ServeMux.
func (c *core) buildHandler(routes []route) http.Handler {
	pages, api := http.NewServeMux(), http.NewServeMux()
	for _, rt := range routes {
		mux := pages
		if isAPIPattern(rt.pattern) {
			mux = api
		}
		mux.Handle(rt.pattern, c.wrapRoute(rt))
	}
	apiHandler := serveAPI(api)
	dispatch := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/api" || strings.HasPrefix(p, "/api/"):
			apiHandler.ServeHTTP(w, r)
		case strings.HasPrefix(p, "/"):
			pages.ServeHTTP(w, r)
		default:
			// "OPTIONS *" and other request targets that are not a path.
			http.NotFound(w, r)
		}
	})
	return c.outer(c.site.stripBasePath(dispatch))
}

// serveAPI serves the API ServeMux. A request that no API route matches is
// answered with the JSON 404 not_found, or with the JSON 405
// method_not_allowed and the Allow header when routes of other methods match
// the path.
func serveAPI(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordOf(r).api = true
		h, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		probe := &statusRecorder{header: http.Header{}}
		h.ServeHTTP(probe, r)
		if probe.status == http.StatusMethodNotAllowed {
			w.Header().Set("Allow", probe.header.Get("Allow"))
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "not found")
	})
}

// statusRecorder is a ResponseWriter that keeps the status and the header
// and discards the body.
type statusRecorder struct {
	header http.Header
	status int
}

func (s *statusRecorder) Header() http.Header { return s.header }

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return len(b), nil
}

func (s *statusRecorder) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
}
