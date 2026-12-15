package i18n

import (
	"slices"
	"strings"
)

const (
	// maxTagLength is the longest language tag that is matched.
	maxTagLength = 64
	// maxAcceptLanguageElements is how many non-empty elements of an
	// Accept-Language value are read, from the start.
	maxAcceptLanguageElements = 32
	// qMax is the weight 1 in thousandths.
	qMax = 1000
)

// primaryLanguages maps the primary language subtags that need no script or
// region to their language. zh and yue are matched separately.
var primaryLanguages = map[string]string{
	"ja": "ja", "en": "en", "ko": "ko", "vi": "vi", "ne": "ne", "my": "my",
	"th": "th", "de": "de", "fr": "fr",
	"fil": "fil", "tl": "fil", "id": "id", "in": "id",
	"pt": "pt-BR", "es": "es",
}

// MatchTag returns the language of Languages that the language tag tag
// selects, and false when it selects none.
//
// A tag longer than 64 characters selects none. "_" counts as "-" and case is
// ignored. A one-character subtag and everything after it are not read, so a
// tag starting with "x" or "i" selects none. Up to three three-letter subtags
// right after the primary language are extended languages and are skipped;
// after them, a four-letter subtag is the script and then a two-letter or
// three-digit subtag is the region. zh and yue select zh-Hans for the script
// Hans and zh-Hant for Hant; without a script, zh-Hant for the regions TW, HK
// and MO and zh-Hans for any other region; without either, zh-Hant when the
// primary or an extended language is yue and zh-Hans otherwise.
func MatchTag(tag string) (string, bool) {
	if len(tag) > maxTagLength {
		return "", false
	}
	subtags := strings.Split(strings.ToLower(strings.ReplaceAll(tag, "_", "-")), "-")
	if i := slices.IndexFunc(subtags, func(s string) bool { return len(s) == 1 }); i >= 0 {
		subtags = subtags[:i]
	}
	if len(subtags) == 0 {
		return "", false
	}
	primary, rest := subtags[0], subtags[1:]
	if lang, ok := primaryLanguages[primary]; ok {
		return lang, true
	}
	if primary != "zh" && primary != "yue" {
		return "", false
	}
	yue := primary == "yue"
	for n := 0; n < 3 && len(rest) > 0 && len(rest[0]) == 3 && isAlpha(rest[0]); n++ {
		yue = yue || rest[0] == "yue"
		rest = rest[1:]
	}
	var script, region string
	if len(rest) > 0 && len(rest[0]) == 4 && isAlpha(rest[0]) {
		script, rest = rest[0], rest[1:]
	}
	if len(rest) > 0 && (len(rest[0]) == 2 && isAlpha(rest[0]) || len(rest[0]) == 3 && isDigits(rest[0])) {
		region = rest[0]
	}
	switch {
	case script == "hans":
		return "zh-Hans", true
	case script == "hant":
		return "zh-Hant", true
	case region == "tw" || region == "hk" || region == "mo":
		return "zh-Hant", true
	case region != "":
		return "zh-Hans", true
	case yue:
		return "zh-Hant", true
	default:
		return "zh-Hans", true
	}
}

// MatchTags returns the language that the first matching tag of tags
// selects (see MatchTag), and false when no tag matches.
func MatchTags(tags []string) (string, bool) {
	for _, tag := range tags {
		if lang, ok := MatchTag(tag); ok {
			return lang, true
		}
	}
	return "", false
}

// MatchAcceptLanguage returns the language that an Accept-Language value
// selects: the tags of ParseAcceptLanguage are matched in order (see
// MatchTags). It returns false when no tag matches.
func MatchAcceptLanguage(header string) (string, bool) {
	return MatchTags(ParseAcceptLanguage(header))
}

// MatchLocale returns the language that an OS locale string such as
// "ja_JP.UTF-8" selects: the part from the first "." and the part from the
// first "@" are removed and the rest is matched as a tag. "C" and "POSIX"
// (with any such suffix) select none.
func MatchLocale(locale string) (string, bool) {
	if i := strings.IndexAny(locale, ".@"); i >= 0 {
		locale = locale[:i]
	}
	if locale == "C" || locale == "POSIX" {
		return "", false
	}
	return MatchTag(locale)
}

// weightedTag is one language range of an Accept-Language value with its
// weight in thousandths.
type weightedTag struct {
	tag string
	q   int
}

// ParseAcceptLanguage returns the language ranges of an Accept-Language
// value, highest weight first; ranges of the same weight keep their order.
//
// Only the first 32 non-empty comma-separated elements are read. Each element
// is a range with an optional ";q=" weight (the parameter name in any case)
// in the RFC 9110 qvalue form: 0 to 1 with up to three decimals. An element
// with any other parameter or a malformed weight is ignored, and so are
// ranges of weight 0 and "*". Ranges without a weight have weight 1.
func ParseAcceptLanguage(header string) []string {
	var tags []weightedTag
	elements := 0
	for len(header) > 0 && elements < maxAcceptLanguageElements {
		var element string
		element, header, _ = strings.Cut(header, ",")
		element = strings.Trim(element, " \t")
		if element == "" {
			continue
		}
		elements++
		if t, ok := parseLanguageRange(element); ok && t.q > 0 && t.tag != "*" {
			tags = append(tags, t)
		}
	}
	slices.SortStableFunc(tags, func(a, b weightedTag) int { return b.q - a.q })
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = t.tag
	}
	return out
}

// parseLanguageRange parses one element "range[;q=value]" of an
// Accept-Language value.
func parseLanguageRange(element string) (weightedTag, bool) {
	tag, param, hasParam := strings.Cut(element, ";")
	t := weightedTag{tag: strings.Trim(tag, " \t"), q: qMax}
	if t.tag == "" || strings.ContainsAny(t.tag, " \t") {
		return t, false
	}
	if !hasParam {
		return t, true
	}
	param = strings.Trim(param, " \t")
	if len(param) < 2 || (param[0] != 'q' && param[0] != 'Q') || param[1] != '=' {
		return t, false
	}
	q, ok := parseQValue(param[2:])
	t.q = q
	return t, ok
}

// parseQValue parses an RFC 9110 qvalue ("0", "0.5", "1.000", ...) into
// thousandths.
func parseQValue(s string) (int, bool) {
	if s == "" || (s[0] != '0' && s[0] != '1') {
		return 0, false
	}
	whole := int(s[0]-'0') * qMax
	if len(s) == 1 {
		return whole, true
	}
	frac := s[2:]
	if s[1] != '.' || len(frac) > 3 || !isDigits(frac) && frac != "" {
		return 0, false
	}
	q := whole
	for i, scale := 0, 100; i < len(frac); i, scale = i+1, scale/10 {
		q += int(frac[i]-'0') * scale
	}
	if q > qMax {
		return 0, false
	}
	return q, true
}

// isAlpha reports whether s is non-empty and consists of ASCII letters.
func isAlpha(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') }) < 0
}

// isDigits reports whether s is non-empty and consists of ASCII digits.
func isDigits(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
}
