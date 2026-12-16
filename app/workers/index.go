package workers

import (
	"bytes"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// defaultPageLanguage is the language of a page when Accept-Language selects
// none.
const defaultPageLanguage = "en"

// robotsTxt is the body of GET /robots.txt.
const robotsTxt = "User-agent: *\nDisallow: /\n"

// The delimiters of the actions that newIndexTemplate inserts into
// index.html.
// They are control characters that an HTML file of the build never holds,
// so nothing else in the file is read as an action.
const (
	indexLeftDelim  = "\x01"
	indexRightDelim = "\x02"
)

// headTemplate is the block inserted in the <head> of every index.html
// response, before the first script of the head so that the script reads
// its meta elements. html/template escapes each value for its attribute.
const headTemplate = `<title>{{.Title}}</title>
<meta name="robots" content="noindex, nofollow">
<meta property="og:type" content="website">
<meta property="og:site_name" content="{{.SiteName}}">
<meta property="og:title" content="{{.SiteName}}">
{{- if .Description}}
<meta property="og:description" content="{{.Description}}">
{{- end}}
<meta name="sh-base-path" content="{{.BasePath}}">
<meta name="sh-site-name" content="{{.SiteName}}">
{{- if .PrivacyURL}}
<meta name="sh-privacy-url" content="{{.PrivacyURL}}">
{{- end}}
{{- if .FooterLinks}}
<meta name="sh-footer-links" content="{{.FooterLinks}}">
{{- end}}
{{- if .LoginNotice}}
<meta name="sh-login-notice" content="{{.LoginNotice}}">
{{- end}}
{{- if .Logo}}
<meta name="sh-logo" content="{{.Logo}}">
{{- end}}
{{- if .SignedIn}}
<meta name="sh-signed-in" content="true">
{{- end}}
{{- if .Theme}}
<meta name="sh-theme" content="{{.Theme}}">
{{- end}}
<link rel="manifest" href="{{.ManifestURL}}">
`

var (
	htmlStartTag   = regexp.MustCompile(`(?i)<html(\s[^>]*)?>`)
	langAttribute  = regexp.MustCompile(`(?i)\s+lang\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
	titleElement   = regexp.MustCompile(`(?is)<title\b[^>]*>.*?</title\s*>\s*`)
	headEndTag     = regexp.MustCompile(`(?i)</head\s*>`)
	scriptStartTag = regexp.MustCompile(`(?i)<script\b`)
	unsupportedDiv = regexp.MustCompile(`(?is)(<div\b[^>]*\bid\s*=\s*"unsupported"[^>]*>)\s*(</div\s*>)`)
	noscriptBlock  = regexp.MustCompile(`(?is)(<noscript\b[^>]*>)\s*(</noscript\s*>)`)
	urlAttrDouble  = regexp.MustCompile(`(?i)(\s(?:src|href)\s*=\s*")([^"]*)(")`)
	urlAttrSingle  = regexp.MustCompile(`(?i)(\s(?:src|href)\s*=\s*')([^']*)(')`)
)

// pageKind is the kind of page that an index.html response opens; it
// selects the title and the og:description.
type pageKind int

const (
	pageOther pageKind = iota
	pageLogin
	pageShare
	pageRequest
)

// indexData are the values inserted into one index.html response.
type indexData struct {
	Lang     string
	Title    string
	SiteName string
	// Description is the og:description, empty for pages without one.
	Description string
	BasePath    string
	PrivacyURL  string
	// FooterLinks is the compact JSON of site.footer_links, empty when there
	// are none.
	FooterLinks string
	LoginNotice string
	// Logo is the URL path of the logo, empty while none is set.
	Logo string
	// SignedIn is set when the request carries a session past its second
	// factor.
	SignedIn bool
	// Theme is the theme of the user of that session on the pages after
	// login, empty elsewhere.
	Theme       string
	ManifestURL string
	Unsupported string
}

// newIndexTemplate prepares the index.html of the SPA build for the base
// path, once at start:
//
//   - src and href values that start with "./" or "/" (but not "//") get the
//     base path: "./x" and "/x" become "<base path>/x".
//   - The lang attribute of <html> and every <title> are replaced by the
//     values of each response, and headTemplate is inserted before the
//     first <script> of the head, or before </head> when the head has none.
//   - The empty <div id="unsupported"> and <noscript> elements, when present,
//     get the message for browsers that cannot run the page.
//
// A file without <html> or </head> is an error.
func newIndexTemplate(raw []byte, basePath string) (*template.Template, error) {
	doc := string(raw)
	if strings.ContainsAny(doc, indexLeftDelim+indexRightDelim) {
		return nil, errors.New("index.html contains control characters")
	}
	doc = addBasePath(doc, basePath)
	m := htmlStartTag.FindStringSubmatchIndex(doc)
	if m == nil {
		return nil, errors.New("index.html has no <html> start tag")
	}
	attrs := ""
	if m[2] >= 0 {
		attrs = langAttribute.ReplaceAllString(doc[m[2]:m[3]], "")
	}
	doc = doc[:m[0]] + `<html lang="` + action(".Lang") + `"` + attrs + ">" + doc[m[1]:]
	doc = titleElement.ReplaceAllString(doc, "")
	end := headEndTag.FindStringIndex(doc)
	if end == nil {
		return nil, errors.New("index.html has no </head> end tag")
	}
	at := end[0]
	if script := scriptStartTag.FindStringIndex(doc[:end[0]]); script != nil {
		at = script[0]
	}
	doc = doc[:at] + action(`template "head" .`) + doc[at:]
	doc = unsupportedDiv.ReplaceAllString(doc, "${1}"+action(".Unsupported")+"${2}")
	doc = noscriptBlock.ReplaceAllString(doc, "${1}"+action(".Unsupported")+"${2}")

	t := template.New("index").Delims(indexLeftDelim, indexRightDelim)
	if _, err := t.New("head").Delims("{{", "}}").Parse(headTemplate); err != nil {
		return nil, err
	}
	if _, err := t.Parse(doc); err != nil {
		return nil, err
	}
	// html/template checks the contexts on the first execution; run it now
	// so that a problem stops the start.
	if err := t.Execute(io.Discard, indexData{Lang: defaultPageLanguage}); err != nil {
		return nil, err
	}
	return t, nil
}

// action returns the template action with the index delimiters.
func action(s string) string {
	return indexLeftDelim + s + indexRightDelim
}

// addBasePath puts the base path in front of the src and href values of doc
// that start with "./" or with "/" but not "//".
func addBasePath(doc, basePath string) string {
	fix := func(re *regexp.Regexp) {
		doc = re.ReplaceAllStringFunc(doc, func(attr string) string {
			sub := re.FindStringSubmatch(attr)
			v := sub[2]
			switch {
			case strings.HasPrefix(v, "./"):
				v = basePath + "/" + v[2:]
			case strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "//"):
				v = basePath + v
			}
			return sub[1] + v + sub[3]
		})
	}
	fix(urlAttrDouble)
	fix(urlAttrSingle)
	return doc
}

// pageKindOf returns the kind of page at the path p (without the base path).
func pageKindOf(p string) pageKind {
	switch {
	case p == "/login":
		return pageLogin
	case isTokenPath(p, "/s/"):
		return pageShare
	case isTokenPath(p, "/r/"):
		return pageRequest
	default:
		return pageOther
	}
}

// isTokenPath reports whether p is prefix followed by one non-empty path
// segment.
func isTokenPath(p, prefix string) bool {
	rest, ok := strings.CutPrefix(p, prefix)
	return ok && rest != "" && !strings.Contains(rest, "/")
}

// isPublicPage reports whether p (without the base path) is a page that
// follows Accept-Language and the OS theme even for a signed-in user: the
// paths that start with /s/, /r/, /login or /legal, and /password/forgot
// and /password/reset.
func isPublicPage(p string) bool {
	for _, prefix := range []string{"/s/", "/r/", "/login", "/legal"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return p == "/password/forgot" || p == "/password/reset"
}

// pageUser returns the user of the session cookie of r when the session is
// valid and past its second factor, or nil. It only reads: the session is
// neither touched nor rotated, and a cookie that fails is left as it is.
func (c *core) pageUser(r *http.Request) *models.User {
	if c.sessions == nil {
		return nil
	}
	cookie, err := r.Cookie(c.site.sessionCookieName())
	if err != nil || cookie.Value == "" {
		return nil
	}
	auth, err := c.sessions.Lookup(r.Context(), cookie.Value)
	if err != nil {
		if !errors.Is(err, services.ErrUnauthenticated) {
			slog.Warn("failed to read the session of a page request", "error", err)
		}
		return nil
	}
	if auth.Session.State == models.SessionMFAPending {
		return nil
	}
	return &auth.User
}

// requestLanguage returns the language of the pages of r: the language that
// Accept-Language selects, or defaultPageLanguage.
func requestLanguage(r *http.Request) string {
	if lang, ok := i18n.MatchAcceptLanguage(strings.Join(r.Header.Values("Accept-Language"), ",")); ok {
		return lang
	}
	return defaultPageLanguage
}

// serveIndex answers with index.html for a page of kind at the path p
// (without the base path), with status. The values come from the current
// settings snapshot, the logo (only its media type and hash are read) and
// the language of the request; Content-Language is that language. With a
// session past its second factor the page is marked as signed in, and the
// pages after login (every page but the public ones) take the language and
// the theme of its user.
func (c *core) serveIndex(w http.ResponseWriter, r *http.Request, p string, kind pageKind, status int) {
	snap := c.settings.Snapshot(r.Context())
	lang := requestLanguage(r)
	user := c.pageUser(r)
	theme := ""
	if user != nil && !isPublicPage(p) {
		if i18n.IsLanguage(user.Language) {
			lang = user.Language
		}
		theme = user.Theme
	}
	name := snap.String(settings.SiteName)
	d := indexData{
		Lang:        lang,
		Title:       name,
		SiteName:    name,
		BasePath:    c.site.basePath,
		PrivacyURL:  snap.String(settings.SitePrivacyPolicyURL),
		LoginNotice: snap.String(settings.SiteLoginNotice),
		SignedIn:    user != nil,
		Theme:       theme,
		ManifestURL: c.site.path("/manifest.webmanifest"),
		Unsupported: i18n.Text(lang, "server.unsupportedBrowser", nil),
	}
	if len(snap.FooterLinks()) > 0 {
		d.FooterLinks = snap.String(settings.SiteFooterLinks)
	}
	if logo := c.logoURL(r.Context()); logo != nil {
		d.Logo = *logo
	}
	siteParam := map[string]string{"siteName": name}
	switch kind {
	case pageLogin:
		d.Title = i18n.Text(lang, "server.pageTitle.login", siteParam)
	case pageShare:
		d.Title = i18n.Text(lang, "server.pageTitle.share", siteParam)
		d.Description = i18n.Text(lang, "server.ogDescription.share", nil)
	case pageRequest:
		d.Title = i18n.Text(lang, "server.pageTitle.request", siteParam)
		d.Description = i18n.Text(lang, "server.ogDescription.request", nil)
	}
	var buf bytes.Buffer
	if err := c.index.Execute(&buf, d); err != nil {
		slog.Error("failed to render index.html", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	h := w.Header()
	c.site.applyHeaders(h, headersPage)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", lang)
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// handleIndex answers GET / with index.html.
func (c *core) handleIndex(w http.ResponseWriter, r *http.Request) {
	c.serveIndex(w, r, "/", pageOther, http.StatusOK)
}

// handleFallback answers the GET requests that no other route matches: an
// embedded file of the SPA build at the path, a 404 under the paths of
// noFallbackPrefixes, and index.html for every other path (the routes of the
// web interface).
func (c *core) handleFallback(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	for _, prefix := range noFallbackPrefixes {
		if strings.HasPrefix(p, prefix) {
			c.notFound(w, r)
			return
		}
	}
	name := strings.TrimPrefix(p, "/")
	if f, ok := c.static[name]; ok {
		c.serveFile(w, r, f, staticKind(name))
		return
	}
	c.serveIndex(w, r, p, pageKindOf(p), http.StatusOK)
}

// handleRobots answers GET /robots.txt: every path is disallowed.
func (c *core) handleRobots(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", cacheRobots)
	_, _ = io.WriteString(w, robotsTxt)
}

// manifestIconSizes are the sizes of the PNG icons under /icons/ that the
// manifest lists.
var manifestIconSizes = []int{72, 96, 128, 144, 152, 192, 384, 512}

// webManifest is the body of GET /manifest.webmanifest.
type webManifest struct {
	Name            string         `json:"name"`
	ShortName       string         `json:"short_name"`
	StartURL        string         `json:"start_url"`
	Scope           string         `json:"scope"`
	Display         string         `json:"display"`
	BackgroundColor string         `json:"background_color"`
	ThemeColor      string         `json:"theme_color"`
	Icons           []manifestIcon `json:"icons"`
}

// manifestIcon is one entry of the icons of the manifest.
type manifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

// handleManifest answers GET /manifest.webmanifest with the manifest of the
// site: the site name, the base path as the start URL and the scope, and the
// icons for any purpose.
func (c *core) handleManifest(w http.ResponseWriter, r *http.Request) {
	name := c.settings.Snapshot(r.Context()).String(settings.SiteName)
	m := webManifest{
		Name:            name,
		ShortName:       name,
		StartURL:        c.site.path("/"),
		Scope:           c.site.path("/"),
		Display:         "standalone",
		BackgroundColor: "#f8fafc",
		ThemeColor:      "#4f46e5",
	}
	for _, size := range manifestIconSizes {
		s := strconv.Itoa(size)
		m.Icons = append(m.Icons, manifestIcon{
			Src:     c.site.path("/icons/icon-" + s + "x" + s + ".png"),
			Sizes:   s + "x" + s,
			Type:    "image/png",
			Purpose: "any",
		})
	}
	b, err := modules.MarshalJSON(m, false)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	h := w.Header()
	c.site.applyHeaders(h, headersStatic)
	h.Set("Content-Type", "application/manifest+json")
	h.Set("ETag", strongETag(b))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}
