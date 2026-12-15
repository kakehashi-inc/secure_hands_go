package services

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"

	"secure_hands/app/modules/security"
)

// TestErrorCodes checks that the error codes with an HTTP status are
// exactly the ErrorCode enum of Documents/openapi.json.
func TestErrorCodes(t *testing.T) {
	raw, err := os.ReadFile("../../../Documents/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Enum []string `json:"enum"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	want := doc.Components.Schemas["ErrorCode"].Enum
	if len(want) == 0 {
		t.Fatal("no ErrorCode enum")
	}
	var got []string
	for code := range codeStatus {
		got = append(got, code)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("codes with a status:\n%v\nErrorCode enum:\n%v", got, want)
	}
	if StatusOf(unknownCode) != 0 {
		t.Error("an unknown code has a status")
	}
	if e := (&Error{Code: unknownCode}); e.Status() != 500 {
		t.Errorf("status of an unknown code = %d", e.Status())
	}
	for _, e := range []*Error{ErrUnauthenticated, ErrCSRFFailed, ErrSessionRequired, ErrReauthRequired, ErrReauthFailed, RateLimited(3), ServerBusy(5)} {
		if e.Status() < 400 || e.Params == nil || e.Message == "" {
			t.Errorf("%s: status %d, params %v, message %q", e.Code, e.Status(), e.Params, e.Message)
		}
	}
	if e := RateLimited(3); e.RetryAfter != 3 || e.Params["retry_after"] != 3 || e.Status() != 429 {
		t.Errorf("RateLimited = %+v", e)
	}
	if e := UnauthenticatedKey(ReasonKeyExpired); e.Status() != 401 || e.Params["reason"] != ReasonKeyExpired {
		t.Errorf("UnauthenticatedKey = %+v", e)
	}
}

// unknownCode is not an error code of the API.
const unknownCode = "no_such_code"

func TestPasswordPoolError(t *testing.T) {
	for _, err := range []error{
		security.ErrPasswordBusy, context.Canceled, context.DeadlineExceeded, fmt.Errorf("wait: %w", context.Canceled),
	} {
		var se *Error
		if !errors.As(passwordPoolError(err), &se) || se.Code != CodeServerBusy || se.RetryAfter != security.PasswordBusyRetryAfter {
			t.Errorf("passwordPoolError(%v) = %v", err, passwordPoolError(err))
		}
	}
	other := errors.New("no randomness")
	if err := passwordPoolError(other); err != other {
		t.Errorf("passwordPoolError(other) = %v", err)
	}
}
