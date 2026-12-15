package services

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/url"
)

// cursorHashBytes is how many bytes of the SHA-256 of the conditions a
// cursor keeps.
const cursorHashBytes = 16

// cursor is the content of next_cursor: the sort key (s), the sort value
// (v) and the id (i) of the last row of the page, and the hash of the
// conditions of the list (q). Clients treat it as opaque.
type cursor struct {
	Sort  string         `json:"s"`
	Value jsontext.Value `json:"v"`
	ID    int64          `json:"i"`
	Query string         `json:"q"`
}

// conditionsHash returns the base64url (unpadded) of the first
// cursorHashBytes bytes of the SHA-256 of the normalized conditions of a
// list: its filters, sort and order without cursor, limit and with_total,
// encoded as a query string with sorted names.
func conditionsHash(conditions url.Values) string {
	sum := sha256.Sum256([]byte(conditions.Encode()))
	return base64.RawURLEncoding.EncodeToString(sum[:cursorHashBytes])
}

// encodeCursor returns the cursor after the row with sort value value and
// id under the sort key sort and the conditions.
func encodeCursor(sort string, value any, id int64, conditions url.Values) (string, error) {
	v, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(cursor{Sort: sort, Value: v, ID: id, Query: conditionsHash(conditions)})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// decodeCursor reads a cursor for the sort key sort and the conditions into
// value and returns the id of its row. A cursor that is not one, belongs to
// another sort key or other conditions, or whose value does not fit value is
// ErrInvalidCursor.
func decodeCursor(s, sort string, conditions url.Values, value any) (int64, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return 0, ErrInvalidCursor
	}
	var c cursor
	if err := json.Unmarshal(raw, &c, json.RejectUnknownMembers(true)); err != nil {
		return 0, ErrInvalidCursor
	}
	if c.Sort != sort || c.Query != conditionsHash(conditions) || len(c.Value) == 0 {
		return 0, ErrInvalidCursor
	}
	if err := json.Unmarshal(c.Value, value); err != nil {
		return 0, ErrInvalidCursor
	}
	return c.ID, nil
}

// checkPageLimit adds an error to errs unless limit, the page size of a
// list, is 1 to MaxPageLimit.
func checkPageLimit(limit int, errs *[]FieldError) {
	switch {
	case limit < 1:
		*errs = append(*errs, FieldLimit("limit", RuleOutOfRange, 1))
	case limit > MaxPageLimit:
		*errs = append(*errs, FieldLimit("limit", RuleOutOfRange, MaxPageLimit))
	}
}
