package main

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// materialIconsFont matches the file names that the frontend build gives the
// Material Icons fonts.
var materialIconsFont = regexp.MustCompile(`^material-icons(-outlined|-round|-sharp|-two-tone)?-[0-9A-Za-z_-]+\.woff2$`)

// fontExtensions are the extensions of font files.
var fontExtensions = []string{".woff", ".woff2", ".ttf", ".otf", ".eot", ".ttc", ".fnt", ".fon"}

// TestFrontendDistFonts checks that the Material Icons fonts are the only
// fonts of the embedded SPA build: no other font file, and no font inlined
// into the CSS or JavaScript as a data URL.
func TestFrontendDistFonts(t *testing.T) {
	icons := 0
	err := fs.WalkDir(frontendFS, "frontend/dist", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := strings.ToLower(path.Ext(p))
		if slices.Contains(fontExtensions, ext) {
			if materialIconsFont.MatchString(path.Base(p)) {
				icons++
			} else {
				t.Errorf("%s is a font other than Material Icons", p)
			}
			return nil
		}
		if ext != ".css" && ext != ".js" {
			return nil
		}
		b, err := fs.ReadFile(frontendFS, p)
		if err != nil {
			return err
		}
		lower := strings.ToLower(string(b))
		for _, s := range []string{"data:font/", "data:application/font", "data:application/x-font", "data:application/vnd.ms-fontobject"} {
			if strings.Contains(lower, s) {
				t.Errorf("%s inlines a font (%s)", p, s)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if icons == 0 {
		t.Fatal("frontend/dist has no Material Icons font; run the frontend build first")
	}
}

// TestFrontendDistRelativeURLs checks that the CSS and JavaScript of the
// embedded SPA build refer to each other with relative URLs only: the server
// puts the base path in front of the URLs of index.html, but not of these
// files, so an absolute URL would break a site under a base path.
func TestFrontendDistRelativeURLs(t *testing.T) {
	absolute := []string{"url(/", `"/assets/`, `"/fonts/`, `"/icons/`}
	checked := 0
	err := fs.WalkDir(frontendFS, "frontend/dist", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ext := path.Ext(p); ext != ".css" && ext != ".js" {
			return nil
		}
		b, err := fs.ReadFile(frontendFS, p)
		if err != nil {
			return err
		}
		checked++
		for _, s := range absolute {
			if strings.Contains(string(b), s) {
				t.Errorf("%s contains the absolute URL prefix %s", p, s)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("frontend/dist has no CSS or JavaScript file; run the frontend build first")
	}
}
