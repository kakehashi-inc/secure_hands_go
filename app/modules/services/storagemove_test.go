package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"

	"secure_hands/app/models"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// switchHook, when set, is run by the SQL function sh_test_switch_hook, which
// a trigger of TestMoveStorageCanceledAtSwitch calls inside the update that
// points a blob at its moved object.
var switchHook atomic.Pointer[func()]

func init() {
	sqlite.MustRegisterScalarFunction("sh_test_switch_hook", 0,
		func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			if hook := switchHook.Load(); hook != nil {
				(*hook)()
			}
			return nil, nil
		})
}

// storedDigest computes the digest of content in pieces of chunk bytes, as
// the blobs keep it.
func storedDigest(t *testing.T, content []byte, chunk int64) string {
	t.Helper()
	var sums []string
	for off := int64(0); off < int64(len(content)) || off == 0; off += chunk {
		sum := sha256.Sum256(content[off:min(off+chunk, int64(len(content)))])
		sums = append(sums, hex.EncodeToString(sum[:]))
	}
	digest, err := storage.CombineDigests(sums)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

// checkMovedBlob checks that the blob of the file id is stored on the
// storage backendID with an object of its stored size and digest.
func checkMovedBlob(t *testing.T, f *filesFixture, id, backendID int64) {
	t.Helper()
	ctx := context.Background()
	blob, err := models.GetBlob(ctx, f.db, mustFile(t, f, id).BlobID)
	if err != nil {
		t.Fatal(err)
	}
	if blob.StorageBackendID != backendID {
		t.Errorf("file %d: blob on the storage %d, want %d", id, blob.StorageBackendID, backendID)
		return
	}
	backend, err := f.files.backends.Get(ctx, backendID)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := backend.Open(ctx, blob.ObjectKey)
	if err != nil {
		t.Fatalf("file %d: open the moved object: %v", id, err)
	}
	defer obj.Close()
	stored, err := io.ReadAll(obj)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(stored)) != blob.StoredSize || storedDigest(t, stored, blob.DigestChunkBytes) != blob.StoredDigest {
		t.Errorf("file %d: moved object of %d bytes does not match the blob %+v", id, len(stored), blob)
	}
}

