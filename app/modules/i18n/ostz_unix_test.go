//go:build unix

package i18n

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
)

func TestTZEnvName(t *testing.T) {
	for tz, want := range map[string]string{
		"":                                      "UTC",
		"Asia/Tokyo":                            "Asia/Tokyo",
		":America/New_York":                     "America/New_York",
		"/usr/share/zoneinfo/Europe/Berlin":     "Europe/Berlin",
		":/usr/share/zoneinfo/posix/Asia/Seoul": "Asia/Seoul",
		"/etc/custom":                           "",
		"JST-9":                                 "JST-9",
	} {
		if got := tzEnvName(tz); got != want {
			t.Errorf("tzEnvName(%q) = %q, want %q", tz, got, want)
		}
	}
}

func TestZoneinfoName(t *testing.T) {
	for path, want := range map[string]string{
		"/usr/share/zoneinfo/Asia/Tokyo":             "Asia/Tokyo",
		"../usr/share/zoneinfo/America/Sao_Paulo":    "America/Sao_Paulo",
		"/var/db/timezone/zoneinfo/Europe/Paris":     "Europe/Paris",
		"/usr/share/zoneinfo/right/UTC":              "UTC",
		"/usr/share/zoneinfo/posix/Asia/Ho_Chi_Minh": "Asia/Ho_Chi_Minh",
		"/zoneinfo/a/zoneinfo/Asia/Kathmandu":        "Asia/Kathmandu",
		"/etc/localtime.real":                        "",
	} {
		if got := zoneinfoName(path); got != want {
			t.Errorf("zoneinfoName(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestUnixTimeZoneNames(t *testing.T) {
	missing := func(string) (string, error) { return "", fs.ErrNotExist }
	noFile := func(string) ([]byte, error) { return nil, fs.ErrNotExist }
	noEnv := func(string) (string, bool) { return "", false }
	env := func(v string) func(string) (string, bool) {
		return func(name string) (string, bool) { return v, name == "TZ" }
	}
	link := func(target string) func(string) (string, error) {
		return func(path string) (string, error) {
			if path != localtimePath {
				return "", errors.New("unexpected path " + path)
			}
			return target, nil
		}
	}
	file := func(content string) func(string) ([]byte, error) {
		return func(path string) ([]byte, error) {
			if path != timezonePath {
				return nil, errors.New("unexpected path " + path)
			}
			return []byte(content), nil
		}
	}
	tests := []struct {
		name     string
		names    []string
		wantZone string
		wantOK   bool
	}{
		{"all sources", unixTimeZoneNames(env("Europe/London"), link("/usr/share/zoneinfo/Asia/Tokyo"),
			file("America/Chicago\n")), "Europe/London", true},
		{"empty TZ is UTC", unixTimeZoneNames(env(""), link("/usr/share/zoneinfo/Asia/Tokyo"), noFile), "UTC", true},
		{"invalid TZ falls back to the link", unixTimeZoneNames(env("JST-9"),
			link("../usr/share/zoneinfo/Asia/Tokyo"), noFile), "Asia/Tokyo", true},
		{"unknown link falls back to /etc/timezone", unixTimeZoneNames(noEnv,
			link("/usr/share/zoneinfo/Etc/Unknown"), file(" Asia/Saigon \nignored\n")), "Asia/Ho_Chi_Minh", true},
		{"nothing", unixTimeZoneNames(noEnv, missing, noFile), "", false},
	}
	for _, tt := range tests {
		got, ok := firstTimeZone(tt.names)
		if got != tt.wantZone || ok != tt.wantOK {
			t.Errorf("%s: names %q give %q, %v, want %q, %v", tt.name, tt.names, got, ok, tt.wantZone, tt.wantOK)
		}
	}
	if got := unixTimeZoneNames(env("Asia/Tokyo"), missing, noFile); !slices.Equal(got, []string{"Asia/Tokyo"}) {
		t.Errorf("unixTimeZoneNames with TZ only = %q", got)
	}
}
