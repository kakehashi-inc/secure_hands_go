// Command perfcheck measures a running SecureHands site through its API with
// an API key and prints the values as a table on the standard output:
//
//   - the upload and the download speed of one large file (-large-size),
//   - the total speed of parallel downloads of one file (-parallel and
//     -parallel-size),
//   - the largest memory use that the status page of the site reports while
//     these run,
//   - the response time of the first page of the file list for each scope,
//     sort and order, the next page, the total and the keyword search, with
//     -list-files files of the API key owner (perfcheck uploads the missing
//     ones, named perfcheck-list-..., and leaves them for the next run).
//
// The values pass or fail nothing. perfcheck exits 1 only when a check of
// correctness fails: a request failed or the server answered 5xx, a
// download differs from what was uploaded, or, when a status command is
// given, the goroutines of the server do not return to their number before
// the parallel downloads within -leak-wait. The status command (the
// arguments after "--") must print the JSON of "secure_hands service status
// --json" of the server, for example
//
//	go run ./tools/perfcheck -url https://files.example.org -api-key-file key.txt \
//	  -- ssh files.example.org secure_hands --data-dir /srv/secure_hands/data service status --json
//
// The API key needs the scopes files:read, files:write and files:delete (the
// large file and the file of the parallel downloads are deleted at the end
// unless -keep is set), and settings:read with an administrator as its owner
// for the memory values (without them the memory is reported as not
// measured). It uses only the standard library.
//
// Exit codes: 0 every check passed, 1 a check failed, 2 invalid arguments,
// 6 the API key file or the CA file could not be read.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Exit codes.
const (
	exitSuccess  = 0
	exitFailed   = 1
	exitArgument = 2
	exitFileIO   = 6
)

const (
	kib = 1 << 10
	mib = 1 << 20
	gib = 1 << 30
)

// options are the parsed command line.
type options struct {
	siteURL      string
	keyFile      string
	caFile       string
	largeSize    int64
	parallelSize int64
	parallel     int
	listFiles    int
	listRuns     int
	leakWait     time.Duration
	keep         bool
	quiet        bool
	statusCmd    []string
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run parses args, measures the site and returns the exit code. stdin is
// read for "-api-key-file -".
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, code := parseArgs(args, stderr)
	if code != exitSuccess {
		return code
	}
	key, err := readKey(opts.keyFile, stdin)
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return exitFileIO
	}
	client, err := newHTTPClient(opts.caFile, opts.parallel)
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return exitFileIO
	}
	level := slog.LevelInfo
	if opts.quiet {
		level = slog.LevelWarn
	}
	c := &checker{
		opts: opts,
		base: strings.TrimSuffix(opts.siteURL, "/") + "/api/v1",
		key:  key,
		http: client,
		log:  slog.New(newLineHandler(stdout, stderr, level)),
	}
	if u, _ := url.Parse(opts.siteURL); u.Scheme == "http" && !isLoopback(u.Hostname()) {
		c.log.Warn("the site URL uses http: the API key is sent unencrypted")
	}
	c.measure(ctx)
	c.report(stdout)
	if c.failed() {
		return exitFailed
	}
	return exitSuccess
}

