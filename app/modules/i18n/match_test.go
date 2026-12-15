package i18n

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// langMatchVector is one entry of testdata/lang_match_vectors.json; a nil
// Want means that no tag matches.
type langMatchVector struct {
	Tags []string `json:"tags"`
	Want *string  `json:"want"`
}

func TestMatchTagsVectors(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/lang_match_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []langMatchVector
	if err := json.Unmarshal(b, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, v := range vectors {
		got, ok := MatchTags(v.Tags)
		switch {
		case v.Want == nil && ok:
			t.Errorf("MatchTags(%q) = %q, want no match", v.Tags, got)
		case v.Want != nil && (!ok || got != *v.Want):
			t.Errorf("MatchTags(%q) = %q, %v, want %q", v.Tags, got, ok, *v.Want)
		case v.Want != nil && !IsLanguage(*v.Want):
			t.Errorf("vector %q wants %q, which is not a language", v.Tags, *v.Want)
		}
	}
}

func TestMatchAcceptLanguage(t *testing.T) {
	var many []string
	for range 32 {
		many = append(many, "nb")
	}
	for header, want := range map[string]string{
		"fr-CH, fr;q=0.9, en;q=0.8, *;q=0.5": "fr",
		"de;q=0.5, ja;q=0.8":                 "ja",
		"ja;q=0, ko":                         "ko",
		"ja;q=abc, ko":                       "ko",
		"ja;q=1.5, ko":                       "ko",
		"ja;q=1.001, ko":                     "ko",
		"ja;q=0.1234, ko":                    "ko",
		"ja;q = 0.5, ko;q=0.1":               "ko",
		"ja;level=1, ko;q=0.1":               "ko",
		"ja;Q=0.5, ko;q=0.4":                 "ja",
		"ja ; q=0.5 , ko;q=0.4":              "ja",
		"ja;q=1., ko":                        "ja",
		"ja;q=0., ko":                        "ko",
		"zh-TW;q=0.8, zh-CN;q=0.9":           "zh-Hans",
		"de;q=0.5, fr;q=0.5":                 "de",
		"nb, da;q=0.9":                       "",
		"*":                                  "",
		"":                                   "",
		" , ,ja":                             "ja",
		strings.Join(append(slices.Clone(many), "ja"), ", "):               "",
		strings.Join(append(slices.Clone(many[:31]), "ja"), ", "):          "ja",
		",,,,," + strings.Join(append(slices.Clone(many[:31]), "ja"), ","): "ja",
	} {
		got, ok := MatchAcceptLanguage(header)
		if want == "" && ok || want != "" && (!ok || got != want) {
			t.Errorf("MatchAcceptLanguage(%q) = %q, %v, want %q", header, got, ok, want)
		}
	}
}

func TestParseAcceptLanguage(t *testing.T) {
	got := ParseAcceptLanguage("en;q=0.5, ja, fr;q=0.5, *;q=0.9, de;q=0, ko;q=1.0")
	want := []string{"ja", "ko", "en", "fr"}
	if !slices.Equal(got, want) {
		t.Errorf("ParseAcceptLanguage = %q, want %q", got, want)
	}
}

func TestMatchLocale(t *testing.T) {
	for locale, want := range map[string]string{
		"ja_JP.UTF-8":         "ja",
		"en_US":               "en",
		"zh_TW.UTF-8":         "zh-Hant",
		"zh_CN.GB18030":       "zh-Hans",
		"de_DE@euro":          "de",
		"sr_RS.UTF-8@latin":   "",
		"pt_PT.UTF-8":         "pt-BR",
		"C":                   "",
		"C.UTF-8":             "",
		"POSIX":               "",
		"":                    "",
		"fil_PH.UTF-8@xxxxxx": "fil",
	} {
		got, ok := MatchLocale(locale)
		if want == "" && ok || want != "" && (!ok || got != want) {
			t.Errorf("MatchLocale(%q) = %q, %v, want %q", locale, got, ok, want)
		}
	}
}
