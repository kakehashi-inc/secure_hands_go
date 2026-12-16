package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"secure_hands/app/modules/security"
)

// Error codes of the API (the ErrorCode enum of Documents/openapi.json).
const (
	CodeBadRequest             = "bad_request"
	CodeValidationFailed       = "validation_failed"
	CodeInvalidCursor          = "invalid_cursor"
	CodeDigestMismatch         = "digest_mismatch"
	CodePolicyViolation        = "policy_violation"
	CodeTooManyChunks          = "too_many_chunks"
	CodeVerificationFailed     = "verification_failed"
	CodeUnauthenticated        = "unauthenticated"
	CodeLoginFailed            = "login_failed"
	CodeTOTPFailed             = "totp_failed"
	CodePasswordRequired       = "password_required"
	CodePasswordIncorrect      = "password_incorrect"
	CodeForbidden              = "forbidden"
	CodeInsufficientScope      = "insufficient_scope"
	CodeCSRFFailed             = "csrf_failed"
	CodeCrossOriginRejected    = "cross_origin_rejected"
	CodeReauthRequired         = "reauth_required"
	CodeReauthFailed           = "reauth_failed"
	CodePasswordChangeRequired = "password_change_required"
	CodeTOTPEnrollmentRequired = "totp_enrollment_required"
	CodeSessionRequired        = "session_required"
	CodeUploadRevoked          = "upload_revoked"
	CodeNotFound               = "not_found"
	CodeUploadNotFound         = "upload_not_found"
	CodeMethodNotAllowed       = "method_not_allowed"
	CodeStateConflict          = "state_conflict"
	CodeLastAdmin              = "last_admin"
	CodeEmailTaken             = "email_taken"
	CodeGroupNameTaken         = "group_name_taken"
	CodeUploadIncomplete       = "upload_incomplete"
	CodeRequestFull            = "request_full"
	CodeUploadExpired          = "upload_expired"
	CodePreconditionFailed     = "precondition_failed"
	CodePayloadTooLarge        = "payload_too_large"
	CodeQuotaExceeded          = "quota_exceeded"
	CodeUnsupportedMediaType   = "unsupported_media_type"
	CodeRangeNotSatisfiable    = "range_not_satisfiable"
	CodeRateLimited            = "rate_limited"
	CodeConcurrencyLimited     = "concurrency_limited"
	CodeInternalError          = "internal_error"
	CodeServerBusy             = "server_busy"
	CodeStorageUnavailable     = "storage_unavailable"
	CodeMailUnavailable        = "mail_unavailable"
	CodeInsufficientStorage    = "insufficient_storage"
)

// codeStatus is the HTTP status of each error code.
var codeStatus = map[string]int{
	CodeBadRequest:             http.StatusBadRequest,
	CodeValidationFailed:       http.StatusBadRequest,
	CodeInvalidCursor:          http.StatusBadRequest,
	CodeDigestMismatch:         http.StatusBadRequest,
	CodePolicyViolation:        http.StatusBadRequest,
	CodeTooManyChunks:          http.StatusBadRequest,
	CodeVerificationFailed:     http.StatusBadRequest,
	CodeUnauthenticated:        http.StatusUnauthorized,
	CodeLoginFailed:            http.StatusUnauthorized,
	CodeTOTPFailed:             http.StatusUnauthorized,
	CodePasswordRequired:       http.StatusUnauthorized,
	CodePasswordIncorrect:      http.StatusUnauthorized,
	CodeForbidden:              http.StatusForbidden,
	CodeInsufficientScope:      http.StatusForbidden,
	CodeCSRFFailed:             http.StatusForbidden,
	CodeCrossOriginRejected:    http.StatusForbidden,
	CodeReauthRequired:         http.StatusForbidden,
	CodeReauthFailed:           http.StatusForbidden,
	CodePasswordChangeRequired: http.StatusForbidden,
	CodeTOTPEnrollmentRequired: http.StatusForbidden,
	CodeSessionRequired:        http.StatusForbidden,
	CodeUploadRevoked:          http.StatusForbidden,
	CodeNotFound:               http.StatusNotFound,
	CodeUploadNotFound:         http.StatusNotFound,
	CodeMethodNotAllowed:       http.StatusMethodNotAllowed,
	CodeStateConflict:          http.StatusConflict,
	CodeLastAdmin:              http.StatusConflict,
	CodeEmailTaken:             http.StatusConflict,
	CodeGroupNameTaken:         http.StatusConflict,
	CodeUploadIncomplete:       http.StatusConflict,
	CodeRequestFull:            http.StatusConflict,
	CodeUploadExpired:          http.StatusGone,
	CodePreconditionFailed:     http.StatusPreconditionFailed,
	CodePayloadTooLarge:        http.StatusRequestEntityTooLarge,
	CodeQuotaExceeded:          http.StatusRequestEntityTooLarge,
	CodeUnsupportedMediaType:   http.StatusUnsupportedMediaType,
	CodeRangeNotSatisfiable:    http.StatusRequestedRangeNotSatisfiable,
	CodeRateLimited:            http.StatusTooManyRequests,
	CodeConcurrencyLimited:     http.StatusTooManyRequests,
	CodeInternalError:          http.StatusInternalServerError,
	CodeServerBusy:             http.StatusServiceUnavailable,
	CodeStorageUnavailable:     http.StatusServiceUnavailable,
	CodeMailUnavailable:        http.StatusServiceUnavailable,
	CodeInsufficientStorage:    http.StatusInsufficientStorage,
}