// isLoopback reports whether host is localhost or a loopback IP address.
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// parseArgs parses the flags and the status command of args.
func parseArgs(args []string, stderr io.Writer) (options, int) {
	opts := options{largeSize: 10 * gib, parallelSize: 1 * gib}
	fs := flag.NewFlagSet("perfcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: perfcheck -url URL -api-key-file FILE [flags] [-- STATUS COMMAND...]")
		fs.PrintDefaults()
	}
	fs.StringVar(&opts.siteURL, "url", "", "public `URL` of the site")
	fs.StringVar(&opts.keyFile, "api-key-file", "", "`FILE` with the API key on its first line (- reads the standard input)")
	fs.StringVar(&opts.caFile, "ca-file", "", "PEM `FILE` of a certificate authority to trust in addition to the system ones")
	fs.Var((*sizeFlag)(&opts.largeSize), "large-size", "`SIZE` of the large file (bytes, or with KiB, MiB or GiB; 0 skips the large file)")
	fs.Var((*sizeFlag)(&opts.parallelSize), "parallel-size", "`SIZE` of the file of the parallel downloads (0 skips them)")
	fs.IntVar(&opts.parallel, "parallel", 50, "number of parallel downloads (1 to 200)")
	fs.IntVar(&opts.listFiles, "list-files", 100000, "number of files of the list measurements (0 skips them)")
	fs.IntVar(&opts.listRuns, "list-runs", 5, "times each list request is measured (1 to 100)")
	fs.DurationVar(&opts.leakWait, "leak-wait", 10*time.Minute, "how long the goroutines of the server may take to return after the parallel downloads")
	fs.BoolVar(&opts.keep, "keep", false, "keep the large file and the file of the parallel downloads")
	fs.BoolVar(&opts.quiet, "q", false, "print only the table of the results (and the warnings and errors)")
	if err := fs.Parse(args); err != nil {
		return opts, exitArgument
	}
	opts.statusCmd = fs.Args()
	var problems []string
	if u, err := url.Parse(opts.siteURL); opts.siteURL == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		problems = append(problems, "-url must be the http or https URL of the site")
	}
	if opts.keyFile == "" {
		problems = append(problems, "-api-key-file is required")
	}
	if opts.largeSize < 0 || opts.parallelSize < 0 {
		problems = append(problems, "-large-size and -parallel-size must not be negative")
	}
	if opts.parallel < 1 || opts.parallel > 200 {
		problems = append(problems, "-parallel must be 1 to 200")
	}
	if opts.listFiles < 0 {
		problems = append(problems, "-list-files must not be negative")
	}
	if opts.listRuns < 1 || opts.listRuns > 100 {
		problems = append(problems, "-list-runs must be 1 to 100")
	}
	if opts.leakWait <= 0 {
		problems = append(problems, "-leak-wait must be positive")
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(stderr, "Error:", p)
		}
		fs.Usage()
		return opts, exitArgument
	}
	return opts, exitSuccess
}

// sizeFlag is a size in bytes, written as a number of bytes or with the
// suffix KiB, MiB or GiB.
type sizeFlag int64

func (s *sizeFlag) String() string { return formatBytes(int64(*s)) }

func (s *sizeFlag) Set(v string) error {
	n, err := parseSize(v)
	if err != nil {
		return err
	}
	*s = sizeFlag(n)
	return nil
}

// parseSize reads a number of bytes with an optional KiB, MiB or GiB suffix.
func parseSize(v string) (int64, error) {
	unit := int64(1)
	num := v
	for _, s := range []struct {
		suffix string
		unit   int64
	}{{"GiB", gib}, {"MiB", mib}, {"KiB", kib}} {
		if rest, ok := strings.CutSuffix(v, s.suffix); ok {
			num, unit = strings.TrimSpace(rest), s.unit
			break
		}
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 0 || n > (1<<62)/unit {
		return 0, fmt.Errorf("invalid size %q: use a number of bytes, or a number with KiB, MiB or GiB", v)
	}
	return n * unit, nil
}

// formatBytes writes n in the largest of GiB, MiB and KiB that it reaches.
func formatBytes(n int64) string {
	switch {
	case n >= gib && n%gib == 0:
		return fmt.Sprintf("%d GiB", n/gib)
	case n >= gib:
		return fmt.Sprintf("%.1f GiB", float64(n)/gib)
	case n >= mib:
		return fmt.Sprintf("%.1f MiB", float64(n)/mib)
	case n >= kib:
		return fmt.Sprintf("%.1f KiB", float64(n)/kib)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// readKey returns the first line of the file at path ("-" reads stdin).
func readKey(path string, stdin io.Reader) (string, error) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(io.LimitReader(stdin, 4*kib))
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("cannot read the API key: %w", err)
	}
	line, _, _ := strings.Cut(string(b), "\n")
	key := strings.TrimSpace(line)
	if key == "" {
		return "", errors.New("the API key file is empty")
	}
	return key, nil
}

// newHTTPClient returns the client of the API: HTTP/2 when the server offers
// it, no transparent compression, enough idle connections for parallel
// downloads, and the certificate authority of caFile in addition to the
// system ones.
func newHTTPClient(caFile string, parallel int) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableCompression = true
	tr.ForceAttemptHTTP2 = true
	tr.MaxIdleConnsPerHost = parallel + 4
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("cannot read the CA file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%s holds no PEM certificate", caFile)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: tr}, nil
}
