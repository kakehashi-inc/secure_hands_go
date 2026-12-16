//go:build linux

package workers

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// The idle test runs only when idleTestEnv is "1" (make idle-test).
const idleTestEnv = "SECURE_HANDS_IDLE_TEST"

const (
	// idleGOMAXPROCS is the GOMAXPROCS of the server and the reference server.
	idleGOMAXPROCS = "2"
	// idleSettle is the wait between the preparation and the first
	// measurement: the delay of the usage statistics and 30 seconds.
	idleSettle = services.UsageSaveDelay + 30*time.Second
	// idleWindow is how long the processes are left alone between the two
	// measurements.
	idleWindow = 10 * time.Minute
	// idleMaxCPUTicks is the largest CPU time increase, in USER_HZ (100)
	// ticks: 200 ms. The Go runtime keeps running while idle (a forced GC
	// every 2 minutes and sysmon, which sleeps up to a minute).
	idleMaxCPUTicks = 20
	// idleMaxExtraSwitches is how many more context switches than the
	// reference server the server may make.
	idleMaxExtraSwitches = 100
	// idleWakeBytes is the size of the eventfd write with which the Go
	// runtime wakes the thread waiting in the network poller. Garbage
	// collections and runtime timers may make that write even in the
	// reference server; wchar counts it although nothing leaves the process.
	idleWakeBytes = 8
	// idleStartTimeout bounds the wait for a process to answer.
	idleStartTimeout = 30 * time.Second
)

// idleFileDaysKeys are the settings that give how many days each kind of log
// file is kept, by the directory name of the kind.
var idleFileDaysKeys = map[string]string{
	"app":    settings.LogsAppFileDays,
	"error":  settings.LogsErrorFileDays,
	"auth":   settings.LogsAuthFileDays,
	"access": settings.LogsAccessFileDays,
	"audit":  settings.LogsAuditFileDays,
}

// idleLogFileName matches the name of a log file of a past or current day.
var idleLogFileName = regexp.MustCompile(`^([a-z]+)-(\d{4}-\d{2}-\d{2})\.(log|jsonl)$`)

// procSample holds the counters of one process read from /proc.
type procSample struct {
	cpuTicks   int64 // utime + stime of /proc/<pid>/stat
	writeBytes int64 // write_bytes of /proc/<pid>/io
	wchar      int64 // wchar of /proc/<pid>/io
	switches   int64 // voluntary and nonvoluntary context switches of all threads
}

// fileState is the size and modification time of one file or directory.
type fileState struct {
	size  int64
	mtime int64 // UNIX nanoseconds
}

// idleStatus is the part of "service status --json" the idle test checks.
type idleStatus struct {
	Goroutines  int     `json:"goroutines"`
	NextTimerAt *string `json:"next_timer_at"`
}

