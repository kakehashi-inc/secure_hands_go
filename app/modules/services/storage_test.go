package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"secure_hands/app/models"
	"secure_hands/app/modules/storage"
)

// fakeS3 is an S3 service in memory with the bucket "bkt".
type fakeS3 struct {
	backend *s3mem.Backend
	srv     *httptest.Server
	// onRequest, when set, runs before the service answers a request.
	onRequest atomic.Pointer[func(*http.Request)]
}

// newFakeS3 starts a fake S3 service for the test.
func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	backend := s3mem.New()
	if err := backend.CreateBucket("bkt"); err != nil {
		t.Fatal(err)
	}
	s := &fakeS3{backend: backend}
	inner := gofakes3.New(backend).Server()
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hook := s.onRequest.Load(); hook != nil {
			(*hook)(r)
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// target returns the body of a change of the upload target to the bucket
// of s under prefix.
func (s *fakeS3) target(prefix string) StorageTarget {
	return StorageTarget{
		Kind: Value(models.StorageKindS3),
		Location: Value(StorageLocationInput{Endpoint: Value(s.srv.URL), AllowHTTP: Value(true),
			Bucket: Value("bkt"), Prefix: Value(prefix)}),
		Options: Value(StorageOptionsInput{Region: Value("us-east-1"), AccessKeyID: Value("AKID")}),
		Secret:  Value("top-secret"),
	}
}

// keys returns the keys of the objects of the bucket.
func (s *fakeS3) keys(t *testing.T) []string {
	t.Helper()
	list, err := s.backend.ListBucket("bkt", &gofakes3.Prefix{}, gofakes3.ListBucketPage{})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, c := range list.Contents {
		keys = append(keys, c.Key)
	}
	return keys
}

// useS3 makes the bucket of s under prefix the upload target and returns
// the row.
func useS3(t *testing.T, f *filesFixture, s *fakeS3, prefix string) StorageBackend {
	t.Helper()
	row, err := NewStorage(f.files).Set(context.Background(), LocalActor(), s.target(prefix))
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestStorageS3Uploads(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "sh/")
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))

	plain := UploadOptions{ServerEncryption: Value(false)}
	small := f.upload(t, actor, "small.txt", "hello", plain)
	empty := f.upload(t, actor, "empty.txt", "", plain)
	big := bytes.Repeat([]byte("0123456789abcdef"), 9<<16) // 9 MiB: two chunks, two parts
	chunked := f.uploadChunked(t, actor, big, false, nil)
	sealed := f.uploadChunked(t, actor, []byte("sealed content"), true, nil)

	for _, c := range []struct {
		id   int64
		want []byte
	}{{small.ID, []byte("hello")}, {chunked.ID, big}, {sealed.ID, []byte("sealed content")}} {
		got, err := f.readContent(t, actor, c.id, "")
		if err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("file %d read %d bytes, %v", c.id, len(got), err)
		}
	}
	if got, err := f.readContent(t, actor, chunked.ID, "bytes=8388600-8388615"); err != nil || !bytes.Equal(got, big[8388600:8388616]) {
		t.Errorf("range across the parts = %q, %v", got, err)
	}
	if d, err := f.files.FileContent(ctx, actor, empty.ID, PublicRequest{}); err != nil || d.Object.Size() != 0 {
		t.Errorf("empty file: %v", err)
	} else {
		d.Close()
	}
	blob, err := models.GetBlob(ctx, f.db, mustFile(t, f, chunked.ID).BlobID)
	if err != nil || blob.StorageBackendID != row.ID {
		t.Fatalf("blob %+v, %v", blob, err)
	}
	keys := s3.keys(t)
	if len(keys) != 4 {
		t.Errorf("objects %q", keys)
	}
	want := "sh/" + blob.ObjectKey[0:2] + "/" + blob.ObjectKey[2:4] + "/" + blob.ObjectKey
	if !slices.Contains(keys, want) {
		t.Errorf("objects %q, want %s", keys, want)
	}
	if names, _ := f.files.store.ListUploads(); len(names) != 0 {
		t.Errorf("temporary files left: %q", names)
	}
	status, err := NewStorage(f.files).Status(ctx, LocalActor())
	if err != nil || len(status.Items) != 2 || status.Items[1].BlobCount != 4 || !status.Items[1].SecretSet ||
		!status.Items[1].IsUploadTarget || status.Items[0].IsUploadTarget {
		t.Errorf("status %+v, %v", status, err)
	}

	// Encrypting the existing blobs covers S3; the old objects are queued.
	res, err := f.files.EncryptExisting(ctx, LocalActor(), false, nil)
	if err != nil || res.Blobs != 3 || res.Failed != 0 {
		t.Fatalf("encrypt existing = %+v, %v", res, err)
	}
	for _, c := range []struct {
		id   int64
		want []byte
	}{{small.ID, []byte("hello")}, {chunked.ID, big}} {
		if got, err := f.readContent(t, actor, c.id, ""); err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("file %d after encryption read %d bytes, %v", c.id, len(got), err)
		}
	}
	if keys := s3.keys(t); len(keys) != 7 {
		t.Errorf("objects before the old ones were deleted: %q", keys)
	}
	// The schema triggers queue with the time of the database.
	if err := f.files.deleteGarbage(ctx, time.Now().Unix()+6*3600); err != nil {
		t.Fatal(err)
	}
	if keys := s3.keys(t); len(keys) != 4 {
		t.Errorf("objects after the old ones were deleted: %q", keys)
	}
}

