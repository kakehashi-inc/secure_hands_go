package workers

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
)

// initWeb prepares the web interface of the public listener for the public
// URL saved at start: the site values, the cross-origin protection that
// trusts the origin of the public URL, the index.html template and the other
// files of the SPA build (frontend/dist in frontend), the license texts of
// legal, and the API description of api (modules.OpenAPIFile; a nil api
// leaves GET /api/v1/openapi.json without a file). An invalid public URL is
// an ExitError with ExitConfig.
func (c *core) initWeb(frontend, legal, api fs.FS, publicURL string) error {
	s, err := newSite(publicURL)
	if err != nil {
		return modules.NewExitError(modules.ExitConfig, err.Error())
	}
	spa, err := fs.Sub(frontend, "frontend/dist")
	if err != nil {
		return fmt.Errorf("failed to load embedded frontend: %w", err)
	}
	raw, err := fs.ReadFile(spa, "index.html")
	if err != nil {
		return fmt.Errorf("failed to load embedded frontend: %w", err)
	}
	index, err := newIndexTemplate(raw, s.basePath)
	if err != nil {
		return fmt.Errorf("failed to load embedded frontend: index.html: %w", err)
	}
	static, err := loadSPAFiles(spa)
	if err != nil {
		return fmt.Errorf("failed to load embedded frontend: %w", err)
	}
	legalFiles, err := loadLegalFiles(legal)
	if err != nil {
		return fmt.Errorf("failed to load the license texts: %w", err)
	}
	var openAPI *staticFile
	if api != nil {
		if openAPI, err = loadStaticFile(api, modules.OpenAPIFile, openAPIPath); err != nil {
			return fmt.Errorf("failed to load the API description: %w", err)
		}
	}
	cop := http.NewCrossOriginProtection()
	if err := cop.AddTrustedOrigin(s.origin); err != nil {
		return modules.NewExitError(modules.ExitConfig, err.Error())
	}
	cop.SetDenyHandler(http.HandlerFunc(denyCrossOrigin))
	c.site, c.crossOrigin, c.index, c.static, c.legal, c.openAPI = s, cop, index, static, legalFiles, openAPI
	return nil
}

// contentTypes maps the extensions (in lower case) of the embedded files to
// their Content-Type. The table is fixed in the code and the MIME table of the
// OS is not read, so a host whose table maps ".js" to another type (such as
// text/plain in the Windows registry) still serves scripts that browsers run
// under X-Content-Type-Options: nosniff. Other extensions are served as
// application/octet-stream.
var contentTypes = map[string]string{
	".avif":        "image/avif",
	".css":         "text/css; charset=utf-8",
	".gif":         "image/gif",
	".html":        "text/html; charset=utf-8",
	".ico":         "image/x-icon",
	".jpeg":        "image/jpeg",
	".jpg":         "image/jpeg",
	".js":          "text/javascript; charset=utf-8",
	".json":        "application/json",
	".map":         "application/json",
	".mjs":         "text/javascript; charset=utf-8",
	".png":         "image/png",
	".svg":         "image/svg+xml",
	".txt":         "text/plain; charset=utf-8",
	".wasm":        "application/wasm",
	".webmanifest": "application/manifest+json",
	".webp":        "image/webp",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
}

// contentType returns the Content-Type of a file named name from
// contentTypes, and application/octet-stream for an unknown extension.
func contentType(name string) string {
	if t, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	return "application/octet-stream"
}

// compressedExtensions are the extensions of the embedded files that are
// also kept gzip-compressed.
var compressedExtensions = map[string]bool{".js": true, ".css": true, ".svg": true, ".json": true}

// openAPIPath is the URL path of the API description without the leading
// "/". It decides the Content-Type and the compression of the file.
const openAPIPath = "api/v1/openapi.json"

// noFallbackPrefixes are the paths that never get index.html: a missing file
// under them is a 404.
var noFallbackPrefixes = []string{"/assets/", "/icons/", "/_sw/", "/boot/", "/branding/"}

// legalPaths maps the URL paths of the license texts (without the leading
// "/") to their names in modules.LegalFS.
var legalPaths = map[string]string{
	"legal/LICENSE.txt":              "LICENSE",
	"legal/NOTICE.txt":               "NOTICE",
	"legal/THIRD_PARTY_LICENSES.txt": "THIRD_PARTY_LICENSES.txt",
}

// staticFile is one embedded file that is served as it is.
type staticFile struct {
	fsys  fs.FS
	name  string
	ctype string
	// etag is the strongETag of the content.
	etag string
	// gz is the gzip-compressed content of a compressible file when it is
	// smaller than the content; nil otherwise.
	gz []byte
}

// loadStaticFile reads name from fsys once to compute its ETag and, for a
// compressible extension of urlPath, its gzip-compressed form.
func loadStaticFile(fsys fs.FS, name, urlPath string) (*staticFile, error) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	f := &staticFile{
		fsys:  fsys,
		name:  name,
		ctype: contentType(urlPath),
		etag:  strongETag(b),
	}
	if compressedExtensions[strings.ToLower(path.Ext(urlPath))] {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if _, err := zw.Write(b); err != nil {
			return nil, err
		}
		if err := zw.Close(); err != nil {
			return nil, err
		}
		if buf.Len() < len(b) {
			f.gz = buf.Bytes()
		}
	}
	return f, nil
}

