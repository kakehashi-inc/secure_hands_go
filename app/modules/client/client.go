// Package client is the HTTP client of the CLI: the remote mode, which runs
// the commands through the API of a server with an API key, and the public
// operations, which use the public routes of a site without one. Requests
// and answers use the bodies of the services package, the same values that
// the local mode passes to the operations.
package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// APIPath is the path of the API under the public URL of a site.
const APIPath = "/api/v1"

// RequestTimeout bounds one request of the API that has no deadline of its
// own: connecting, sending and reading the whole answer.
const RequestTimeout = 60 * time.Second

// maxAnswerBytes caps the body of an answer that the client reads.
const maxAnswerBytes = 16 << 20

// Messages of the plain HTTP rule.
const (
	// RefuseHTTPMessage refuses plain HTTP to a host that is not a loopback
	// address.
	RefuseHTTPMessage = "refusing to send credentials over plain HTTP to a non-loopback host: pass --allow-http to accept the risk"
	// HTTPWarning is the WARN of every run that sends over plain HTTP to a
	// host that is not a loopback address.
	HTTPWarning = "sending the API key and passwords over plain HTTP to a non-loopback host"
)

// ParseServerURL returns the public URL of a site in its normalized form
// (the rules of the setting server.public_url): http or https, a host, an
// optional port and path, without user information, query or fragment.
func ParseServerURL(raw string) (*url.URL, error) {
	norm, err := settings.NormalizeValue(settings.ServerPublicURL, raw)
	if err != nil {
		var fe *settings.FieldError
		if errors.As(err, &fe) {
			return nil, errors.New(fe.Message)
		}
		return nil, err
	}
	return url.Parse(norm)
}

// IsLoopbackHost reports whether the host of a URL (without the port) is
// localhost, an address in 127.0.0.0/8 or ::1.
func IsLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if err != nil || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	return (addr.Is4() && addr.As4()[0] == 127) || addr == netip.IPv6Loopback()
}

// CheckScheme applies the plain HTTP rule to server: https and a loopback
// host are accepted; any other http is refused (ExitArgument) unless
// allowHTTP is set, and then reported with the WARN HTTPWarning.
func CheckScheme(server *url.URL, allowHTTP bool) error {
	if server.Scheme != "http" || IsLoopbackHost(server.Hostname()) {
		return nil
	}
	if !allowHTTP {
		return modules.NewExitError(modules.ExitArgument, RefuseHTTPMessage)
	}
	slog.Warn(HTTPWarning)
	return nil
}

// LoadCAPool returns the system certificate authorities with those of the
// PEM file at path added.
func LoadCAPool(path string) (*x509.CertPool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(raw) {
		return nil, errors.New("no PEM certificate in the file")
	}
	return pool, nil
}

// Options configure a Client.
type Options struct {
	// Server is the public URL of the site (ParseServerURL).
	Server *url.URL
	// APIKey is sent as the Bearer token; empty for the public operations.
	APIKey string
	// RootCAs are the certificate authorities of HTTPS; nil for the
	// system ones.
	RootCAs *x509.CertPool
	// AllowHTTP accepts plain HTTP to a host that is not a loopback
	// address (CheckScheme).
	AllowHTTP bool
	// Transport sends the requests; nil for the network.
	Transport http.RoundTripper
}

// Client sends requests to the API of one site.
type Client struct {
	server *url.URL
	apiKey string
	http   *http.Client
}

