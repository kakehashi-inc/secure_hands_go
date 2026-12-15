//go:build s3integration

package services

import (
	"bytes"
	"context"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/storage"
	"secure_hands/app/modules/storage/s3gateway"
)

// TestIntegrationMaintenanceVerify runs the S3 checks of maintenance verify
// against versitygw: an object changed in the bucket (with Content), an
// object and a multipart upload that nothing refers to, and the removal of
// both with Fix, which keeps the objects of the files and the multipart
// upload of an open session.
func TestIntegrationMaintenanceVerify(t *testing.T) {
	endpoint := s3gateway.Start(t, "", "")
	f := newFilesFixture(t)
	ctx := context.Background()
	row, err := NewStorage(f.files).Set(ctx, LocalActor(), StorageTarget{
		Kind: Value(models.StorageKindS3),
		Location: Value(StorageLocationInput{Endpoint: Value(endpoint), AllowHTTP: Value(true),
			Bucket: Value("bkt"), Prefix: Value("verify/")}),
		Options: Value(StorageOptionsInput{Region: Value("us-east-1"), AccessKeyID: Value(s3gateway.AccessKey)}),
		Secret:  Value(s3gateway.Secret),
	})
	if err != nil {
		t.Fatal(err)
	}
	remote, err := f.files.backends.S3(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	plain := f.upload(t, actor, "plain.txt", "stored as it is", UploadOptions{ServerEncryption: Value(false)})
	sealed := f.uploadChunked(t, actor, randomContent(t, 70000), true, nil)
	if _, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("open.bin"), Size: Value[int64](3),
		FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}}); err != nil {
		t.Fatal(err)
	}

	// An object and a multipart upload that nothing refers to, and the
	// object of the encrypted file overwritten with as many other bytes.
	orphan, err := storage.NewObjectKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Put(ctx, orphan, bytes.NewReader([]byte("left over")), 9); err != nil {
		t.Fatal(err)
	}
	left, err := storage.NewObjectKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remote.CreateMultipart(ctx, left); err != nil {
		t.Fatal(err)
	}
	blob := mustBlobOf(t, f, sealed.ID)
	changed := make([]byte, blob.StoredSize)
	if err := remote.Put(ctx, blob.ObjectKey, bytes.NewReader(changed), blob.StoredSize); err != nil {
		t.Fatal(err)
	}

	m := NewMaintenance(f.files, f.files.keyring)
	m.now = func() time.Time { return time.Now().Add(VerifyMinAge + time.Hour) }
	report, err := m.Verify(ctx, VerifyOptions{Content: true})
	if err != nil {
		t.Fatal(err)
	}
	if c := verifyCheck(t, report, CheckObjects); c.Status != VerifyError || c.Count != 1 {
		t.Errorf("objects with Content = %+v", c)
	}
	for _, name := range []string{CheckOrphanObjects, CheckMultipartUploads} {
		if c := verifyCheck(t, report, name); c.Status != VerifyWarn || c.Count != 1 {
			t.Errorf("%s = %+v", name, c)
		}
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
	if c := verifyCheck(t, report, CheckObjects); c.Status != VerifyOK {
		t.Errorf("objects without Content = %+v", c)
	}
	if ok, err := remote.Exists(ctx, orphan); err != nil || ok {
		t.Errorf("the orphan object after the fix: %v, %v", ok, err)
	}
	for _, id := range []int64{plain.ID, sealed.ID} {
		if ok, err := remote.Exists(ctx, mustBlobOf(t, f, id).ObjectKey); err != nil || !ok {
			t.Errorf("the object of file %d after the fix: %v, %v", id, ok, err)
		}
	}
	if n := multipartCount(t, f, row.ID); n != 1 {
		t.Errorf("multipart uploads after the fix: %d (the open session keeps its own)", n)
	}
}
