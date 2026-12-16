package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
)

// Limits of the retries of the uploads and the downloads.
const (
	// maxRetryAfter caps the wait of a Retry-After header.
	maxRetryAfter = 60
	// finalizingWait bounds the wait for a session that the server is
	// completing.
	finalizingWait = 130 * time.Second
	// abortWait bounds the cancellation of an upload that stopped.
	abortWait = 10 * time.Second
	// maxParallel is the most chunks that --parallel sends at once.
	maxParallel = 4
)

// Messages of the uploads.
const (
	uploadInterruptedMessage = "upload interrupted; the upload was cancelled"
	uploadNotCancelledText   = "upload interrupted; the upload could not be cancelled and ends when it expires"
)

var (
	// retryDelays are the waits before the retries of one request; their
	// number is the number of retries.
	retryDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}
	// finalizingPoll is the wait between the checks of a session that the
	// server is completing.
	finalizingPoll = 2 * time.Second
)

// retriesExhausted is the last failure of a request whose retries ran out.
type retriesExhausted struct{ err error }

func (e *retriesExhausted) Error() string { return e.err.Error() }
func (e *retriesExhausted) Unwrap() error { return e.err }

// failureOf returns the HTTP status, the error code, params.reason and the
// Retry-After (seconds) of an error of an operation in either mode, and
// false for an error that is not an answer of an operation. A busy
// database of the local mode is server_busy.
func failureOf(err error) (status int, code, reason string, retryAfter int, ok bool) {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status, apiErr.Code, apiErr.Reason(), apiErr.RetryAfter, true
	}
	var se *services.Error
	if errors.As(err, &se) {
		reason, _ := se.Params["reason"].(string)
		return se.Status(), se.Code, reason, se.RetryAfter, true
	}
	if models.IsBusy(err) {
		return http.StatusServiceUnavailable, services.CodeServerBusy, "", 1, true
	}
	return 0, "", "", 0, false
}

// transient reports whether a request that failed with err may succeed
// when sent again: a failed exchange, 408, 429, 500, 502, 503, 504, and
// 409 with the reason chunk_in_progress. wait is the Retry-After of the
// answer, at most maxRetryAfter seconds; 0 when it has none.
func transient(err error) (wait time.Duration, ok bool) {
	var te *client.TransportError
	if errors.As(err, &te) {
		return 0, true
	}
	status, _, reason, retryAfter, ok := failureOf(err)
	if !ok {
		return 0, false
	}
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
	case http.StatusConflict:
		if reason != services.ReasonChunkInProgress {
			return 0, false
		}
	default:
		return 0, false
	}
	return time.Duration(min(retryAfter, maxRetryAfter)) * time.Second, true
}

// sessionBusy reports whether the creation of an upload session that
// failed with err may be sent again: server_busy, and 429 whose
// Retry-After is at most maxRetryAfter seconds.
func sessionBusy(err error) (wait time.Duration, ok bool) {
	status, code, _, retryAfter, found := failureOf(err)
	switch {
	case !found:
		return 0, false
	case code == services.CodeServerBusy:
		return time.Duration(min(retryAfter, maxRetryAfter)) * time.Second, true
	case status == http.StatusTooManyRequests && retryAfter > 0 && retryAfter <= maxRetryAfter:
		return time.Duration(retryAfter) * time.Second, true
	}
	return 0, false
}