// Values of params.reason of unauthenticated for API keys.
const (
	ReasonKeyInvalid = "invalid"
	ReasonKeyRevoked = "revoked"
	ReasonKeyExpired = "expired"
)

// Values of params.reason of forbidden and state_conflict (the ErrorReason
// enum of Documents/openapi.json).
const (
	// ReasonFeatureDisabled: the function is turned off by the settings.
	ReasonFeatureDisabled = "feature_disabled"
	// ReasonCannotDeleteSelf: an administrator deleting the own account.
	ReasonCannotDeleteSelf = "cannot_delete_self"
	// ReasonSelfServiceRequired: an administrator changing the own email
	// address, password or two-factor authentication through the routes of
	// user management.
	ReasonSelfServiceRequired = "self_service_required"
	// ReasonUploadFinalizing: an upload that the operation would revoke is
	// completing; the request can be repeated after Retry-After.
	ReasonUploadFinalizing = "upload_finalizing"
	// ReasonNoRoute: no operation of the API has the path of the request
	// (not_found), so the server is older than the client.
	ReasonNoRoute = "no_route"
	// ReasonNotGroupMember: a group the actor does not belong to was given
	// as the owner of a file.
	ReasonNotGroupMember = "not_group_member"
	// ReasonChunkInProgress: another request is writing the same chunk;
	// the request can be repeated after Retry-After.
	ReasonChunkInProgress = "chunk_in_progress"
	// ReasonChunkConflict: the chunk was received before with another
	// content.
	ReasonChunkConflict = "chunk_conflict"
	// ReasonUploadTargetChanged: the owner, the group or the replaced file
	// of an upload no longer allows it to complete; the session failed.
	ReasonUploadTargetChanged = "upload_target_changed"
	// ReasonE2EKeyRequired: the operation needs the file key of an
	// end-to-end encrypted file.
	ReasonE2EKeyRequired = "e2e_key_required"
	// ReasonOwnerDeleted: the user or the group that owns the file or the
	// link was deleted.
	ReasonOwnerDeleted = "owner_deleted"
	// ReasonOwnerCannotBeMember: the owner of a link, a user or a group,
	// was given as its member.
	ReasonOwnerCannotBeMember = "owner_cannot_be_member"
	// ReasonParentDeleted: the link the file was received through is being
	// deleted.
	ReasonParentDeleted = "parent_deleted"
	// ReasonHotlinkNotAllowed: the file cannot have a hotlink (params.cause
	// tells why) or has none to regenerate.
	ReasonHotlinkNotAllowed = "hotlink_not_allowed"
	// ReasonE2EKeyUnavailable: the actor cannot open the end-to-end key
	// that the operation needs.
	ReasonE2EKeyUnavailable = "e2e_key_unavailable"
	// ReasonE2EKeyChanged: a user_key_id is not the active end-to-end key
	// of its user.
	ReasonE2EKeyChanged = "e2e_key_changed"
	// ReasonE2EKeyVersionMismatch: the end-to-end key changed since the
	// client read it.
	ReasonE2EKeyVersionMismatch = "e2e_key_version_mismatch"
	// ReasonLastKeyHolder: the operation would leave end-to-end encrypted
	// files that nobody can decrypt (params files and received_files).
	ReasonLastKeyHolder = "last_key_holder"
	// ReasonRequestKeyChanged: a request_key_id is not the active key of
	// its link.
	ReasonRequestKeyChanged = "request_key_changed"
	// ReasonGroupKeyChanged: a group_key_id is not the active generation
	// of its group, or the generation the request builds on changed.
	ReasonGroupKeyChanged = "group_key_changed"
	// ReasonUserNotDeleted: an operation that applies only to a deleted
	// user was asked for a user that is not deleted.
	ReasonUserNotDeleted = "user_not_deleted"
	// ReasonVerificationExpired: there is no email address change or
	// two-factor enrollment waiting for its code, or it expired.
	ReasonVerificationExpired = "verification_expired"
	// ReasonTOTPEnabled: the user already uses two-factor authentication.
	ReasonTOTPEnabled = "totp_enabled"
	// ReasonTOTPNotEnabled: the user does not use two-factor
	// authentication.
	ReasonTOTPNotEnabled = "totp_not_enabled"
	// ReasonTOTPRequired: the policy security.totp_policy requires
	// two-factor authentication of the user, who cannot turn it off.
	ReasonTOTPRequired = "totp_required"
	// ReasonE2ERequiresHTTPS: end-to-end encryption is unavailable because
	// the public URL is not a secure connection.
	ReasonE2ERequiresHTTPS = "e2e_requires_https"
	// ReasonE2ELossNotAccepted: the operation would leave end-to-end
	// encrypted files that nobody can decrypt and accept_e2e_loss was not
	// given (params files and received_files).
	ReasonE2ELossNotAccepted = "e2e_loss_not_accepted"
)

