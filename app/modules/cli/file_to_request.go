package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"secure_hands/app/modules"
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
// then sends the files one after the other like the other uploads. The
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
	keep := false
	if path := c.Request.UploaderTokenFile; path != nil {
		token, found, err := readUploaderToken(*path, link.server, link.token)
		if err != nil {
			return err
		}
		link.uploader, keep = token, !found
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
	if view.E2E {
		return argumentErrorf("%s", e2eRequestMessage)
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
		if err := writeUploaderToken(*c.Request.UploaderTokenFile, link.server, link.token, link.uploader); err != nil {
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
		f, err := sendSource(sigCtx, sender, src, services.UploadCreate{})
		if err != nil {
			sendErr = uploadRateLimited(err)
			break
		}
		files = append(files, f)
		env.Text("Sent %s (ID %d) to the link.", f.Name, f.ID)
		env.Quiet(idText(f.ID))
	}
	if env.Mode == modules.OutputJSON && (len(files) > 0 || sendErr == nil) {
		if err := env.JSONAt(files, time.Local); err != nil {
			return err
		}
	}
	return sendErr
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
		if view.MaxFileBytes > 0 && info.Size() > view.MaxFileBytes {
			return argumentErrorf("%s is larger than the largest file that the link accepts (%s)", src.name,
				formatBytes(uint64(view.MaxFileBytes)))
		}
	}
	return nil
}
