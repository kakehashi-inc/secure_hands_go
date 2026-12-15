package i18n

import "testing"

func TestDetectLanguage(t *testing.T) {
	ui := func(tags ...string) func() []string { return func() []string { return tags } }
	tests := []struct {
		name   string
		env    map[string]string
		ui     func() []string
		want   string
		wantOK bool
	}{
		{"LANG", map[string]string{"LANG": "ja_JP.UTF-8"}, nil, "ja", true},
		{"LC_ALL first", map[string]string{"LC_ALL": "de_DE.UTF-8", "LC_MESSAGES": "fr_FR", "LANG": "en_US"}, nil, "de", true},
		{"LC_MESSAGES before LANG", map[string]string{"LC_MESSAGES": "fr_FR@euro", "LANG": "en_US"}, nil, "fr", true},
		{"first non-empty decides alone", map[string]string{"LC_ALL": "C.UTF-8", "LANG": "ja_JP.UTF-8"}, nil, "", false},
		{"POSIX", map[string]string{"LANG": "POSIX"}, nil, "", false},
		{"region", map[string]string{"LANG": "zh_TW.UTF-8"}, nil, "zh-Hant", true},
		{"unsupported", map[string]string{"LANG": "ru_RU.UTF-8"}, nil, "", false},
		{"nothing set", nil, nil, "", false},
		{"UI languages when no variable", nil, ui("ru-RU", "pt-BR", "en-US"), "pt-BR", true},
		{"variables before UI languages", map[string]string{"LANG": "en_US"}, ui("ja-JP"), "en", true},
		{"no UI language matches", nil, ui("ru-RU"), "", false},
	}
	for _, tt := range tests {
		getenv := func(name string) string { return tt.env[name] }
		got, ok := detectLanguage(getenv, tt.ui)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("%s: detectLanguage = %q, %v, want %q, %v", tt.name, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestFirstTimeZone(t *testing.T) {
	tests := []struct {
		names  []string
		want   string
		wantOK bool
	}{
		{[]string{"Asia/Tokyo"}, "Asia/Tokyo", true},
		{[]string{"", "Etc/Unknown", "JST-9", "asia/calcutta"}, "Asia/Kolkata", true},
		{[]string{"Etc/UTC"}, "UTC", true},
		{[]string{"Etc/Unknown"}, "", false},
		{nil, "", false},
	}
	for _, tt := range tests {
		got, ok := firstTimeZone(tt.names)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("firstTimeZone(%q) = %q, %v, want %q, %v", tt.names, got, ok, tt.want, tt.wantOK)
		}
	}
}
