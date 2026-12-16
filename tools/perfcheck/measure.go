package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"slices"
	"strconv"
	"sync"
	"time"
)

// listPrefix starts the names of the files of the list measurements.
const listPrefix = "perfcheck-list-"

// seedInterval paces the uploads of the list files below the request limit
// of an API key.
const seedInterval = 25 * time.Millisecond

// measure runs every measurement that the options select and records the
// results.
func (c *checker) measure(ctx context.Context) {
	c.memoryMax = -1
	var info struct {
		Version string `json:"version"`
	}
	if err := c.get(ctx, "/system/info", &info); err != nil {
		c.fail("cannot reach the site", err)
		return
	}
	var cfg siteConfig
	if err := c.get(ctx, "/system/config", &cfg); err != nil {
		c.fail("cannot read the limits of the site", err)
		return
	}
	c.add("site", fmt.Sprintf("%s (version %s)", c.opts.siteURL, info.Version))
	c.add("measured at", time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
	c.sampleMemory(ctx)
	if c.opts.largeSize > 0 {
		c.measureLarge(ctx, cfg)
	}
	if c.opts.parallelSize > 0 && ctx.Err() == nil {
		c.measureParallel(ctx, cfg)
	}
	if c.opts.listFiles > 0 && ctx.Err() == nil {
		c.measureList(ctx, cfg)
	}
	switch {
	case c.memoryMax >= 0:
		c.add("memory max", formatBytes(c.memoryMax)+" (memory.total_bytes of GET /system/status)")
	default:
		c.add("memory max", "not measured (the API key needs settings:read and an administrator as its owner)")
	}
}

// add records one result.
func (c *checker) add(name, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.results = append(c.results, result{name, value})
}

// sampleMemory reads the memory of the status page once and keeps the
// largest value. A status page that cannot be read stops the sampling.
func (c *checker) sampleMemory(ctx context.Context) {
	c.mu.Lock()
	unreadable := c.memoryMax == -2
	c.mu.Unlock()
	if unreadable {
		return
	}
	var st struct {
		Memory struct {
			TotalBytes int64 `json:"total_bytes"`
		} `json:"memory"`
	}
	err := c.get(ctx, "/system/status", &st)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ae := (*apiError)(nil); errors.As(err, &ae) && ae.status < 500 {
		c.memoryMax = -2
		c.log.Warn("the memory is not measured: the status page cannot be read", "error", err)
		return
	}
	if err != nil {
		return
	}
	c.memoryMax = max(c.memoryMax, st.Memory.TotalBytes)
}

// whileSampling runs f while reading the memory of the status page every
// second.
func (c *checker) whileSampling(ctx context.Context, f func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				c.sampleMemory(ctx)
			case <-ctx.Done():
				return
			}
		}
	})
	f()
	cancel()
	wg.Wait()
}

// speed returns the transfer speed of size bytes in d.
func speed(size int64, d time.Duration) string {
	return fmt.Sprintf("%.1f s (%.1f MiB/s)", d.Seconds(), float64(size)/mib/d.Seconds())
}

// measureLarge uploads one file of -large-size bytes, downloads it and
// checks its SHA-256.
func (c *checker) measureLarge(ctx context.Context, cfg siteConfig) {
	size := c.opts.largeSize
	if cfg.Limits.MaxFileBytes > 0 && size > cfg.Limits.MaxFileBytes {
		c.fail("the large file is over the file size limit of the site", fmt.Errorf("%s > %s; set -large-size", formatBytes(size), formatBytes(cfg.Limits.MaxFileBytes)))
		return
	}
	const seed = 1
	label := "large file " + formatBytes(size)
	c.log.Info("computing the SHA-256 of the large file", "size", formatBytes(size))
	want := contentSHA256(seed, size)
	var f fileRef
	c.whileSampling(ctx, func() {
		c.log.Info("uploading the large file")
		start := time.Now()
		var err error
		f, err = c.uploadContent(ctx, cfg, "perfcheck-large.bin", seed, size)
		if err != nil {
			c.fail("the upload of the large file failed", err)
			return
		}
		c.add("upload "+label, speed(size, time.Since(start)))
		c.log.Info("downloading the large file")
		start = time.Now()
		sum, n, err := c.download(ctx, f.ID)
		if err != nil {
			c.fail("the download of the large file failed", err)
			return
		}
		c.add("download "+label, speed(n, time.Since(start)))
		if n != size || sum != want {
			c.mismatches.Add(1)
			c.log.Error("the downloaded large file differs from the upload", "size", n)
		}
	})
	c.cleanUp(ctx, f.ID)
}

