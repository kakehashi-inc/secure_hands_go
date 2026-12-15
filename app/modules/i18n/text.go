package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
)

// localeFS holds the texts that the server writes itself, one JSON file per
// language (locales/<code>.json). ja.json defines the keys.
//
//go:embed locales/*.json
var localeFS embed.FS

// fallbackLanguages are the languages tried, in order, for a key that the
// requested language lacks.
var fallbackLanguages = []string{"en", "ja"}

// texts maps each language code to its texts by dotted key, for example
// "server.pageTitle.login". A file that cannot be read is a build error and
// panics.
var texts = sync.OnceValue(func() map[string]map[string]string {
	out := map[string]map[string]string{}
	paths, err := fs.Glob(localeFS, "locales/*.json")
	if err != nil {
		panic(err)
	}
	for _, p := range paths {
		b, err := localeFS.ReadFile(p)
		if err != nil {
			panic(err)
		}
		var tree map[string]any
		if err := json.Unmarshal(b, &tree); err != nil {
			panic(fmt.Sprintf("i18n: %s: %v", p, err))
		}
		flat := map[string]string{}
		flatten(flat, "", tree)
		out[strings.TrimSuffix(strings.TrimPrefix(p, "locales/"), ".json")] = flat
	}
	return out
})

// flatten stores the strings of a nested JSON object in out under their
// dotted keys. Values other than strings and objects are ignored.
func flatten(out map[string]string, prefix string, tree map[string]any) {
	for k, v := range tree {
		switch v := v.(type) {
		case string:
			out[prefix+k] = v
		case map[string]any:
			flatten(out, prefix+k+".", v)
		}
	}
}

// Text returns the text of key in lang, taking it from en and then ja when
// lang lacks it, and the key itself when none has it. Each "{{name}}" in the
// text is replaced by params[name]; the values are inserted as they are and
// must be escaped by the caller for the output they go to.
func Text(lang, key string, params map[string]string) string {
	all := texts()
	text, ok := all[lang][key]
	for _, fb := range fallbackLanguages {
		if ok {
			break
		}
		text, ok = all[fb][key]
	}
	if !ok {
		return key
	}
	if len(params) == 0 {
		return text
	}
	pairs := make([]string, 0, 2*len(params))
	for _, name := range slices.Sorted(maps.Keys(params)) {
		pairs = append(pairs, "{{"+name+"}}", params[name])
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
