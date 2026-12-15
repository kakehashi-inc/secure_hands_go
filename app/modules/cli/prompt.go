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

// fail reports an invalid answer.
func (p *Prompter) fail(msg string) {
	modules.WriteError(p.errOut, msg, "", modules.OutputText)
}
