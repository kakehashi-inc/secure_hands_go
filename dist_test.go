package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// appIconSHA256 holds the SHA-256 of each application icon of the project
// template, by its path below frontend/public.
var appIconSHA256 = map[string]string{
	"favicon.ico":                "3833ad0a20fc248712612d2d3828c22d2e289a723664b72284452a63adb7b744",
	"icons/app-icon-org.png":     "b402b1370e9b6e76f9c7c559ea94998bf68461c906d63df33e24b8567744d850",
	"icons/apple-touch-icon.png": "505ebd7c3fd9c0de64c55cfa3205b58190574a7bee4104f3bcea426e3857b1b7",
	"icons/icon-128x128.png":     "edead637361ae0d103b2791b4ca80a1ba4295bce8134451e699115d60cd3fa1e",
	"icons/icon-144x144.png":     "5bf4377ea854e786b40bf47d0672d6313ee2e2a2435b269e2edadf1a0a0598bf",
	"icons/icon-152x152.png":     "d484011c47045651732ec74fb53f522c04634958ceb373c983d0bab437bde03f",
	"icons/icon-192x192.png":     "671fced0076028dd8f4ba67106e234b946a4219d62101b8e74a47631d01c6d7e",
	"icons/icon-384x384.png":     "41b6626cb48c326a311784669ac9f6136c28cc002c4a7af2712d10a46a89c24c",
	"icons/icon-512x512.png":     "60420a1c064e4949352fb070070304dbf98ef35a67f1bff811a1826ab0e406a9",
	"icons/icon-72x72.png":       "b119d4cb94e005ce8a44bc85028eebfea2eb085ae8c2e1b599381b93263c9350",
	"icons/icon-96x96.png":       "63de71feeeacd60e2e09a82d0ab9e44fdbf58f7f45c3d8c4eb1738f76a345e1b",
}

// TestAppIconsMatchTemplate checks that frontend/public/favicon.ico and
// frontend/public/icons/ hold exactly the icons of the project template,
// byte for byte, and that the embedded SPA build carries the same bytes.
func TestAppIconsMatchTemplate(t *testing.T) {
	entries, err := os.ReadDir("frontend/public/icons")
	if err != nil {
		t.Fatal(err)
	}
	found := []string{"favicon.ico"}
	for _, e := range entries {
		found = append(found, "icons/"+e.Name())
	}
	want := make([]string, 0, len(appIconSHA256))
	for name := range appIconSHA256 {
		want = append(want, name)
	}
	slices.Sort(found)
	slices.Sort(want)
	if !slices.Equal(found, want) {
		t.Errorf("frontend/public icons = %v, want %v", found, want)
	}
	for name, sum := range appIconSHA256 {
		src, err := os.ReadFile(path.Join("frontend/public", name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := sha256Hex(src); got != sum {
			t.Errorf("frontend/public/%s has SHA-256 %s, want the template's %s", name, got, sum)
		}
		built, err := fs.ReadFile(frontendFS, path.Join("frontend/dist", name))
		if err != nil {
			t.Errorf("frontend/dist/%s: %v; run the frontend build first", name, err)
			continue
		}
		if got := sha256Hex(built); got != sum {
			t.Errorf("frontend/dist/%s has SHA-256 %s, want the template's %s", name, got, sum)
		}
	}
}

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

// sha256Hex returns the SHA-256 of b in lowercase hexadecimal.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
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
