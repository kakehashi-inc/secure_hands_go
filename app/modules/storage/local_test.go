package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestNewObjectKey(t *testing.T) {
	a, err := NewObjectKey()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewObjectKey()
	if !ValidObjectKey(a) || !ValidObjectKey(b) || a == b {
		t.Fatalf("keys %q %q", a, b)
	}
	for _, bad := range []string{"", strings.Repeat("A", 32), strings.Repeat("0", 31), "../" + strings.Repeat("0", 29)} {
		if ValidObjectKey(bad) {
			t.Errorf("ValidObjectKey(%q) = true", bad)
		}
	}
	if got := ObjectPath("0123456789abcdef0123456789abcdef"); got != "01/23/0123456789abcdef0123456789abcdef" {
		t.Errorf("ObjectPath = %q", got)
	}
}

func TestLocalUploadLifecycle(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx := context.Background()
	const id = "abcdefghijklmnopqrstuvwxyz"
	if err := l.CreateUpload(id); err != nil {
		t.Fatal(err)
	}
	// Chunks arrive out of order.
	if _, err := l.WriteUpload(id, 5, strings.NewReader("world")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.WriteUpload(id, 0, strings.NewReader("hello")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, "tmp", "uploads", id))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("upload file mode %v, %v", fi, err)
		}
	}
	names, err := l.ListUploads()
	if err != nil || !slices.Equal(names, []string{id}) {
		t.Fatalf("ListUploads = %v, %v", names, err)
	}
	key, _ := NewObjectKey()
	if err := l.CommitUpload(id, key); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.Exists(key); !ok || err != nil {
		t.Fatalf("Exists = %v, %v", ok, err)
	}
	obj, err := l.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(obj)
	_ = obj.Close()
	if string(b) != "helloworld" || obj.Size() != 10 {
		t.Fatalf("object %q size %d", b, obj.Size())
	}
	if _, err := os.Stat(filepath.Join(dir, "blobs", key[0:2], key[2:4], key)); err != nil {
		t.Fatal(err)
	}
	if names, _ := l.ListUploads(); len(names) != 0 {
		t.Fatalf("upload file left: %v", names)
	}
	if err := l.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := l.Delete(ctx, key); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := l.Open(ctx, key); !errors.Is(err, ErrNotExist) {
		t.Fatalf("open after delete: %v", err)
	}
	if free, err := l.Free(); err != nil || free <= 0 {
		t.Fatalf("Free = %d, %v", free, err)
	}
}

func TestLocalRejectsEscapingNames(t *testing.T) {
	l, err := OpenLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, id := range []string{"", "..", "../x", `a\b`} {
		if err := l.CreateUpload(id); !errors.Is(err, ErrNotExist) {
			t.Errorf("CreateUpload(%q) = %v", id, err)
		}
	}
	if _, err := l.Open(context.Background(), "../../secret.key"); !errors.Is(err, ErrNotExist) {
		t.Errorf("Open escaping key = %v", err)
	}
	if _, err := l.WriteUpload("missing", 0, strings.NewReader("x")); !errors.Is(err, ErrNotExist) {
		t.Errorf("WriteUpload missing = %v", err)
	}
}

func TestLocalRemoveImportsAndUploads(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.MkdirAll(filepath.Join(dir, "tmp", "import-1", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := l.RemoveImports(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tmp", "import-1")); !os.IsNotExist(err) {
		t.Fatalf("import directory left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tmp", "uploads")); err != nil {
		t.Fatalf("uploads directory removed: %v", err)
	}
	_ = l.CreateUpload("u1")
	if err := l.RemoveUpload("u1"); err != nil {
		t.Fatal(err)
	}
	if err := l.RemoveUpload("u1"); err != nil {
		t.Fatal(err)
	}
}