// TestIdle checks that the server does no periodic work while idle: after
// setup with an administrator and SMTP pointed at tools/smtpsink, a start,
// one /healthz request and the preparation of idlePrepare, it leaves the
// server and a minimal reference server alone for idleWindow and compares
// their CPU time, writes and context switches, the files of the data
// directory, the goroutine count, the next timer deadline and the SMTP
// connections, of which there must be none.
func TestIdle(t *testing.T) {
	if os.Getenv(idleTestEnv) != "1" {
		t.Skip("set " + idleTestEnv + "=1 to run the idle test (make idle-test)")
	}
	work := t.TempDir()
	bin := filepath.Join(work, "secure_hands")
	ref := filepath.Join(work, "idleref")
	sink := filepath.Join(work, "smtpsink")
	idleBuild(t, "../..", bin, ".")
	idleBuild(t, "../..", ref, "./app/workers/testdata/idleref")
	idleBuild(t, "../..", sink, "./tools/smtpsink")

	dataDir, mailDir := filepath.Join(work, "data"), filepath.Join(work, "mail")
	port, refPort, sinkPort := idleFreePort(t), idleFreePort(t), idleFreePort(t)
	sinkOut := &lockedBuffer{}
	idleStart(t, sinkOut, sink, "-dir", mailDir, "-addr", net.JoinHostPort("127.0.0.1", strconv.Itoa(sinkPort)))
	if err := idleWait(func() error { _, err := idleSMTPConnections(mailDir); return err }); err != nil {
		t.Fatalf("smtpsink did not start: %v\n%s", err, sinkOut.String())
	}
	idleSetup(t, bin, dataDir, port, sinkPort)

	started := time.Now().Unix()
	srvOut, refOut := &lockedBuffer{}, &lockedBuffer{}
	srv := idleStart(t, srvOut, bin, "--data-dir", dataDir, "service", "start")
	if err := idleWait(func() error { _, err := idleReadStatus(bin, dataDir); return err }); err != nil {
		t.Fatalf("server did not start: %v\n%s", err, srvOut.String())
	}
	base := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if err := idleGet(base + "/healthz"); err != nil {
		t.Fatalf("healthz: %v\n%s", err, srvOut.String())
	}
	expiresAt, err := idlePrepare(base)
	if err != nil {
		t.Fatalf("preparation: %v\n%s", err, srvOut.String())
	}
	if names, _ := filepath.Glob(filepath.Join(mailDir, "*.eml")); len(names) != 1 {
		t.Fatalf("the test mail reached smtpsink %d times\n%s", len(names), sinkOut.String())
	}
	refProc := idleStart(t, refOut, ref, "-addr", net.JoinHostPort("127.0.0.1", strconv.Itoa(refPort)))
	if err := idleWait(func() error { return idleGet("http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(refPort)) + "/") }); err != nil {
		t.Fatalf("reference server did not start: %v\n%s", err, refOut.String())
	}
	time.Sleep(idleSettle)

	status1, err := idleReadStatus(bin, dataDir)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	ready := time.Now().Unix()
	srv1 := idleReadProc(t, srv.Process.Pid)
	ref1 := idleReadProc(t, refProc.Process.Pid)
	files1 := idleListFiles(t, dataDir)
	printed1 := len(srvOut.String())
	smtp1, err := idleSMTPConnections(mailDir)
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(idleWindow)

	srv2 := idleReadProc(t, srv.Process.Pid)
	ref2 := idleReadProc(t, refProc.Process.Pid)
	files2 := idleListFiles(t, dataDir)
	printed2 := len(srvOut.String())
	smtp2, err := idleSMTPConnections(mailDir)
	if err != nil {
		t.Fatal(err)
	}
	status2, err := idleReadStatus(bin, dataDir)
	if err != nil {
		t.Fatalf("status: %v", err)
	}

	cpu := srv2.cpuTicks - srv1.cpuTicks
	if cpu > idleMaxCPUTicks {
		t.Errorf("CPU time grew by %d ticks; at most %d", cpu, idleMaxCPUTicks)
	}
	if d := srv2.writeBytes - srv1.writeBytes; d != 0 {
		t.Errorf("the server wrote %d bytes to storage (write_bytes)", d)
	}
	if d := srv2.wchar - srv1.wchar; d%idleWakeBytes != 0 || d/idleWakeBytes > idleMaxExtraSwitches {
		t.Errorf("the server wrote %d bytes (wchar); only runtime wake-ups of %d bytes, at most %d, are expected",
			d, idleWakeBytes, idleMaxExtraSwitches)
	}
	if printed2 != printed1 {
		t.Errorf("the server printed %d bytes to its standard output and error", printed2-printed1)
	}
	if changed := idleChangedFiles(files1, files2); len(changed) > 0 {
		t.Errorf("files changed in the data directory: %s", strings.Join(changed, ", "))
	}
	switches, refSwitches := srv2.switches-srv1.switches, ref2.switches-ref1.switches
	if switches > refSwitches+idleMaxExtraSwitches {
		t.Errorf("context switches grew by %d; at most %d (reference %d + %d)",
			switches, refSwitches+idleMaxExtraSwitches, refSwitches, idleMaxExtraSwitches)
	}
	if smtp2 != smtp1 {
		t.Errorf("the server opened %d SMTP connections", smtp2-smtp1)
	}
	if status1.Goroutines != status2.Goroutines {
		t.Errorf("goroutines changed from %d to %d", status1.Goroutines, status2.Goroutines)
	}
	lo, hi, err := idleExpectedNextTimer(dataDir, started, ready)
	if err != nil {
		t.Fatalf("expected next timer: %v", err)
	}
	// The uploaded file is removed FilePurgeDelay after its expiry, which
	// comes before any log retention deadline (at least a day away).
	purge := expiresAt + models.FilePurgeDelay
	lo, hi = min(lo, purge), min(hi, purge)
	next, err := idleParseTime(status2.NextTimerAt)
	if err != nil {
		t.Errorf("next_timer_at: %v", err)
	} else if next < lo || next > hi {
		t.Errorf("next_timer_at is %s; expected between %s and %s",
			idleTimeText(next), idleTimeText(lo), idleTimeText(hi))
	}

	if t.Failed() {
		t.Logf("server: start %+v end %+v", srv1, srv2)
		t.Logf("reference: start %+v end %+v", ref1, ref2)
		t.Logf("status: start %s end %s", idleStatusText(status1), idleStatusText(status2))
		t.Logf("files at start: %v", files1)
		t.Logf("files at end: %v", files2)
		t.Logf("server output:\n%s", srvOut.String())
		t.Logf("reference output:\n%s", refOut.String())
	}
}

// idleBuild builds the package pkg of the module in dir into out.
func idleBuild(t *testing.T, dir, out, pkg string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", out, pkg)
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, b)
	}
}

