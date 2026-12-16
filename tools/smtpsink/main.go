// Command smtpsink is a local SMTP server for the tests: it listens on a
// loopback address only, accepts every message without TLS or
// authentication and writes each one to a directory instead of delivering
// it. It uses only the standard library.
//
// Usage:
//
//	go run ./tools/smtpsink -dir DIR [-addr 127.0.0.1:0]
//
// It prints the address it listens on as one line to the standard output
// and runs until SIGINT or SIGTERM. Each message is written to DIR as
// NNNNNN.eml (numbered from 000001 in the order of arrival) with the lines
// X-Smtpsink-Envelope-From and X-Smtpsink-Envelope-To before the message as
// received. DIR/connections holds the number of connections accepted so
// far as a decimal line. The servers under test use smtp.security none and
// smtp.auth false. Exit codes: 0 stopped by a signal, 2 invalid arguments,
// 6 the directory or the address could not be used.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Exit codes.
const (
	exitSuccess  = 0
	exitArgument = 2
	exitIO       = 6
)

const (
	// maxLineBytes caps a command line and a line of the message data.
	maxLineBytes = 4096
	// maxMessageBytes caps the message data; a larger message is refused.
	maxMessageBytes = 10 << 20
	// maxRecipients caps the recipients of one message.
	maxRecipients = 100
	// idleTimeout closes a connection that sends nothing for this long.
	idleTimeout = time.Minute
	// countFile is the name of the file with the number of connections.
	countFile = "connections"
)

// errLineTooLong reports a line over maxLineBytes.
var errLineTooLong = errors.New("line too long")

func main() {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, stop))
}

// run parses args, serves until stop receives a value and returns the exit
// code.
func run(args []string, stdout, stderr io.Writer, stop <-chan os.Signal) int {
	fs := flag.NewFlagSet("smtpsink", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", "127.0.0.1:0", "loopback address and port to listen on (port 0 picks a free one)")
	dir := fs.String("dir", "", "directory to write the messages to (created when missing)")
	if err := fs.Parse(args); err != nil {
		return exitArgument
	}
	if *dir == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: smtpsink -dir DIR [-addr 127.0.0.1:0]")
		return exitArgument
	}
	if err := checkLoopback(*addr); err != nil {
		fmt.Fprintln(stderr, "smtpsink:", err)
		return exitArgument
	}
	if err := os.MkdirAll(*dir, 0o700); err != nil {
		fmt.Fprintln(stderr, "smtpsink:", err)
		return exitIO
	}
	s := &sink{dir: *dir}
	if err := s.writeCount(); err != nil {
		fmt.Fprintln(stderr, "smtpsink:", err)
		return exitIO
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(stderr, "smtpsink:", err)
		return exitIO
	}
	fmt.Fprintln(stdout, ln.Addr().String())
	go func() {
		<-stop
		ln.Close()
	}()
	s.serve(ln, stderr)
	return exitSuccess
}

// checkLoopback returns an error unless addr is a loopback IP address with
// a port.
func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid -addr %q: %v", addr, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("invalid -addr %q: the host must be a loopback IP address", addr)
	}
	return nil
}

// sink writes the messages it receives to dir and counts the connections.
type sink struct {
	dir string

	mu       sync.Mutex
	conns    int
	messages int
}

// serve accepts connections on ln until it is closed, handling each in a
// goroutine of its own.
func (s *sink) serve(ln net.Listener, stderr io.Writer) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns++
		err = s.writeCount()
		s.mu.Unlock()
		if err != nil {
			fmt.Fprintln(stderr, "smtpsink:", err)
		}
		go s.handle(c, stderr)
	}
}

// writeCount writes the number of connections to countFile; s.mu is held
// or s is not shared yet.
func (s *sink) writeCount() error {
	return writeFile(filepath.Join(s.dir, countFile), []byte(strconv.Itoa(s.conns)+"\n"))
}

// session is the state of one SMTP connection.
type session struct {
	r       *bufio.Reader
	w       *bufio.Writer
	c       net.Conn
	greeted bool
	hasFrom bool
	from    string
	rcpts   []string
}

// reply writes one reply line and reports whether it was sent.
func (ss *session) reply(line string) bool {
	_ = ss.c.SetWriteDeadline(time.Now().Add(idleTimeout))
	if _, err := ss.w.WriteString(line + "\r\n"); err != nil {
		return false
	}
	return ss.w.Flush() == nil
}

