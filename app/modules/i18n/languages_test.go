package i18n

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// TestLanguagesMatchWebInterface checks that Languages lists the languages of
// the web interface (frontend/src/i18n/languages.json) in the same order and
// that MachineTranslated matches their status.
func TestLanguagesMatchWebInterface(t *testing.T) {
	b, err := os.ReadFile("../../../frontend/src/i18n/languages.json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		Code   string `json:"code"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	codes := make([]string, len(entries))
	for i, e := range entries {
		codes[i] = e.Code
		if got := MachineTranslated(e.Code); got != (e.Status == "machine") {
			t.Errorf("MachineTranslated(%q) = %v, languages.json has status %q", e.Code, got, e.Status)
		}
	}
	if !slices.Equal(codes, Languages) {
		t.Errorf("languages.json lists %q, Languages is %q", codes, Languages)
	}
}