// idleFreePort returns a TCP port of 127.0.0.1 that was free a moment ago.
func idleFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// The administrator that idleSetup creates.
const (
	idleAdminEmail    = "admin@example.org"
	idleAdminPassword = "quiet harbor lantern 2048"
)

// idleSetup sets up dataDir with bin: local storage, the administrator
// idleAdminEmail, the public URL on 127.0.0.1:port behind a proxy and SMTP
// without TLS or authentication to 127.0.0.1:smtpPort.
func idleSetup(t *testing.T, bin, dataDir string, port, smtpPort int) {
	t.Helper()
	passwordFile := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(passwordFile, []byte(idleAdminPassword+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	url := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	cmd := exec.Command(bin, "--data-dir", dataDir, "-q", "setup",
		"--public-url", url, "--exposure", "proxy", "--port", strconv.Itoa(port),
		"--admin-email", idleAdminEmail, "--admin-password-file", passwordFile,
		"--set", settings.SMTPHost+"=127.0.0.1", "--set", settings.SMTPPort+"="+strconv.Itoa(smtpPort),
		"--set", settings.SMTPSecurity+"="+settings.SMTPSecurityNone, "--set", settings.SMTPFromAddress+"=noreply@example.org", "-y")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("setup: %v\n%s", err, b)
	}
}

// The file that idlePrepare uploads: 1 KiB that expires in an hour and may
// be downloaded 10 times.
const (
	idleFileSize      = 1024
	idleFileExpiresIn = 3600
	idleFileDownloads = 10
)

// idlePrepare signs the administrator in at base, uploads a file
// (POST /api/v1/files), opens its download page (/s) and downloads it
// (/dl), opens the event stream and closes it after its first line, sends
// the test mail (POST /api/v1/system/mail/test) and signs out, each request
// on its own connection. It returns the expiry of the file in UNIX seconds.
func idlePrepare(base string) (int64, error) {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second}
	body, err := json.Marshal(map[string]string{"email": idleAdminEmail, "password": idleAdminPassword})
	if err != nil {
		return 0, err
	}
	resp, err := client.Post(base+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	var login struct {
		CSRFToken string `json:"csrf_token"`
	}
	err = idleDecode(resp, http.StatusOK, &login)
	if err != nil {
		return 0, fmt.Errorf("login: %v", err)
	}
	cookies := resp.Cookies()
	// send sends a request of the signed-in administrator; the session
	// cookie is Secure, so it is sent by hand over plain HTTP.
	send := func(method, url string, body io.Reader, header map[string]string) (*http.Response, error) {
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			return nil, err
		}
		for _, c := range cookies {
			req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
		req.Header.Set("X-CSRF-Token", login.CSRFToken)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		return client.Do(req)
	}

	options, err := json.Marshal(map[string]any{
		"name": "idle.txt", "expires_in": idleFileExpiresIn, "downloads_remaining": idleFileDownloads,
	})
	if err != nil {
		return 0, err
	}
	resp, err = send(http.MethodPost, base+"/api/v1/files", bytes.NewReader(make([]byte, idleFileSize)), map[string]string{
		"Content-Type":        "application/octet-stream",
		"X-SH-Upload-Options": base64.RawURLEncoding.EncodeToString(options),
	})
	if err != nil {
		return 0, err
	}
	var file struct {
		ExpiresAt string `json:"expires_at"`
		ShareURL  string `json:"share_url"`
		DirectURL string `json:"direct_url"`
	}
	if err := idleDecode(resp, http.StatusCreated, &file); err != nil {
		return 0, fmt.Errorf("upload: %v", err)
	}
	expires, err := time.Parse(time.RFC3339, file.ExpiresAt)
	if err != nil {
		return 0, fmt.Errorf("upload: expires_at: %v", err)
	}

	if err := idleGet(file.ShareURL); err != nil {
		return 0, fmt.Errorf("download page: %v", err)
	}
	resp, err = client.Get(file.DirectURL)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || n != idleFileSize {
		return 0, fmt.Errorf("download: status %d, %d bytes, %v", resp.StatusCode, n, err)
	}

	resp, err = send(http.MethodGet, base+"/api/v1/events", nil, map[string]string{"Accept": "text/event-stream"})
	if err != nil {
		return 0, err
	}
	_, err = bufio.NewReader(resp.Body).ReadString('\n')
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("event stream: status %d, %v", resp.StatusCode, err)
	}

	resp, err = send(http.MethodPost, base+"/api/v1/system/mail/test", strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return 0, err
	}
	var mailResult struct {
		OK bool `json:"ok"`
	}
	if err := idleDecode(resp, http.StatusOK, &mailResult); err != nil || !mailResult.OK {
		return 0, fmt.Errorf("test mail: %+v, %v", mailResult, err)
	}

	resp, err = send(http.MethodPost, base+"/api/v1/auth/logout", nil, nil)
	if err != nil {
		return 0, err
	}
	if err := idleDecode(resp, http.StatusNoContent, nil); err != nil {
		return 0, fmt.Errorf("logout: %v", err)
	}
	return expires.Unix(), nil
}

