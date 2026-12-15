package workers

import (
	"context"
	"encoding/json/v2"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// cliS3 starts an S3 service in memory with the bucket "bkt" and returns
// the storage arguments of the bucket under prefix, with a secret file.
func cliS3(t *testing.T, prefix string) []string {
	t.Helper()
	backend := s3mem.New()
	if err := backend.CreateBucket("bkt"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	return []string{"--storage", "s3", "--s3-endpoint", srv.URL, "--s3-allow-http", "--s3-region", "us-east-1",
		"--s3-bucket", "bkt", "--s3-prefix", prefix, "--s3-access-key-id", "AKID",
		"--s3-secret-file", writeSecret(t, "top-secret")}
}

// cliStorageScenario runs the storage commands that both modes have on an
// S3 service in memory and returns the ID of the S3 storage it made and its
// arguments; the local storage is the upload target again at the end.
// reauth are the re-authentication arguments of the mode.
func cliStorageScenario(t *testing.T, r *cliRunner, reauth ...string) (string, []string) {
	with := func(args ...string) []string { return append(args, reauth...) }
	cmd := func(name string, args ...string) []string { return with(append([]string{"storage", name}, args...)...) }
	mode := "local"
	if r.remote {
		mode = "remote"
	}
	s3 := cliS3(t, mode)

	if got := r.must(modules.OutputQuiet, "storage", "status"); got != "1\n" {
		t.Errorf("%s: storage status -q = %q", mode, got)
	}
	if out := r.must(modules.OutputText, "storage", "status"); !strings.Contains(out, "data directory") ||
		!strings.Contains(out, "target") {
		t.Errorf("%s: storage status printed %q", mode, out)
	}

	// The connection check saves nothing; a failed one is ExitExec.
	if out := r.must(modules.OutputText, cmd("test", "--storage", "local")...); !strings.Contains(out, "needs no connection check") {
		t.Errorf("%s: storage test --storage local printed %q", mode, out)
	}
	if got := r.must(modules.OutputQuiet, cmd("test", s3...)...); got != "ok\n" {
		t.Errorf("%s: storage test -q = %q", mode, got)
	}
	missing := slices.Clone(s3)
	missing[slices.Index(missing, "bkt")] = "nobucket"
	for _, name := range []string{"test", "set"} {
		_, err := r.run(modules.OutputText, cmd(name, missing...)...)
		if modules.ExitCodeOf(err) != modules.ExitExec || !strings.Contains(err.Error(), "failed at put_object") {
			t.Errorf("%s: storage %s of a missing bucket = %v", mode, name, err)
		}
	}
	for _, args := range [][]string{
		cmd("test"),
		cmd("set", "--storage", "local", "--name", "x"),
		cmd("test", append(slices.Clone(s3), "--s3-bucket", "Bad_Bucket")...),
	} {
		if code := r.exitCode(args...); code != modules.ExitArgument {
			t.Errorf("%s: %q = exit %d", mode, args, code)
		}
	}
	if got := r.must(modules.OutputQuiet, "storage", "status"); got != "1\n" {
		t.Errorf("%s: storage status after the checks = %q", mode, got)
	}

	// The S3 storage becomes the upload target, then changes its options.
	var row services.StorageBackend
	r.mustJSON(&row, cmd("set", append([]string{"--name", mode + " bucket"}, s3...)...)...)
	if row.Kind != models.StorageKindS3 || row.Name != mode+" bucket" || !row.IsUploadTarget || !row.SecretSet {
		t.Errorf("%s: storage set = %+v", mode, row)
	}
	id := strconv.FormatInt(row.ID, 10)
	r.mustJSON(&row, cmd("update", id, "--s3-delivery", "redirect", "--s3-checksum", "when_supported")...)
	if opts, _ := row.Options.(map[string]any); opts["delivery"] != "redirect" || opts["checksum"] != "when_supported" {
		t.Errorf("%s: storage update = %+v", mode, row)
	}
	r.mustJSON(&row, cmd("update", id, "--s3-standard-credentials")...)
	if opts, _ := row.Options.(map[string]any); row.SecretSet || opts["access_key_id"] != "" {
		t.Errorf("%s: storage update --s3-standard-credentials = %+v", mode, row)
	}
	secret := s3[len(s3)-1]
	if got := r.quietID(cmd("update", id, "--s3-access-key-id", "AKID", "--s3-secret-file", secret)...); got != id {
		t.Errorf("%s: storage update -q = %s, want %s", mode, got, id)
	}
	for _, args := range [][]string{
		cmd("update", id),
		cmd("update", "99", "--s3-delivery", "proxy"),
		cmd("update", "x", "--s3-delivery", "proxy"),
		cmd("update", id, "--s3-delivery", "teleport"),
		cmd("update", id, "--s3-standard-credentials", "--s3-secret-file", secret),
		cmd("update", "1", "--s3-delivery", "proxy"),
	} {
		if code := r.exitCode(args...); code != modules.ExitArgument {
			t.Errorf("%s: %q = exit %d", mode, args, code)
		}
	}
	if r.remote {
		if code := r.exitCode(cmd("update", id, "--s3-ca-file", "ca.pem")...); code != modules.ExitArgument {
			t.Errorf("remote: a relative --s3-ca-file = exit %d", code)
		}
	}

	// The local storage is the upload target again.
	if got := r.quietID(cmd("set", "--storage", "local")...); got != "1" {
		t.Errorf("%s: storage set --storage local = %s", mode, got)
	}
	out := r.must(modules.OutputText, "storage", "status")
	if !strings.Contains(out, mode+" bucket") || !strings.Contains(out, "bucket bkt, prefix "+mode+"/") {
		t.Errorf("%s: storage status printed %q", mode, out)
	}
	if got := r.must(modules.OutputQuiet, "storage", "status"); got != "1\n"+id+"\n" {
		t.Errorf("%s: storage status -q = %q", mode, got)
	}
	return id, s3
}

// cliLocalStorageScenario runs the storage commands of the local mode
// only: storage delete and storage encrypt-existing. id and s3 are the S3
// storage of cliStorageScenario; owner is the email of the owner of the
// files it uploads.
func cliLocalStorageScenario(t *testing.T, r *cliRunner, id string, s3 []string, owner string) {
	dir := t.TempDir()
	plain := writeScenarioFile(t, dir, "plain.txt", []byte("stored without server-side encryption\n"))
	upload := func(args ...string) cliFile {
		t.Helper()
		var up []cliFile
		r.mustJSON(&up, append([]string{"file", "upload", plain, "--owner", owner, "--expires-in", "1d", "--unlimited"}, args...)...)
		return up[0]
	}

	for _, args := range [][]string{
		{"storage", "delete", id},
		{"storage", "delete", "1", "-y"},
		{"storage", "delete", "99", "-y"},
		{"storage", "delete", "x", "-y"},
	} {
		if code := r.exitCode(args...); code != modules.ExitArgument {
			t.Errorf("%q = exit %d", args, code)
		}
	}

	// A storage that receives the uploads, or holds files, stays.
	r.quietID(append([]string{"storage", "set"}, s3...)...)
	if _, err := r.run(modules.OutputText, "storage", "delete", id, "-y"); modules.ExitCodeOf(err) != modules.ExitArgument ||
		!strings.Contains(err.Error(), "make another storage the upload target first") {
		t.Errorf("storage delete of the upload target = %v", err)
	}
	upload("--no-server-encryption")
	encrypted := upload("--server-encryption")
	r.quietID("storage", "set", "--storage", "local")
	if _, err := r.run(modules.OutputText, "storage", "delete", id, "-y"); modules.ExitCodeOf(err) != modules.ExitArgument ||
		!strings.Contains(err.Error(), "still in use") {
		t.Errorf("storage delete of a storage with files = %v", err)
	}
	local := upload("--no-server-encryption")

	// encrypt-existing encrypts the files of every storage.
	n, err := strconv.Atoi(strings.TrimSpace(r.must(modules.OutputQuiet, "storage", "encrypt-existing", "--dry-run")))
	if err != nil || n < 2 {
		t.Fatalf("storage encrypt-existing --dry-run -q = %d, %v", n, err)
	}
	var result services.EncryptExistingResult
	r.mustJSON(&result, "storage", "encrypt-existing")
	if result.Blobs != int64(n) || result.Failed != 0 || result.Bytes == 0 {
		t.Errorf("storage encrypt-existing = %+v, want %d files", result, n)
	}
	if got := r.must(modules.OutputQuiet, "storage", "encrypt-existing", "--dry-run"); got != "0\n" {
		t.Errorf("storage encrypt-existing --dry-run after the run = %q", got)
	}
	if out := r.must(modules.OutputText, "storage", "encrypt-existing"); !strings.Contains(out, "Encrypted 0 files") {
		t.Errorf("storage encrypt-existing with nothing to do printed %q", out)
	}
	for _, f := range []cliFile{encrypted, local} {
		var shown struct {
			ServerEncryption bool `json:"server_encryption"`
		}
		r.mustJSON(&shown, "file", "show", strconv.FormatInt(f.ID, 10))
		if !shown.ServerEncryption {
			t.Errorf("file %d has no server-side encryption", f.ID)
		}
	}
	out := filepath.Join(dir, "out.txt")
	r.must(modules.OutputText, "file", "download", strconv.FormatInt(local.ID, 10), "-o", out)

	// A storage that holds nothing is deleted.
	spare := slices.Clone(s3)
	spare[slices.Index(spare, "--s3-prefix")+1] = "spare"
	spareID := r.quietID(append([]string{"storage", "set", "--name", "spare"}, spare...)...)
	r.quietID("storage", "set", "--storage", "local")
	if got := r.quietID("storage", "delete", spareID, "-y"); got != spareID {
		t.Errorf("storage delete -q = %s, want %s", got, spareID)
	}
	if got := r.must(modules.OutputQuiet, "storage", "status"); got != "1\n"+id+"\n" {
		t.Errorf("storage status after the deletion = %q", got)
	}
}

// TestCLIServerEncryption checks --server-encryption and
// --no-server-encryption of file upload in both modes, and the message of
// a choice against the policy of the site.
func TestCLIServerEncryption(t *testing.T) {
	f := newAPIFixture(t)
	ctx := context.Background()
	key := f.addKey(t, f.admin, models.AllScopes...)
	path := writeScenarioFile(t, t.TempDir(), "s.txt", []byte("server-side encryption\n"))
	runners := func() []*cliRunner {
		return []*cliRunner{localRunner(t, f), remoteRunner(t, newRecordingTransport(f), key)}
	}
	upload := func(r *cliRunner, args ...string) (bool, error) {
		args = append([]string{"file", "upload", path, "--expires-in", "1d", "--downloads", "5"}, args...)
		if !r.remote {
			args = append(args, "--owner", f.admin.Email)
		}
		out, err := r.run(modules.OutputJSON, args...)
		if err != nil {
			return false, err
		}
		var up []struct {
			ServerEncryption bool `json:"server_encryption"`
		}
		if err := json.Unmarshal([]byte(out), &up); err != nil || len(up) != 1 {
			t.Fatalf("%q printed %q: %v", args, out, err)
		}
		return up[0].ServerEncryption, nil
	}
	for _, r := range runners() {
		for flag, want := range map[string]bool{"--server-encryption": true, "--no-server-encryption": false} {
			if got, err := upload(r, flag); err != nil || got != want {
				t.Errorf("remote %v: file upload %s = %v, %v", r.remote, flag, got, err)
			}
		}
		if got, err := upload(r); err != nil || !got {
			t.Errorf("remote %v: file upload under optional_on = %v, %v", r.remote, got, err)
		}
	}

	if err := models.SetSetting(ctx, f.c.db, settings.EncryptionServerPolicy, settings.PolicyRequired); err != nil {
		t.Fatal(err)
	}
	if err := f.c.settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	for _, r := range runners() {
		_, err := upload(r, "--no-server-encryption")
		if modules.ExitCodeOf(err) != modules.ExitArgument || !strings.Contains(err.Error(), "policy: server_encryption_required") {
			t.Errorf("remote %v: file upload --no-server-encryption under required = %v", r.remote, err)
		}
		if got, err := upload(r); err != nil || !got {
			t.Errorf("remote %v: file upload under required = %v, %v", r.remote, got, err)
		}
	}
}
