package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// Messages of the transfers.
const (
	keyInArgumentMessage = "pass a link that contains a key with --url-file, not as an argument"
	downloadStopped      = "download interrupted; nothing was written"
	// spoolInterruptedMessage ends an upload interrupted while the
	// standard input is read, before anything is sent.
	spoolInterruptedMessage = "upload interrupted; nothing was sent"
)

// interruptContext returns a context that ends on Ctrl+C or SIGTERM, and
// the function that stops listening for them.
func interruptContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// uploadSource is one file to send: its path ("-" for the standard input)
// and the name it gets.
type uploadSource struct {
	path string
	name string
}

// collectUploads returns the files of paths to send, named name when it is
// given. Directories are skipped with a WARN; the standard input needs
// name. No file left, more than services.MaxFilesPerUpload files and name
// with several files are ExitErrors with ExitArgument; a path that cannot
// be read one with ExitFileIO.
func collectUploads(paths []string, name *string) ([]uploadSource, error) {
	var out []uploadSource
	dirs := 0
	for _, p := range paths {
		if p == "-" {
			if name == nil {
				return nil, argumentErrorf("give --name for the file of the standard input")
			}
			out = append(out, uploadSource{path: p, name: *name})
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", p, err)
		}
		switch {
		case info.IsDir():
			dirs++
			continue
		case !info.Mode().IsRegular():
			return nil, argumentErrorf("%s is not a regular file", p)
		}
		n := filepath.Base(p)
		if name != nil {
			n = *name
		}
		out = append(out, uploadSource{path: p, name: n})
	}
	if dirs > 0 {
		slog.Warn(fmt.Sprintf("skipped %d directories: folders are not supported", dirs))
	}
	switch {
	case len(out) == 0:
		return nil, argumentErrorf("no files to send")
	case len(out) > services.MaxFilesPerUpload:
		return nil, argumentErrorf("give at most %d files at once", services.MaxFilesPerUpload)
	case name != nil && len(out) > 1:
		return nil, argumentErrorf("--name can be used only with one file")
	}
	return out, nil
}

// spoolStdin copies the standard input of env into a private temporary
// file for the source "-" of sources, so that its chunks can be read
// again, and returns the function that removes the file. When ctx ends
// during the copy, the file is removed at once and the result is an
// ExitError with ExitExec.
func spoolStdin(ctx context.Context, env *Env, sources []uploadSource) (func(), error) {
	for i := range sources {
		if sources[i].path != "-" {
			continue
		}
		tmp, err := os.CreateTemp("", modules.AppName+"-upload-*")
		if err != nil {
			return func() {}, modules.NewExitErrorf(modules.ExitFileIO, "cannot create a temporary file: %v", err)
		}
		remove := func() {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
		copied := make(chan error, 1)
		go func() {
			_, err := io.Copy(tmp, env.Stdin)
			copied <- err
		}()
		select {
		case err := <-copied:
			if err != nil {
				remove()
				return func() {}, modules.NewExitErrorf(modules.ExitFileIO, "cannot read the standard input: %v", err)
			}
		case <-ctx.Done():
			remove()
			return func() {}, modules.NewExitError(modules.ExitExec, spoolInterruptedMessage)
		}
		sources[i].path = tmp.Name()
		return remove, nil
	}
	return func() {}, nil
}

// newChunkSender returns the sender of b with parallel chunks at once; 0
// takes limits.parallel of the site values of b (the setting
// upload.parallel), or the default of the setting when the site gives a
// number out of 1 to maxParallel.
func newChunkSender(ctx context.Context, b Backend, parallel int) (*chunkSender[services.File], error) {
	if parallel < 0 || parallel > maxParallel {
		return nil, argumentErrorf("--parallel must be 1 to %d", maxParallel)
	}
	if parallel == 0 {
		cfg, err := b.SystemConfig(ctx)
		if err != nil {
			return nil, err
		}
		parallel = int(cfg.Limits.Parallel)
		if parallel < 1 || parallel > maxParallel {
			parallel = int(settings.Defaults().Int(settings.UploadParallel))
		}
	}
	return &chunkSender[services.File]{b: b, parallel: parallel}, nil
}

// sendSource sends the file of src with the options of in, named src.name
// unless in has a name, with the content type of its extension.
func sendSource[T any](ctx context.Context, s *chunkSender[T], src uploadSource, in services.UploadCreate) (T, error) {
	var zero T
	f, err := os.Open(src.path)
	if err != nil {
		return zero, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", src.path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return zero, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", src.path, err)
	}
	if !in.Name.Present() {
		in.Name = services.Value(src.name)
	}
	in.Size = services.Value(info.Size())
	if mt, _, err := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(src.name))); err == nil {
		in.ContentType = services.Value(mt)
	}
	return s.send(ctx, in, f, info.Size())
}

