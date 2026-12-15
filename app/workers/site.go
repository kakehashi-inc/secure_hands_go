package workers

import (
	"fmt"
	"net/url"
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
