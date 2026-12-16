package cli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

// Headers of the public routes of the links.
const (
	headerAcceptance  = "X-SH-Acceptance-Token"
	headerUploader    = "X-SH-Uploader"
	headerUploadToken = "X-SH-Upload-Token"
)

// uploaderTokenVersion is the version of the uploader token files.
const uploaderTokenVersion = 1

// Messages of the public operations of the links.
const (
	requestPasswordAsk = "the link needs its access password: pass --request-password-file or run on a terminal"
)

// requestLink reads the URL of a file request link (<public URL>/r/TOKEN)
// and returns the public URL of its site and its token.
func requestLink(link string) (*url.URL, string, error) {
	bad := argumentErrorf("invalid link %q: give the URL of a file request link (.../r/...)", link)
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, "", bad
	}
	i := strings.LastIndex(u.Path, "/r/")
	if i < 0 {
		return nil, "", bad
	}
	token, ok := security.ParseLinkToken(strings.TrimSuffix(u.Path[i+len("/r/"):], "/"))
	if !ok {
		return nil, "", bad
	}
	server, err := client.ParseServerURL(u.Scheme + "://" + u.Host + u.Path[:i])
	if err != nil {
		return nil, "", bad
	}
	return server, token, nil
}

// uploaderTokenFile is the content of an uploader token file: the token
// that identifies the person who sent files to one link, the link it
// belongs to (the origin of the public URL of its site and the SHA-256 of
// the token of the link) and, for a link with end-to-end encryption, the
// file key of each file sent (base64url by file ID).
type uploaderTokenFile struct {
	Version int               `json:"version"`
	Origin  string            `json:"origin"`
	Request string            `json:"request"`
	Token   string            `json:"token"`
	Keys    map[string]string `json:"keys,omitempty"`
}

// fileKey returns the file key of the file id kept in the token file, nil
// for none; a key that is not 32 bytes of base64url is an ExitError with
// ExitArgument.
func (f *uploaderTokenFile) fileKey(id int64, path string) ([]byte, error) {
	v, ok := f.Keys[strconv.FormatInt(id, 10)]
	if !ok {
		return nil, nil
	}
	key, err := encryption.ParseLinkKey(v)
	if err != nil {
		return nil, argumentErrorf("the key of file %d in %s is damaged", id, path)
	}
	return key, nil
}

// linkIdentity returns the origin and the hash of the link of server and
// token, as an uploader token file records them.
func linkIdentity(server *url.URL, token string) (origin, hash string) {
	return server.Scheme + "://" + strings.ToLower(server.Host), security.TokenHash(token)
}

// readUploaderToken returns the uploader token file at path for the link
// of server and token, and nil when the file does not exist. A file that
// cannot be read is an ExitError with ExitFileIO; one that holds no token,
// or the token of another link, one with ExitArgument.
func readUploaderToken(path string, server *url.URL, token string) (*uploaderTokenFile, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", path, err)
	}
	var f uploaderTokenFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Version != uploaderTokenVersion ||
		!security.ValidPrefixedToken(security.UploaderTokenPrefix, f.Token) {
		return nil, argumentErrorf("%s is not an uploader token file", path)
	}
	origin, hash := linkIdentity(server, token)
	if f.Origin != origin || f.Request != hash {
		return nil, argumentErrorf("the uploader token file %s belongs to another link", path)
	}
	return &f, nil
}

// newUploaderToken returns the content of a new uploader token file with
// the uploader token uploader of the link of server and token.
func newUploaderToken(server *url.URL, token, uploader string) *uploaderTokenFile {
	origin, hash := linkIdentity(server, token)
	return &uploaderTokenFile{Version: uploaderTokenVersion, Origin: origin, Request: hash, Token: uploader}
}

// addKey records the file key of the file id in f and rewrites the file
// at path, readable by its owner only.
func (f *uploaderTokenFile) addKey(path string, id int64, key []byte) error {
	if f.Keys == nil {
		f.Keys = map[string]string{}
	}
	f.Keys[strconv.FormatInt(id, 10)] = encryption.EncodeLinkKey(key)
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return writePrivateFile(path, append(raw, '\n'))
}

// writeUploaderToken creates the file at path, readable by its owner only,
// with the content f. An existing file is not replaced.
func writeUploaderToken(path string, f *uploaderTokenFile) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	_, werr := out.Write(append(raw, '\n'))
	if cerr := out.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(path)
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, werr)
	}
	return nil
}

// publicLink is a file request link reached through the public routes of
// its site, with the uploader token and the acceptance token that its
// requests carry.
type publicLink struct {
	client *client.Client
	server *url.URL
	token  string
	// uploader is the uploader token; "" for none.
	uploader string
	// acceptance is the acceptance token once the link is unlocked; the
	// answers renew it.
	mu         sync.Mutex
	acceptance string
}

// openPublicLink returns the link of the URL link, reached with the public
// client of env.
func openPublicLink(env *Env, link string) (*publicLink, error) {
	server, token, err := requestLink(link)
	if err != nil {
		return nil, err
	}
	c, err := OpenPublicClient(env, server)
	if err != nil {
		return nil, err
	}
	return &publicLink{client: c, server: server, token: token}, nil
}

// path returns the path of the public routes of the link with suffix.
func (p *publicLink) path(suffix string) string {
	return "/public/requests/" + p.token + suffix
}