// FileUploadCmd sends files.
type FileUploadCmd struct {
	Paths            []string       `arg:"" name:"path" placeholder:"PATH" help:"Files to send, or - for the standard input (with --name); directories are skipped"`
	Owner            OwnerFlags     `embed:""`
	Name             *string        `placeholder:"NAME" help:"Name of the file (one file only; required for the standard input)"`
	Limits           FileLimitFlags `embed:""`
	PasswordFile     *string        `name:"password-file" placeholder:"FILE|-" help:"File with the download password on its first line"`
	ServerEncryption *bool          `name:"server-encryption" negatable:"" help:"Encrypt the files on the server, or not (default: the policy of the site)"`
	Parallel         int            `placeholder:"N" help:"Chunks sent at once: 1 to 4 (default: the setting upload.parallel)"`
	E2E              E2EUploadFlags `embed:""`
	Request          ToRequestFlags `embed:""`
}

func (c *FileUploadCmd) stdinArgs() []*string {
	out := []*string{c.PasswordFile, c.Request.RequestPasswordFile, c.Request.CommentFile, c.E2E.Unlock.PassphraseFile, c.E2E.Unlock.RecoveryKeyFile}
	for i := range c.Paths {
		out = append(out, &c.Paths[i])
	}
	return out
}

// modeRule makes the upload to a file request link a public operation,
// which needs neither --remote nor an API key; the other uploads run in
// both modes.
func (c *FileUploadCmd) modeRule() modeRule {
	if c.Request.ToRequest != nil {
		return publicOperation
	}
	return bothModes
}

// Run sends the files one after the other, each in chunks, and prints the
// download link of each as it completes (--json: every file at the end).
// The expiration and the download limit are required. An interrupted
// upload is cancelled and ends the command. With --e2e the files are
// encrypted on this device and the links carry their keys (sendE2E). With
// --to-request the files go to the link instead (sendToRequest).
func (c *FileUploadCmd) Run(env *Env) error {
	ctx := context.Background()
	if c.Request.ToRequest != nil {
		if c.E2E.E2E || c.E2E.NoOwnerCopy || c.E2E.URLOut != nil || c.E2E.Unlock.given() {
			return argumentErrorf("--to-request follows the encryption of the link: --e2e and its arguments cannot be used with it")
		}
		return c.sendToRequest(ctx, env)
	}
	if err := c.Request.checkUnused(); err != nil {
		return err
	}
	if err := c.Limits.check(true); err != nil {
		return err
	}
	if err := c.E2E.check(env.Conn.Remote); err != nil {
		return err
	}
	if c.E2E.E2E && c.ServerEncryption != nil {
		return argumentErrorf("--server-encryption and --no-server-encryption cannot be used with --e2e")
	}
	sources, err := collectUploads(c.Paths, c.Name)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	var in services.UploadCreate
	err = c.Owner.apply(ctx, b, func(userID int64, shared bool, groupID *int64) {
		in.OwnerUserID = userID
		if shared {
			in.Shared = services.Value(true)
		}
		setOptional(&in.OwnerGroupID, groupID)
	})
	if err != nil {
		return err
	}
	if in.FileLimits, err = c.Limits.limits(ctx, env); err != nil {
		return err
	}
	if c.PasswordFile != nil {
		p, err := readPasswordFile(env, *c.PasswordFile)
		if err != nil {
			return err
		}
		in.Password = services.Value(p)
	}
	setOptional(&in.ServerEncryption, c.ServerEncryption)
	sender, err := newChunkSender(ctx, b, c.Parallel)
	if err != nil {
		return err
	}
	if c.E2E.E2E {
		rb, ok := b.(*RemoteBackend)
		if !ok {
			return argumentErrorf("%s", e2eRemoteMessage)
		}
		return c.sendE2E(ctx, env, rb, sender, sources, in)
	}
	sigCtx, stop := interruptContext()
	defer stop()
	cleanup, err := spoolStdin(sigCtx, env, sources)
	defer cleanup()
	if err != nil {
		return err
	}
	files := []services.File{}
	var sendErr error
	for _, src := range sources {
		f, err := sendSource(sigCtx, sender, src, in)
		if err != nil {
			sendErr = err
			break
		}
		files = append(files, f)
		link := stringOrDash(f.ShareURL)
		env.Text("Uploaded %s (ID %d): %s", f.Name, f.ID, link)
		env.Quiet(link)
	}
	if env.Mode == modules.OutputJSON && (len(files) > 0 || sendErr == nil) {
		loc, err := env.Location(ctx)
		if err != nil {
			return errors.Join(sendErr, err)
		}
		if err := env.JSONAt(files, loc); err != nil {
			return err
		}
	}
	return sendErr
}