// idleSMTPConnections returns the number of connections that smtpsink
// writing to mailDir accepted.
func idleSMTPConnections(mailDir string) (int, error) {
	b, err := os.ReadFile(filepath.Join(mailDir, "connections"))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

// idleDecode closes resp after checking its status and decoding its JSON
// body into out, when out is not nil.
func idleDecode(resp *http.Response, status int, out any) error {
	defer resp.Body.Close()
	if resp.StatusCode != status {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("status %d: %s", resp.StatusCode, b)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// idleStart starts name with args and GOMAXPROCS=idleGOMAXPROCS, writing
// its output to out, and stops it when the test ends.
func idleStart(t *testing.T, out *lockedBuffer, name string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "GOMAXPROCS="+idleGOMAXPROCS)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(idleStartTimeout):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	return cmd
}

// idleWait calls check until it succeeds or idleStartTimeout passes, and
// returns its last error.
func idleWait(check func() error) error {
	deadline := time.Now().Add(idleStartTimeout)
	for {
		err := check()
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// idleGet sends one GET to url without keep-alive and expects 200.
func idleGet(url string) error {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// idleReadStatus runs "service status --json" on dataDir.
func idleReadStatus(bin, dataDir string) (idleStatus, error) {
	var st idleStatus
	cmd := exec.Command(bin, "--data-dir", dataDir, "--json", "service", "status")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return st, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return st, fmt.Errorf("%v: %s", err, out)
	}
	return st, nil
}

// idleReadProc reads the counters of pid from /proc. A failure ends the
// test, since the idle test cannot judge without them.
func idleReadProc(t *testing.T, pid int) procSample {
	t.Helper()
	var s procSample
	dir := filepath.Join("/proc", strconv.Itoa(pid))
	stat, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		t.Fatalf("read /proc: %v", err)
	}
	// The fields after the command name, which is in parentheses, start
	// with the state (field 3); utime and stime are fields 14 and 15.
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) < 13 {
		t.Fatalf("unexpected %s/stat: %q", dir, stat)
	}
	s.cpuTicks = idleInt(t, fields[11]) + idleInt(t, fields[12])

	io := idleKeyValues(t, filepath.Join(dir, "io"))
	s.writeBytes, s.wchar = idleInt(t, io["write_bytes"]), idleInt(t, io["wchar"])

	tasks, err := os.ReadDir(filepath.Join(dir, "task"))
	if err != nil {
		t.Fatalf("read /proc: %v", err)
	}
	for _, task := range tasks {
		st := idleKeyValues(t, filepath.Join(dir, "task", task.Name(), "status"))
		s.switches += idleInt(t, st["voluntary_ctxt_switches"]) + idleInt(t, st["nonvoluntary_ctxt_switches"])
	}
	return s
}

// idleKeyValues reads the "key: value" lines of path.
func idleKeyValues(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read /proc: %v", err)
	}
	m := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), ":"); ok {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}

