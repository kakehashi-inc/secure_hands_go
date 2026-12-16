package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// maxRetryWait is the longest wait for a 429 before a request is retried.
const maxRetryWait = time.Minute

// checker measures one site and keeps the results and the counts of the
// checks.
type checker struct {
	opts options
	base string
	key  string
	http *http.Client
	log  *slog.Logger

	// requestFailures counts the requests that failed (no answer, an
	// unexpected status or a broken body), serverErrors the 5xx answers
	// among them, and mismatches the downloads that differ from the upload.
	requestFailures atomic.Int64
	serverErrors    atomic.Int64
	mismatches      atomic.Int64
	// leak is the outcome of the goroutine check, or "" when not run.
	leak       string
	leakFailed bool

	mu      sync.Mutex
	results []result
	// memoryMax is the largest memory.total_bytes of the status page, or -1
	// while the status page could not be read.
	memoryMax int64
}

// result is one line of the table: a measurement and its value.
type result struct {
	name, value string
}

// apiError is an answer of the API with a status other than the expected.
type apiError struct {
	method, path string
	status       int
	code         string
}

func (e *apiError) Error() string {
	if e.code != "" {
		return fmt.Sprintf("%s %s: %d %s", e.method, e.path, e.status, e.code)
	}
	return fmt.Sprintf("%s %s: %d", e.method, e.path, e.status)
}

// request is one API request; body makes the body again for each attempt
// (nil without a body).
type request struct {
	method string
	path   string
	header http.Header
	body   func() io.Reader
	length int64
}

// send sends req with the API key and returns the answer. A 429 is retried
// after its Retry-After (at most maxRetryWait); a 5xx is counted. The caller
// closes the body.
func (c *checker) send(ctx context.Context, req request) (*http.Response, error) {
	for {
		var body io.Reader
		if req.body != nil {
			body = req.body()
		}
		hr, err := http.NewRequestWithContext(ctx, req.method, c.base+req.path, body)
		if err != nil {
			return nil, err
		}
		for k, v := range req.header {
			hr.Header[k] = v
		}
		hr.Header.Set("Authorization", "Bearer "+c.key)
		if req.body != nil {
			hr.ContentLength = req.length
		}
		res, err := c.http.Do(hr)
		if err != nil {
			return nil, err
		}
		if res.StatusCode >= 500 {
			c.serverErrors.Add(1)
		}
		if res.StatusCode != http.StatusTooManyRequests {
			return res, nil
		}
		wait := retryAfter(res.Header.Get("Retry-After"))
		drain(res)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// retryAfter reads the seconds of a Retry-After header: 1 second when it is
// missing or invalid, at most maxRetryWait.
func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return time.Second
	}
	return min(time.Duration(n)*time.Second, maxRetryWait)
}

// drain reads the rest of the body of res and closes it, so that its
// connection can be used again.
func drain(res *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64*kib))
	res.Body.Close()
}

// call sends req and decodes the JSON answer into out (nil skips it). An
// answer other than want is an *apiError with the code of the error body.
func (c *checker) call(ctx context.Context, req request, want int, out any) error {
	res, err := c.send(ctx, req)
	if err != nil {
		return err
	}
	defer drain(res)
	if res.StatusCode != want {
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64*kib)).Decode(&e)
		return &apiError{method: req.method, path: req.path, status: res.StatusCode, code: e.Error.Code}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("%s %s: invalid JSON answer: %w", req.method, req.path, err)
	}
	return nil
}

// get sends a GET to path and decodes the 200 answer into out.
func (c *checker) get(ctx context.Context, path string, out any) error {
	return c.call(ctx, request{method: http.MethodGet, path: path}, http.StatusOK, out)
}

// jsonRequest returns a request with v as its JSON body.
func jsonRequest(method, path string, v any) (request, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return request{}, err
	}
	return request{
		method: method, path: path,
		header: http.Header{"Content-Type": {"application/json"}},
		body:   func() io.Reader { return bytes.NewReader(b) },
		length: int64(len(b)),
	}, nil
}

// fail counts a failed request and logs its error.
func (c *checker) fail(msg string, err error) {
	c.requestFailures.Add(1)
	c.log.Error(msg, "error", err)
}

// siteConfig is the part of GET /system/config that perfcheck uses.
type siteConfig struct {
	Limits struct {
		AllowNoExpiry           bool  `json:"allow_no_expiry"`
		AllowUnlimitedDownloads bool  `json:"allow_unlimited_downloads"`
		MaxExpiryDays           int64 `json:"max_expiry_days"`
		MaxDownloads            int64 `json:"max_downloads"`
		MaxFileBytes            int64 `json:"max_file_bytes"`
		Parallel                int   `json:"parallel"`
	} `json:"limits"`
}