// strongETag returns the strong ETag of content: the hex of the first 16
// bytes of its SHA-256, quoted.
func strongETag(content []byte) string {
	sum := sha256.Sum256(content)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// loadSPAFiles returns every file of the SPA build except index.html, by its
// URL path without the leading "/".
func loadSPAFiles(spa fs.FS) (map[string]*staticFile, error) {
	files := map[string]*staticFile{}
	err := fs.WalkDir(spa, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == "index.html" {
			return err
		}
		f, err := loadStaticFile(spa, p, p)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		files[p] = f
		return nil
	})
	return files, err
}

// loadLegalFiles returns the license texts of legal by their URL paths. A
// nil legal or a missing text leaves its route without a file (404).
func loadLegalFiles(legal fs.FS) (map[string]*staticFile, error) {
	files := map[string]*staticFile{}
	if legal == nil {
		return files, nil
	}
	for urlPath, name := range legalPaths {
		f, err := loadStaticFile(legal, name, urlPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		files[urlPath] = f
	}
	return files, nil
}

// serveFile answers with the file f and the headers of kind: Content-Type,
// the ETag (304 for a matching If-None-Match), Range support, and the
// gzip-compressed form when f has one and the request accepts gzip.
func (c *core) serveFile(w http.ResponseWriter, r *http.Request, f *staticFile, kind headerKind) {
	h := w.Header()
	c.site.applyHeaders(h, kind)
	h.Set("Content-Type", f.ctype)
	etag := f.etag
	var content io.ReadSeeker
	if f.gz != nil {
		h.Add("Vary", "Accept-Encoding")
		if acceptsGzip(r.Header.Values("Accept-Encoding")) {
			h.Set("Content-Encoding", "gzip")
			etag = strings.TrimSuffix(f.etag, `"`) + `-gz"`
			content = bytes.NewReader(f.gz)
		}
	}
	if content == nil {
		file, err := f.fsys.Open(f.name)
		if err != nil {
			c.notFound(w, r)
			return
		}
		defer file.Close()
		rs, ok := file.(io.ReadSeeker)
		if !ok {
			b, err := io.ReadAll(file)
			if err != nil {
				c.notFound(w, r)
				return
			}
			rs = bytes.NewReader(b)
		}
		content = rs
	}
	h.Set("ETag", etag)
	http.ServeContent(w, r, "", time.Time{}, content)
}

// acceptsGzip reports whether the Accept-Encoding values accept gzip: gzip
// is listed with a weight above 0, or "*" is and gzip is not listed.
func acceptsGzip(values []string) bool {
	star := false
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			coding, params, _ := strings.Cut(part, ";")
			weighted := codingWeight(params) > 0
			switch strings.ToLower(strings.TrimSpace(coding)) {
			case "gzip", "x-gzip":
				return weighted
			case "*":
				star = weighted
			}
		}
	}
	return star
}

// codingWeight returns the q parameter of an Accept-Encoding element (1 when
// absent, 0 when malformed).
func codingWeight(params string) float64 {
	for _, p := range strings.Split(params, ";") {
		name, value, _ := strings.Cut(strings.TrimSpace(p), "=")
		if strings.EqualFold(name, "q") {
			q, err := strconv.ParseFloat(value, 64)
			if err != nil || q < 0 || q > 1 {
				return 0
			}
			return q
		}
	}
	return 1
}

// staticKind returns the header kind of the embedded file at urlPath.
func staticKind(urlPath string) headerKind {
	switch {
	case strings.HasPrefix(urlPath, "assets/"):
		return headersAsset
	case strings.HasPrefix(urlPath, "_sw/"):
		return headersWorker
	default:
		return headersStatic
	}
}

// handleStatic serves the embedded file of the SPA build at the request path
// (GET /assets/, /icons/, /boot/, /_sw/ and /favicon.ico).
func (c *core) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	f, ok := c.static[name]
	if !ok {
		c.notFound(w, r)
		return
	}
	c.serveFile(w, r, f, staticKind(name))
}

// handleLegal serves a license text (GET /legal/*.txt).
func (c *core) handleLegal(w http.ResponseWriter, r *http.Request) {
	f, ok := c.legal[strings.TrimPrefix(r.URL.Path, "/")]
	if !ok {
		c.notFound(w, r)
		return
	}
	c.serveFile(w, r, f, headersLegal)
}

// handleOpenAPI serves the API description (GET /api/v1/openapi.json) with
// the restricted headers, or the JSON 404 not_found when there is none.
func (c *core) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	if c.openAPI == nil {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	c.serveFile(w, r, c.openAPI, headersRestricted)
}

// notFound answers the text 404 with the restricted headers.
func (c *core) notFound(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	for _, name := range []string{"Content-Encoding", "ETag", "Vary"} {
		h.Del(name)
	}
	c.site.applyHeaders(h, headersRestricted)
	http.NotFound(w, r)
}