// sendE2E encrypts and sends the files of sources with the options of in
// (sendE2ESource) after choosing the owner envelope (ownerCopy), and prints
// the link with the key of each as it completes, or writes it to
// --url-out (--json: every file at the end).
func (c *FileUploadCmd) sendE2E(ctx context.Context, env *Env, b *RemoteBackend, sender *chunkSender[services.File], sources []uploadSource, in services.UploadCreate) error {
	keys := newE2EKeys(env, b, &c.E2E.Unlock)
	var groupID *int64
	if in.OwnerGroupID.Present() {
		groupID = &in.OwnerGroupID.Value
	}
	owner, err := c.E2E.ownerCopy(ctx, keys, groupID)
	if err != nil {
		return err
	}
	sigCtx, stop := interruptContext()
	defer stop()
	cleanup, err := spoolStdin(sigCtx, env, sources)
	defer cleanup()
	if err != nil {
		return err
	}
	links := &keyLinks{path: c.E2E.URLOut}
	files := []e2eUploaded{}
	var sendErr error
	for _, src := range sources {
		f, key, err := sendE2ESource(sigCtx, sender, src, in, owner)
		if err != nil {
			sendErr = err
			break
		}
		if f.ShareURL == nil {
			sendErr = modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
			break
		}
		link := keyLink(*f.ShareURL, key)
		item := e2eUploaded{File: f}
		label := e2eFileLabel(src.name, f.ID)
		if c.E2E.URLOut != nil {
			if err := links.add(link); err != nil {
				sendErr = err
				slog.Warn(fmt.Sprintf("the link of %s cannot be written to %s; it is shown instead", label, *c.E2E.URLOut))
			} else {
				env.Text("Uploaded %s; its link was written to %s", label, *c.E2E.URLOut)
				env.Quiet(idText(f.ID))
				files = append(files, item)
				continue
			}
		}
		item.KeyURL = &link
		env.Text("Uploaded %s: %s", label, link)
		env.Quiet(link)
		files = append(files, item)
		if sendErr != nil {
			break
		}
	}
	if env.Mode == modules.OutputJSON && (len(files) > 0 || sendErr == nil) {
		loc, err := env.Location(ctx)
		if err != nil {
			return errors.Join(sendErr, err)
		}
		if err := env.JSONAt(files, loc); err != nil {
			return err
		}
	}
	return sendErr
}

// localFileName returns name made safe as the name of a local file: the
// rules of the stored names, "_" for the characters that Windows does not
// accept, and "_" for a leading dot, so that a download never creates a
// hidden file such as .npmrc or .git.
func localFileName(name string) string {
	local := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, security.SanitizeFileName(name))
	if rest, ok := strings.CutPrefix(local, "."); ok {
		local = "_" + rest
	}
	return local
}

// outputFile is a file being written: a private temporary file next to
// its path that replaces the path once complete.
type outputFile struct {
	*os.File
	path string
}

