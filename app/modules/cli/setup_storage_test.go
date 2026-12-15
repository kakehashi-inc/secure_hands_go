package cli

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/storage"
)

// fakeS3Server starts an S3 service in memory with the bucket "bkt" and
// returns its URL.
func fakeS3Server(t *testing.T) string {
	t.Helper()
	backend := s3mem.New()
	if err := backend.CreateBucket("bkt"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	return srv.URL
}

// s3Args returns the arguments of the S3 storage at endpoint with prefix,
// whose secret is in a file of dir.
func s3Args(t *testing.T, endpoint, prefix string) []string {
	t.Helper()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("top-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{"--storage", "s3", "--s3-endpoint", endpoint, "--s3-allow-http", "--s3-region", "us-east-1",
		"--s3-bucket", "bkt", "--s3-prefix", prefix, "--s3-access-key-id", "AKID", "--s3-secret-file", secret}
}

// uploadTarget returns the upload target of the database in dir.
func uploadTarget(t *testing.T, dir string) models.StorageBackend {
	t.Helper()
	_, db := openSnapshot(t, dir)
	row, err := models.GetUploadTargetStorageBackend(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestSetupS3(t *testing.T) {
	endpoint := fakeS3Server(t)
	base := []string{"--public-url", "https://files.example.org", "--exposure", "direct", "--no-admin"}

	// A bucket that does not exist fails the check, and nothing is created.
	dir, _ := setupTest(t)
	env, out, _ := newEnv(modules.OutputText)
	args := append(append([]string{}, base...), s3Args(t, endpoint, "sh")...)
	missing := append([]string{}, args...)
	missing[slices.Index(missing, "--s3-bucket")+1] = "nobucket"
	err := runSetup(t, env, missing...)
	if modules.ExitCodeOf(err) != modules.ExitExec || !strings.Contains(err.Error(), "failed at put_object: NoSuchBucket") ||
		!strings.Contains(out.String(), "put_object: failed: NoSuchBucket") {
		t.Fatalf("setup with a missing bucket = %v; %q", err, out)
	}
	mustNotExist(t, dir)

	// The S3 storage becomes the upload target of the new installation.
	env, out, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env, args...); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Checking the S3 storage...", "  head_deleted: ok",
		"Storage: s3 (" + endpoint + ", bucket bkt, prefix sh/)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	row := uploadTarget(t, dir)
	loc, _ := storage.ParseLocation(row.Location)
	if row.Kind != models.StorageKindS3 || row.Name != "s3-2" || row.SecretEnc == nil || loc.Prefix != "sh/" ||
		!loc.AllowHTTP {
		t.Errorf("upload target %+v", row)
	}

	// A re-run back to the local storage, then to the S3 row with a new
	// delivery, keeping its secret; both are audited.
	env, out, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env, "--storage", "local"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "  storage: s3 ("+endpoint+", bucket bkt, prefix sh/) -> local (") {
		t.Errorf("re-run printed %q", out)
	}
	if got := uploadTarget(t, dir); got.ID != models.LocalStorageBackendID {
		t.Errorf("upload target after --storage local: %+v", got)
	}
	env, out, _ = newEnv(modules.OutputJSON)
	again := []string{"--storage", "s3", "--s3-endpoint", endpoint, "--s3-allow-http", "--s3-region", "us-east-1",
		"--s3-bucket", "bkt", "--s3-prefix", "sh/", "--s3-delivery", "redirect"}
	if err := runSetup(t, env, again...); err != nil {
		t.Fatal(err)
	}
	var got setupOutput
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Result != "updated" || got.Storage != models.StorageKindS3 || len(got.Changes) != 1 ||
		got.Changes[0].Key != storageChangeKey || !strings.HasSuffix(*got.Changes[0].After, "with new options.delivery") {
		t.Errorf("--json = %+v", got)
	}
	back := uploadTarget(t, dir)
	opts, _ := storage.ParseOptions(back.Options)
	if back.ID != row.ID || opts.Delivery != storage.DeliveryRedirect || back.SecretEnc == nil {
		t.Errorf("upload target after the re-run %+v", back)
	}
	_, db := openSnapshot(t, dir)
	var audits int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action = 'storage.set' AND actor_type = 'cli_local'`).
		Scan(&audits); err != nil || audits != 2 {
		t.Errorf("storage.set rows %d, %v", audits, err)
	}

	// The same storage again changes nothing; a nested prefix is refused.
	env, out, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env, again...); err != nil || !strings.Contains(out.String(), "No changes; nothing was saved.") {
		t.Errorf("same storage = %v; %q", err, out)
	}
	env, _, _ = newEnv(modules.OutputText)
	nested := append(s3Args(t, endpoint, "sh/inner"), "--skip-check")
	if err := runSetup(t, env, nested...); modules.ExitCodeOf(err) != modules.ExitArgument ||
		!strings.Contains(err.Error(), "invalid --s3-prefix: the prefix nests") {
		t.Errorf("nested prefix = %v", err)
	}
}

func TestSetupS3SkipCheck(t *testing.T) {
	dir, logs := setupTest(t)
	env, out, _ := newEnv(modules.OutputText)
	args := append([]string{"--public-url", "https://files.example.org", "--exposure", "direct", "--no-admin", "--skip-check"},
		s3Args(t, "http://127.0.0.1:1", "")...)
	if err := runSetup(t, env, args...); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), " WARN "+skipCheckWarning) || strings.Contains(out.String(), "Checking") {
		t.Errorf("logs %q, stdout %q", logs, out)
	}
	if row := uploadTarget(t, dir); row.Kind != models.StorageKindS3 {
		t.Errorf("upload target %+v", row)
	}
}

func TestSetupS3Dialog(t *testing.T) {
	dir, _ := setupTest(t)
	answers := strings.Join([]string{
		"https://files.example.org", // public URL
		"direct",                    // exposure
		"", "", "", "", "", "",      // listen address, port, TLS, site name, language, time zone
		"s3",                  // storage
		"http://127.0.0.1:1",  // rejected: http
		"https://127.0.0.1:1", // endpoint
		"",                    // rejected: the region is required
		"us-east-1",           // region
		"Bucket",              // rejected
		"bkt",                 // bucket
		"sh",                  // prefix
		"",                    // path style: yes
		"AKID",                // access key ID
		"",                    // delivery: proxy
		"",                    // checksum: when_required
		"", "",                // encryption policies
		"n", // no administrator
	}, "\n") + "\n"
	env, out, errb := terminalEnv(answers)
	env.ReadSecret = func(prompt string) (string, error) {
		out.WriteString(prompt)
		return "top-secret", nil
	}
	err := runSetup(t, env)
	if modules.ExitCodeOf(err) != modules.ExitExec || !strings.Contains(err.Error(), "the connection check of the S3 storage failed") {
		t.Fatalf("setup = %v; stdout %q; stderr %q", err, out, errb)
	}
	for _, want := range []string{"Storage of new uploads (local, s3) [local]: ", "S3 endpoint URL (empty for AWS): ",
		"S3 region: ", "Prefix of the object keys: ", "Use path-style URLs? [Y/n]: ", "Secret access key: ",
		"Delivery of downloads (proxy, redirect) [proxy]: ", "Checksums (when_required, when_supported) [when_required]: "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errb.String(), httpAnswerHint) || strings.Count(errb.String(), "Error: ") != 3 {
		t.Errorf("stderr %q", errb)
	}
	mustNotExist(t, dir)
}
