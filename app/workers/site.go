package workers

import (
	"fmt"
	"net/http"
	"net/url"

	"secure_hands/app/modules/services"
)

// site holds the values that the public URL saved at start decides for the
// whole run: the origin that cross-origin checks trust, the base path that
// every route lives under, and whether browsers reach the site over HTTPS
// (HSTS and upgrade-insecure-requests).
type site struct {
	publicURL string
	// origin is "scheme://host[:port]" without the default port.
	origin string
	// basePath is the path of the public URL without the trailing "/", or ""
	// when the site is at the root.
	basePath string
	https    bool
}

// newSite returns the site of a normalized public URL (see the server.public_url
// setting): lower-case scheme and host, no default port, no trailing "/".
func newSite(publicURL string) (site, error) {
	u, err := url.Parse(publicURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return site{}, fmt.Errorf("invalid public URL %q", publicURL)
	}
	return site{
		publicURL: publicURL,
		origin:    u.Scheme + "://" + u.Host,
		basePath:  u.Path,
		https:     u.Scheme == "https",
	}, nil
}

// path returns p (which starts with "/") under the base path.
func (s site) path(p string) string {
	return s.basePath + p
}

// sessionCookieName returns the name of the session cookie:
// __Host-sh_session for HTTPS at the root, __Secure-sh_session for HTTPS
// under a base path and sh_session for plain HTTP.
func (s site) sessionCookieName() string {
	return s.cookiePrefix() + "sh_session"
}

// cookiePrefix returns the prefix of the names of the cookies of the site:
// __Host- over HTTPS at the root, __Secure- over HTTPS under a base path,
// none over HTTP.
func (s site) cookiePrefix() string {
	switch {
	case s.https && s.basePath == "":
		return "__Host-"
	case s.https:
		return "__Secure-"
	}
	return ""
}

// uploaderCookieName returns the name of the uploader cookie of the file
// request link with the URL token.
func (s site) uploaderCookieName(token string) string {
	return s.cookiePrefix() + services.UploaderCookieName(token)
}

// uploaderCookie returns the uploader cookie of the link with the URL token
// holding value: HttpOnly, SameSite=Strict, without Domain, on the base
// path, Secure over HTTPS, kept services.UploaderCookieSeconds.
func (s site) uploaderCookie(token, value string) *http.Cookie {
	return &http.Cookie{
		Name: s.uploaderCookieName(token), Value: value, Path: s.basePath + "/",
		MaxAge: services.UploaderCookieSeconds, Secure: s.https, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
}

// sessionCookie returns the session cookie holding value for maxAge
// seconds; with 0 the browser drops the cookie when it is closed, and a
// negative maxAge deletes the cookie. It is HttpOnly,
// SameSite=Strict, without Domain, on the base path, and Secure over HTTPS.
func (s site) sessionCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     s.sessionCookieName(),
		Value:    value,
		Path:     s.basePath + "/",
		MaxAge:   maxAge,
		Secure:   s.https,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
}
