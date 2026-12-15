package i18n

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// TestLanguagesMatchWebInterface checks that Languages lists the languages of
// the web interface (frontend/src/i18n/languages.json) in the same order.
func TestLanguagesMatchWebInterface(t *testing.T) {
	b, err := os.ReadFile("../../../frontend/src/i18n/languages.json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	codes := make([]string, len(entries))
	for i, e := range entries {
		codes[i] = e.Code
	}
	if !slices.Equal(codes, Languages) {
		t.Errorf("languages.json lists %q, Languages is %q", codes, Languages)
	}
}