// mustFile returns the row of the file id.
func mustFile(t *testing.T, f *filesFixture, id int64) models.File {
	t.Helper()
	row, err := models.GetFile(context.Background(), f.db, id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// multipartCount returns the number of multipart uploads in progress on s.
func multipartCount(t *testing.T, f *filesFixture, id int64) int {
	t.Helper()
	remote, err := f.files.backends.S3(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	if err := remote.ListMultiparts(context.Background(), func(storage.MultipartInfo) error { n++; return nil }); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestStorageS3ReservedChunk leaves a chunk reserved with its content but
// not recorded as sent: it is not among the received chunks, and only the
// reserved content is sent again.
func TestStorageS3ReservedChunk(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	s3 := newFakeS3(t)
	useS3(t, f, s3, "")
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	created, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("a.txt"), Size: Value[int64](5),
		ServerEncryption: Value(true), FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := models.GetUploadSessionByPublicID(ctx, f.db, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hello"))
	if _, err := models.ReserveUploadChunk(ctx, f.db, models.UploadChunk{UploadSessionID: sess.ID, ChunkIndex: 0,
		ReceivedSize: 5, ReceivedSHA256: hex.EncodeToString(sum[:]), StoredSHA256: strings.Repeat("0", 64),
		ReceivedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if got, err := f.files.GetUpload(ctx, actor, created.ID); err != nil || len(got.ReceivedChunks) != 0 {
		t.Fatalf("received chunks of a reserved chunk: %+v, %v", got.ReceivedChunks, err)
	}
	put := func(content string) error {
		return f.files.PutChunk(ctx, actor, created.ID, 0, ChunkBody{Body: strings.NewReader(content), ContentLength: 5})
	}
	var se *Error
	if err := put("world"); !errors.As(err, &se) || se.Code != CodeStateConflict || se.Params["reason"] != ReasonChunkConflict {
		t.Fatalf("another content = %v", err)
	}
	if err := put("hello"); err != nil {
		t.Fatalf("the reserved content = %v", err)
	}
	chunks, err := models.ListUploadChunks(ctx, f.db, sess.ID)
	if err != nil || len(chunks) != 1 || chunks[0].ETag == nil || chunks[0].StoredSHA256 == strings.Repeat("0", 64) {
		t.Fatalf("chunks after sending %+v, %v", chunks, err)
	}
	file, _, err := f.files.CompleteUpload(ctx, actor, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.readContent(t, actor, file.ID, ""); err != nil || string(got) != "hello" {
		t.Errorf("content %q, %v", got, err)
	}
}

func TestStorageS3IncompleteUploads(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "")
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))

	created, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("a.txt"), Size: Value[int64](3),
		FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}})
	if err != nil {
		t.Fatal(err)
	}
	if n := multipartCount(t, f, row.ID); n != 1 {
		t.Fatalf("multipart uploads after the creation: %d", n)
	}
	if err := f.files.AbortUpload(ctx, actor, created.ID); err != nil {
		t.Fatal(err)
	}
	// The schema trigger queues with the time of the database.
	now := time.Now().Unix() + 1
	garbage, err := models.ListDueStorageGarbage(ctx, f.db, now, 10)
	if err != nil || len(garbage) != 1 || garbage[0].Reason != models.GarbageIncompleteUpload || garbage[0].S3UploadID == nil {
		t.Fatalf("garbage %+v, %v", garbage, err)
	}
	if err := f.files.deleteGarbage(ctx, now); err != nil {
		t.Fatal(err)
	}
	if n := multipartCount(t, f, row.ID); n != 0 {
		t.Errorf("multipart uploads after the garbage round: %d", n)
	}
	if left, _ := models.ListDueStorageGarbage(ctx, f.db, now, 10); len(left) != 0 {
		t.Errorf("garbage left %+v", left)
	}
}

func TestStorageGarbageRetry(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "")
	now := f.clock.t.Unix()
	for range 2 {
		key, err := storage.NewObjectKey()
		if err != nil {
			t.Fatal(err)
		}
		if err := inTx(ctx, f.db, func(tx *sql.Tx) error {
			return models.InsertStorageGarbage(ctx, tx, &models.StorageGarbage{StorageBackendID: row.ID, ObjectKey: key,
				Reason: models.GarbageUnreferenced, EnqueuedAt: now, NotBefore: now})
		}); err != nil {
			t.Fatal(err)
		}
	}
	s3.srv.Close()
	for i, wait := range []int64{60, 300, 1800, 3600, 3600} {
		if err := f.files.deleteGarbage(ctx, now); err != nil {
			t.Fatal(err)
		}
		rows, err := models.ListDueStorageGarbage(ctx, f.db, now+wait, 10)
		if err != nil || len(rows) != 2 {
			t.Fatalf("round %d: rows %+v, %v", i, rows, err)
		}
		for _, g := range rows {
			if g.Attempts != int64(i+1) || g.NotBefore != now+wait || g.LastError == nil || g.FirstFailedAt == nil {
				t.Errorf("round %d: %+v", i, g)
			}
		}
		now += wait
	}
	if got := garbageRetryWait(100); got != 3600 {
		t.Errorf("wait after many failures = %d", got)
	}
	w := garbageWarnings{}
	at := time.Unix(0, 0)
	if !w.due(1, at) || w.due(1, at.Add(time.Hour)) || !w.due(1, at.Add(garbageWarnEvery)) || !w.due(2, at) {
		t.Error("warnings are not once a day per row")
	}
}

func TestStorageRedirectDelivery(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "")
	st := NewStorage(f.files)
	if _, err := st.Update(ctx, LocalActor(), row.ID,
		StorageUpdate{Options: Value(StorageOptionsInput{Delivery: Value(storage.DeliveryRedirect)})}); err != nil {
		t.Fatal(err)
	}
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	off := Value(false)
	plain := f.upload(t, actor, "plain.txt", "plain", UploadOptions{ServerEncryption: off})
	limited := f.upload(t, actor, "limited.txt", "limited", UploadOptions{DownloadsRemaining: Value[int64](3), ServerEncryption: off})
	locked := f.upload(t, actor, "locked.txt", "locked", UploadOptions{Password: Value("pass phrase 1"), ServerEncryption: off})
	sealed := f.upload(t, actor, "sealed.txt", "sealed", UploadOptions{ServerEncryption: Value(true)})
	download := func(file File, req PublicRequest) *Delivery {
		t.Helper()
		_, req.Token, _ = strings.Cut(*file.ShareURL, "/s/")
		req.IP = netip.MustParseAddr("198.51.100.1")
		d, err := f.files.DownloadShare(ctx, req)
		if err != nil {
			t.Fatalf("%s: %v", file.Name, err)
		}
		t.Cleanup(d.Close)
		return d
	}

	d := download(plain, PublicRequest{})
	if !strings.HasPrefix(d.Redirect, s3.srv.URL+"/bkt/") || d.Object != nil || d.Resume == "" ||
		!strings.Contains(d.Redirect, "response-content-disposition=attachment") ||
		!strings.Contains(d.Redirect, "response-content-type=application%2Foctet-stream") {
		t.Errorf("redirect %q, resume %q", d.Redirect, d.Resume)
	}
	if got := mustFile(t, f, plain.ID); got.DownloadCount != 1 {
		t.Errorf("download count %d", got.DownloadCount)
	}
	logs, err := models.ListAccessLogs(ctx, f.db, 10)
	if err != nil || len(logs) != 1 || logs[0].Event != models.EventFileDownloadRedirected {
		t.Errorf("access logs %+v, %v", logs, err)
	}
	// A resumed range is redirected as well, without counting or logging.
	d = download(plain, PublicRequest{Range: "bytes=2-", Resume: d.Resume})
	if d.Redirect == "" || d.Resume != "" || mustFile(t, f, plain.ID).DownloadCount != 1 {
		t.Errorf("resumed range: redirect %q, resume %q", d.Redirect, d.Resume)
	}
	if logs, err := models.ListAccessLogs(ctx, f.db, 10); err != nil || len(logs) != 1 {
		t.Errorf("access logs after the resumed range: %d, %v", len(logs), err)
	}
	// HEAD and the other files are sent by the server.
	if d := download(plain, PublicRequest{Head: true}); d.Redirect != "" || d.Object == nil {
		t.Error("HEAD was redirected")
	}
	for _, file := range []File{limited, sealed} {
		if d := download(file, PublicRequest{}); d.Redirect != "" || d.Object == nil {
			t.Errorf("%s was redirected", file.Name)
		}
	}
	_, token, _ := strings.Cut(*locked.ShareURL, "/s/")
	if _, err := f.files.DownloadShare(ctx, PublicRequest{Token: token, IP: netip.MustParseAddr("198.51.100.1")}); !errors.Is(err, ErrPasswordRequired) {
		t.Errorf("locked file: %v", err)
	}
}