// jitter returns d changed by up to 20% either way.
func jitter(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

// sleep waits for d or the end of ctx.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// withRetry runs op until it succeeds or fails with an error that retry
// does not accept, waiting before each retry for the Retry-After of the
// answer or else for retryDelays with jitter. When the retries run out the
// error is a *retriesExhausted; when ctx ends it is the error of ctx.
func withRetry(ctx context.Context, retry func(error) (time.Duration, bool), op func() error) error {
	for n := 0; ; n++ {
		err := op()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait, ok := retry(err)
		if !ok {
			return err
		}
		if n >= len(retryDelays) {
			return &retriesExhausted{err: err}
		}
		if wait == 0 {
			wait = jitter(retryDelays[n])
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// interrupted reports whether err stopped an upload: the end of ctx
// (Ctrl+C) or retries that ran out.
func interrupted(ctx context.Context, err error) bool {
	var exhausted *retriesExhausted
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.As(err, &exhausted)
}

// sessionGone reports whether err shows that the upload session has ended:
// it expired, was cancelled, or does not exist.
func sessionGone(err error) bool {
	_, code, _, _, _ := failureOf(err)
	return code == services.CodeUploadExpired || code == services.CodeUploadNotFound || code == services.CodeUploadRevoked
}

// sessionBackend is the part of a backend that sends a file in chunks
// through an upload session whose completion gives a T.
type sessionBackend[T any] interface {
	CreateUpload(ctx context.Context, in services.UploadCreate) (services.UploadCreated, error)
	// PutChunk sends the chunk index of the session id: length bytes of
	// body whose SHA-256 is sum.
	PutChunk(ctx context.Context, id string, index int64, body io.Reader, length int64, sum []byte) error
	CompleteUpload(ctx context.Context, id string) (T, error)
	GetUpload(ctx context.Context, id string) (services.UploadSession, error)
	AbortUpload(ctx context.Context, id string) error
}

// chunkSender sends files in chunks through the upload sessions of b,
// parallel chunks at once; the completion of a session gives a T.
type chunkSender[T any] struct {
	b        sessionBackend[T]
	parallel int
}

// send creates a session with in for the size bytes of r, sends the chunks
// and completes it. When the upload stops after the session was created,
// the session is cancelled; an interruption (the end of ctx, or retries
// that ran out) is then an ExitError with ExitExec.
func (s *chunkSender[T]) send(ctx context.Context, in services.UploadCreate, r io.ReaderAt, size int64) (T, error) {
	var zero T
	var created services.UploadCreated
	err := withRetry(ctx, sessionBusy, func() error {
		var err error
		created, err = s.b.CreateUpload(ctx, in)
		return err
	})
	if err != nil {
		if interrupted(ctx, err) {
			s.explain(err)
			return zero, modules.NewExitError(modules.ExitExec, uploadInterruptedMessage)
		}
		return zero, err
	}
	if err := s.sendChunks(ctx, created, r, size); err != nil {
		return zero, s.abandon(ctx, created.ID, err)
	}
	f, err := s.complete(ctx, created.ID)
	if err != nil {
		return zero, s.abandon(ctx, created.ID, err)
	}
	return f, nil
}

// sendChunks sends every chunk of the session created, parallel at once,
// and stops all of them at the first failure.
func (s *chunkSender[T]) sendChunks(ctx context.Context, created services.UploadCreated, r io.ReaderAt, size int64) error {
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		once  sync.Once
		first error
		wg    sync.WaitGroup
	)
	fail := func(err error) {
		once.Do(func() {
			first = err
			cancel()
		})
	}
	indices := make(chan int64)
	for range max(1, min(int64(s.parallel), created.ChunkCount)) {
		wg.Go(func() {
			for i := range indices {
				if err := s.putChunk(work, created, i, r, size); err != nil {
					fail(err)
					return
				}
			}
		})
	}
feed:
	for i := range created.ChunkCount {
		select {
		case indices <- i:
		case <-work.Done():
			break feed
		}
	}
	close(indices)
	wg.Wait()
	if first != nil {
		return first
	}
	return ctx.Err()
}

// chunkReleaser is a source of chunks that forgets what it keeps for the
// bytes the server accepted.
type chunkReleaser interface {
	release(off, n int64)
}

// sourceReader reads its source and keeps the first failure other than
// io.EOF.
type sourceReader struct {
	r   io.ReaderAt
	mu  sync.Mutex
	err error
}

// ReadAt reads the source at off.
func (s *sourceReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := s.r.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) {
		s.mu.Lock()
		if s.err == nil {
			s.err = err
		}
		s.mu.Unlock()
	}
	return n, err
}

// failure returns the first failure of the source, or nil.
func (s *sourceReader) failure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// putChunk reads the chunk index of r to compute its SHA-256, then sends
// it with the retry rule. A chunk holds chunk_body_size bytes of r, or
// chunk_size bytes when the answer has no chunk_body_size. A failure to
// read r is not retried and is an ExitError with ExitFileIO. Once the
// server accepts the chunk, a chunkReleaser r releases its bytes.
func (s *chunkSender[T]) putChunk(ctx context.Context, created services.UploadCreated, index int64, r io.ReaderAt, size int64) error {
	stride := created.ChunkBodySize
	if stride <= 0 {
		stride = created.ChunkSize
	}
	off := index * stride
	n := max(0, min(stride, size-off))
	src := &sourceReader{r: r}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(src, off, n)); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot read the file: %v", err)
	}
	sum := h.Sum(nil)
	err := withRetry(ctx, func(err error) (time.Duration, bool) {
		if src.failure() != nil {
			return 0, false
		}
		return transient(err)
	}, func() error {
		return s.b.PutChunk(ctx, created.ID, index, io.NewSectionReader(src, off, n), n, sum)
	})
	if failed := src.failure(); failed != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot read the file: %v", failed)
	}
	if rel, ok := r.(chunkReleaser); ok && err == nil {
		rel.release(off, n)
	}
	return err
}