// uploadOptions returns the expiry and download options of the uploads of
// perfcheck under the limits of cfg: no expiry and unlimited downloads when
// the site allows them, otherwise the longest expiry and the most downloads.
func uploadOptions(cfg siteConfig, name string) map[string]any {
	o := map[string]any{"name": name}
	switch {
	case cfg.Limits.AllowNoExpiry:
		o["no_expiry"] = true
	case cfg.Limits.MaxExpiryDays > 0:
		o["expires_in"] = cfg.Limits.MaxExpiryDays * 86400
	default:
		o["expires_in"] = 365 * 86400
	}
	switch {
	case cfg.Limits.AllowUnlimitedDownloads:
		o["unlimited_downloads"] = true
	case cfg.Limits.MaxDownloads > 0:
		o["downloads_remaining"] = cfg.Limits.MaxDownloads
	default:
		o["downloads_remaining"] = 1000000
	}
	return o
}

// fileRef is the part of a file of the API that perfcheck uses.
type fileRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// uploadSmall uploads data in one request (POST /files) and returns the file.
func (c *checker) uploadSmall(ctx context.Context, cfg siteConfig, name string, data []byte) (fileRef, error) {
	opts, err := json.Marshal(uploadOptions(cfg, name))
	if err != nil {
		return fileRef{}, err
	}
	req := request{
		method: http.MethodPost, path: "/files",
		header: http.Header{
			"Content-Type":        {"application/octet-stream"},
			"X-Sh-Upload-Options": {base64.RawURLEncoding.EncodeToString(opts)},
		},
		body:   func() io.Reader { return bytes.NewReader(data) },
		length: int64(len(data)),
	}
	var f fileRef
	err = c.call(ctx, req, http.StatusCreated, &f)
	return f, err
}

// uploadContent uploads size bytes of the content of seed in chunks
// (POST /uploads, PUT of each chunk, POST complete) with the number of
// parallel chunks of the site, and returns the file.
func (c *checker) uploadContent(ctx context.Context, cfg siteConfig, name string, seed uint64, size int64) (fileRef, error) {
	in := uploadOptions(cfg, name)
	in["size"] = size
	in["content_type"] = "application/octet-stream"
	req, err := jsonRequest(http.MethodPost, "/uploads", in)
	if err != nil {
		return fileRef{}, err
	}
	var up struct {
		ID         string `json:"id"`
		ChunkSize  int64  `json:"chunk_size"`
		ChunkCount int64  `json:"chunk_count"`
	}
	if err := c.call(ctx, req, http.StatusCreated, &up); err != nil {
		return fileRef{}, err
	}
	if up.ChunkSize < 1 || up.ChunkCount < 1 {
		return fileRef{}, fmt.Errorf("POST /uploads: invalid chunk size %d or count %d", up.ChunkSize, up.ChunkCount)
	}
	parallel := min(max(cfg.Limits.Parallel, 1), 16)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	indexes := make(chan int64)
	errs := make(chan error, parallel)
	var wg sync.WaitGroup
	for range parallel {
		wg.Go(func() {
			for i := range indexes {
				off := i * up.ChunkSize
				n := min(up.ChunkSize, size-off)
				chunk := request{
					method: http.MethodPut,
					path:   "/uploads/" + up.ID + "/chunks/" + strconv.FormatInt(i, 10),
					header: http.Header{"Content-Type": {"application/octet-stream"}},
					body:   func() io.Reader { return newContentReader(seed, off, n) },
					length: n,
				}
				if err := c.call(ctx, chunk, http.StatusNoContent, nil); err != nil {
					errs <- err
					cancel()
					return
				}
			}
		})
	}
send:
	for i := range up.ChunkCount {
		select {
		case indexes <- i:
		case <-ctx.Done():
			break send
		}
	}
	close(indexes)
	wg.Wait()
	select {
	case err := <-errs:
		return fileRef{}, err
	default:
	}
	if err := ctx.Err(); err != nil {
		return fileRef{}, err
	}
	var f fileRef
	err = c.call(ctx, request{method: http.MethodPost, path: "/uploads/" + up.ID + "/complete"}, http.StatusCreated, &f)
	return f, err
}

// download reads the content of the file id and returns its SHA-256 and size.
func (c *checker) download(ctx context.Context, id int64) ([32]byte, int64, error) {
	var sum [32]byte
	path := "/files/" + strconv.FormatInt(id, 10) + "/content"
	res, err := c.send(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		return sum, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return sum, 0, &apiError{method: http.MethodGet, path: path, status: res.StatusCode}
	}
	h := sha256.New()
	n, err := io.CopyBuffer(h, res.Body, make([]byte, 256*kib))
	if err != nil {
		return sum, n, fmt.Errorf("GET %s: %w", path, err)
	}
	h.Sum(sum[:0])
	return sum, n, nil
}

// deleteFile deletes the file id (into the deletion grace period).
func (c *checker) deleteFile(ctx context.Context, id int64) error {
	return c.call(ctx, request{method: http.MethodDelete, path: "/files/" + strconv.FormatInt(id, 10)}, http.StatusNoContent, nil)
}