// createOutput returns the output file of path. An existing path is an
// ExitError with ExitArgument unless force.
func createOutput(path string, force bool) (*outputFile, error) {
	if _, err := os.Lstat(path); err == nil && !force {
		return nil, argumentErrorf("%s already exists: pass --force to replace it", path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+modules.AppName+"-*")
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	return &outputFile{File: tmp, path: path}, nil
}

// commit closes the file and moves it to its path.
func (o *outputFile) commit() error {
	if err := o.Close(); err != nil {
		o.discard()
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", o.path, err)
	}
	if err := os.Rename(o.Name(), o.path); err != nil {
		o.discard()
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", o.path, err)
	}
	return nil
}

// discard closes and removes the temporary file.
func (o *outputFile) discard() {
	_ = o.Close()
	_ = os.Remove(o.Name())
}

// writePrivateFile writes data to path, replacing it, readable by its
// owner only.
func writePrivateFile(path string, data []byte) error {
	out, err := createOutput(path, true)
	if err != nil {
		return err
	}
	if _, err := out.Write(data); err != nil {
		out.discard()
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, err)
	}
	return out.commit()
}

// writeError is a failure to write the output, which sending again does
// not fix.
type writeError struct{ err error }

func (e *writeError) Error() string { return e.err.Error() }
func (e *writeError) Unwrap() error { return e.err }

// outputWriter wraps the failures of w in writeError.
type outputWriter struct{ w io.Writer }

// Write writes to w.
func (o outputWriter) Write(p []byte) (int, error) {
	n, err := o.w.Write(p)
	if err != nil {
		err = &writeError{err: err}
	}
	return n, err
}

// contentOpener opens the content of a file from offset; etag and resume
// are those of the previous answer.
type contentOpener func(ctx context.Context, offset int64, etag, resume string) (*fileContent, error)

// fetchContent writes the content that open returns to out, through dec
// when it is end-to-end ciphertext (nil for plain content). After a
// failure that the retry rule accepts it asks for the rest with a range,
// and starts again from the beginning when the server sends the whole
// content; an answer that moved bytes starts the count of the retries
// again. It returns the size written to out.
func fetchContent(ctx context.Context, open contentOpener, out *outputFile, dec *e2eDecrypter) (int64, error) {
	var written int64
	var etag, resume string
	retries := 0
	var sink io.Writer = outputWriter{w: out}
	if dec != nil {
		dec.out = out
		sink = dec
	}
	for {
		fc, err := open(ctx, written, etag, resume)
		if err == nil {
			if fc.Start != written {
				if err := restartOutput(out); err != nil {
					fc.Body.Close()
					return 0, err
				}
				if dec != nil {
					dec.reset()
				}
				written = 0
			}
			etag = fc.ETag
			if fc.Resume != "" {
				resume = fc.Resume
			}
			var n int64
			n, err = io.Copy(sink, fc.Body)
			fc.Body.Close()
			written += n
			if n > 0 {
				retries = 0
			}
			if werr, ok := errors.AsType[*writeError](err); ok {
				return 0, modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", out.path, werr.err)
			}
			if err == nil && fc.Size >= 0 && written != fc.Size {
				err = &client.TransportError{Exit: modules.NewExitError(modules.ExitExec, "the server ended the content early")}
			}
			if err == nil && dec != nil {
				if err := dec.finish(); err != nil {
					return 0, err
				}
				return dec.written, nil
			}
			if err == nil {
				return written, nil
			}
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		wait, ok := transient(err)
		if !ok {
			return 0, err
		}
		if retries >= len(retryDelays) {
			return 0, &retriesExhausted{err: err}
		}
		if wait == 0 {
			wait = jitter(retryDelays[retries])
		}
		retries++
		if err := sleep(ctx, wait); err != nil {
			return 0, err
		}
	}
}

// restartOutput empties out to write it again from the beginning.
func restartOutput(out *outputFile) error {
	if err := out.Truncate(0); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", out.path, err)
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", out.path, err)
	}
	return nil
}

// downloadPath returns where a file named name is written: output, a file
// named name in the directory output, or name in the current directory.
func downloadPath(output *string, name string) string {
	local := localFileName(name)
	if output == nil {
		return local
	}
	if info, err := os.Stat(*output); err == nil && info.IsDir() {
		return filepath.Join(*output, local)
	}
	return *output
}

// FileDownloadCmd downloads a file.
type FileDownloadCmd struct {
	publicCommand
	Target       *string        `arg:"" optional:"" placeholder:"ID|URL" help:"ID of the file (local or remote mode), or its download link (the page or the direct link); a link with a key (#k=) goes through --url-file or the terminal"`
	URLFile      *string        `name:"url-file" placeholder:"FILE|-" help:"File with the download link on its first line (default without ID|URL: ask on the terminal)"`
	Output       *string        `short:"o" placeholder:"PATH" help:"Where to write the file: a path, or an existing directory (default: the name of the file in the current directory)"`
	PasswordFile *string        `name:"password-file" placeholder:"FILE|-" help:"File with the download password on its first line (default: ask on the terminal)"`
	Force        bool           `help:"Replace an existing file"`
	Unlock       E2EUnlockFlags `embed:""`
}