// do sends req with the uploader token and the acceptance token, and keeps
// the acceptance token that the answer renews.
func (p *publicLink) do(ctx context.Context, req client.Request, out any) (*client.Response, error) {
	req.Header = p.header(req.Header)
	resp, err := p.client.Do(ctx, req, out)
	if err == nil {
		if a := resp.Header.Get(headerAcceptance); a != "" {
			p.mu.Lock()
			p.acceptance = a
			p.mu.Unlock()
		}
	}
	return resp, err
}

// header returns h (a new header when nil) with the uploader token and the
// acceptance token.
func (p *publicLink) header(h http.Header) http.Header {
	if h == nil {
		h = http.Header{}
	}
	if p.uploader != "" {
		h.Set(headerUploader, p.uploader)
	}
	p.mu.Lock()
	if p.acceptance != "" {
		h.Set(headerAcceptance, p.acceptance)
	}
	p.mu.Unlock()
	return h
}

// open reads the public view of the link, first unlocking it with the
// access password from passwordFile or the terminal when the link has one.
func (p *publicLink) open(ctx context.Context, env *Env, passwordFile *string) (services.PublicRequestView, error) {
	var view services.PublicRequestView
	if _, err := p.do(ctx, client.Request{Method: http.MethodGet, Path: p.path("")}, &view); err != nil {
		return view, err
	}
	if view.PasswordRequired {
		if err := p.unlock(ctx, env, passwordFile); err != nil {
			return view, err
		}
		view = services.PublicRequestView{}
		if _, err := p.do(ctx, client.Request{Method: http.MethodGet, Path: p.path("")}, &view); err != nil {
			return view, err
		}
	}
	return view, nil
}

// unlock sends the access password, from passwordFile or the terminal, and
// keeps the acceptance token of the answer.
func (p *publicLink) unlock(ctx context.Context, env *Env, passwordFile *string) error {
	var password string
	switch {
	case passwordFile != nil:
		pw, err := readPasswordFile(env, *passwordFile)
		if err != nil {
			return err
		}
		password = pw
	case env.Interactive():
		pw, err := env.askSecret("Access password of the link: ")
		if err != nil {
			return cancelled(err)
		}
		password = pw
	default:
		return argumentErrorf("%s", requestPasswordAsk)
	}
	var out services.RequestUnlocked
	body := map[string]string{"password": password}
	if _, err := p.client.Do(ctx, client.Request{Method: http.MethodPost, Path: p.path("/unlock"), Body: body}, &out); err != nil {
		return err
	}
	p.mu.Lock()
	p.acceptance = out.AcceptanceToken
	p.mu.Unlock()
	return nil
}

// publicUploads sends files to a link through its public upload sessions,
// with comment on each; the write token of each session is kept by its id.
type publicUploads struct {
	link    *publicLink
	comment services.Optional[string]
	mu      sync.Mutex
	tokens  map[string]string
}

// newPublicUploads returns the sender of files to link with comment.
func newPublicUploads(link *publicLink, comment services.Optional[string]) *publicUploads {
	return &publicUploads{link: link, comment: comment, tokens: map[string]string{}}
}

// sessionRequest returns the request method on the public session id
// with suffix, carrying its write token.
func (u *publicUploads) sessionRequest(method, id, suffix string) client.Request {
	u.mu.Lock()
	token := u.tokens[id]
	u.mu.Unlock()
	return client.Request{Method: method, Path: "/public" + uploadPath(id, suffix), Header: http.Header{headerUploadToken: {token}}}
}

// CreateUpload creates a session of the link for the name, the size and
// the content type of in, with the comment of u; an end-to-end encrypted
// upload carries the e2e member of in, its comment sealed in it.
func (u *publicUploads) CreateUpload(ctx context.Context, in services.UploadCreate) (services.UploadCreated, error) {
	body := services.PublicUploadCreate{Name: in.Name, Size: in.Size, ContentType: in.ContentType, Comment: u.comment, E2E: in.E2E}
	if in.E2E.Present() {
		body.Comment = services.Optional[string]{}
	}
	var out services.UploadCreated
	if _, err := u.link.do(ctx, client.Request{Method: http.MethodPost, Path: u.link.path("/uploads"), Body: &body}, &out); err != nil {
		return out, err
	}
	u.mu.Lock()
	u.tokens[out.ID] = out.UploadToken
	u.mu.Unlock()
	return out, nil
}

func (u *publicUploads) PutChunk(ctx context.Context, id string, index int64, body io.Reader, length int64, sum []byte) error {
	req := u.sessionRequest(http.MethodPut, id, "/chunks/"+strconv.FormatInt(index, 10))
	req.Raw, req.RawLength = body, length
	req.Header.Set("Content-Digest", contentDigest(sum))
	_, err := u.link.client.Do(ctx, req, nil)
	return err
}

// CompleteUpload waits up to completeWait for the answer.
func (u *publicUploads) CompleteUpload(ctx context.Context, id string) (services.MyFile, error) {
	ctx, cancel := context.WithTimeout(ctx, completeWait)
	defer cancel()
	var f services.MyFile
	_, err := u.link.client.Do(ctx, u.sessionRequest(http.MethodPost, id, "/complete"), &f)
	return f, err
}

func (u *publicUploads) GetUpload(ctx context.Context, id string) (services.UploadSession, error) {
	var out services.UploadSession
	_, err := u.link.client.Do(ctx, u.sessionRequest(http.MethodGet, id, ""), &out)
	return out, err
}

func (u *publicUploads) AbortUpload(ctx context.Context, id string) error {
	_, err := u.link.client.Do(ctx, u.sessionRequest(http.MethodDelete, id, ""), nil)
	return err
}
