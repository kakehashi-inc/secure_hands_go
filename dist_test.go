package main

import (
	"io/fs"
	"path"
	"strings"
	"testing"
)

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