// complete completes the session id. While the server is completing it
// (409 upload_finalizing), its state is checked every finalizingPoll for
// up to finalizingWait; these checks are not retries.
func (s *chunkSender[T]) complete(ctx context.Context, id string) (T, error) {
	var deadline time.Time
	for {
		var f T
		err := withRetry(ctx, transient, func() error {
			var err error
			f, err = s.b.CompleteUpload(ctx, id)
			return err
		})
		if _, _, reason, _, _ := failureOf(err); err == nil || reason != services.ReasonUploadFinalizing {
			return f, err
		}
		if deadline.IsZero() {
			deadline = time.Now().Add(finalizingWait)
		}
		if err := s.awaitCompletion(ctx, id, deadline); err != nil {
			var zero T
			return zero, err
		}
	}
}

// awaitCompletion checks the session id every finalizingPoll until the
// server stops completing it or deadline passes: a completed session gives
// its file and an open one is completed again by the next request. A
// session that ended otherwise is an error with its error code.
func (s *chunkSender[T]) awaitCompletion(ctx context.Context, id string, deadline time.Time) error {
	for {
		if time.Now().After(deadline) {
			return modules.NewExitError(modules.ExitTimeout, "the server did not finish the upload in time")
		}
		if err := sleep(ctx, finalizingPoll); err != nil {
			return err
		}
		var sess services.UploadSession
		err := withRetry(ctx, transient, func() error {
			var err error
			sess, err = s.b.GetUpload(ctx, id)
			return err
		})
		if err != nil {
			return err
		}
		switch sess.Status {
		case models.UploadCompleting:
		case models.UploadCompleted, models.UploadOpen:
			return nil
		default:
			code := ""
			if sess.ErrorCode != nil {
				code = *sess.ErrorCode
			}
			return &modules.ExitError{Code: modules.ExitExec, ErrorCode: code,
				Message: fmt.Sprintf("the upload ended with the status %s (%s)", sess.Status, valueOrDash(code))}
		}
	}
}

