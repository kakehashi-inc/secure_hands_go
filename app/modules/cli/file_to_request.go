package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// maxCommentFileBytes bounds the file of --comment-file; the server checks
// the length of the comment itself.
const maxCommentFileBytes = 64 << 10

// ToRequestFlags send the files of file upload to a file request link, as
// anyone who knows its URL.
type ToRequestFlags struct {
	ToRequest           *string `name:"to-request" placeholder:"URL" help:"Send the files to this file request link, as anyone who knows its URL (needs neither --remote nor an API key); the link decides the owner, the expiration and the encryption"`
	RequestPasswordFile *string `name:"request-password-file" placeholder:"FILE|-" help:"File with the access password of the link on its first line, with --to-request (default: ask on the terminal)"`
	Comment             *string `placeholder:"TEXT" help:"Comment on every file sent, with --to-request"`
	CommentFile         *string `name:"comment-file" placeholder:"FILE|-" help:"File with the comment on every file sent, with --to-request"`
	UploaderTokenFile   *string `name:"uploader-token-file" placeholder:"PATH" help:"File that keeps the token of the person who sent the files, with --to-request: created when missing (readable by you only) and needed by \"request my-files\""`
}

// checkUnused rejects the arguments of a link without --to-request.
func (f *ToRequestFlags) checkUnused() error {
	if f.RequestPasswordFile != nil || f.Comment != nil || f.CommentFile != nil || f.UploaderTokenFile != nil {
		return argumentErrorf("--request-password-file, --comment, --comment-file and --uploader-token-file can be used only with --to-request")
	}
	return nil
}

// linkSettingFlag returns the first argument of c that the link decides
// with --to-request, "" for none.
func (c *FileUploadCmd) linkSettingFlag() string {
	for _, f := range []struct {
		given bool
		name  string
	}{
		{c.Owner.Owner != nil, "--owner"}, {c.Owner.Shared, "--shared"}, {c.Owner.OwnerGroup != nil, "--owner-group"},
		{c.Limits.ExpiresIn != nil, "--expires-in"}, {c.Limits.ExpiresAt != nil, "--expires-at"},
		{c.Limits.NoExpiry, "--no-expiry"}, {c.Limits.Downloads != nil, "--downloads"}, {c.Limits.Unlimited, "--unlimited"},
		{c.PasswordFile != nil, "--password-file"}, {c.ServerEncryption != nil, "--server-encryption"},
	} {
		if f.given {
			return f.name
		}
	}
	return ""
}

// commentArg returns the comment of --comment (text) or --comment-file
// (file: its whole content without one final line ending), and an unset
// value when neither is given.
func commentArg(env *Env, text, file *string) (services.Optional[string], error) {
	var none services.Optional[string]
	switch {
	case text != nil && file != nil:
		return none, argumentErrorf("give only one of --comment and --comment-file")
	case text != nil:
		return services.Value(*text), nil
	case file == nil:
		return none, nil
	}
	var r io.Reader
	if *file == "-" {
		r = env.Stdin
	} else {
		f, err := os.Open(*file)
		if err != nil {
			return none, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", *file, err)
		}
		defer f.Close()
		r = f
	}
	raw, err := io.ReadAll(io.LimitReader(r, maxCommentFileBytes+1))
	if err != nil {
		return none, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", fileLabel(*file), err)
	}
	if len(raw) > maxCommentFileBytes {
		return none, argumentErrorf("%s is too large: a comment has at most %d characters", fileLabel(*file), services.MaxCommentLength)
	}
	s := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	return services.Value(s), nil
}

// uploadRateLimited returns err, or for a session that the link refused
// with 429 rate_limited and a Retry-After longer than maxRetryAfter
// seconds the error that names the wait (ExitExec).
func uploadRateLimited(err error) error {
	status, code, _, retryAfter, ok := failureOf(err)
	if !ok || status != http.StatusTooManyRequests || code != services.CodeRateLimited || retryAfter <= maxRetryAfter {
		return err
	}
	return &modules.ExitError{Code: modules.ExitExec, ErrorCode: code,
		Message: fmt.Sprintf("upload rate limit reached: retry after %d seconds", retryAfter)}
}