// measureParallel uploads one file of -parallel-size bytes and downloads it
// -parallel times at once, with the goroutine check of the status command.
func (c *checker) measureParallel(ctx context.Context, cfg siteConfig) {
	size := c.opts.parallelSize
	if cfg.Limits.MaxFileBytes > 0 && size > cfg.Limits.MaxFileBytes {
		c.fail("the file of the parallel downloads is over the file size limit of the site", fmt.Errorf("%s > %s; set -parallel-size", formatBytes(size), formatBytes(cfg.Limits.MaxFileBytes)))
		return
	}
	const seed = 2
	want := contentSHA256(seed, size)
	c.log.Info("uploading the file of the parallel downloads", "size", formatBytes(size))
	f, err := c.uploadContent(ctx, cfg, "perfcheck-parallel.bin", seed, size)
	if err != nil {
		c.fail("the upload of the file of the parallel downloads failed", err)
		return
	}
	defer c.cleanUp(ctx, f.ID)
	// The goroutines of the server are counted without connections of
	// perfcheck, which each keep a goroutine of the server while idle.
	c.http.CloseIdleConnections()
	before, statusOK := c.goroutines(ctx)
	n := c.opts.parallel
	label := fmt.Sprintf("parallel downloads %d x %s", n, formatBytes(size))
	c.whileSampling(ctx, func() {
		c.log.Info("downloading in parallel", "downloads", n)
		var total int64
		var mu sync.Mutex
		var wg sync.WaitGroup
		start := time.Now()
		for range n {
			wg.Go(func() {
				sum, got, err := c.download(ctx, f.ID)
				if err != nil {
					c.fail("a parallel download failed", err)
					return
				}
				if got != size || sum != want {
					c.mismatches.Add(1)
					c.log.Error("a parallel download differs from the upload", "size", got)
				}
				mu.Lock()
				total += got
				mu.Unlock()
			})
		}
		wg.Wait()
		c.add(label, "total "+speed(total, time.Since(start)))
	})
	c.http.CloseIdleConnections()
	if statusOK {
		c.checkGoroutines(ctx, before)
	}
}

// goroutines returns the goroutines of the server from the status command,
// and false without a status command or when it fails.
func (c *checker) goroutines(ctx context.Context) (int, bool) {
	if len(c.opts.statusCmd) == 0 {
		c.leak = "not checked (no status command after --)"
		return 0, false
	}
	out, err := exec.CommandContext(ctx, c.opts.statusCmd[0], c.opts.statusCmd[1:]...).Output()
	if err != nil {
		c.leak = "not checked (the status command failed)"
		c.leakFailed = true
		c.log.Error("the status command failed", "error", err)
		return 0, false
	}
	var st struct {
		Goroutines *int `json:"goroutines"`
	}
	if err := json.Unmarshal(out, &st); err != nil || st.Goroutines == nil {
		c.leak = "not checked (the status command printed no goroutines)"
		c.leakFailed = true
		c.log.Error("the status command printed no JSON with goroutines")
		return 0, false
	}
	return *st.Goroutines, true
}

// checkGoroutines waits up to -leak-wait for the goroutines of the server to
// return to before.
func (c *checker) checkGoroutines(ctx context.Context, before int) {
	deadline := time.Now().Add(c.opts.leakWait)
	start := time.Now()
	for {
		now, ok := c.goroutines(ctx)
		if !ok {
			return
		}
		if now <= before {
			c.leak = fmt.Sprintf("%d before, %d after %.0f s", before, now, time.Since(start).Seconds())
			return
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			c.leak = fmt.Sprintf("%d before, still %d after %s", before, now, c.opts.leakWait)
			c.leakFailed = true
			c.log.Error("the goroutines of the server did not return after the parallel downloads", "before", before, "after", now)
			return
		}
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
		}
	}
}

// cleanUp deletes the file id unless -keep is set (a zero id is skipped).
func (c *checker) cleanUp(ctx context.Context, id int64) {
	if id == 0 || c.opts.keep || ctx.Err() != nil {
		return
	}
	if err := c.deleteFile(ctx, id); err != nil {
		c.fail("cannot delete a file of perfcheck", err)
	}
}

// filePage is the part of a page of GET /files that perfcheck uses.
type filePage struct {
	Items      []fileRef `json:"items"`
	NextCursor *string   `json:"next_cursor"`
	Total      *int64    `json:"total"`
}

