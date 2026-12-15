package services

import (
	"encoding/base64"
	"errors"
	"net/url"
	"testing"
)

func TestCursor(t *testing.T) {
	conditions := url.Values{"q": {"a"}}
	c, err := encodeCursor("id", int64(42), 42, conditions)
	if err != nil {
		t.Fatal(err)
	}
	var v int64
	if id, err := decodeCursor(c, "id", url.Values{"q": {"a"}}, &v); err != nil || id != 42 || v != 42 {
		t.Errorf("decode = %d %d, %v", id, v, err)
	}
	for name, tc := range map[string]struct {
		cursor, sort string
		conditions   url.Values
	}{
		"other sort":       {c, "name", conditions},
		"other conditions": {c, "id", url.Values{"q": {"b"}}},
		"padded":           {c + "=", "id", conditions},
		"not base64":       {"!!", "id", conditions},
		"not JSON":         {base64.RawURLEncoding.EncodeToString([]byte("x")), "id", conditions},
		"unknown member":   {base64.RawURLEncoding.EncodeToString([]byte(`{"s":"id","v":1,"i":1,"q":"","x":1}`)), "id", conditions},
		"no value":         {base64.RawURLEncoding.EncodeToString([]byte(`{"s":"id","i":1,"q":"` + conditionsHash(conditions) + `"}`)), "id", conditions},
	} {
		if _, err := decodeCursor(tc.cursor, tc.sort, tc.conditions, &v); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s = %v", name, err)
		}
	}
	var s string
	if _, err := decodeCursor(c, "id", conditions, &s); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("value of another type = %v", err)
	}
}
