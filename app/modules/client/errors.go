package client

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// TOTPEnrollmentMessage is the error of totp_enrollment_required: the owner
// of the API key must enable two-factor authentication first.
const TOTPEnrollmentMessage = `two-factor authentication must be enabled: run "secure_hands --remote me 2fa enable" or enroll on the web`

// APIError is an error answer of the API: the HTTP status and the body
// {"error":{"code","message","params"}}, with the Retry-After header.
type APIError struct {
	Status     int
	Code       string
	Message    string
	Params     map[string]any
	RetryAfter int
}

// Error returns the message with the details of the params: the fields of
// validation_failed, the reason and its cause, the broken policy and the
// failed step of a connection check.
func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = fmt.Sprintf("the server answered %d %s", e.Status, http.StatusText(e.Status))
	}
	var details []string
	if list, ok := e.Params["errors"].([]any); ok {
		for _, item := range list {
			fe, _ := item.(map[string]any)
			field, _ := fe["field"].(string)
			rule, _ := fe["rule"].(string)
			d := field + ": " + rule
			if limit, ok := fe["limit"].(float64); ok {
				d += " " + strconv.FormatFloat(limit, 'f', -1, 64)
			}
			details = append(details, d)
		}
	}
	if reason, ok := e.Params["reason"].(string); ok && reason != "" {
		details = append(details, "reason: "+reason)
	}
	if cause, ok := e.Params["cause"].(string); ok && cause != "" {
		details = append(details, "cause: "+cause)
	}
	if policy, ok := e.Params["policy"].(string); ok && policy != "" {
		details = append(details, "policy: "+policy)
	}
	if step := failedStep(e.Params); step != "" {
		details = append(details, "failed step "+step)
	}
	if len(details) > 0 {
		msg += " (" + strings.Join(details, "; ") + ")"
	}
	return msg
}

// failedStep returns the first failed step of params.steps (the steps of a
// connection check of a storage) as "<step>: <message>", or "".
func failedStep(params map[string]any) string {
	steps, _ := params["steps"].([]any)
	for _, s := range steps {
		step, _ := s.(map[string]any)
		if ok, _ := step["ok"].(bool); ok {
			continue
		}
		name, _ := step["step"].(string)
		msg, _ := step["message"].(string)
		return name + ": " + msg
	}
	return ""
}

// Reason returns params.reason, or "".
func (e *APIError) Reason() string {
	r, _ := e.Params["reason"].(string)
	return r
}

// missingOperation reports whether the answer shows that the server has no
// such operation: 405, or 404 with the reason no_route.
func (e *APIError) missingOperation() bool {
	return e.Status == http.StatusMethodNotAllowed ||
		(e.Status == http.StatusNotFound && e.Reason() == services.ReasonNoRoute)
}

// decodeError reads the error answer of resp with body.
func decodeError(resp *http.Response, body []byte) *APIError {
	e := &APIError{Status: resp.StatusCode}
	if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && ra > 0 {
		e.RetryAfter = ra
	}
	var answer struct {
		Error struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Params  map[string]any `json:"params"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &answer) == nil {
		e.Code, e.Message, e.Params = answer.Error.Code, answer.Error.Message, answer.Error.Params
	}
	return e
}

// ExitCode returns the exit code of an error of the API with status and
// code, the same table for the answers of the remote mode and for the
// errors of the operations in the local mode: 400, 404, 409 and 413 are
// ExitArgument; 401 and 403 ExitAuth; server_busy ExitTimeout; anything
// else (405, 410, 412, 415, 416, 429 and 5xx) ExitExec.
func ExitCode(status int, code string) int {
	if code == services.CodeServerBusy {
		return modules.ExitTimeout
	}
	switch status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge:
		return modules.ExitArgument
	case http.StatusUnauthorized, http.StatusForbidden:
		return modules.ExitAuth
	}
	return modules.ExitExec
}

// ExitErrorOf converts err into the ExitError of the command: an *APIError
// and a *services.Error by ExitCode, with the error code for the JSON
// output; totp_enrollment_required with TOTPEnrollmentMessage; a busy
// database as server_busy. Other errors are returned as they are.
func ExitErrorOf(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return exitError(apiErr.Status, apiErr.Code, apiErr.Error())
	}
	var se *services.Error
	if errors.As(err, &se) {
		return exitError(se.Status(), se.Code, serviceMessage(se))
	}
	if models.IsBusy(err) {
		se = services.ServerBusy(1)
		return exitError(se.Status(), se.Code, se.Message)
	}
	return err
}

// exitError returns the ExitError of an error with status, code and msg.
func exitError(status int, code, msg string) error {
	if code == services.CodeTOTPEnrollmentRequired {
		msg = TOTPEnrollmentMessage
	}
	return &modules.ExitError{Code: ExitCode(status, code), Message: msg, ErrorCode: code}
}

// serviceMessage renders a *services.Error as the client renders the same
// answer of the API.
func serviceMessage(se *services.Error) string {
	raw, err := json.Marshal(se.Params)
	var params map[string]any
	if err == nil {
		_ = json.Unmarshal(raw, &params)
	}
	e := &APIError{Status: se.Status(), Code: se.Code, Message: se.Message, Params: params, RetryAfter: se.RetryAfter}
	return e.Error()
}
