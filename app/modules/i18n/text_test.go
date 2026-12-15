package i18n

import (
	"maps"
	"regexp"
	"slices"
	"testing"
)

// placeholderPattern finds the "{{name}}" placeholders of a text.
var placeholderPattern = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// placeholders returns the sorted, distinct placeholders of text.
func placeholders(text string) []string {
	return slices.Compact(slices.Sorted(slices.Values(placeholderPattern.FindAllString(text, -1))))
}

func TestLocaleFiles(t *testing.T) {
	all := texts()
	if got := slices.Sorted(maps.Keys(all)); !slices.Equal(got, slices.Sorted(slices.Values(Languages))) {
		t.Fatalf("locale files %v, want one per language %v", got, Languages)
	}
	ja, en := all["ja"], all["en"]
	if len(ja) == 0 {
		t.Fatal("ja.json has no texts")
	}
	if !slices.Equal(slices.Sorted(maps.Keys(ja)), slices.Sorted(maps.Keys(en))) {
		t.Errorf("ja and en have different keys: %v / %v", slices.Sorted(maps.Keys(ja)), slices.Sorted(maps.Keys(en)))
	}
	for lang, m := range all {
		covered := 0
		for key, text := range m {
			base, ok := ja[key]
			if !ok {
				t.Errorf("%s has the key %s, which ja lacks", lang, key)
				continue
			}
			if text == "" {
				t.Errorf("%s: %s is empty", lang, key)
			}
			if !slices.Equal(placeholders(text), placeholders(base)) {
				t.Errorf("%s: %s has placeholders %v, want %v", lang, key, placeholders(text), placeholders(base))
			}
			covered++
		}
		t.Logf("%s: %d of %d keys", lang, covered, len(ja))
	}
}

func TestText(t *testing.T) {
	site := map[string]string{"siteName": "Files <A&B>"}
	if got := Text("ja", "server.pageTitle.login", site); got != "ログイン - Files <A&B>" {
		t.Errorf("ja title = %q", got)
	}
	if got := Text("de", "server.pageTitle.share", site); got != "Datei herunterladen - Files <A&B>" {
		t.Errorf("de title = %q", got)
	}
	if got := Text("en", "server.ogDescription.share", nil); got != "A file has been shared" {
		t.Errorf("en description = %q", got)
	}
	// An unknown language takes en; an unknown key returns the key.
	if got := Text("xx", "server.ogDescription.share", nil); got != "A file has been shared" {
		t.Errorf("unknown language = %q", got)
	}
	if got := Text("ja", "server.missing", nil); got != "server.missing" {
		t.Errorf("unknown key = %q", got)
	}
}
