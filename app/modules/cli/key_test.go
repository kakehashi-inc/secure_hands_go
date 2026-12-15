package cli

import (
	"context"
	"encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
)

// readLocalFile returns the content of the file id read through the local
// backend.
func readLocalFile(t *testing.T, id int64) string {
	t.Helper()
	ctx := context.Background()
	b, err := OpenLocalBackend(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	content, err := b.OpenFileContent(ctx, id, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer content.Body.Close()
	raw, err := io.ReadAll(content.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestKeyRotate(t *testing.T) {
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("a long enough password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := setupLocal(t, "--admin-email", "admin@example.org", "--admin-password-file", pw)
	key := strings.TrimSpace(mustLocal(t, modules.OutputQuiet, "apikey", "create", "ci", "--scope", "me:read",
		"--user", "admin@example.org"))
	var keys struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(mustLocal(t, modules.OutputJSON, "apikey", "list", "--user", "admin@example.org")), &keys); err != nil ||
		len(keys.Items) != 1 {
		t.Fatalf("apikey list = %+v, %v", keys, err)
	}
	keyID := strconv.FormatInt(keys.Items[0].ID, 10)
	encrypted := uploadShared(t, "e.txt", "encrypted on the server\n", "--server-encryption")
	plain := uploadShared(t, "p.txt", "stored as it is\n", "--no-server-encryption")

	var out services.KeyRotation
	if err := json.Unmarshal([]byte(mustLocal(t, modules.OutputJSON, "key", "rotate")), &out); err != nil {
		t.Fatal(err)
	}
	if out.Resumed || out.Current != 2 || !slices.Equal(out.Removed, []uint32{1}) || out.Rewrapped.Blobs != 1 ||
		out.Rewrapped.APIKeys != 1 {
		t.Errorf("key rotate = %+v", out)
	}
	if filepath.Dir(out.Backup) != filepath.Join(dir, modules.BackupsDirName) ||
		!regexp.MustCompile(`^pre-rotate-\d{8}T\d{6}Z-v\d+\.db$`).MatchString(filepath.Base(out.Backup)) {
		t.Errorf("key rotate backup = %q", out.Backup)
	}
	k, err := encryption.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if gens := k.Generations(); !slices.Equal(gens, []uint32{2}) {
		t.Errorf("secret.key generations = %v", gens)
	}

	// The keys and the files stay usable.
	if got := strings.TrimSpace(mustLocal(t, modules.OutputQuiet, "apikey", "show", keyID)); got != key {
		t.Errorf("apikey show after key rotate = %q, want %q", got, key)
	}
	if got := readLocalFile(t, encrypted); got != "encrypted on the server\n" {
		t.Errorf("encrypted file after key rotate = %q", got)
	}
	if got := readLocalFile(t, plain); got != "stored as it is\n" {
		t.Errorf("plain file after key rotate = %q", got)
	}
	if got := mustLocal(t, modules.OutputQuiet, "maintenance", "verify", "--content"); got != "" {
		t.Errorf("maintenance verify after key rotate printed %q", got)
	}

	text := mustLocal(t, modules.OutputText, "key", "rotate")
	for _, want := range []string{"Key generation 3 is now current.", "Removed key generations: 2.",
		"Back up the new secret.key now", "pre-rotate-"} {
		if !strings.Contains(text, want) {
			t.Errorf("key rotate printed no %q:\n%s", want, text)
		}
	}
	if got := mustLocal(t, modules.OutputQuiet, "key", "rotate"); got != "4\n" {
		t.Errorf("key rotate -q = %q", got)
	}
	if got := readLocalFile(t, encrypted); got != "encrypted on the server\n" {
		t.Errorf("encrypted file after three rotations = %q", got)
	}
}

// TestKeyRotateResumed continues a rotation whose secret.key already holds
// the new generation: the run makes no backup and names none.
func TestKeyRotateResumed(t *testing.T) {
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("a long enough password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := setupLocal(t, "--admin-email", "admin@example.org", "--admin-password-file", pw)
	k, err := encryption.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	next, err := k.WithNewGeneration(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Save(dir); err != nil {
		t.Fatal(err)
	}
	text := mustLocal(t, modules.OutputText, "key", "rotate")
	for _, want := range []string{"Continued the unfinished rotation to key generation 2.", "Removed key generations: 1.",
		keyRotateKeyAdvice, keyRotateResumedAdvice} {
		if !strings.Contains(text, want) {
			t.Errorf("key rotate printed no %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "pre-rotate-") {
		t.Errorf("key rotate named a backup:\n%s", text)
	}
	if backups, err := filepath.Glob(filepath.Join(dir, modules.BackupsDirName, "pre-rotate-*")); err != nil || len(backups) != 0 {
		t.Errorf("pre-rotate backups %v, %v", backups, err)
	}
}
