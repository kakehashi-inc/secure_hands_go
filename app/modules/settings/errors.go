package settings

import (
	"errors"
	"strings"
)

// Rules of a FieldError, the same names as the rule of the API error
// validation_failed.
const (
	RuleRequired      = "required"
	RuleTooShort      = "too_short"
	RuleTooLong       = "too_long"
	RuleOutOfRange    = "out_of_range"
	RuleInvalidFormat = "invalid_format"
	RuleNotAllowed    = "not_allowed"
)

// FieldError is one rejected setting value.
type FieldError struct {
	// Key is the setting key (the field of validation_failed).
	Key string
	// Rule is one of the Rule* names.
	Rule string
	// Limit is the length limit of too_short and too_long, otherwise nil.
	Limit *int64
	// Message tells what the value must be, in English.
	Message string
}

func (e *FieldError) Error() string {
	return e.Key + ": " + e.Message
}

// ValidationError lists every rejected value of a change; nothing was
// saved.
type ValidationError struct {
	Errors []*FieldError
}

func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Errors))
	for i, fe := range e.Errors {
		parts[i] = fe.Error()
	}
	return "invalid settings: " + strings.Join(parts, "; ")
}

// ErrE2ERequiresHTTPS rejects a change of encryption.e2e_policy to a value
// other than disabled while the public URL is not a secure connection
// (state_conflict, reason e2e_requires_https).
var ErrE2ERequiresHTTPS = errors.New(EncryptionE2EPolicy +
	" can only be changed to disabled while the public URL is not HTTPS")

// ErrConcurrentChange reports that the settings were saved by someone else
// between reading and writing; nothing was saved and the change can be
// tried again.
var ErrConcurrentChange = errors.New("the settings were changed at the same time; try again")

// valueError is the reason a single value is rejected, before the key is
// known.
type valueError struct {
	rule    string
	limit   *int64
	message string
}

func (e *valueError) Error() string { return e.message }

// invalid returns a valueError of RuleInvalidFormat.
func invalid(message string) *valueError {
	return &valueError{rule: RuleInvalidFormat, message: message}
}

// outOfRange returns a valueError of RuleOutOfRange.
func outOfRange(message string) *valueError {
	return &valueError{rule: RuleOutOfRange, message: message}
}

// lengthError returns a valueError of rule with the length limit.
func lengthError(rule string, limit int, message string) *valueError {
	l := int64(limit)
	return &valueError{rule: rule, limit: &l, message: message}
}

// fieldError converts err for key into a FieldError.
func fieldError(key string, err error) *FieldError {
	var ve *valueError
	if errors.As(err, &ve) {
		return &FieldError{Key: key, Rule: ve.rule, Limit: ve.limit, Message: ve.message}
	}
	return &FieldError{Key: key, Rule: RuleInvalidFormat, Message: err.Error()}
}
