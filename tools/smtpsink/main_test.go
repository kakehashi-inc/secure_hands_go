package main

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a bytes.Buffer that run may write while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// startSink runs the sink writing to dir and returns its address; it stops
// when the test ends.
func startSink(t *testing.T, dir string) string {
	t.Helper()
	stop := make(chan os.Signal, 1)
	var out, errOut syncBuffer
	done := make(chan int)
	go func() { done <- run([]string{"-dir", dir}, &out, &errOut, stop) }()
	t.Cleanup(func() {
		stop <- os.Interrupt
		if code := <-done; code != exitSuccess || errOut.String() != "" {
			t.Errorf("run = %d %q", code, errOut.String())
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if addr := strings.TrimSpace(out.String()); addr != "" {
			return addr
		}
		if time.Now().After(deadline) {
			t.Fatalf("no address: %q", errOut.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// readFile returns the content of the file name of dir.
func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mail")
	addr := startSink(t, dir)
	if got := readFile(t, dir, countFile); got != "0\n" {
		t.Errorf("connections before any = %q", got)
	}
	msg := "Subject: Hi\r\n\r\nline one\r\n.dotted line\r\n"
	if err := smtp.SendMail(addr, nil, "from@example.org", []string{"a@example.org", "b@example.org"}, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	want := "X-Smtpsink-Envelope-From: <from@example.org>\r\nX-Smtpsink-Envelope-To: <a@example.org>, <b@example.org>\r\n" + msg
	if got := readFile(t, dir, "000001.eml"); got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
	if err := smtp.SendMail(addr, nil, "", []string{"c@example.org"}, []byte("Subject: Two\r\n\r\nx\r\n")); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir, "000002.eml"); !strings.HasPrefix(got, "X-Smtpsink-Envelope-From: <>\r\n") {
		t.Errorf("second message = %q", got)
	}
	if got := readFile(t, dir, countFile); got != "2\n" {
		t.Errorf("connections = %q", got)
	}
}

func TestSinkDialogue(t *testing.T) {
	dir := t.TempDir()
	addr := startSink(t, dir)
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	// say sends line and returns the code of the last line of the reply.
	say := func(line string) string {
		t.Helper()
		if line != "" {
			if _, err := io.WriteString(c, line+"\r\n"); err != nil {
				t.Fatal(err)
			}
		}
		for {
			reply, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("after %q: %v", line, err)
			}
			if len(reply) < 4 || reply[3] != '-' {
				return reply[:3]
			}
		}
	}
	for _, step := range []struct{ line, code string }{
		{"", "220"},
		{"MAIL FROM:<a@example.org>", "503"},
		{"EHLO client", "250"},
		{"RCPT TO:<b@example.org>", "503"},
		{"MAIL FROM:a@example.org", "501"},
		{"MAIL FROM:<a@example.org> SIZE=10", "250"},
		{"DATA", "503"},
		{"RCPT TO:<>", "501"},
		{"STARTTLS", "502"},
		{"AUTH PLAIN AAAA", "502"},
		{"RCPT TO:<b@example.org>", "250"},
		{"RSET", "250"},
		{"DATA", "503"},
		{"NOOP", "250"},
		{"QUIT", "221"},
	} {
		if got := say(step.line); got != step.code {
			t.Errorf("%q = %s, want %s", step.line, got, step.code)
		}
	}
	if names, _ := filepath.Glob(filepath.Join(dir, "*.eml")); len(names) != 0 {
		t.Errorf("messages = %v", names)
	}
}

func TestRunErrors(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{nil, exitArgument, "usage"},
		{[]string{"-dir", t.TempDir(), "extra"}, exitArgument, "usage"},
		{[]string{"-dir", t.TempDir(), "-addr", "0.0.0.0:0"}, exitArgument, "loopback"},
		{[]string{"-dir", t.TempDir(), "-addr", "localhost:0"}, exitArgument, "loopback"},
		{[]string{"-dir", t.TempDir(), "-addr", "127.0.0.1"}, exitArgument, "invalid -addr"},
	} {
		var out, errOut bytes.Buffer
		code := run(c.args, &out, &errOut, nil)
		if code != c.code || !strings.Contains(errOut.String(), c.err) || out.Len() != 0 {
			t.Errorf("run(%q) = %d %q %q", c.args, code, out.String(), errOut.String())
		}
	}
}
