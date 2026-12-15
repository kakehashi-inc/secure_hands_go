package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"secure_hands/app/modules"
)

// errInputClosed reports that the input ended (Ctrl-D) while a question
// waited for its answer.
var errInputClosed = errors.New("the input ended")

// noneAnswer is the answer that clears an optional value whose default is
// not empty.
const noneAnswer = "-"

// isTerminal reports whether f is an *os.File connected to a terminal.
func isTerminal(f any) bool {
	file, ok := f.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

// Prompter asks questions on a terminal: each question is written to out,
// the answer is one line read from in, and an invalid answer is reported on
// errOut and the question is asked again, without limit.
type Prompter struct {
	in     *bufio.Reader
	out    io.Writer
	errOut io.Writer
}

// NewPrompter returns a Prompter reading answers from in, writing questions
// to out and errors to errOut.
func NewPrompter(in io.Reader, out, errOut io.Writer) *Prompter {
	return &Prompter{in: bufio.NewReader(in), out: out, errOut: errOut}
}

// Question is one question of a Prompter.
type Question struct {
	// Label is the question, without the default and the colon.
	Label string
	// Default is the value an empty answer selects; it is shown in brackets.
	Default string
	// Optional accepts an empty value: an empty answer selects it when
	// Default is empty, and the answer "-" selects it otherwise.
	Optional bool
	// Check validates an answer and returns the value to use; nil accepts
	// any answer.
	Check func(string) (string, error)
}

// Ask asks q until it gets a valid answer and returns the value. The answer
// is read without surrounding spaces. An empty answer selects the default;
// without a default it is an error unless q is optional. The end of the
// input returns errInputClosed.
func (p *Prompter) Ask(q Question) (string, error) {
	prompt := q.Label
	switch {
	case q.Default != "" && q.Optional:
		prompt += fmt.Sprintf(" [%s] (%s for none)", q.Default, noneAnswer)
	case q.Default != "":
		prompt += fmt.Sprintf(" [%s]", q.Default)
	}
	for {
		answer, err := p.readLine(prompt + ": ")
		if err != nil {
			return "", err
		}
		switch {
		case answer == "" && q.Default != "":
			answer = q.Default
		case answer == "" && q.Optional, answer == noneAnswer && q.Optional:
			return "", nil
		case answer == "":
			p.fail("a value is required")
			continue
		}
		if q.Check == nil {
			return answer, nil
		}
		v, err := q.Check(answer)
		if err == nil {
			return v, nil
		}
		p.fail(err.Error())
	}
}

// Confirm asks a yes or no question; an empty answer selects def.
func (p *Prompter) Confirm(label string, def bool) (bool, error) {
	choices := "y/N"
	if def {
		choices = "Y/n"
	}
	for {
		answer, err := p.readLine(fmt.Sprintf("%s [%s]: ", label, choices))
		if err != nil {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		p.fail("answer y or n")
	}
}

// readLine writes prompt and reads one line without its line ending and
// surrounding spaces. A last line without a line ending is returned as it
// is; the end of the input before any character is errInputClosed.
func (p *Prompter) readLine(prompt string) (string, error) {
	fmt.Fprint(p.out, prompt)
	line, err := p.in.ReadString('\n')
	if errors.Is(err, io.EOF) {
		if line == "" {
			fmt.Fprintln(p.out)
			return "", errInputClosed
		}
		err = nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// maxSecretFileBytes caps what readPasswordFile reads of a file.
const maxSecretFileBytes = 64 << 10

// readFirstLine returns the first line of the file at path ("-" for the
// standard input of env) without surrounding spaces: the API key and code
// files hold one value on their first line. A file that cannot be read is an
// ExitError with ExitFileIO, an empty first line one with ExitArgument.
func readFirstLine(env *Env, path string) (string, error) {
	line, err := readPasswordFile(env, path)
	if err != nil {
		return "", err
	}
	if line = strings.TrimSpace(line); line == "" {
		return "", argumentErrorf("%s is empty", fileLabel(path))
	}
	return line, nil
}

// readPasswordFile returns the password on the first line of the file at
// path ("-" for the standard input of env): only the line ending (LF or
// CRLF) is removed, so that spaces stay part of the password. A file that
// cannot be read is an ExitError with ExitFileIO, an empty first line one
// with ExitArgument.
func readPasswordFile(env *Env, path string) (string, error) {
	var r io.Reader
	if path == "-" {
		r = env.Stdin
	} else {
		f, err := os.Open(path)
		if err != nil {
			return "", modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", path, err)
		}
		defer f.Close()
		r = f
	}
	line, err := bufio.NewReader(io.LimitReader(r, maxSecretFileBytes)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", fileLabel(path), err)
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if line == "" {
		return "", argumentErrorf("%s is empty", fileLabel(path))
	}
	return line, nil
}

// fileLabel names the file argument path in messages.
func fileLabel(path string) string {
	if path == "-" {
		return "the standard input"
	}
	return path
}

// askSecret prints prompt to stdout and reads one answer without echo, with
// ReadSecret or from the terminal of the standard input. The end of the
// input is errInputClosed.
func (e *Env) askSecret(prompt string) (string, error) {
	if e.ReadSecret != nil {
		return e.ReadSecret(prompt)
	}
	f, ok := e.Stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", argumentErrorf("a terminal is required to ask: %s", strings.TrimSuffix(strings.TrimSpace(prompt), ":"))
	}
	fmt.Fprint(e.Stdout, prompt)
	b, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(e.Stdout)
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", nil
	}
	return string(b), nil
}

// askNewPassword asks for a new password twice on the terminal until both
// answers are the same and not empty. The end of the input cancels it with
// an ExitError with ExitArgument.
func (e *Env) askNewPassword(label string) (string, error) {
	for {
		p, err := e.askSecret(label + ": ")
		if err != nil {
			return "", cancelled(err)
		}
		if p == "" {
			modules.WriteError(e.Stderr, "a value is required", "", modules.OutputText)
			continue
		}
		again, err := e.askSecret(label + " (again): ")
		if err != nil {
			return "", cancelled(err)
		}
		if p == again {
			return p, nil
		}
		modules.WriteError(e.Stderr, "the passwords do not match", "", modules.OutputText)
	}
}

// cancelled converts the end of the input while asking into an ExitError
// with ExitArgument; other errors are returned as they are.
func cancelled(err error) error {
	if errors.Is(err, errInputClosed) || errors.Is(err, io.EOF) {
		return argumentErrorf("cancelled; nothing was changed")
	}
	return err
}

// fail reports an invalid answer.
func (p *Prompter) fail(msg string) {
	modules.WriteError(p.errOut, msg, "", modules.OutputText)
}