func TestMoveStorage(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	f.setSetting(t, settings.UploadChunkBytes, strconv.Itoa(5<<20))
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	big := randomContent(t, (5<<20)+70000)
	files := []struct {
		id      int64
		content []byte
	}{
		{f.uploadChunked(t, actor, big, false, nil).ID, big},
		{f.uploadChunked(t, actor, nil, false, nil).ID, nil},
		{f.uploadChunked(t, actor, []byte("sealed content"), true, nil).ID, []byte("sealed content")},
	}
	broken := f.uploadChunked(t, actor, []byte("broken content"), false, nil)
	_, brokenPath := f.objectPath(t, broken.ID)
	if err := os.WriteFile(brokenPath, []byte("BROKEN content"), 0o600); err != nil {
		t.Fatal(err)
	}
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "sh/")

	// The storages are checked first; only an administrator moves.
	for _, c := range []struct {
		to, from int64
		field    string
	}{{999, 0, "to"}, {0, 999, "from"}, {row.ID, row.ID, "from"}, {0, row.ID, "from"}} {
		_, err := f.files.MoveStorage(ctx, LocalActor(), c.to, c.from, true, nil)
		var se *Error
		if !errors.As(err, &se) || se.Code != CodeValidationFailed || se.Params["errors"].([]FieldError)[0].Field != c.field {
			t.Errorf("move to %d from %d = %v, want validation_failed on %s", c.to, c.from, err, c.field)
		}
	}
	if _, err := f.files.MoveStorage(ctx, actor, 0, 0, true, nil); errCode(err) != CodeForbidden {
		t.Errorf("move by a user = %v", err)
	}

	dry, err := f.files.MoveStorage(ctx, LocalActor(), 0, 0, true, nil)
	if err != nil || dry.Blobs != 4 || dry.To != row.ID || dry.Failed != 0 {
		t.Fatalf("dry run %+v, %v", dry, err)
	}
	if keys := s3.keys(t); len(keys) != 0 {
		t.Errorf("the dry run wrote %q", keys)
	}

	// A download that started before the move reads to its end: the old
	// object stays until the delay of the deletion queue.
	reading, err := f.files.FileContent(ctx, actor, files[0].id, PublicRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer reading.Close()
	head := make([]byte, 1000)
	if _, err := io.ReadFull(reading.Object, head); err != nil {
		t.Fatal(err)
	}

	// A run that stops continues on the next one.
	stopping, stop := context.WithCancel(ctx)
	first, err := f.files.MoveStorage(stopping, LocalActor(), 0, 0, false, func(done, total int64) {
		if done == 1 {
			stop()
		}
	})
	if !errors.Is(err, context.Canceled) || first.Blobs != 1 || first.Failed != 0 {
		t.Fatalf("stopped run %+v, %v", first, err)
	}
	checkMovedBlob(t, f, files[0].id, row.ID)
	rest, err := io.ReadAll(reading.Object)
	if err != nil || !bytes.Equal(append(head, rest...), big) {
		t.Errorf("download across the move: %d bytes, %v", 1000+len(rest), err)
	}

	second, err := f.files.MoveStorage(ctx, LocalActor(), 0, 0, false, nil)
	if err != nil || second.Blobs != 2 || second.Failed != 1 || len(second.From) != 1 || second.From[0] != models.LocalStorageBackendID {
		t.Fatalf("second run %+v, %v", second, err)
	}
	for _, file := range files {
		checkMovedBlob(t, f, file.id, row.ID)
		if got, err := f.readContent(t, actor, file.id, ""); err != nil || !bytes.Equal(got, file.content) {
			t.Errorf("file %d: content after the move: %v", file.id, err)
		}
	}
	if blob, _ := f.objectPath(t, broken.ID); blob.StorageBackendID != models.LocalStorageBackendID {
		t.Error("the object that does not match its digest was moved")
	}
	var queued int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM storage_garbage WHERE reason = 'rewritten' AND storage_backend_id = 1`).
		Scan(&queued); err != nil || queued != 3 {
		t.Errorf("old objects queued: %d, %v", queued, err)
	}
	if keys := s3.keys(t); len(keys) != 3 {
		t.Errorf("objects of S3 %q", keys)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.dir, filepath.FromSlash(storage.UploadsDir))); len(entries) != 0 {
		t.Errorf("temporary files left: %v", entries)
	}
	audits := f.actionsOf(t, ActionStorageMove)
	if len(audits) != 2 {
		t.Fatalf("audit rows %d", len(audits))
	}
	var details map[string]any
	if err := json.Unmarshal([]byte(audits[1].Details), &details); err != nil || details["blobs"] != float64(2) ||
		details["failed"] != float64(1) || details["to"] != float64(row.ID) {
		t.Errorf("audit details %s, %v", audits[1].Details, err)
	}

	// Back to the local storage, from the S3 storage only.
	back, err := f.files.MoveStorage(ctx, LocalActor(), models.LocalStorageBackendID, row.ID, false, nil)
	if err != nil || back.Blobs != 3 || back.Failed != 0 {
		t.Fatalf("move back %+v, %v", back, err)
	}
	for _, file := range files {
		checkMovedBlob(t, f, file.id, models.LocalStorageBackendID)
		if got, err := f.readContent(t, actor, file.id, ""); err != nil || !bytes.Equal(got, file.content) {
			t.Errorf("file %d: content after the move back: %v", file.id, err)
		}
	}
	if again, err := f.files.MoveStorage(ctx, LocalActor(), models.LocalStorageBackendID, row.ID, false, nil); err != nil ||
		again.Blobs != 0 || len(f.actionsOf(t, ActionStorageMove)) != 3 {
		t.Errorf("nothing left to move: %+v, %v", again, err)
	}
}

// TestMoveStorageCanceledAtSwitch checks that a run stopped while the update
// that points a blob at its moved object runs keeps the blob and its new
// object together.
func TestMoveStorageCanceledAtSwitch(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	content := []byte("moved while the run stops")
	file := f.upload(t, actor, "moved.txt", string(content), UploadOptions{ServerEncryption: Value(false)})
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "sh/")
	if _, err := f.db.Exec(`CREATE TRIGGER test_switch_hook AFTER UPDATE OF object_key ON blobs
		BEGIN SELECT sh_test_switch_hook(); END`); err != nil {
		t.Fatal(err)
	}
	stopping, stop := context.WithCancel(ctx)
	defer stop()
	hook := func() { stop() }
	switchHook.Store(&hook)
	t.Cleanup(func() { switchHook.Store(nil) })

	out, err := f.files.MoveStorage(stopping, LocalActor(), 0, 0, false, nil)
	if !errors.Is(err, context.Canceled) || out.Blobs != 1 || out.Failed != 0 {
		t.Fatalf("run stopped at the switch %+v, %v", out, err)
	}
	checkMovedBlob(t, f, file.ID, row.ID)
	if got, err := f.readContent(t, actor, file.ID, ""); err != nil || !bytes.Equal(got, content) {
		t.Errorf("content after the stopped run: %q, %v", got, err)
	}
	if keys := s3.keys(t); len(keys) != 1 {
		t.Errorf("objects of S3 %q", keys)
	}
	if n := len(f.actionsOf(t, ActionStorageMove)); n != 1 {
		t.Errorf("audit rows %d", n)
	}
}

// TestRemoveUnusedObject checks that a new object is removed only when its
// blob does not point at it, also once the context of the run has ended.
func TestRemoveUnusedObject(t *testing.T) {
	f := newFilesFixture(t)
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	file := f.upload(t, actor, "kept.txt", "kept", UploadOptions{ServerEncryption: Value(false)})
	blob, path := f.objectPath(t, file.ID)
	backend, err := f.files.backends.Get(context.Background(), models.LocalStorageBackendID)
	if err != nil {
		t.Fatal(err)
	}
	key, err := storage.NewObjectKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.files.store.CreateUpload(moveTempPrefix + key); err != nil {
		t.Fatal(err)
	}
	if err := f.files.store.CommitUpload(moveTempPrefix+key, key); err != nil {
		t.Fatal(err)
	}
	ended, end := context.WithCancel(context.Background())
	end()
	if f.files.removeUnusedObject(ended, backend, models.LocalStorageBackendID, blob.ID, blob.ObjectKey) {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the object of the blob was removed: %v", err)
		}
	} else {
		t.Error("the object of the blob was not reported as used")
	}
	if f.files.removeUnusedObject(ended, backend, models.LocalStorageBackendID, blob.ID, key) {
		t.Error("an object that no blob uses was reported as used")
	}
	unused := filepath.Join(f.dir, storage.BlobsDir, filepath.FromSlash(storage.ObjectPath(key)))
	if _, err := os.Stat(unused); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the unused object was kept: %v", err)
	}
}

// TestTempSpaceStopsRuns checks that storage move and the encryption of the
// existing blobs stop before a temporary file would use the space kept free,
// and continue once the space is there.
func TestTempSpaceStopsRuns(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	content := []byte("content that needs room")
	file := f.upload(t, actor, "room.txt", string(content), UploadOptions{ServerEncryption: Value(false)})
	// An open local upload that still expects more bytes than any disk has.
	open, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("open.bin"), Size: Value[int64](1),
		FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}})
	if err != nil {
		t.Fatal(err)
	}
	setDeclared := func(size int64) {
		t.Helper()
		if _, err := f.db.Exec(`UPDATE upload_sessions SET declared_size = ? WHERE public_id = ?`, size, open.ID); err != nil {
			t.Fatal(err)
		}
	}
	setDeclared(1 << 60)
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "sh/")

	moved, err := f.files.MoveStorage(ctx, LocalActor(), 0, 0, false, nil)
	space, ok := errors.AsType[*TempSpaceError](err)
	if !ok || moved.Blobs != 0 || space.Need != int64(len(content)) || space.Kept < 1<<60 {
		t.Fatalf("move without space %+v, %v", moved, err)
	}
	encrypted, err := f.files.EncryptExisting(ctx, LocalActor(), false, nil)
	if _, ok := errors.AsType[*TempSpaceError](err); !ok || encrypted.Blobs != 0 || encrypted.Failed != 0 {
		t.Fatalf("encryption without space %+v, %v", encrypted, err)
	}
	if blob, _ := f.objectPath(t, file.ID); blob.StorageBackendID != models.LocalStorageBackendID || blob.ServerHeader != nil {
		t.Errorf("blob changed without space: %+v", blob)
	}
	if keys := s3.keys(t); len(keys) != 0 {
		t.Errorf("objects of S3 written without space %q", keys)
	}
	if names, err := f.files.store.ListUploads(); err != nil || len(names) != 1 || names[0] != open.ID {
		t.Errorf("temporary files %q, %v", names, err)
	}
	if n := len(f.actionsOf(t, ActionStorageMove)) + len(f.actionsOf(t, ActionStorageEncryptExisting)); n != 0 {
		t.Errorf("audit rows of runs that changed nothing: %d", n)
	}

	setDeclared(1)
	if moved, err := f.files.MoveStorage(ctx, LocalActor(), 0, 0, false, nil); err != nil || moved.Blobs != 1 {
		t.Fatalf("move with space %+v, %v", moved, err)
	}
	checkMovedBlob(t, f, file.ID, row.ID)
	if encrypted, err := f.files.EncryptExisting(ctx, LocalActor(), false, nil); err != nil || encrypted.Blobs != 1 {
		t.Fatalf("encryption with space %+v, %v", encrypted, err)
	}
	if got, err := f.readContent(t, actor, file.ID, ""); err != nil || !bytes.Equal(got, content) {
		t.Errorf("content after the runs: %q, %v", got, err)
	}
}

// TestSweepDuringMove checks that the sweep of the temporary files without a
// session, which the server runs while storage move runs in another
// process, leaves the temporary file of the blob being moved, and that a
// temporary file of these commands left unwritten for an hour is removed.
func TestSweepDuringMove(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	file := f.upload(t, actor, "swept.txt", "content of a moved file", UploadOptions{ServerEncryption: Value(false)})
	s3 := newFakeS3(t)
	row := useS3(t, f, s3, "sh/")

	var during []string
	hook := func(r *http.Request) {
		if r.Method != http.MethodPut || during != nil {
			return
		}
		if err := f.files.removeOrphanTemps(ctx); err != nil {
			t.Errorf("sweep: %v", err)
		}
		names, err := f.files.store.ListUploads()
		if err != nil {
			t.Error(err)
		}
		during = append([]string{}, names...)
	}
	s3.onRequest.Store(&hook)
	moved, err := f.files.MoveStorage(ctx, LocalActor(), 0, 0, false, nil)
	s3.onRequest.Store(nil)
	if err != nil || moved.Blobs != 1 || moved.Failed != 0 {
		t.Fatalf("move %+v, %v", moved, err)
	}
	if len(during) != 1 || !strings.HasPrefix(during[0], moveTempPrefix) {
		t.Errorf("temporary files after the sweep during the move: %q", during)
	}
	checkMovedBlob(t, f, file.ID, row.ID)

	// Files of an ended run, unwritten for longer than VerifyTempMinAge,
	// and a file without a session go; a file being written stays.
	old := time.Now().Add(-VerifyTempMinAge - time.Minute)
	for _, name := range []string{moveTempPrefix + "old", encryptTempPrefix + "old", moveTempPrefix + "new", "orphan"} {
		if err := f.files.store.CreateUpload(name); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "old") {
			path := filepath.Join(f.dir, filepath.FromSlash(storage.UploadsDir), name)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := f.files.removeOrphanTemps(ctx); err != nil {
		t.Fatal(err)
	}
	if names, err := f.files.store.ListUploads(); err != nil || len(names) != 1 || names[0] != moveTempPrefix+"new" {
		t.Errorf("temporary files after the sweep: %q, %v", names, err)
	}
}
