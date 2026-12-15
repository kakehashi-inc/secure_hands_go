//go:build unix

package security

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMkdirAndCheckPrivateDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "data")
	if err := MkdirPrivate(dir); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("created directory: %v %v", fi, err)
	}
	if err := CheckPrivateDir(dir); err != nil {
		t.Errorf("CheckPrivateDir on 0700: %v", err)
	}
	// An existing directory is left as it is.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MkdirPrivate(dir); err != nil {
		t.Fatal(err)
	}
	err = CheckPrivateDir(dir)
	var insecure *InsecurePermissionsError
	want := "insecure permissions on " + dir + ` (mode 0755): run "chmod 700 ` + dir + `"`
	if !errors.As(err, &insecure) || err.Error() != want {
		t.Errorf("CheckPrivateDir on 0755 = %v, want %q", err, want)
	}
	if err := CheckPrivateDir(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("CheckPrivateDir on a missing path = %v", err)
	}
}

func TestCheckPrivateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.key")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateFile(path); err != nil {
		t.Errorf("CheckPrivateFile on 0600: %v", err)
	}

	var insecure *InsecurePermissionsError
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	want := "insecure permissions on " + path + ` (mode 0640): run "chmod 600 ` + path + `"`
	if err := CheckPrivateFile(path); !errors.As(err, &insecure) || err.Error() != want {
		t.Errorf("CheckPrivateFile on 0640 = %v, want %q", err, want)
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateFile(link); !errors.As(err, &insecure) || insecure.Detail != "symbolic link" {
		t.Errorf("CheckPrivateFile on a symbolic link = %v", err)
	}
	if err := CheckPrivateFile(dir); !errors.As(err, &insecure) || insecure.Detail != "not a regular file" {
		t.Errorf("CheckPrivateFile on a directory = %v", err)
	}
}

func TestGrantsOthersAccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.pem")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode os.FileMode
		want bool
	}{{0o600, false}, {0o400, false}, {0o640, true}, {0o604, true}, {0o644, true}} {
		if err := os.Chmod(path, tc.mode); err != nil {
			t.Fatal(err)
		}
		// A symbolic link is followed to the file.
		for _, p := range []string{path, link} {
			if open, err := GrantsOthersAccess(p); err != nil || open != tc.want {
				t.Errorf("GrantsOthersAccess(%s) with mode %04o = %v, %v, want %v", p, tc.mode, open, err, tc.want)
			}
		}
	}
	if _, err := GrantsOthersAccess(filepath.Join(dir, "missing")); err == nil {
		t.Error("GrantsOthersAccess on a missing file has no error")
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/srv/data":    "/srv/data",
		"/srv/my data": "'/srv/my data'",
		"/srv/it's":    `'/srv/it'\''s'`,
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
