package modules

import (
	"errors"
	"fmt"
)

// Exit codes returned by the CLI.
const (
	ExitSuccess  = 0  // normal termination
	ExitGeneral  = 1  // unspecified error
	ExitArgument = 2  // invalid arguments or flags
	ExitConfig   = 3  // configuration, data directory, lock or database error
	ExitAuth     = 4  // authentication or authorization failure
	ExitExec     = 5  // server or remote execution error, or the server is unreachable
	ExitFileIO   = 6  // file or directory I/O error
	ExitTimeout  = 7  // operation timed out
	ExitUsage    = 80 // the command line could not be parsed (unknown command or flag, bad flag value)
)

// ExitError is an error that carries the exit code of the command and, when
// known, the API error code of the failure (shown in the JSON error output).
// An empty Message means that the command has already printed its result and
// only the exit code remains to be returned.
type ExitError struct {
	Code      int
	Message   string
	ErrorCode string
}

func (e *ExitError) Error() string { return e.Message }

// ExitCode returns the exit code carried by the error.
func (e *ExitError) ExitCode() int { return e.Code }

// NewExitError creates an ExitError with the given code and message.
func NewExitError(code int, msg string) *ExitError {
	return &ExitError{Code: code, Message: msg}
}

// NewExitErrorf creates an ExitError with a formatted message.
func NewExitErrorf(code int, format string, args ...any) *ExitError {
	return &ExitError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// ExitCodeOf returns the exit code for err: 0 for nil, the code carried by an
// ExitError, and ExitGeneral for any other error.
func ExitCodeOf(err error) int {
	if err == nil {
		return ExitSuccess
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr.Code
	}
	return ExitGeneral
}

// ErrorCodeOf returns the API error code carried by err, or "" when it has
// none.
func ErrorCodeOf(err error) string {
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ErrorCode
	}
	return ""
}