// measureList uploads the list files that are missing and measures the
// list requests.
func (c *checker) measureList(ctx context.Context, cfg siteConfig) {
	var page filePage
	if err := c.get(ctx, "/files?"+url.Values{"scope": {"mine"}, "q": {listPrefix}, "with_total": {"true"}, "limit": {"1"}}.Encode(), &page); err != nil {
		c.fail("cannot count the list files", err)
		return
	}
	have := 0
	if page.Total != nil {
		have = int(*page.Total)
	}
	if missing := c.opts.listFiles - have; missing > 0 {
		c.log.Info("uploading the missing list files", "have", have, "missing", missing)
		if !c.seedList(ctx, cfg, missing) {
			return
		}
	}
	var all filePage
	if err := c.get(ctx, "/files?"+url.Values{"scope": {"all"}, "with_total": {"true"}, "limit": {"1"}}.Encode(), &all); err != nil {
		c.fail("cannot count the files", err)
		return
	}
	if all.Total != nil {
		c.add("list files", fmt.Sprintf("%d (%d of perfcheck); the first page holds 50 files", *all.Total, max(have, c.opts.listFiles)))
	}
	var first filePage
	if err := c.get(ctx, "/files?"+url.Values{"scope": {"all"}, "limit": {"50"}}.Encode(), &first); err != nil {
		c.fail("cannot read the first page of the list", err)
		return
	}
	type query struct {
		label  string
		values url.Values
	}
	var queries []query
	for _, scope := range []string{"all", "mine"} {
		for _, sort := range []string{"uploaded", "expires", "name", "size", "downloads"} {
			for _, order := range []string{"desc", "asc"} {
				queries = append(queries, query{
					fmt.Sprintf("list scope=%s sort=%s order=%s", scope, sort, order),
					url.Values{"scope": {scope}, "sort": {sort}, "order": {order}},
				})
			}
		}
	}
	for _, scope := range []string{"shared", "others"} {
		queries = append(queries, query{"list scope=" + scope, url.Values{"scope": {scope}}})
	}
	if first.NextCursor != nil {
		queries = append(queries, query{"list scope=all next page", url.Values{"scope": {"all"}, "cursor": {*first.NextCursor}}})
	}
	queries = append(queries,
		query{"list scope=all with_total", url.Values{"scope": {"all"}, "with_total": {"true"}}},
		query{"list scope=all keyword (every list file)", url.Values{"scope": {"all"}, "q": {listPrefix}}},
	)
	if len(first.Items) > 0 {
		queries = append(queries, query{"list scope=all keyword (one file)", url.Values{"scope": {"all"}, "q": {first.Items[0].Name}}})
	}
	pace := time.NewTicker(seedInterval)
	defer pace.Stop()
	for _, q := range queries {
		q.values.Set("limit", "50")
		path := "/files?" + q.values.Encode()
		var times []time.Duration
		for range c.opts.listRuns {
			select {
			case <-pace.C:
			case <-ctx.Done():
				return
			}
			start := time.Now()
			var p filePage
			if err := c.get(ctx, path, &p); err != nil {
				c.fail("a list request failed", err)
				break
			}
			times = append(times, time.Since(start))
		}
		if len(times) > 0 {
			slices.Sort(times)
			c.add(q.label, fmt.Sprintf("median %s, max %s", ms(times[len(times)/2]), ms(times[len(times)-1])))
		}
	}
}

// ms writes d in milliseconds with one decimal.
func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 1, 64) + " ms"
}

// seedList uploads n small list files, a few at a time and paced below the
// request limit of the API key. It returns false when one fails.
func (c *checker) seedList(ctx context.Context, cfg siteConfig, n int) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stamp := time.Now().UTC().Format("20060102150405")
	jobs := make(chan int)
	var failed bool
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range jobs {
				name := fmt.Sprintf("%s%s-%06d.txt", listPrefix, stamp, i)
				if _, err := c.uploadSmall(ctx, cfg, name, []byte(name+"\n")); err != nil {
					if ctx.Err() == nil {
						c.fail("the upload of a list file failed", err)
					}
					mu.Lock()
					failed = true
					mu.Unlock()
					cancel()
					return
				}
			}
		})
	}
	pace := time.NewTicker(seedInterval)
	defer pace.Stop()
feed:
	for i := range n {
		select {
		case <-pace.C:
		case <-ctx.Done():
			break feed
		}
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
		if (i+1)%5000 == 0 {
			c.log.Info("list files uploaded", "count", i+1, "of", n)
		}
	}
	close(jobs)
	wg.Wait()
	return !failed && ctx.Err() == nil
}