func (c *FileDownloadCmd) stdinArgs() []*string {
	return append([]*string{c.URLFile, c.PasswordFile}, c.Unlock.files()...)
}

// download is a file to download: its name, the opener of its content and
// the decrypter of end-to-end ciphertext (nil for plain content).
type download struct {
	name string
	open contentOpener
	dec  *e2eDecrypter
}

// target returns the ID or the link to download: the argument, the first
// line of --url-file, or a line asked on the terminal without echo; and
// whether it came from the argument.
func (c *FileDownloadCmd) target(env *Env) (string, bool, error) {
	switch {
	case c.Target != nil && c.URLFile != nil:
		return "", false, argumentErrorf("give only one of ID|URL and --url-file")
	case c.Target != nil:
		return strings.TrimSpace(*c.Target), true, nil
	case c.URLFile != nil:
		line, err := readFirstLine(env, *c.URLFile)
		return line, false, err
	case env.Interactive():
		line, err := env.askSecret("Download link: ")
		return strings.TrimSpace(line), false, cancelled(err)
	}
	return "", false, argumentErrorf("give ID|URL or --url-file, or run on a terminal")
}

// Run downloads the file of the ID through the backend, or of the link
// through the public routes of its site, resuming after a broken
// connection. End-to-end encrypted content is decrypted on this device
// with the key of the link or, by ID in the remote mode, with the keys of
// the API key owner.
func (c *FileDownloadCmd) Run(env *Env) error {
	ctx := context.Background()
	target, fromArg, err := c.target(env)
	if err != nil {
		return err
	}
	var d download
	if id, ok := parseID(target); ok {
		d, err = c.byID(ctx, env, id)
	} else {
		if c.Unlock.given() {
			return argumentErrorf("--passphrase-file and --recovery-key-file apply to a file given by its ID")
		}
		d, err = c.byLink(ctx, env, target, fromArg)
	}
	if err != nil {
		return err
	}
	return downloadTo(env, d.name, c.Output, c.Force, d.open, d.dec)
}

// e2eDownload returns the name and the decrypter of the end-to-end
// encrypted file f with the metadata envelope meta (base64url).
func e2eDownload(f *e2eFile, meta *string) (string, *e2eDecrypter, error) {
	if meta == nil {
		return "", nil, modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
	}
	m, err := f.openMeta(*meta)
	if err != nil {
		return "", nil, err
	}
	dec, err := f.decrypter(encryption.SHC1StoredSize(m.Size, encryption.SHC1ChunkSize))
	return m.Name, dec, err
}

// downloadTo writes the content that open returns to the file of output
// (downloadPath) for a file named name, through a temporary file that
// replaces it once complete (an existing file needs force), and prints the
// file written. End-to-end ciphertext is decrypted with dec (nil for plain
// content) and the file replaces its path only once every chunk is
// authenticated. An interruption (Ctrl+C, SIGTERM, retries that ran out)
// writes nothing and is an ExitError with ExitExec.
func downloadTo(env *Env, name string, output *string, force bool, open contentOpener, dec *e2eDecrypter) error {
	path := downloadPath(output, name)
	out, err := createOutput(path, force)
	if err != nil {
		return err
	}
	sigCtx, stop := interruptContext()
	defer stop()
	size, err := fetchContent(sigCtx, open, out, dec)
	if err != nil {
		out.discard()
		if interrupted(sigCtx, err) {
			var exhausted *retriesExhausted
			if errors.As(err, &exhausted) {
				slog.Warn("the retries ran out", "error", client.ExitErrorOf(exhausted.err).Error())
			}
			return modules.NewExitError(modules.ExitExec, downloadStopped)
		}
		return err
	}
	if err := out.commit(); err != nil {
		return err
	}
	env.Text("Downloaded %s (%s) to %s", name, formatBytes(uint64(size)), path)
	env.Quiet(path)
	return env.JSON(map[string]any{"name": name, "size": size, "path": path})
}

