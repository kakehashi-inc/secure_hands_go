package client

import (
	"context"
	"io"
	"sync"
	"time"

	"secure_hands/app/modules"
)

// TransportError is a failed exchange with the server: it could not be
// reached, the connection broke or no answer came in time. Sending the
// request again may succeed.
type TransportError struct {
	Exit *modules.ExitError
}

// Error returns the message of the exit error.
func (e *TransportError) Error() string { return e.Exit.Message }

// Unwrap returns the exit error, which carries the exit code.
func (e *TransportError) Unwrap() error { return e.Exit }

// idleTimer cancels its context when no byte moved for its duration.
type idleTimer struct {
	mu sync.Mutex
	d  time.Duration
	t  *time.Timer
}

// withIdleTimeout returns a context of ctx that is canceled when the
// returned timer is not kicked for d, and the function that stops both.
func withIdleTimeout(ctx context.Context, d time.Duration) (context.Context, *idleTimer, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	it := &idleTimer{d: d}
	it.t = time.AfterFunc(d, cancel)
	return ctx, it, func() {
		it.t.Stop()
		cancel()
	}
}

// kick starts the duration of the timer again.
func (it *idleTimer) kick() {
	it.mu.Lock()
	defer it.mu.Unlock()
	it.t.Reset(it.d)
}

// progressReader calls kick after every read that moved bytes.
type progressReader struct {
	r    io.Reader
	kick func()
}

// Read reads from the wrapped reader.
func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.kick()
	}
	return n, err
}

// Stream is the answer of a successful request whose body is read as it
// arrives.
type Stream struct {
	Response
	// Body is the content of the answer. Reading fails with a
	// *TransportError when the connection breaks or no byte arrives for
	// RequestTimeout.
	Body io.ReadCloser
	// ContentLength is the length of Body, or -1 when unknown.
	ContentLength int64
}

// streamBody is the body of a Stream: reads reset the idle timer, and
// Close stops it.
type streamBody struct {
	c      *Client
	ctx    context.Context
	body   io.ReadCloser
	idle   *idleTimer
	cancel context.CancelFunc
	once   sync.Once
}

// Read reads from the answer; a failure is a *TransportError.
func (s *streamBody) Read(b []byte) (int, error) {
	n, err := s.body.Read(b)
	if n > 0 {
		s.idle.kick()
	}
	if err != nil && err != io.EOF {
		return n, s.c.transportError(s.ctx, err)
	}
	return n, err
}

// Close closes the answer and stops the idle timer.
func (s *streamBody) Close() error {
	err := s.body.Close()
	s.once.Do(s.cancel)
	return err
}

// Stream sends req and returns the answer of a successful request with its
// body to be read by the caller, which closes it. The exchange ends when
// no byte moved for RequestTimeout, however long the whole transfer takes.
// Failures are those of Do.
func (c *Client) Stream(ctx context.Context, req Request) (*Stream, error) {
	ctx, idle, cancel := withIdleTimeout(ctx, RequestTimeout)
	if req.Raw != nil {
		req.Raw = &progressReader{r: req.Raw, kick: idle.kick}
	}
	resp, err := c.open(ctx, req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer cancel()
		defer resp.Body.Close()
		body, err := readAnswer(ctx, c, resp)
		if err != nil {
			return nil, err
		}
		apiErr := decodeError(resp, body)
		if apiErr.missingOperation() {
			return nil, c.unsupported(ctx)
		}
		return nil, apiErr
	}
	idle.kick()
	return &Stream{
		Response:      Response{Status: resp.StatusCode, Header: resp.Header},
		Body:          &streamBody{c: c, ctx: ctx, body: resp.Body, idle: idle, cancel: cancel},
		ContentLength: resp.ContentLength,
	}, nil
}