// readLine returns the next line without its line end.
func (ss *session) readLine() (string, error) {
	_ = ss.c.SetReadDeadline(time.Now().Add(idleTimeout))
	b, err := ss.r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", errLineTooLong
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// handle runs the SMTP dialogue of c.
func (s *sink) handle(c net.Conn, stderr io.Writer) {
	defer c.Close()
	ss := &session{r: bufio.NewReaderSize(c, maxLineBytes), w: bufio.NewWriter(c), c: c}
	if !ss.reply("220 smtpsink ESMTP ready") {
		return
	}
	for {
		line, err := ss.readLine()
		if err != nil {
			if errors.Is(err, errLineTooLong) {
				ss.reply("500 5.5.2 line too long")
			}
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		ok := true
		switch strings.ToUpper(verb) {
		case "EHLO":
			ss.greeted, ss.hasFrom, ss.from, ss.rcpts = true, false, "", nil
			ok = ss.reply("250-smtpsink") && ss.reply("250-8BITMIME") && ss.reply("250 SIZE "+strconv.Itoa(maxMessageBytes))
		case "HELO":
			ss.greeted, ss.hasFrom, ss.from, ss.rcpts = true, false, "", nil
			ok = ss.reply("250 smtpsink")
		case "MAIL":
			ok = ss.mail(arg)
		case "RCPT":
			ok = ss.rcpt(arg)
		case "DATA":
			ok = s.data(ss, stderr)
		case "RSET":
			ss.hasFrom, ss.from, ss.rcpts = false, "", nil
			ok = ss.reply("250 2.0.0 OK")
		case "NOOP":
			ok = ss.reply("250 2.0.0 OK")
		case "QUIT":
			ss.reply("221 2.0.0 Bye")
			return
		default:
			ok = ss.reply("502 5.5.1 command not implemented")
		}
		if !ok {
			return
		}
	}
}

// mail handles MAIL FROM:<address>.
func (ss *session) mail(arg string) bool {
	if !ss.greeted {
		return ss.reply("503 5.5.1 send EHLO first")
	}
	addr, ok := pathArg(arg, "FROM:")
	if !ok {
		return ss.reply("501 5.5.4 syntax: MAIL FROM:<address>")
	}
	ss.hasFrom, ss.from, ss.rcpts = true, addr, nil
	return ss.reply("250 2.1.0 OK")
}

// rcpt handles RCPT TO:<address>.
func (ss *session) rcpt(arg string) bool {
	if !ss.hasFrom {
		return ss.reply("503 5.5.1 send MAIL first")
	}
	addr, ok := pathArg(arg, "TO:")
	if !ok || addr == "" {
		return ss.reply("501 5.5.4 syntax: RCPT TO:<address>")
	}
	if len(ss.rcpts) >= maxRecipients {
		return ss.reply("452 4.5.3 too many recipients")
	}
	ss.rcpts = append(ss.rcpts, addr)
	return ss.reply("250 2.1.5 OK")
}

// data handles DATA: it reads the message up to the line with a single dot,
// removes the dot stuffing and writes the message.
func (s *sink) data(ss *session, stderr io.Writer) bool {
	if len(ss.rcpts) == 0 {
		return ss.reply("503 5.5.1 send RCPT first")
	}
	if !ss.reply("354 end data with <CR><LF>.<CR><LF>") {
		return false
	}
	var b strings.Builder
	tooLarge := false
	for {
		line, err := ss.readLine()
		if err != nil {
			if errors.Is(err, errLineTooLong) {
				ss.reply("500 5.5.2 line too long")
			}
			return false
		}
		if line == "." {
			break
		}
		line = strings.TrimPrefix(line, ".")
		if b.Len()+len(line)+2 > maxMessageBytes {
			tooLarge = true
			continue
		}
		b.WriteString(line + "\r\n")
	}
	from, rcpts := ss.from, ss.rcpts
	ss.hasFrom, ss.from, ss.rcpts = false, "", nil
	if tooLarge {
		return ss.reply("552 5.3.4 message too large")
	}
	if err := s.save(from, rcpts, b.String()); err != nil {
		fmt.Fprintln(stderr, "smtpsink:", err)
		return ss.reply("451 4.3.0 the message could not be stored")
	}
	return ss.reply("250 2.0.0 OK")
}

// save writes the message with its envelope as the next numbered file.
func (s *sink) save(from string, rcpts []string, data string) error {
	s.mu.Lock()
	s.messages++
	n := s.messages
	s.mu.Unlock()
	head := "X-Smtpsink-Envelope-From: <" + from + ">\r\nX-Smtpsink-Envelope-To: <" + strings.Join(rcpts, ">, <") + ">\r\n"
	return writeFile(filepath.Join(s.dir, fmt.Sprintf("%06d.eml", n)), []byte(head+data))
}

// pathArg returns the address of "<keyword><address>" (the keyword in any
// case, parameters after the address ignored) and whether arg has that
// form with an address without control characters or angle brackets.
func pathArg(arg, keyword string) (string, bool) {
	if len(arg) < len(keyword) || !strings.EqualFold(arg[:len(keyword)], keyword) {
		return "", false
	}
	rest := strings.TrimLeft(arg[len(keyword):], " ")
	if !strings.HasPrefix(rest, "<") {
		return "", false
	}
	addr, _, ok := strings.Cut(rest[1:], ">")
	if !ok || strings.ContainsAny(addr, "<") {
		return "", false
	}
	for _, r := range addr {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return addr, true
}

// writeFile writes data to path through a temporary file in the same
// directory, so that readers see the whole file or none.
func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