// uploadFinalizingRetryAfter is the Retry-After, in seconds, of
// upload_finalizing: completing an upload takes a short time.
const uploadFinalizingRetryAfter = 2

// Rules of the entries of params.errors of validation_failed (the
// ValidationRule enum of Documents/openapi.json).
const (
	RuleRequired      = "required"
	RuleTooShort      = "too_short"
	RuleTooLong       = "too_long"
	RuleOutOfRange    = "out_of_range"
	RuleInvalidFormat = "invalid_format"
	RuleNotNullable   = "not_nullable"
	RuleNotAllowed    = "not_allowed"
)

// FieldError is one entry of params.errors of validation_failed: the
// field (a member of the body, a query parameter or a header), the rule it
// breaks and, for rules with a bound, the bound.
type FieldError struct {
	Field string `json:"field"`
	Rule  string `json:"rule"`
	Limit *int64 `json:"limit,omitempty"`
}

// Field returns the FieldError of field breaking rule.
func Field(field, rule string) FieldError {
	return FieldError{Field: field, Rule: rule}
}

// FieldLimit returns the FieldError of field breaking rule with the bound
// limit.
func FieldLimit(field, rule string, limit int64) FieldError {
	return FieldError{Field: field, Rule: rule, Limit: &limit}
}

// Invalid returns the validation_failed error of errs.
func Invalid(errs ...FieldError) *Error {
	return &Error{Code: CodeValidationFailed, Message: "validation failed", Params: map[string]any{"errors": errs}}
}

// nullMember is a member of a request body and whether it was null.
type nullMember struct {
	name string
	null bool
}

// notNullable returns the not_nullable entries of the members that were
// null, in the order given.
func notNullable(members ...nullMember) []FieldError {
	var errs []FieldError
	for _, m := range members {
		if m.null {
			errs = append(errs, Field(m.name, RuleNotNullable))
		}
	}
	return errs
}