// idleInt parses a counter of /proc.
func idleInt(t *testing.T, s string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatalf("unexpected /proc value %q", s)
	}
	return n
}

// idleListFiles returns the size and modification time of every file and
// directory under dir, by the path relative to dir.
func idleListFiles(t *testing.T, dir string) map[string]fileState {
	t.Helper()
	files := map[string]fileState{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[rel] = fileState{size: info.Size(), mtime: info.ModTime().UnixNano()}
		return nil
	})
	if err != nil {
		t.Fatalf("list the data directory: %v", err)
	}
	return files
}

// idleChangedFiles returns the paths that were added, removed or changed
// between before and after.
func idleChangedFiles(before, after map[string]fileState) []string {
	var changed []string
	for path, b := range before {
		if a, ok := after[path]; !ok || a != b {
			changed = append(changed, path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			changed = append(changed, path)
		}
	}
	return changed
}

// idleExpectedNextTimer returns the range of the next timer deadline: the
// earliest log retention deadline read from the database and the log files
// of dataDir (read-only), raised to the startup run plus one hour, where
// the startup run happened between the UNIX seconds started and ready.
func idleExpectedNextTimer(dataDir string, started, ready int64) (lo, hi int64, err error) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, modules.DBFileName)+"?mode=ro")
	if err != nil {
		return 0, 0, err
	}
	defer db.Close()
	snap, err := settings.Read(ctx, db)
	if err != nil {
		return 0, 0, err
	}
	var at int64
	found := false
	take := func(t int64) {
		if !found || t < at {
			at, found = t, true
		}
	}
	const day = 86400
	for _, table := range []string{"access_logs", "audit_logs"} {
		for _, q := range []struct {
			where string
			days  int64
		}{
			{"WHERE ip IS NOT NULL", snap.Int(settings.LogsIPRetentionDays)},
			{"", snap.Int(settings.LogsRetentionDays)},
		} {
			var oldest sql.NullInt64
			if err := db.QueryRowContext(ctx, "SELECT MIN(occurred_at) FROM "+table+" "+q.where).Scan(&oldest); err != nil {
				return 0, 0, err
			}
			if oldest.Valid {
				take(oldest.Int64 + q.days*day)
			}
		}
	}
	for kind, key := range idleFileDaysKeys {
		entries, err := os.ReadDir(filepath.Join(dataDir, modules.LogsDirName, kind))
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return 0, 0, err
		}
		days := int(snap.Int(key))
		for _, e := range entries {
			var y, d int
			var m time.Month
			if match := idleLogFileName.FindStringSubmatch(e.Name()); match != nil && match[1] == kind {
				date, err := time.ParseInLocation("2006-01-02", match[2], time.Local)
				if err != nil {
					return 0, 0, err
				}
				y, m, d = date.Date()
			} else if kind == "auth" && e.Name() == "auth.log" {
				info, err := e.Info()
				if err != nil {
					return 0, 0, err
				}
				y, m, d = info.ModTime().In(time.Local).Date()
			} else {
				continue
			}
			take(time.Date(y, m, d+1+days, 0, 0, 0, 0, time.Local).Unix())
		}
	}
	if !found {
		return 0, 0, fmt.Errorf("no log rows and no log files in %s", dataDir)
	}
	const interval = 3600
	return max(at, started+interval), max(at, ready+interval), nil
}

// idleParseTime parses an RFC 3339 time of the status into UNIX seconds.
func idleParseTime(s *string) (int64, error) {
	if s == nil {
		return 0, fmt.Errorf("null")
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		return 0, err
	}
	return t.Unix(), nil
}

// idleTimeText renders UNIX seconds in the OS time zone.
func idleTimeText(sec int64) string {
	return i18n.FormatRFC3339(time.Unix(sec, 0), time.Local)
}

// idleStatusText renders the checked part of a status.
func idleStatusText(st idleStatus) string {
	next := "null"
	if st.NextTimerAt != nil {
		next = *st.NextTimerAt
	}
	return "goroutines=" + strconv.Itoa(st.Goroutines) + " next_timer_at=" + next
}
