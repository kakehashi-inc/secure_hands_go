package main

import (
	"strings"
	"testing"
)

// testFiles returns a minimal set of archive members.
func testFiles() map[string][]byte {
	files := map[string][]byte{
		"version": []byte("2099z\n"),
		"zone.tab": []byte("# comment\n" +
			"JP\t+353916+1394441\tAsia/Tokyo\n" +
			"IN\t+2232+08822\tAsia/Kolkata\n" +
			"US\t+340308-1181434\tAmerica/Los_Angeles\tPacific\n"),
	}
	for _, name := range linkFiles {
		files[name] = nil
	}
	files["backward"] = []byte("Link\tAsia/Kolkata\t\tAsia/Calcutta\n" +
		"Link\tAmerica/Los_Angeles\tUS/Pacific  # comment\n" +
		"Link\tUS/Pacific\t\tUS/Pacific-New\n" +
		"Link\tEtc/UTC\t\t\tUTC\n" +
		"Link\tEtc/GMT\t\t\tGMT\n" +
		"Link\tEtc/GMT\t\t\tEtc/Greenwich\n" +
		"Link\tEtc/GMT+5\t\tEST-ish\n" +
		"#Link\tAsia/Tokyo\tJapan-commented\n")
	files["asia"] = []byte("Link\tAsia/Tokyo\tJapan\n")
	return files
}

func TestBuild(t *testing.T) {
	db, err := build(testFiles())
	if err != nil {
		t.Fatal(err)
	}
	if db.version != "2099z" {
		t.Errorf("version %q", db.version)
	}
	if strings.Join(db.zones, ",") != "UTC,America/Los_Angeles,Asia/Kolkata,Asia/Tokyo" {
		t.Errorf("zones %v", db.zones)
	}
	for alias, want := range map[string]string{
		"Asia/Calcutta":  "Asia/Kolkata",
		"US/Pacific":     "America/Los_Angeles",
		"US/Pacific-New": "America/Los_Angeles", // a chain is resolved
		"Japan":          "Asia/Tokyo",
		"GMT":            "UTC", // the override replaces the link to Etc/GMT
		"Etc/Greenwich":  "UTC",
		"Etc/GMT+0":      "UTC",
		"Etc/UTC":        "UTC",
	} {
		if got := db.aliases[alias]; got != want {
			t.Errorf("alias %s = %q, want %q", alias, got, want)
		}
	}
	for _, absent := range []string{"UTC", "EST-ish", "Japan-commented"} {
		if _, ok := db.aliases[absent]; ok {
			t.Errorf("alias %s is present", absent)
		}
	}
	src, err := db.source()
	if err != nil || !strings.Contains(string(src), `const TZDataVersion = "2099z"`) {
		t.Errorf("source = %s, %v", src, err)
	}
}

func TestBuildErrors(t *testing.T) {
	files := testFiles()
	delete(files, "zone.tab")
	if _, err := build(files); err == nil {
		t.Error("build accepted an archive without zone.tab")
	}
	files = testFiles()
	files["europe"] = []byte("Link\tEurope/Paris\n")
	if _, err := build(files); err == nil {
		t.Error("build accepted a malformed link line")
	}
}
