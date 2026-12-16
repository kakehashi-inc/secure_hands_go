package workers

import "net/http"

// Response header values of the public listener. Every value is defined here
// and nowhere else.
const (
	// cspPage is the Content-Security-Policy of index.html. cspUpgrade is
	// appended when the public URL is https.
	cspPage = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; " +
		"font-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; frame-src 'self'; " +
		"frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'; " +
		"require-trusted-types-for 'script'; trusted-types sh-sw"
	cspUpgrade = "; upgrade-insecure-requests"
	// cspRestricted is the Content-Security-Policy of API responses, errors,
	// /healthz, robots.txt and the license texts.
	cspRestricted = "default-src 'none'; frame-ancestors 'none'; sandbox"
	// cspWorker is the Content-Security-Policy of the Service Worker scripts.
	cspWorker = "default-src 'none'"
	// cspLogo is the Content-Security-Policy of the logo of the site.
	cspLogo = "default-src 'none'; sandbox"
	// cspFileAttachment and cspFileInline are the Content-Security-Policy
	// of the files of users sent as an attachment and inline.
	cspFileAttachment = "sandbox; default-src 'none'"
	cspFileInline     = "sandbox; default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'"

	permissionsPolicyPage = "camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), " +
		"hid=(), bluetooth=(), midi=(), display-capture=(), clipboard-read=(), clipboard-write=(self), web-share=(self)"

	hstsValue       = "max-age=31536000"
	robotsTagValue  = "noindex, nofollow"
	referrerPolicy  = "no-referrer"
	sameOrigin      = "same-origin"
	crossOrigin     = "cross-origin"
	frameOptionDeny = "DENY"

	cacheNoStore   = "no-store"
	cacheNoCache   = "no-cache"
	cacheImmutable = "public, max-age=31536000, immutable"
	cacheRobots    = "public, max-age=86400"
)

// headerKind selects the security and cache headers of one kind of response.
type headerKind int

const (
	// headersRestricted: API responses, errors, /healthz, robots.txt and the
	// license texts. Every response starts with this kind.
	headersRestricted headerKind = iota
	// headersPage: index.html.
	headersPage
	// headersAsset: the hashed build output under /assets/.
	headersAsset
	// headersStatic: embedded files without a hash in their name (icons,
	// favicon, boot scripts, the manifest).
	headersStatic
	// headersWorker: the Service Worker scripts under /_sw/.
	headersWorker
	// headersLegal: the license texts; the restricted headers with
	// Cache-Control no-cache.
	headersLegal
	// headersFileAttachment: a file of a user sent as an attachment (/dl,
	// the content of a file, a ZIP archive).
	headersFileAttachment
	// headersFileInline: a file of a user shown inline on the site (the
	// preview).
	headersFileInline
	// headersFileHotlink: a file of a user shown inline on any site (/i),
	// with Cache-Control no-store.
	headersFileHotlink
	// headersLogo: the logo of the site under /branding/, whose name holds
	// its hash.
	headersLogo
)

// kindHeaders are the headers that differ between the kinds; applyHeaders
// removes them before it sets the values of a kind.
var kindHeaders = []string{
	"Content-Security-Policy", "X-Frame-Options", "Cross-Origin-Resource-Policy",
	"Cross-Origin-Opener-Policy", "Permissions-Policy", "Cache-Control",
}

// setBaseHeaders sets the headers of every response of the public listener
// and the restricted kind.
func (s site) setBaseHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", referrerPolicy)
	h.Set("X-Robots-Tag", robotsTagValue)
	if s.https {
		h.Set("Strict-Transport-Security", hstsValue)
	}
	s.applyHeaders(h, headersRestricted)
}

// applyHeaders replaces the kind-specific headers of h with those of kind.
func (s site) applyHeaders(h http.Header, kind headerKind) {
	for _, name := range kindHeaders {
		h.Del(name)
	}
	switch kind {
	case headersRestricted, headersLegal:
		h.Set("Content-Security-Policy", cspRestricted)
		h.Set("X-Frame-Options", frameOptionDeny)
		h.Set("Cross-Origin-Resource-Policy", sameOrigin)
		if kind == headersLegal {
			h.Set("Cache-Control", cacheNoCache)
		} else {
			h.Set("Cache-Control", cacheNoStore)
		}
	case headersPage:
		csp := cspPage
		if s.https {
			csp += cspUpgrade
		}
		h.Set("Content-Security-Policy", csp)
		h.Set("Cross-Origin-Opener-Policy", sameOrigin)
		h.Set("Cross-Origin-Resource-Policy", sameOrigin)
		h.Set("X-Frame-Options", frameOptionDeny)
		h.Set("Permissions-Policy", permissionsPolicyPage)
		h.Set("Cache-Control", cacheNoStore)
	case headersAsset:
		h.Set("Cross-Origin-Resource-Policy", sameOrigin)
		h.Set("Cache-Control", cacheImmutable)
	case headersStatic:
		h.Set("Cross-Origin-Resource-Policy", sameOrigin)
		h.Set("Cache-Control", cacheNoCache)
	case headersWorker:
		h.Set("Content-Security-Policy", cspWorker)
		h.Set("Cross-Origin-Resource-Policy", sameOrigin)
		h.Set("Cache-Control", cacheNoCache)
	case headersFileAttachment:
		h.Set("Content-Security-Policy", cspFileAttachment)
		h.Set("Cross-Origin-Resource-Policy", sameOrigin)
		h.Set("Cache-Control", cacheNoStore)
	case headersFileInline:
		h.Set("Content-Security-Policy", cspFileInline)
		h.Set("Cross-Origin-Resource-Policy", sameOrigin)
		h.Set("Cache-Control", cacheNoStore)
	case headersFileHotlink:
		h.Set("Content-Security-Policy", cspFileInline)
		h.Set("Cross-Origin-Resource-Policy", crossOrigin)
		h.Set("Cache-Control", cacheNoStore)
	case headersLogo:
		h.Set("Content-Security-Policy", cspLogo)
		h.Set("Cross-Origin-Resource-Policy", sameOrigin)
		h.Set("Cache-Control", cacheImmutable)
	}
}
