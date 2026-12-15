package i18n

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the zones load the same way on every OS
)

func TestZonesAndAliases(t *testing.T) {
	if len(Zones) < 2 || Zones[0] != "UTC" {
		t.Fatalf("Zones starts with %v", Zones[:1])
	}
	isZone := map[string]bool{}
	for i, z := range Zones {
		if isZone[z] {
			t.Errorf("zone %s appears twice", z)
		}
		isZone[z] = true
		if i > 1 && Zones[i-1] >= z {
			t.Errorf("zones are not in lexical order at %s", z)
		}
		if _, err := time.LoadLocation(z); err != nil {
			t.Errorf("LoadLocation(%s) = %v", z, err)
		}
	}
	for alias, zone := range Aliases {
		if !isZone[zone] {
			t.Errorf("alias %s points to %s, which is not a candidate", alias, zone)
		}
		if isZone[alias] {
			t.Errorf("alias %s is also a candidate", alias)
		}
	}
}

func TestNormalizeTimeZone(t *testing.T) {
	for in, want := range map[string]string{
		"Asia/Tokyo":       "Asia/Tokyo",
		" asia/tokyo ":     "Asia/Tokyo",
		"UTC":              "UTC",
		"utc":              "UTC",
		"Asia/Calcutta":    "Asia/Kolkata",
		"Asia/Saigon":      "Asia/Ho_Chi_Minh",
		"Asia/Katmandu":    "Asia/Kathmandu",
		"Asia/Rangoon":     "Asia/Yangon",
		"Etc/UTC":          "UTC",
		"Etc/GMT+0":        "UTC",
		"Etc/GMT-0":        "UTC",
		"Etc/GMT0":         "UTC",
		"Etc/GMT":          "UTC",
		"GMT":              "UTC",
		"Zulu":             "UTC",
		"US/Pacific":       "America/Los_Angeles",
		"Japan":            "Asia/Tokyo",
		"america/new_york": "America/New_York",
	} {
		if got, err := NormalizeTimeZone(in); err != nil || got != want {
			t.Errorf("NormalizeTimeZone(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", " ", "Local", "Etc/GMT+9", "Etc/GMT-14", "Etc/GMT+1", "JST-9", "Asia/Nowhere", "Etc/Unknown"} {
		if got, err := NormalizeTimeZone(in); !errors.Is(err, ErrUnknownTimeZone) {
			t.Errorf("NormalizeTimeZone(%q) = %q, %v, want ErrUnknownTimeZone", in, got, err)
		}
	}
}

// TestTZDataVersion checks that the candidates come from the tzdata release
// that the Go toolchain embeds (DATA in lib/time/update.bash).
func TestTZDataVersion(t *testing.T) {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Skipf("go env GOROOT: %v", err)
	}
	f, err := os.Open(filepath.Join(strings.TrimSpace(string(out)), "lib", "time", "update.bash"))
	if err != nil {
		t.Skipf("update.bash: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if data, ok := strings.CutPrefix(sc.Text(), "DATA="); ok {
			if data != TZDataVersion {
				t.Errorf("TZDataVersion %s, the toolchain uses %s: run tools/tzlistgen with tzdata%s.tar.gz", TZDataVersion, data, data)
			}
			return
		}
	}
	t.Error("update.bash has no DATA= line")
}

func TestIsLanguage(t *testing.T) {
	if len(Languages) != 15 || !IsLanguage("ja") || !IsLanguage("pt-BR") || IsLanguage("pt-br") || IsLanguage("zh") {
		t.Errorf("Languages %v", Languages)
	}
}