func TestStorageTargetChanges(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	s3 := newFakeS3(t)
	st := NewStorage(f.files)
	admin := LocalActor()
	row := useS3(t, f, s3, "a/")
	if row.Name != "s3-2" || !row.IsUploadTarget || !row.SecretSet {
		t.Errorf("new row %+v", row)
	}
	invalid := func(in StorageTarget) []FieldError {
		t.Helper()
		_, err := st.Set(ctx, admin, in)
		var se *Error
		if !errors.As(err, &se) || se.Code != CodeValidationFailed {
			t.Fatalf("set %+v: %v", in, err)
		}
		return se.Params["errors"].([]FieldError)
	}
	nested := s3.target("a/b/")
	if errs := invalid(nested); errs[0].Field != "location.prefix" || errs[0].Rule != RuleNotAllowed {
		t.Errorf("nested prefix: %+v", errs)
	}
	named := s3.target("c/")
	named.Name = Value(row.Name)
	if errs := invalid(named); errs[0].Field != "name" {
		t.Errorf("used name: %+v", errs)
	}
	noSecret := s3.target("c/")
	noSecret.Secret = Optional[string]{}
	if errs := invalid(noSecret); errs[0].Field != "secret" || errs[0].Rule != RuleRequired {
		t.Errorf("new row without its secret: %+v", errs)
	}
	both := StorageTarget{BackendID: Value[int64](1), Kind: Value(models.StorageKindLocal)}
	if errs := invalid(both); errs[0].Field != "kind" {
		t.Errorf("backend_id with kind: %+v", errs)
	}

	// The local storage becomes the target again, then the S3 row given by
	// its location with a new delivery and the secret kept.
	local, err := st.Set(ctx, admin, StorageTarget{Kind: Value(models.StorageKindLocal)})
	if err != nil || local.ID != models.LocalStorageBackendID || !local.IsUploadTarget {
		t.Fatalf("local %+v, %v", local, err)
	}
	again := s3.target("a")
	again.Secret = Optional[string]{}
	again.Options.Value.Delivery = Value(storage.DeliveryRedirect)
	back, err := st.Set(ctx, admin, again)
	if err != nil || back.ID != row.ID || !back.IsUploadTarget || back.Options.(storage.S3Options).Delivery != storage.DeliveryRedirect {
		t.Fatalf("back %+v, %v", back, err)
	}
	audits, err := models.ListAuditLogs(ctx, f.db, 10)
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for _, a := range audits {
		if a.Action == ActionStorageSet {
			details = append(details, a.Details)
		}
	}
	if len(details) != 3 || !strings.Contains(details[0], `"changed":["options.delivery"]`) ||
		!strings.Contains(details[0], `"created":false`) || strings.Contains(strings.Join(details, ""), "top-secret") {
		t.Errorf("storage.set details %q", details)
	}

	// A failed check saves nothing.
	st.check = func(context.Context, storage.S3Config) ([]storage.CheckResult, bool) {
		return []storage.CheckResult{{Step: storage.CheckPutObject, Message: "AccessDenied"}}, false
	}
	_, err = st.Update(ctx, admin, row.ID, StorageUpdate{Options: Value(StorageOptionsInput{Region: Value("eu-west-1")})})
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeStorageUnavailable || se.Params["steps"] == nil {
		t.Fatalf("update with a failed check: %v", err)
	}
	if got, _ := models.GetStorageBackend(ctx, f.db, row.ID); strings.Contains(got.Options, "eu-west-1") {
		t.Error("a failed check saved the options")
	}
	if res, err := st.Test(ctx, admin, StorageTarget{BackendID: Value(row.ID)}); err != nil || res.OK || len(res.Steps) != 1 {
		t.Errorf("test = %+v, %v", res, err)
	}
	st.check = CheckS3

	// Clearing the secret falls back to the standard credential chain.
	cleared, err := st.Update(ctx, admin, row.ID, StorageUpdate{Secret: Null[string]()})
	if err != nil || cleared.SecretSet || cleared.Options.(storage.S3Options).AccessKeyID != "" {
		t.Errorf("cleared %+v, %v", cleared, err)
	}
	if _, err := st.Update(ctx, admin, models.LocalStorageBackendID, StorageUpdate{}); errCode(err) != CodeValidationFailed {
		t.Errorf("update of the local row: %v", err)
	}
	if _, err := st.Update(ctx, admin, 99, StorageUpdate{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a missing row: %v", err)
	}
	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if _, err := st.Status(ctx, user); !errors.Is(err, ErrForbidden) {
		t.Errorf("status for a user: %v", err)
	}
}
