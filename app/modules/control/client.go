package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

// ErrUnreachable reports that the control socket could not be connected to:
// it does not exist, or nothing is listening on it.
var ErrUnreachable = errors.New("the control socket is unreachable")

// ErrTimeout reports that a control request did not finish in time.
var ErrTimeout = errors.New("the control request timed out")

// StatusError is a response of the control channel with an unexpected status.
type StatusError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *StatusError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("control request failed with status %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("control request failed with status %d", e.StatusCode)
}

// dialError marks a failure to connect to the socket, so that it can be told
// apart from failures after the connection was made.
type dialError struct{ err error }

func (e *dialError) Error() string { return e.err.Error() }
func (e *dialError) Unwrap() error { return e.err }

// Client sends requests to the control socket of a running server.
type Client struct {
	token string
	http  *http.Client
}

// NewClient returns a client for the control socket at socketPath that
// authenticates with token and bounds each request by timeout.
func NewClient(socketPath, token string, timeout time.Duration) *Client {
	var d net.Dialer
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := d.DialContext(ctx, "unix", socketPath)
			if err != nil {
				return nil, &dialError{err: err}
			}
			return conn, nil
		},
		DisableKeepAlives: true,
	}
	return &Client{token: token, http: &http.Client{Transport: tr, Timeout: timeout}}
}

// Status returns the status of the running server.
func (c *Client) Status(ctx context.Context) (*Status, error) {
	var s Status
	if err := c.do(ctx, http.MethodGet, PathStatus, nil, http.StatusOK, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// Reload asks the running server to reload its settings and related state.
func (c *Client) Reload(ctx context.Context) (*ReloadResult, error) {
	var r ReloadResult
	if err := c.do(ctx, http.MethodPost, PathReload, nil, http.StatusOK, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Shutdown asks the running server to stop. It returns once the server has
// accepted the request; the server stops afterwards.
func (c *Client) Shutdown(ctx context.Context) error {
	var r ShutdownResult
	return c.do(ctx, http.MethodPost, PathShutdown, nil, http.StatusAccepted, &r)
}

// Unblock asks the running server to clear the rate-limit records of an email
// address or an IP address, and returns how many were cleared.
func (c *Client) Unblock(ctx context.Context, kind, value string) (int, error) {
	var r UnblockResult
	if err := c.do(ctx, http.MethodPost, PathUnblock, UnblockRequest{Kind: kind, Value: value}, http.StatusOK, &r); err != nil {
		return 0, err
	}
	return r.Cleared, nil
}

// do sends one request and decodes the JSON response into out when the
// status is want. Connection failures wrap ErrUnreachable and timeouts wrap
// ErrTimeout.
func (c *Client) do(ctx context.Context, method, path string, body any, want int, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	// The host is ignored by the dialer; it only makes the URL valid.
	req, err := http.NewRequestWithContext(ctx, method, "http://control"+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var de *dialError
		switch {
		case errors.As(err, &de) && !isTimeout(err):
			return fmt.Errorf("%w: %v", ErrUnreachable, de.err)
		case isTimeout(err):
			return fmt.Errorf("%w: %v", ErrTimeout, err)
		default:
			return err
		}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		if isTimeout(err) {
			return fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		return err
	}
	if resp.StatusCode != want {
		se := &StatusError{StatusCode: resp.StatusCode}
		var eb ErrorBody
		if json.Unmarshal(data, &eb) == nil {
			se.Code, se.Message = eb.Error.Code, eb.Error.Message
		}
		return se
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("invalid control response: %v", err)
	}
	return nil
}

// isTimeout reports whether err is a deadline or timeout error.
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// Notify sends POST /reload to tell a running server that the database was
// changed. It reports true when the server reloaded or is not running, and
// false when a server holds the data directory lock (lockedByAnother) but
// could not be notified.
func Notify(ctx context.Context, c *Client, lockedByAnother func() (bool, error)) bool {
	if _, err := c.Reload(ctx); err == nil {
		return true
	}
	locked, err := lockedByAnother()
	return err == nil && !locked
}
