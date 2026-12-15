package services

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/storage"
)

// s3Request sends an unsigned request to the fake S3 service s and fails
// the test unless it answers with want.
func (s *fakeS3) s3Request(t *testing.T, method, path, body string, want int) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, s.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("%s %s = %d, want %d", method, path, resp.StatusCode, want)
	}
}

// verifyCheck returns the check name of report.
func verifyCheck(t *testing.T, report VerifyReport, name string) VerifyCheck {
	t.Helper()
	i := slices.IndexFunc(report.Checks, func(c VerifyCheck) bool { return c.Check == name })
	if i < 0 {
		t.Fatalf("no check %s in %+v", name, report)
	}
	return report.Checks[i]
}

func TestMaintenanceVerifyS3Leftovers(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "pfx/")
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	stored := f.upload(t, actor, "a.txt", "stored", UploadOptions{})
	if _, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("b.txt"), Size: Value[int64](3),
		FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}}); err != nil {
		t.Fatal(err)
	}

	// An object and a multipart upload that nothing refers to, and objects
	// outside the form of the keys or the prefix.
	orphan, err := storage.NewObjectKey()
	if err != nil {
		t.Fatal(err)
	}
	s3.s3Request(t, http.MethodPut, "/bkt/pfx/"+storage.ObjectPath(orphan), "left over", http.StatusOK)
	s3.s3Request(t, http.MethodPut, "/bkt/pfx/notes.txt", "not an object", http.StatusOK)
	s3.s3Request(t, http.MethodPut, "/bkt/other/"+storage.ObjectPath(orphan), "another prefix", http.StatusOK)
	s3.s3Request(t, http.MethodPost, "/bkt/pfx/"+storage.ObjectPath(orphan)+"?uploads", "", http.StatusOK)
	if n := multipartCount(t, f, row.ID); n != 2 {
		t.Fatalf("multipart uploads before the check: %d", n)
	}

	m := NewMaintenance(f.files, f.files.keyring)
	report, err := m.Verify(ctx, VerifyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{CheckOrphanObjects, CheckMultipartUploads} {
		if c := verifyCheck(t, report, name); c.Status != VerifyOK {
			t.Errorf("%s of recent objects = %+v", name, c)
		}
	}

	m.now = func() time.Time { return time.Now().Add(VerifyMinAge + time.Hour) }
	report, err = m.Verify(ctx, VerifyOptions{Content: true})
	if err != nil {
		t.Fatal(err)
	}
	if c := verifyCheck(t, report, CheckOrphanObjects); c.Status != VerifyWarn || c.Count != 1 ||
		c.Details[0] != "storage "+strconv.FormatInt(row.ID, 10)+": pfx/"+storage.ObjectPath(orphan)+" (9 bytes)" {
		t.Errorf("orphan_objects = %+v", c)
	}
	if c := verifyCheck(t, report, CheckMultipartUploads); c.Status != VerifyWarn || c.Count != 1 {
		t.Errorf("multipart_uploads = %+v", c)
	}
	if c := verifyCheck(t, report, CheckObjects); c.Status != VerifyOK {
		t.Errorf("objects = %+v", c)
	}

	report, err = m.Verify(ctx, VerifyOptions{Fix: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{CheckOrphanObjects, CheckMultipartUploads} {
		if c := verifyCheck(t, report, name); c.Status != VerifyOK || c.Fixed != 1 {
			t.Errorf("%s with Fix = %+v", name, c)
		}
	}
	keys := s3.keys(t)
	if slices.Contains(keys, "pfx/"+storage.ObjectPath(orphan)) || !slices.Contains(keys, "pfx/notes.txt") ||
		!slices.Contains(keys, "other/"+storage.ObjectPath(orphan)) {
		t.Errorf("objects after the fix: %q", keys)
	}
	blob := mustBlobOf(t, f, stored.ID)
	if !slices.Contains(keys, "pfx/"+storage.ObjectPath(blob.ObjectKey)) {
		t.Errorf("the fix removed the object of a file: %q", keys)
	}
	if n := multipartCount(t, f, row.ID); n != 1 {
		t.Errorf("multipart uploads after the fix: %d (the open session keeps its own)", n)
	}
}

// TestMaintenanceVerifySamePlace reaches one bucket and prefix through two
// rows whose endpoints are written in two ways: the objects and the
// multipart upload of one row are in use for the other as well.
func TestMaintenanceVerifySamePlace(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	s3 := newFakeS3(t)
	first := useS3(t, f, s3, "pfx/")
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	stored := f.upload(t, actor, "a.txt", "stored", UploadOptions{})
	if _, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("b.txt"), Size: Value[int64](3),
		FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}}); err != nil {
		t.Fatal(err)
	}

	other := s3.target("pfx/")
	other.Location.Value.Endpoint = Value(strings.Replace(s3.srv.URL, "127.0.0.1", "localhost", 1))
	change, err := PlanStorage(ctx, f.db, f.files.keyring, other)
	if err != nil || change.Row != nil || !slices.Equal(change.Overlapping, []int64{first.ID}) {
		t.Fatalf("PlanStorage of the other notation = %+v, %v", change, err)
	}
	second, err := NewStorage(f.files).Set(ctx, LocalActor(), other)
	if err != nil || second.ID == first.ID {
		t.Fatalf("Set of the other notation = %+v, %v", second, err)
	}

	m := NewMaintenance(f.files, f.files.keyring)
	m.now = func() time.Time { return time.Now().Add(VerifyMinAge + time.Hour) }
	report, err := m.Verify(ctx, VerifyOptions{Fix: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{CheckOrphanObjects, CheckMultipartUploads} {
		if c := verifyCheck(t, report, name); c.Status != VerifyOK || c.Count != 0 || c.Fixed != 0 {
			t.Errorf("%s = %+v", name, c)
		}
	}
	blob := mustBlobOf(t, f, stored.ID)
	if keys := s3.keys(t); !slices.Contains(keys, "pfx/"+storage.ObjectPath(blob.ObjectKey)) {
		t.Errorf("the fix removed the object of a file: %q", keys)
	}
	if n := multipartCount(t, f, second.ID); n != 1 {
		t.Errorf("multipart uploads after the fix: %d", n)
	}
}

// mustBlobOf returns the blob of the file id.
func mustBlobOf(t *testing.T, f *filesFixture, id int64) models.Blob {
	t.Helper()
	file := mustFile(t, f, id)
	blob, err := models.GetBlob(context.Background(), f.db, file.BlobID)
	if err != nil {
		t.Fatal(err)
	}
	return blob
}
