package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// writeFiles creates the files of contents in a temporary directory and
// returns their paths in the order of names.
func writeFiles(t *testing.T, names []string, contents map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(contents[name]), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func TestRun(t *testing.T) {
	contents := map[string]string{"b.zip": "hello\n", "a.zip": ""}
	paths := writeFiles(t, []string{"b.zip", "a.zip"}, contents)
	want := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  a.zip\n" +
		"5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03  b.zip\n"

	var out, errOut bytes.Buffer
	if code := run(paths, &out, &errOut); code != exitSuccess || out.String() != want || errOut.Len() != 0 {
		t.Errorf("run = %d %q %q", code, out.String(), errOut.String())
	}

	sums := filepath.Join(t.TempDir(), "SHA256SUMS")
	out.Reset()
	if code := run(append([]string{"-o", sums}, paths...), &out, &errOut); code != exitSuccess || out.String() != "wrote "+sums+" (2 files)\n" {
		t.Fatalf("run -o = %d %q %q", code, out.String(), errOut.String())
	}
	if b, err := os.ReadFile(sums); err != nil || string(b) != want {
		t.Errorf("SHA256SUMS = %q, %v", b, err)
	}

	// sha256sum reads the file, when it is installed.
	if _, err := exec.LookPath("sha256sum"); err == nil {
		cmd := exec.Command("sha256sum", "-c", sums)
		cmd.Dir = filepath.Dir(paths[0])
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("sha256sum -c: %v: %s", err, b)
		}
	}
}

func TestRunErrors(t *testing.T) {
	paths := writeFiles(t, []string{"a.zip"}, map[string]string{"a.zip": "x"})
	other := writeFiles(t, []string{"a.zip"}, map[string]string{"a.zip": "y"})
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{nil, exitArgument, "no file given"},
		{[]string{"-x"}, exitArgument, "flag provided but not defined"},
		{[]string{paths[0], other[0]}, exitArgument, "have the same name"},
		{[]string{filepath.Join(t.TempDir(), "missing.zip")}, exitFileIO, "missing.zip"},
		{[]string{"-o", filepath.Join(t.TempDir(), "no", "dir"), paths[0]}, exitFileIO, "Error: "},
	} {
		var out, errOut bytes.Buffer
		code := run(c.args, &out, &errOut)
		if code != c.code || !strings.Contains(errOut.String(), c.err) || out.Len() != 0 {
			t.Errorf("run(%q) = %d %q %q", c.args, code, out.String(), errOut.String())
		}
	}
}