// byID returns the download of the file with id. An end-to-end encrypted
// file is decrypted in the remote mode with a key of the API key owner
// that opens it; the local mode, which opens no keys, writes its
// ciphertext as it is, named file-<ID>.e2e by default.
func (c *FileDownloadCmd) byID(ctx context.Context, env *Env, id int64) (download, error) {
	if !env.Conn.Remote && (env.Conn.CAFile != nil || env.Conn.AllowHTTP) {
		return download{}, argumentErrorf("--ca-file and --allow-http apply to download links; an ID needs --remote for a server")
	}
	if c.PasswordFile != nil {
		return download{}, argumentErrorf("--password-file applies to download links; a file is downloaded by its ID without its password")
	}
	b, err := env.Backend(nil)
	if err != nil {
		return download{}, err
	}
	f, err := b.GetFile(ctx, id)
	if err != nil {
		return download{}, err
	}
	d := download{name: f.Name, open: func(ctx context.Context, offset int64, etag, _ string) (*fileContent, error) {
		return b.OpenFileContent(ctx, id, offset, etag)
	}}
	if !f.E2E {
		if c.Unlock.given() {
			return download{}, argumentErrorf("--passphrase-file and --recovery-key-file apply to end-to-end encrypted files")
		}
		return d, nil
	}
	rb, ok := b.(*RemoteBackend)
	switch {
	case !ok && c.Unlock.given():
		return download{}, argumentErrorf("%s", e2eRemoteMessage)
	case !ok:
		slog.Warn(fmt.Sprintf("file %d is end-to-end encrypted: the local mode writes its ciphertext as it is", id))
		d.name = fmt.Sprintf("file-%d.e2e", id)
		return d, nil
	}
	ef, err := openOwnedFile(ctx, newE2EKeys(env, rb, &c.Unlock), f)
	if err != nil {
		return download{}, err
	}
	d.name, d.dec, err = e2eDownload(ef, f.E2EMeta)
	return d, err
}

// openOwnedFile returns the encryption of the end-to-end encrypted file f
// with its file key opened by keys.
func openOwnedFile(ctx context.Context, keys *e2eKeys, f services.File) (*e2eFile, error) {
	key, err := keys.fileKey(ctx, f)
	if err != nil {
		return nil, err
	}
	header, err := decodeB64(*f.E2EHeader)
	if err != nil {
		return nil, err
	}
	ef, err := openE2EFile(key, header)
	return ef, e2eFailure(fmt.Sprintf("file %d", f.ID), err)
}

// shareLink reads a download link: the page (/s/TOKEN) or the direct link
// (/dl/TOKEN) under the public URL of a site.
func shareLink(link string) (*url.URL, string, error) {
	bad := argumentErrorf("invalid download link %q: give the URL of a download page or a direct download", link)
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", bad
	}
	var base, token string
	for _, sep := range []string{"/s/", "/dl/"} {
		if i := strings.LastIndex(u.Path, sep); i >= 0 {
			base, token = u.Path[:i], strings.TrimSuffix(u.Path[i+len(sep):], "/")
			break
		}
	}
	token, ok := security.ParseLinkToken(token)
	if !ok {
		return nil, "", bad
	}
	server, err := client.ParseServerURL(u.Scheme + "://" + u.Host + base)
	if err != nil {
		return nil, "", bad
	}
	return server, token, nil
}

