package workers

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"secure_hands/app/modules/services"
)

// decodeBody reads the JSON body of r into v with the rules of the API:
// unknown members, duplicate names and invalid UTF-8 are 400 bad_request,
// and a body over maxJSONBodyBytes is 413 payload_too_large.
func decodeBody(r *http.Request, v any) error {
	err := json.UnmarshalRead(r.Body, v, json.RejectUnknownMembers(true))
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return &services.Error{
			Code: services.CodePayloadTooLarge, Message: "request body too large",
			Params: map[string]any{"limit": maxJSONBodyBytes},
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return services.BadRequest("request body is not valid JSON")
	}
	return services.BadRequest("invalid request body: " + err.Error())
}

// writeAPI writes v as the JSON response of an API route with status.
func writeAPI(w http.ResponseWriter, r *http.Request, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(append(raw, '\n'))
}

// writeResult answers r with v and status, or with err when it is not nil.
func writeResult(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeAPI(w, r, status, v)
}

// writeNoContent answers r with 204, or with err when it is not nil.
func writeNoContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pathID returns the path value name of r as a resource id; anything other
// than a positive decimal integer is 404 not_found.
func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != r.PathValue(name) {
		return 0, services.ErrNotFound
	}
	return id, nil
}

// queryParams reads the query parameters of r. A parameter given more than
// once is 400 validation_failed (not_allowed).
type queryParams struct {
	values url.Values
	errs   []services.FieldError
}

// newQueryParams returns the query parameters of r.
func newQueryParams(r *http.Request) *queryParams {
	return &queryParams{values: r.URL.Query()}
}

// value returns the parameter name and whether it was given.
func (q *queryParams) value(name string) (string, bool) {
	values, ok := q.values[name]
	if !ok {
		return "", false
	}
	if len(values) > 1 {
		q.errs = append(q.errs, services.Field(name, services.RuleNotAllowed))
	}
	return values[0], true
}

// str returns the parameter name, or "" when it is absent.
func (q *queryParams) str(name string) string {
	v, _ := q.value(name)
	return v
}

// boolean returns the parameter name: true or false, def when absent.
func (q *queryParams) boolean(name string, def bool) bool {
	v, ok := q.value(name)
	if !ok {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil || (v != "true" && v != "false") {
		q.errs = append(q.errs, services.Field(name, services.RuleInvalidFormat))
	}
	return b
}

// integer returns the parameter name as a decimal integer, def when absent.
func (q *queryParams) integer(name string, def int64) int64 {
	v, ok := q.value(name)
	if !ok {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		q.errs = append(q.errs, services.Field(name, services.RuleInvalidFormat))
	}
	return n
}

// id returns the parameter name as a resource id, 0 when absent; anything
// other than a positive decimal integer is invalid_format.
func (q *queryParams) id(name string) int64 {
	v, ok := q.value(name)
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 {
		q.errs = append(q.errs, services.Field(name, services.RuleInvalidFormat))
		return 0
	}
	return n
}

// timestamp returns the parameter name, a date-time in RFC 3339 with an
// offset, nil when absent.
func (q *queryParams) timestamp(name string) *time.Time {
	v, ok := q.value(name)
	if !ok {
		return nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		q.errs = append(q.errs, services.Field(name, services.RuleInvalidFormat))
		return nil
	}
	return &t
}

// flag returns whether the parameter name is given; the only accepted value
// is true.
func (q *queryParams) flag(name string) bool {
	v, ok := q.value(name)
	if ok && v != "true" {
		q.errs = append(q.errs, services.Field(name, services.RuleInvalidFormat))
	}
	return ok
}

// err returns the validation_failed error of the parameters that could not
// be read, or nil.
func (q *queryParams) err() error {
	if len(q.errs) == 0 {
		return nil
	}
	return services.Invalid(q.errs...)
}

// ifMatch returns the If-Match header of r ("" when absent).
func ifMatch(r *http.Request) string {
	return r.Header.Get("If-Match")
}

// setETag sets the ETag of a resource at row_version v.
func setETag(w http.ResponseWriter, v int64) {
	w.Header().Set("ETag", services.ETag(v))
}