// abandon cancels the session id after the failure cause and returns the
// error of the command: for an interruption ExitExec with
// uploadInterruptedMessage, else cause.
func (s *chunkSender[T]) abandon(ctx context.Context, id string, cause error) error {
	cancelled := true
	if !sessionGone(cause) {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortWait)
		defer cancel()
		if err := s.b.AbortUpload(actx, id); err != nil && !sessionGone(err) {
			cancelled = false
			slog.Warn("cannot cancel the upload", "upload", id, "error", client.ExitErrorOf(err).Error())
		}
	}
	if !interrupted(ctx, cause) {
		return cause
	}
	s.explain(cause)
	if !cancelled {
		return modules.NewExitError(modules.ExitExec, uploadNotCancelledText)
	}
	return modules.NewExitError(modules.ExitExec, uploadInterruptedMessage)
}

// explain reports the last failure of retries that ran out as a WARN.
func (s *chunkSender[T]) explain(err error) {
	var exhausted *retriesExhausted
	if errors.As(err, &exhausted) {
		slog.Warn("the retries ran out", "error", client.ExitErrorOf(exhausted.err).Error())
	}
}

// UploadCmd groups the commands on the unfinished uploads of the API key
// owner.
type UploadCmd struct {
	List  UploadListCmd  `cmd:"" help:"List your unfinished uploads (remote mode only)"`
	Show  UploadShowCmd  `cmd:"" help:"Show an unfinished upload (remote mode only)"`
	Abort UploadAbortCmd `cmd:"" help:"Cancel an unfinished upload, such as one stopped on another device (remote mode only)"`
}

// uploadChunks renders the received chunks of a session.
func uploadChunks(s services.UploadSession) string {
	return strconv.Itoa(len(s.ReceivedChunks)) + "/" + strconv.FormatInt(s.ChunkCount, 10)
}

// UploadListCmd lists the unfinished uploads.
type UploadListCmd struct {
	remoteCommand
}

// Run prints the open and completing upload sessions.
func (c *UploadListCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	list, err := b.ListUploads(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		for _, s := range list.Items {
			env.Quiet(s.ID)
		}
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(list, loc)
	}
	rows := [][]string{{"ID", "NAME", "SIZE", "STATUS", "CHUNKS", "EXPIRES"}}
	for _, s := range list.Items {
		rows = append(rows, []string{s.ID, s.Name, formatBytes(uint64(max(0, s.Size))), s.Status, uploadChunks(s),
			tableTime(&s.UploadExpiresAt, loc)})
	}
	env.Table(rows)
	return nil
}

// UploadShowCmd shows an unfinished upload.
type UploadShowCmd struct {
	remoteCommand
	ID string `arg:"" placeholder:"ID" help:"ID of the upload (upload list)"`
}

// Run prints the upload session.
func (c *UploadShowCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	s, err := b.GetUpload(ctx, c.ID)
	if err != nil {
		return err
	}
	return printItem(ctx, env, s, s.ID, func(loc *time.Location) [][2]string {
		fileID, code := "-", "-"
		if s.FileID != nil {
			fileID = idText(*s.FileID)
		}
		if s.ErrorCode != nil {
			code = *s.ErrorCode
		}
		return [][2]string{
			{"ID", s.ID},
			{"Name", s.Name},
			{"Size", formatBytes(uint64(max(0, s.Size)))},
			{"Status", s.Status},
			{"Error", code},
			{"Chunks", uploadChunks(s)},
			{"File", fileID},
			{"Created", tableTime(&s.CreatedAt, loc)},
			{"Expires", tableTime(&s.UploadExpiresAt, loc)},
		}
	})
}

// UploadAbortCmd cancels an unfinished upload.
type UploadAbortCmd struct {
	remoteCommand
	ID string `arg:"" placeholder:"ID" help:"ID of the upload (upload list)"`
}

// Run cancels the upload session.
func (c *UploadAbortCmd) Run(env *Env) error {
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	if err := b.AbortUpload(context.Background(), c.ID); err != nil {
		return err
	}
	env.Text("Cancelled the upload %s.", c.ID)
	env.Quiet(c.ID)
	return env.JSON(map[string]string{"cancelled": c.ID})
}