// byLink returns the download of the file of a download link, unlocking
// it first when it has a password. The link of an end-to-end encrypted
// file must carry its key (#k=), which never leaves this device.
func (c *FileDownloadCmd) byLink(ctx context.Context, env *Env, link string, fromArg bool) (download, error) {
	if fromArg && strings.Contains(link, "#") {
		return download{}, argumentErrorf("%s", keyInArgumentMessage)
	}
	base, key, err := splitKeyLink(link)
	if err != nil {
		return download{}, err
	}
	server, token, err := shareLink(base)
	if err != nil {
		return download{}, err
	}
	pc, err := OpenPublicClient(env, server)
	if err != nil {
		return download{}, err
	}
	sharePath := "/public/shares/" + token
	var share services.PublicShare
	if _, err := pc.Do(ctx, client.Request{Method: http.MethodGet, Path: sharePath}, &share); err != nil {
		return download{}, err
	}
	unlock := ""
	if share.PasswordRequired && share.DownloadURL == "" {
		if unlock, err = c.unlock(ctx, env, pc, sharePath); err != nil {
			return download{}, err
		}
		req := client.Request{Method: http.MethodGet, Path: sharePath, Header: http.Header{"X-SH-Unlock": {unlock}}}
		if _, err := pc.Do(ctx, req, &share); err != nil {
			return download{}, err
		}
	}
	d := download{name: share.Name}
	if share.E2E {
		if key == nil {
			return download{}, argumentErrorf("%s", e2eLinkNeedsKey)
		}
		f, err := openLinkedFile(key, share.E2EHeader)
		if err != nil {
			return download{}, err
		}
		if d.name, d.dec, err = e2eDownload(f, share.E2EMeta); err != nil {
			return download{}, err
		}
	}
	d.open = func(ctx context.Context, offset int64, etag, resume string) (*fileContent, error) {
		h := http.Header{}
		if unlock != "" {
			h.Set("X-SH-Unlock", unlock)
		}
		if resume != "" {
			h.Set("X-SH-Resume", resume)
		}
		return openRange(ctx, pc, client.Request{Method: http.MethodGet, SitePath: "/dl/" + token, Header: h}, offset, etag)
	}
	return d, nil
}

// unlock sends the download password, from --password-file or the
// terminal, and returns the unlock token.
func (c *FileDownloadCmd) unlock(ctx context.Context, env *Env, pc *client.Client, sharePath string) (string, error) {
	var password string
	switch {
	case c.PasswordFile != nil:
		p, err := readPasswordFile(env, *c.PasswordFile)
		if err != nil {
			return "", err
		}
		password = p
	case env.Interactive():
		p, err := env.askSecret("Download password: ")
		if err != nil {
			return "", cancelled(err)
		}
		password = p
	default:
		return "", argumentErrorf("the link needs its download password: pass --password-file or run on a terminal")
	}
	var out services.ShareUnlocked
	body := map[string]string{"password": password}
	if _, err := pc.Do(ctx, client.Request{Method: http.MethodPost, Path: sharePath + "/unlock", Body: body}, &out); err != nil {
		return "", err
	}
	return out.UnlockToken, nil
}

// FileZipCmd downloads files as one ZIP archive.
type FileZipCmd struct {
	IDs    []string `arg:"" name:"id" placeholder:"ID" help:"IDs of the files; end-to-end encrypted files are left out"`
	Output string   `short:"o" required:"" placeholder:"FILE" help:"Where to write the ZIP archive"`
	Force  bool     `help:"Replace an existing file"`
}

// Run writes the archive of the files through the backend to a temporary
// file that replaces FILE once complete.
func (c *FileZipCmd) Run(env *Env) error {
	ids, err := fileIDs(c.IDs)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	return writeZip(env, c.Output, c.Force, func(ctx context.Context, w io.Writer) (int64, error) {
		return b.ZipFiles(ctx, ids, w)
	})
}

// writeZip writes the archive that zip writes (returning the number of
// files it holds) to a temporary file that replaces path once complete (an
// existing path needs force), and prints the file written. An
// interruption (Ctrl+C, SIGTERM) writes nothing and is an ExitError with
// ExitExec.
func writeZip(env *Env, path string, force bool, zip func(context.Context, io.Writer) (int64, error)) error {
	out, err := createOutput(path, force)
	if err != nil {
		return err
	}
	sigCtx, stop := interruptContext()
	defer stop()
	cw := &countingWriter{w: outputWriter{w: out}}
	files, err := zip(sigCtx, cw)
	if err != nil {
		out.discard()
		if werr, ok := errors.AsType[*writeError](err); ok {
			return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", path, werr.err)
		}
		if sigCtx.Err() != nil {
			return modules.NewExitError(modules.ExitExec, downloadStopped)
		}
		return err
	}
	if err := out.commit(); err != nil {
		return err
	}
	env.Text("Wrote %d files (%s) to %s", files, formatBytes(uint64(cw.n)), path)
	env.Quiet(path)
	return env.JSON(map[string]any{"files": files, "size": cw.n, "path": path})
}

// countingWriter counts the bytes written through it.
type countingWriter struct {
	w io.Writer
	n int64
}

// Write writes p to w.
func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
