// Package cli implements the commands of the command line. The kong
// top-level structure and the global flags live in main.go; each command group
// has one file here.
package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"secure_hands/app/modules"
)

// Env is passed to every command's Run method. It carries the output mode
// chosen with the global flags and the streams to read from and write to.
type Env struct {
	Mode   modules.OutputMode
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Terminal is true when the standard input and the standard output are
	// both terminals.
	Terminal bool
}

// NewEnv returns an Env reading the standard input of the process and
// writing to stdout and stderr in mode.
func NewEnv(mode modules.OutputMode, stdout, stderr io.Writer) *Env {
	return &Env{
		Mode:     mode,
		Stdin:    os.Stdin,
		Stdout:   stdout,
		Stderr:   stderr,
		Terminal: isTerminal(os.Stdin) && isTerminal(stdout),
	}
}

// Interactive reports whether a command may ask questions: both standard
// streams are terminals and neither -q nor --json is given.
func (e *Env) Interactive() bool {
	return e.Terminal && e.Mode == modules.OutputText
}

// Text writes a formatted line to stdout in the text mode only (no -q, no
// --json). Results and status messages for people go through it.
func (e *Env) Text(format string, args ...any) {
	if e.Mode == modules.OutputText {
		fmt.Fprintf(e.Stdout, format+"\n", args...)
	}
}

// Quiet writes s as one line to stdout in the quiet mode (-q) only. It is the
// bare result: an ID, a URL or a value.
func (e *Env) Quiet(s string) {
	if e.Mode == modules.OutputQuiet {
		fmt.Fprintln(e.Stdout, s)
	}
}

// JSON writes v as one indented JSON value to stdout in the JSON mode
// (--json) only.
func (e *Env) JSON(v any) error {
	if e.Mode != modules.OutputJSON {
		return nil
	}
	b, err := modules.MarshalJSON(v, true)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(e.Stdout, string(b))
	return err
}

// Table writes rows as aligned columns to stdout in the text mode only. The
// first row is the header.
func (e *Env) Table(rows [][]string) {
	if e.Mode != modules.OutputText || len(rows) == 0 {
		return
	}
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			if i < len(widths) && len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}
	for _, row := range rows {
		var b strings.Builder
		for i, cell := range row {
			if i == len(row)-1 {
				b.WriteString(cell)
				break
			}
			b.WriteString(cell)
			b.WriteString(strings.Repeat(" ", widths[i]-len(cell)+2))
		}
		fmt.Fprintln(e.Stdout, b.String())
	}
}