// presentMember is a member of a request body and whether it was sent.
type presentMember struct {
	name    string
	present bool
}

// exclusive returns, for members of which at most one may be sent, the
// not_allowed entries of the members sent after the first sent one, in the
// order given.
func exclusive(members ...presentMember) []FieldError {
	var errs []FieldError
	seen := false
	for _, m := range members {
		switch {
		case !m.present:
		case seen:
			errs = append(errs, Field(m.name, RuleNotAllowed))
		default:
			seen = true
		}
	}
	return errs
}

// BadRequest returns the bad_request error with message.
func BadRequest(message string) *Error {
	return NewError(CodeBadRequest, message)
}

// NoRoute returns not_found with params.reason no_route: no operation of
// the API has the path of the request.
func NoRoute() *Error {
	e := NewError(CodeNotFound, "no such API operation")
	e.Params["reason"] = ReasonNoRoute
	return e
}

// Forbidden returns the forbidden error with params.reason, or without a
// reason when reason is "".
func Forbidden(reason string) *Error {
	e := NewError(CodeForbidden, "forbidden")
	if reason != "" {
		e.Params["reason"] = reason
	}
	return e
}

// InsufficientScope returns the insufficient_scope error naming the scope
// that the API key lacks.
func InsufficientScope(scope string) *Error {
	return &Error{Code: CodeInsufficientScope, Message: "the API key lacks the scope " + scope,
		Params: map[string]any{"scope": scope}}
}

// Error is a failure of an operation that the API reports with the error
// body {"error":{"code","message","params"}}.
type Error struct {
	Code    string
	Message string // English, for logs and the CLI
	Params  map[string]any
	// RetryAfter is the value, in seconds, of the Retry-After header; 0
	// sends none.
	RetryAfter int
}

func (e *Error) Error() string {
	return e.Message
}

// Status returns the HTTP status of the error code.
func (e *Error) Status() int {
	if s, ok := codeStatus[e.Code]; ok {
		return s
	}
	return http.StatusInternalServerError
}

// StatusOf returns the HTTP status of an error code, and 0 for a code that
// is not an error code of the API.
func StatusOf(code string) int {
	return codeStatus[code]
}

// NewError returns an Error without params.
func NewError(code, message string) *Error {
	return &Error{Code: code, Message: message, Params: map[string]any{}}
}

// Errors shared by the authentication, the CSRF check and the
// re-authentication.
var (
	// ErrUnauthenticated: no valid session or API key.
	ErrUnauthenticated = NewError(CodeUnauthenticated, "authentication required")
	// ErrCSRFFailed: a request with the session cookie that changes state
	// lacks the CSRF token of its session.
	ErrCSRFFailed = NewError(CodeCSRFFailed, "missing or invalid CSRF token")
	// ErrSessionRequired: an API key on a route of the session only.
	ErrSessionRequired = NewError(CodeSessionRequired, "this operation requires a browser session")
	// ErrPasswordChangeRequired: the user must change the password first.
	ErrPasswordChangeRequired = NewError(CodePasswordChangeRequired, "the password must be changed first")
	// ErrTOTPEnrollmentRequired: the user must enable two-factor
	// authentication first.
	ErrTOTPEnrollmentRequired = NewError(CodeTOTPEnrollmentRequired, "two-factor authentication must be enabled first")
	// ErrReauthRequired: a critical operation without a recent
	// re-authentication.
	ErrReauthRequired = NewError(CodeReauthRequired, "re-authentication required")
	// ErrReauthFailed: the password or code of a re-authentication is
	// wrong.
	ErrReauthFailed = NewError(CodeReauthFailed, "re-authentication failed")
)