// New returns a client of opts.Server after applying the plain HTTP rule
// (CheckScheme). Redirects are not followed: the API never redirects, and
// following one could send the API key elsewhere.
func New(opts Options) (*Client, error) {
	if err := CheckScheme(opts.Server, opts.AllowHTTP); err != nil {
		return nil, err
	}
	rt := opts.Transport
	if rt == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{RootCAs: opts.RootCAs, MinVersion: tls.VersionTLS12}
		rt = tr
	}
	return &Client{
		server: opts.Server,
		apiKey: opts.APIKey,
		http: &http.Client{
			Transport:     rt,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Server returns the public URL of the site of c.
func (c *Client) Server() *url.URL {
	return c.server
}

// auxiliaryKey marks the context of a request that the client parts make
// for nearly every command (resolving users and groups, the account of the
// key owner, the version of the server).
type auxiliaryKey struct{}

// Auxiliary returns ctx marked for the auxiliary requests.
func Auxiliary(ctx context.Context) context.Context {
	return context.WithValue(ctx, auxiliaryKey{}, true)
}

// IsAuxiliary reports whether ctx is marked by Auxiliary.
func IsAuxiliary(ctx context.Context) bool {
	v, _ := ctx.Value(auxiliaryKey{}).(bool)
	return v
}

// Request is one request of the API.
type Request struct {
	Method string
	// Path is the path under APIPath, such as "/users/3".
	Path string
	// SitePath, when set, is the path under the public URL of the site of
	// a route outside the API, such as "/dl/<token>"; Path is then unused.
	SitePath string
	Query    url.Values
	// Body is marshaled as the JSON body; nil for none. Absent members of
	// the services bodies (services.Optional) are left out.
	Body any
	// Raw, when not nil, is sent as the body instead of Body, as
	// application/octet-stream (unless Header names another Content-Type)
	// of RawLength bytes. A request with a Raw body ends when no byte moved
	// for RequestTimeout, however long the whole transfer takes.
	Raw       io.Reader
	RawLength int64
	// Header holds more request headers, which replace the headers of the
	// same name that the client sets; nil for none.
	Header http.Header
	// IfMatch is the If-Match header; "" for none.
	IfMatch string
	// Reauth is sent in the X-SH-Reauth header; nil for none.
	Reauth *services.Reauth
}

// Response is the answer of a successful request.
type Response struct {
	Status int
	Header http.Header
}

// ETag returns the row version of the ETag header, or 0 without one.
func (r *Response) ETag() int64 {
	v, err := strconv.ParseInt(strings.Trim(r.Header.Get("ETag"), `"`), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// Do sends req and decodes a successful JSON answer into out (nil to
// discard it; a *[]byte receives the body as it is). Unknown members of the
// answer are ignored. Failures are an *APIError for an error answer, an
// ExitError with ExitTimeout when the request did not finish in time
// (RequestTimeout without a deadline of ctx) and ExitExec when the server
// could not be reached or answered something that is not the API. An answer
// that shows the server lacks the operation (405, or 404 with reason
// no_route) becomes an ExitError with ExitExec that names the version of
// the server.
func (c *Client) Do(ctx context.Context, req Request, out any) (*Response, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		if req.Raw != nil {
			var idle *idleTimer
			ctx, idle, cancel = withIdleTimeout(ctx, RequestTimeout)
			req.Raw = &progressReader{r: req.Raw, kick: idle.kick}
		} else {
			ctx, cancel = context.WithTimeout(ctx, RequestTimeout)
		}
		defer cancel()
	}
	resp, body, err := c.send(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := decodeError(resp, body)
		if apiErr.missingOperation() {
			return nil, c.unsupported(ctx)
		}
		return nil, apiErr
	}
	if out != nil && len(body) > 0 {
		if raw, ok := out.(*[]byte); ok {
			*raw = body
		} else if err := json.Unmarshal(body, out); err != nil {
			return nil, modules.NewExitErrorf(modules.ExitExec, "the server sent an answer that cannot be read: %v", err)
		}
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header}, nil
}

// send sends req and reads the whole answer.
func (c *Client) send(ctx context.Context, req Request) (*http.Response, []byte, error) {
	resp, err := c.open(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := readAnswer(ctx, c, resp)
	if err != nil {
		return nil, nil, err
	}
	return resp, data, nil
}

// open sends req and returns the answer with its body still to be read. A
// redirect is an ExitError with ExitExec.
func (c *Client) open(ctx context.Context, req Request) (*http.Response, error) {
	u := *c.server
	if req.SitePath != "" {
		u.Path = strings.TrimSuffix(u.Path, "/") + req.SitePath
	} else {
		u.Path = strings.TrimSuffix(u.Path, "/") + APIPath + req.Path
	}
	u.RawPath = ""
	if len(req.Query) > 0 {
		u.RawQuery = req.Query.Encode()
	}
	var body io.Reader
	switch {
	case req.Raw != nil:
		body = req.Raw
	case req.Body != nil:
		raw, err := json.Marshal(req.Body, json.OmitZeroStructFields(true))
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	hr, err := http.NewRequestWithContext(ctx, req.Method, u.String(), body)
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Accept", "application/json")
	hr.Header.Set("User-Agent", modules.AppName+"/"+modules.AppVersion)
	switch {
	case req.Raw != nil:
		hr.Header.Set("Content-Type", "application/octet-stream")
		hr.ContentLength = req.RawLength
		if req.RawLength == 0 {
			hr.Body = http.NoBody
		}
	case req.Body != nil:
		hr.Header.Set("Content-Type", "application/json")
	}
	for name, values := range req.Header {
		hr.Header.Del(name)
		for _, v := range values {
			hr.Header.Add(name, v)
		}
	}
	if c.apiKey != "" {
		hr.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	if req.IfMatch != "" {
		hr.Header.Set("If-Match", req.IfMatch)
	}
	if req.Reauth != nil {
		raw, err := json.Marshal(req.Reauth, json.OmitZeroStructFields(true))
		if err != nil {
			return nil, err
		}
		hr.Header.Set("X-SH-Reauth", base64.RawURLEncoding.EncodeToString(raw))
	}
	resp, err := c.http.Do(hr)
	if err != nil {
		return nil, c.transportError(ctx, err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		resp.Body.Close()
		return nil, modules.NewExitErrorf(modules.ExitExec,
			"the server answered with a redirect to %q: use the public URL of the site", resp.Header.Get("Location"))
	}
	return resp, nil
}

// readAnswer reads the body of resp, at most maxAnswerBytes.
func readAnswer(ctx context.Context, c *Client, resp *http.Response) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	if err != nil {
		return nil, c.transportError(ctx, err)
	}
	if len(data) > maxAnswerBytes {
		return nil, modules.NewExitErrorf(modules.ExitExec, "the answer of the server is larger than %d bytes", maxAnswerBytes)
	}
	return data, nil
}

// transportError converts a failed exchange into a *TransportError: a
// deadline or a network timeout is ExitTimeout, anything else ExitExec. A
// certificate that cannot be verified is an ExitError, since sending again
// does not help.
func (c *Client) transportError(ctx context.Context, err error) error {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || (errors.As(err, &netErr) && netErr.Timeout()) {
		return &TransportError{Exit: &modules.ExitError{Code: modules.ExitTimeout,
			Message: fmt.Sprintf("the server %s did not answer in time", c.server)}}
	}
	var unknownCA x509.UnknownAuthorityError
	if errors.As(err, &unknownCA) {
		return modules.NewExitErrorf(modules.ExitExec,
			"cannot verify the certificate of %s: %v; pass the certificate authority with --ca-file", c.server, err)
	}
	return &TransportError{Exit: modules.NewExitErrorf(modules.ExitExec, "cannot reach %s: %v", c.server, err)}
}

// unsupported returns the error of an operation that the server lacks, with
// the version from GET /system/info.
func (c *Client) unsupported(ctx context.Context) error {
	version := "unknown"
	resp, body, err := c.send(Auxiliary(ctx), Request{Method: http.MethodGet, Path: "/system/info"})
	var info services.SystemInfo
	if err == nil && resp.StatusCode == http.StatusOK && json.Unmarshal(body, &info) == nil && info.Version != "" {
		version = info.Version
	}
	return modules.NewExitErrorf(modules.ExitExec, "the server (version %s) does not support this operation; update the server", version)
}

// SystemInfo returns the version of the server and of its API
// (GET /system/info).
func (c *Client) SystemInfo(ctx context.Context) (services.SystemInfo, error) {
	var info services.SystemInfo
	_, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/system/info"}, &info)
	return info, err
}