// sendToRequest sends the files to the link of --to-request through the
// public routes of its site, as anyone who knows its URL: it unlocks the
// link when it has an access password, checks the number and the sizes of
// the files against the link, keeps the uploader token in
// --uploader-token-file (created before the first upload when missing),
// then sends the files one after the other like the other uploads. On a
// link with end-to-end encryption each file is encrypted on this device
// with a new file key wrapped with the public key of the link, the name
// and the comment sealed with it, and the key kept in the token file. The
// output names each file sent and its ID (--json: every file at the end,
// the dates in the time zone of the OS, as no account gives one).
func (c *FileUploadCmd) sendToRequest(ctx context.Context, env *Env) error {
	if flag := c.linkSettingFlag(); flag != "" {
		return argumentErrorf("%s cannot be used with --to-request: the link decides it", flag)
	}
	if c.Parallel < 0 || c.Parallel > maxParallel {
		return argumentErrorf("--parallel must be 1 to %d", maxParallel)
	}
	sources, err := collectUploads(c.Paths, c.Name)
	if err != nil {
		return err
	}
	comment, err := commentArg(env, c.Request.Comment, c.Request.CommentFile)
	if err != nil {
		return err
	}
	link, err := openPublicLink(env, *c.Request.ToRequest)
	if err != nil {
		return err
	}
	var tokenFile *uploaderTokenFile
	keep := false
	if path := c.Request.UploaderTokenFile; path != nil {
		if tokenFile, err = readUploaderToken(*path, link.server, link.token); err != nil {
			return err
		}
		if tokenFile != nil {
			link.uploader = tokenFile.Token
		}
		keep = tokenFile == nil
	}
	if link.uploader == "" {
		if link.uploader, _, err = security.NewPrefixedToken(security.UploaderTokenPrefix); err != nil {
			return err
		}
	}
	view, err := link.open(ctx, env, c.Request.RequestPasswordFile)
	if err != nil {
		return err
	}
	var linkKey *publicLinkKey
	if view.E2E {
		if linkKey, err = newPublicLinkKey(view.E2EKey); err != nil {
			return err
		}
	}
	sigCtx, stop := interruptContext()
	defer stop()
	cleanup, err := spoolStdin(sigCtx, env, sources)
	defer cleanup()
	if err != nil {
		return err
	}
	if err := checkRequestRoom(view, sources); err != nil {
		return err
	}
	if keep {
		tokenFile = newUploaderToken(link.server, link.token, link.uploader)
		if err := writeUploaderToken(*c.Request.UploaderTokenFile, tokenFile); err != nil {
			return err
		}
	}
	parallel := c.Parallel
	if parallel == 0 {
		parallel = int(settings.Defaults().Int(settings.UploadParallel))
	}
	sender := &chunkSender[services.MyFile]{b: newPublicUploads(link, comment), parallel: parallel}
	files := []services.MyFile{}
	var sendErr error
	for _, src := range sources {
		var f services.MyFile
		name := src.name
		if linkKey == nil {
			f, err = sendSource(sigCtx, sender, src, services.UploadCreate{})
			name = f.Name
		} else {
			var key []byte
			f, key, err = linkKey.send(sigCtx, sender, src, comment.Value)
			if err == nil && tokenFile != nil {
				if kerr := tokenFile.addKey(*c.Request.UploaderTokenFile, f.ID, key); kerr != nil {
					slog.Warn(fmt.Sprintf("the key of file %d cannot be kept: \"request my-files\" cannot open it", f.ID),
						"error", client.ExitErrorOf(kerr).Error())
				}
			}
		}
		if err != nil {
			sendErr = uploadRateLimited(err)
			break
		}
		files = append(files, f)
		env.Text("Sent %s (ID %d) to the link.", localFileName(name), f.ID)
		env.Quiet(idText(f.ID))
	}
	if env.Mode == modules.OutputJSON && (len(files) > 0 || sendErr == nil) {
		if err := env.JSONAt(files, time.Local); err != nil {
			return err
		}
	}
	return sendErr
}

// publicLinkKey is the public key of a link with end-to-end encryption.
type publicLinkKey struct {
	id  int64
	key []byte
}

// newPublicLinkKey returns the public key of the view of a link with
// end-to-end encryption; a view without one is an ExitError with ExitExec.
func newPublicLinkKey(k *services.PublicRequestKey) (*publicLinkKey, error) {
	if k == nil {
		return nil, modules.NewExitError(modules.ExitExec, "the link has end-to-end encryption but no key; its owner makes one")
	}
	pub, err := decodeB64(k.PublicKey)
	if err != nil {
		return nil, err
	}
	if _, err := encryption.ParseE2EPublicKey(pub); err != nil {
		return nil, e2eFailure("the key of the link", err)
	}
	return &publicLinkKey{id: k.RequestKeyID, key: pub}, nil
}

// send encrypts the file of src on this device with a new file key,
// wrapped with the key of the link, and sends it with the name and the
// comment sealed. It returns the file and its file key.
func (k *publicLinkKey) send(ctx context.Context, s *chunkSender[services.MyFile], src uploadSource, comment string) (services.MyFile, []byte, error) {
	file, err := os.Open(src.path)
	if err != nil {
		return services.MyFile{}, nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", src.path, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return services.MyFile{}, nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", src.path, err)
	}
	f, err := newE2EFile()
	if err != nil {
		return services.MyFile{}, nil, err
	}
	meta, err := f.meta(src.name, info.Size())
	if err != nil {
		return services.MyFile{}, nil, err
	}
	note, err := f.comment(comment)
	if err != nil {
		return services.MyFile{}, nil, err
	}
	wrapped, err := encryption.SealE2EForPublicKey(encryption.E2EPurposeRequestFileKey, k.key, f.key)
	if err != nil {
		return services.MyFile{}, nil, e2eFailure("the key of the link", err)
	}
	ct := f.ciphertext(file, info.Size())
	in := services.UploadCreate{Size: services.Value(ct.Size()), E2E: services.Value(services.UploadE2E{
		Header: services.Value(encodeB64(f.header)), Meta: services.Value(encodeB64(meta)),
		WrappedKey: services.Value(encodeB64(wrapped)), RequestKeyID: services.Value(k.id), Comment: services.Value(encodeB64(note)),
	})}
	out, err := s.send(ctx, in, ct, ct.Size())
	return out, f.key, err
}

// checkRequestRoom checks sources against the link of view: no more files
// than it still accepts and none larger than its largest file. Each
// failure is an ExitError with ExitArgument.
func checkRequestRoom(view services.PublicRequestView, sources []uploadSource) error {
	if view.RemainingFiles != nil && *view.RemainingFiles < int64(len(sources)) {
		return argumentErrorf("the link accepts %d more file(s); %d were given", *view.RemainingFiles, len(sources))
	}
	for _, src := range sources {
		info, err := os.Stat(src.path)
		if err != nil {
			return modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", src.path, err)
		}
		size := info.Size()
		if view.E2E {
			size = encryption.SHC1StoredSize(size, encryption.SHC1ChunkSize)
		}
		if view.MaxFileBytes > 0 && size > view.MaxFileBytes {
			return argumentErrorf("%s is larger than the largest file that the link accepts (%s)", src.name,
				formatBytes(uint64(view.MaxFileBytes)))
		}
	}
	return nil
}