// Errors of the operations on users and their data.
var (
	// ErrLoginFailed: the one answer to a login with a wrong address or
	// password.
	ErrLoginFailed = NewError(CodeLoginFailed, "the email address or the password is incorrect")
	// ErrForbidden: the user may see the resource but not run the
	// operation.
	ErrForbidden = Forbidden("")
	// ErrNotFound: the resource does not exist or the user may not see it.
	ErrNotFound = NewError(CodeNotFound, "not found")
	// ErrEmailTaken: another user that is not deleted has the address.
	ErrEmailTaken = NewError(CodeEmailTaken, "the email address is already in use")
	// ErrGroupNameTaken: another group that is not deleted has the name
	// (compared in the folded form).
	ErrGroupNameTaken = NewError(CodeGroupNameTaken, "the group name is already in use")
	// ErrGroupInUse: the group still owns files, links or uploads that keep
	// it from being deleted.
	ErrGroupInUse = NewError(CodeStateConflict, "the group still owns files, links or uploads")
	// ErrLastAdmin: the operation would leave no active administrator.
	ErrLastAdmin = NewError(CodeLastAdmin, "the last active administrator cannot be removed")
	// ErrPreconditionFailed: If-Match differs from the current ETag.
	ErrPreconditionFailed = NewError(CodePreconditionFailed, "the resource was changed by another request")
	// ErrInvalidCursor: a cursor that is broken or belongs to other
	// conditions.
	ErrInvalidCursor = NewError(CodeInvalidCursor, "invalid cursor")
	// ErrMailUnavailable: a mail that the operation sends at once could not
	// be sent.
	ErrMailUnavailable = NewError(CodeMailUnavailable, "the mail could not be sent")
	// ErrTOTPFailed: the code or the recovery code of two-factor
	// authentication is missing or wrong.
	ErrTOTPFailed = NewError(CodeTOTPFailed, "the two-factor authentication code is missing or incorrect")
	// ErrAPIKeyNotStored: the full value of an API key that was revoked or
	// expired is no longer kept.
	ErrAPIKeyNotStored = NewError(CodeStateConflict, "the full key is no longer stored because it was revoked or expired")
)

// UnauthenticatedKey returns the unauthenticated error of an API key that
// cannot be used, with params.reason (invalid, revoked or expired).
func UnauthenticatedKey(reason string) *Error {
	return &Error{Code: CodeUnauthenticated, Message: "invalid API key", Params: map[string]any{"reason": reason}}
}

// RateLimited returns the rate_limited error of a limit that ends in
// retryAfter seconds.
func RateLimited(retryAfter int) *Error {
	return &Error{
		Code:       CodeRateLimited,
		Message:    fmt.Sprintf("too many requests; try again in %d seconds", retryAfter),
		Params:     map[string]any{"retry_after": retryAfter},
		RetryAfter: retryAfter,
	}
}

// ServerBusy returns the server_busy error with the Retry-After retryAfter.
func ServerBusy(retryAfter int) *Error {
	return &Error{Code: CodeServerBusy, Message: "the server is busy; try again later", Params: map[string]any{}, RetryAfter: retryAfter}
}

// passwordPoolError returns the error of taking a slot of the password pool
// as an answer: server_busy with the Retry-After of the pool when the pool
// is full or the context ended while waiting for a slot, err otherwise.
func passwordPoolError(err error) error {
	if errors.Is(err, security.ErrPasswordBusy) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ServerBusy(security.PasswordBusyRetryAfter)
	}
	return err
}

// ConcurrencyLimited returns the concurrency_limited error of a limit of
// limit simultaneous uses of kind (events, archive, uploads or downloads).
// It has no Retry-After.
func ConcurrencyLimited(limit int, kind string) *Error {
	return &Error{
		Code: CodeConcurrencyLimited, Message: fmt.Sprintf("too many simultaneous %s; at most %d", kind, limit),
		Params: map[string]any{"limit": limit, "kind": kind},
	}
}

// VerificationFailed returns the verification_failed error of a wrong
// confirmation code with params.remaining_attempts.
func VerificationFailed(remaining int64) *Error {
	return &Error{
		Code: CodeVerificationFailed, Message: "the verification code is incorrect",
		Params: map[string]any{"remaining_attempts": remaining},
	}
}

// StateConflict returns the state_conflict error with params.reason and the
// Retry-After retryAfter (0 sends none).
func StateConflict(reason, message string, retryAfter int) *Error {
	return &Error{Code: CodeStateConflict, Message: message, Params: map[string]any{"reason": reason}, RetryAfter: retryAfter}
}
