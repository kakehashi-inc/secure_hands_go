package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

func TestServerEncryptionPolicy(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	limits := FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}
	cases := []struct {
		policy   string
		explicit Optional[bool]
		encrypt  bool
		violates string
	}{
		{settings.PolicyDisabled, Optional[bool]{}, false, ""},
		{settings.PolicyDisabled, Value(false), false, ""},
		{settings.PolicyDisabled, Value(true), false, PolicyServerEncryptionUnavailable},
		{settings.PolicyOptionalOff, Optional[bool]{}, false, ""},
		{settings.PolicyOptionalOff, Value(true), true, ""},
		{settings.PolicyOptionalOff, Value(false), false, ""},
		{settings.PolicyOptionalOn, Optional[bool]{}, true, ""},
		{settings.PolicyOptionalOn, Value(false), false, ""},
		{settings.PolicyOptionalOn, Value(true), true, ""},
		{settings.PolicyRequired, Optional[bool]{}, true, ""},
		{settings.PolicyRequired, Value(true), true, ""},
		{settings.PolicyRequired, Value(false), false, PolicyServerEncryptionRequired},
	}
	for _, c := range cases {
		f.setSetting(t, settings.EncryptionServerPolicy, c.policy)
		created, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("a.txt"), Size: Value[int64](3),
			FileLimits: limits, ServerEncryption: c.explicit})
		name := c.policy + "/" + strconv.FormatBool(c.explicit.Present()) + "/" + strconv.FormatBool(c.explicit.Value)
		if c.violates != "" {
			var se *Error
			if !errors.As(err, &se) || se.Code != CodePolicyViolation || se.Params["policy"] != c.violates {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sess, err := models.GetUploadSessionByPublicID(ctx, f.db, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if (sess.ServerHeader != nil) != c.encrypt {
			t.Errorf("%s: encrypted %v", name, sess.ServerHeader != nil)
		}
		if err := f.files.AbortUpload(ctx, actor, created.ID); err != nil {
			t.Fatal(err)
		}
	}
	// A null value is a validation error.
	_, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("a.txt"), Size: Value[int64](3),
		FileLimits: limits, ServerEncryption: Optional[bool]{Set: true, Null: true}})
	if errCode(err) != CodeValidationFailed {
		t.Errorf("null: %v", err)
	}
}

// randomContent returns n random bytes.
func randomContent(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// uploadChunked uploads content in chunks, sent in the order order (all of
// them when nil), with server encryption encrypt, and returns the file.
func (f *filesFixture) uploadChunked(t *testing.T, actor *Actor, content []byte, encrypt bool, order []int64) File {
	t.Helper()
	ctx := context.Background()
	created, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("data.bin"),
		Size: Value(int64(len(content))), ServerEncryption: Value(encrypt),
		FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}})
	if err != nil {
		t.Fatal(err)
	}
	if order == nil {
		for i := range created.ChunkCount {
			order = append(order, i)
		}
	}
	for _, i := range order {
		end := min(int64(len(content)), (i+1)*created.ChunkSize)
		part := content[i*created.ChunkSize : end]
		sum := sha256.Sum256(part)
		err := f.files.PutChunk(ctx, actor, created.ID, i, ChunkBody{Body: bytes.NewReader(part),
			ContentLength: int64(len(part)), SHA256: sum[:]})
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
	}
	file, _, err := f.files.CompleteUpload(ctx, actor, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// readContent reads the content of the file id through FileContent with
// the range header rng.
func (f *filesFixture) readContent(t *testing.T, actor *Actor, id int64, rng string) ([]byte, error) {
	t.Helper()
	d, err := f.files.FileContent(context.Background(), actor, id, PublicRequest{Range: rng})
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return io.ReadAll(io.NewSectionReader(d.Object, d.Range.Start, d.Range.End-d.Range.Start+1))
}

// objectPath returns the path of the object of the blob of the file id.
func (f *filesFixture) objectPath(t *testing.T, id int64) (models.Blob, string) {
	t.Helper()
	ctx := context.Background()
	file, err := models.GetFile(ctx, f.db, id)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := models.GetBlob(ctx, f.db, file.BlobID)
	if err != nil {
		t.Fatal(err)
	}
	return blob, filepath.Join(f.dir, storage.BlobsDir, filepath.FromSlash(storage.ObjectPath(blob.ObjectKey)))
}

func TestEncryptedUploadAndDownload(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	f.setSetting(t, settings.UploadChunkBytes, strconv.Itoa(5<<20))
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	content := randomContent(t, 2*(5<<20)+70000)
	file := f.uploadChunked(t, actor, content, true, []int64{2, 0, 1})
	if !file.ServerEncryption || file.Size != int64(len(content)) {
		t.Fatalf("file = %+v", file)
	}
	blob, path := f.objectPath(t, file.ID)
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantStored := encryption.SHC1StoredSize(int64(len(content)), encryption.SHC1ChunkSize)
	if blob.ContentSize != int64(len(content)) || blob.StoredSize != wantStored || int64(len(stored)) != wantStored ||
		blob.DigestChunkBytes != encryption.SHC1StoredSize(5<<20, encryption.SHC1ChunkSize) {
		t.Errorf("blob sizes %d/%d/%d, object %d", blob.ContentSize, blob.StoredSize, blob.DigestChunkBytes, len(stored))
	}
	if bytes.Contains(stored, content[:64]) {
		t.Error("the object holds the plaintext")
	}
	// The digest is over the stored pieces of digest_chunk_bytes.
	var sums []string
	for off := int64(0); off < int64(len(stored)); off += blob.DigestChunkBytes {
		sum := sha256.Sum256(stored[off:min(off+blob.DigestChunkBytes, int64(len(stored)))])
		sums = append(sums, hex.EncodeToString(sum[:]))
	}
	if digest, _ := storage.CombineDigests(sums); digest != blob.StoredDigest {
		t.Errorf("stored digest %s, computed %s", blob.StoredDigest, digest)
	}
	// The data key is wrapped for the blob with the current generation.
	if blob.KEKID == nil || *blob.KEKID != int64(f.files.keyring.Current()) {
		t.Errorf("kek_id %v", blob.KEKID)
	}
	if _, err := f.files.keyring.UnwrapDataKey(encryption.DataKeyTableBlobs, blob.ID, blob.WrappedDEK); err != nil {
		t.Errorf("unwrap for the blob: %v", err)
	}

	got, err := f.readContent(t, actor, file.ID, "")
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("whole content: %d bytes, %v", len(got), err)
	}
	for range 50 {
		a, _ := rand.Int(rand.Reader, big.NewInt(int64(len(content))))
		b, _ := rand.Int(rand.Reader, big.NewInt(int64(len(content))-a.Int64()))
		start, end := a.Int64(), a.Int64()+b.Int64()
		got, err := f.readContent(t, actor, file.ID, "bytes="+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10))
		if err != nil || !bytes.Equal(got, content[start:end+1]) {
			t.Fatalf("range %d-%d: %v", start, end, err)
		}
	}
	// A plain upload stays plain.
	plain := f.uploadChunked(t, actor, []byte("plain text"), false, nil)
	if plain.ServerEncryption {
		t.Error("the plain upload is encrypted")
	}
	if pb, path := f.objectPath(t, plain.ID); pb.ServerHeader != nil {
		t.Error("the plain blob has a header")
	} else if b, _ := os.ReadFile(path); string(b) != "plain text" {
		t.Errorf("plain object %q", b)
	}
	// An empty encrypted file has one empty final chunk.
	empty := f.uploadChunked(t, actor, nil, true, nil)
	eb, epath := f.objectPath(t, empty.ID)
	if fi, err := os.Stat(epath); err != nil || fi.Size() != encryption.TagSize || eb.StoredSize != encryption.TagSize {
		t.Errorf("empty object: %v", err)
	}
	if got, err := f.readContent(t, actor, empty.ID, ""); err != nil || len(got) != 0 {
		t.Errorf("empty content: %q, %v", got, err)
	}
	// The single request upload is encrypted as well.
	single := f.upload(t, actor, "single.txt", "hello", UploadOptions{})
	if got, err := f.readContent(t, actor, single.ID, ""); !single.ServerEncryption || err != nil || string(got) != "hello" {
		t.Errorf("single upload: %v %q, %v", single.ServerEncryption, got, err)
	}
	if err := f.files.archiveRoundTrip(ctx, actor, []int64{file.ID, single.ID}, [][]byte{content, []byte("hello")}); err != nil {
		t.Error(err)
	}
}

// archiveRoundTrip writes the ZIP archive of ids for the local actor and
// checks that its entries hold want.
func (s *Files) archiveRoundTrip(ctx context.Context, _ *Actor, ids []int64, want [][]byte) error {
	a, err := s.LocalArchive(ctx, LocalActor(), ids)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if _, err := a.WriteTo(ctx, &buf); err != nil {
		return err
	}
	for _, w := range want {
		if !bytes.Contains(buf.Bytes(), w) {
			return errors.New("the archive lacks a plaintext")
		}
	}
	return nil
}

// TestEncryptedIntegrityFailures alters stored objects: a failure in the
// first chunk needed is internal_error before anything is sent, a later
// one fails the read, and both are logged and audited.
func TestEncryptedIntegrityFailures(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	content := randomContent(t, 3*encryption.SHC1ChunkSize+5)
	file := f.uploadChunked(t, actor, content, true, nil)
	blob, path := f.objectPath(t, file.ID)
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write := func(b []byte) {
		t.Helper()
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	integrityRows := func() []models.AuditLog {
		var out []models.AuditLog
		for _, row := range f.auditRows(t) {
			if row.Action == ActionBlobIntegrityFailure {
				out = append(out, row)
			}
		}
		return out
	}

	// A flipped byte in chunk 2.
	altered := bytes.Clone(stored)
	altered[2*(encryption.SHC1ChunkSize+encryption.TagSize)+10] ^= 1
	write(altered)
	// A range inside chunk 0 and 1 is fine.
	if got, err := f.readContent(t, actor, file.ID, "bytes=0-100"); err != nil || !bytes.Equal(got, content[:101]) {
		t.Errorf("range before the altered chunk: %v", err)
	}
	// A range starting in chunk 2 fails before the headers.
	if _, err := f.readContent(t, actor, file.ID, "bytes="+strconv.Itoa(2*encryption.SHC1ChunkSize)+"-"); errCode(err) != CodeInternalError {
		t.Errorf("range in the altered chunk: %v", err)
	}
	rows := integrityRows()
	if len(rows) != 1 || rows[0].TargetID == nil || *rows[0].TargetID != blob.ID || rows[0].Result != models.ResultFailure ||
		!bytes.Contains([]byte(rows[0].Details), []byte(`"chunk":2`)) {
		t.Fatalf("audit rows %+v", rows)
	}
	// A whole read starts fine and fails at chunk 2.
	d, err := f.files.FileContent(ctx, actor, file.ID, PublicRequest{})
	if err != nil {
		t.Fatalf("whole read: %v", err)
	}
	n, err := io.Copy(io.Discard, io.NewSectionReader(d.Object, 0, file.Size))
	d.Close()
	if !errors.Is(err, encryption.ErrChunkAuthFailed) || n != 2*encryption.SHC1ChunkSize {
		t.Errorf("whole read = %d, %v", n, err)
	}
	if len(integrityRows()) != 2 {
		t.Errorf("audit rows after the whole read: %d", len(integrityRows()))
	}
	// HEAD reads nothing.
	if d, err := f.files.FileContent(ctx, actor, file.ID, PublicRequest{Head: true}); err != nil {
		t.Errorf("HEAD: %v", err)
	} else {
		d.Close()
	}

	// Chunks in another order fail at the first one.
	swapped := bytes.Clone(stored)
	size := encryption.SHC1ChunkSize + encryption.TagSize
	copy(swapped[:size], stored[size:2*size])
	copy(swapped[size:2*size], stored[:size])
	write(swapped)
	if _, err := f.readContent(t, actor, file.ID, ""); errCode(err) != CodeInternalError {
		t.Errorf("swapped chunks: %v", err)
	}
	// A cut object is a size mismatch found before reading.
	write(stored[:len(stored)-1])
	if _, err := f.readContent(t, actor, file.ID, ""); errCode(err) != CodeInternalError {
		t.Errorf("cut object: %v", err)
	}
	rows = integrityRows()
	if last := rows[len(rows)-1]; !bytes.Contains([]byte(last.Details), []byte(`"reason":"size_mismatch"`)) {
		t.Errorf("size mismatch details %s", last.Details)
	}
	// A data key wrapped for another row does not open.
	write(stored)
	other := f.uploadChunked(t, actor, []byte("x"), true, nil)
	if _, err := f.db.Exec(`UPDATE blobs SET wrapped_dek = (SELECT wrapped_dek FROM blobs b JOIN files f ON f.blob_id = b.id
		WHERE f.id = ?) WHERE id = ?`, other.ID, blob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.readContent(t, actor, file.ID, ""); errCode(err) != CodeInternalError {
		t.Errorf("data key of another blob: %v", err)
	}
	rows = integrityRows()
	if last := rows[len(rows)-1]; !bytes.Contains([]byte(last.Details), []byte(`"reason":"data_key"`)) {
		t.Errorf("data key details %s", last.Details)
	}
}

// TestChunkLongerThanDeclared sends a chunk body longer than the chunk
// without a Content-Length: it is refused and the next chunk, received
// before, keeps its content, plain or encrypted.
func TestChunkLongerThanDeclared(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	f.setSetting(t, settings.UploadChunkBytes, strconv.Itoa(5<<20))
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	for _, encrypt := range []bool{false, true} {
		content := randomContent(t, (5<<20)+100)
		created, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("a.bin"),
			Size: Value(int64(len(content))), ServerEncryption: Value(encrypt),
			FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.files.PutChunk(ctx, actor, created.ID, 1, ChunkBody{Body: bytes.NewReader(content[5<<20:]),
			ContentLength: -1}); err != nil {
			t.Fatal(err)
		}
		long := append(bytes.Clone(content[:5<<20]), 0xff)
		if err := f.files.PutChunk(ctx, actor, created.ID, 0, ChunkBody{Body: bytes.NewReader(long),
			ContentLength: -1}); errCode(err) != CodeValidationFailed {
			t.Errorf("encrypt %v: long chunk: %v", encrypt, err)
		}
		if err := f.files.PutChunk(ctx, actor, created.ID, 0, ChunkBody{Body: bytes.NewReader(content[:(5<<20)-1]),
			ContentLength: -1}); errCode(err) != CodeValidationFailed {
			t.Errorf("encrypt %v: short chunk: %v", encrypt, err)
		}
		if err := f.files.PutChunk(ctx, actor, created.ID, 0, ChunkBody{Body: bytes.NewReader(content[:5<<20]),
			ContentLength: -1}); err != nil {
			t.Fatal(err)
		}
		file, _, err := f.files.CompleteUpload(ctx, actor, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := f.readContent(t, actor, file.ID, ""); err != nil || !bytes.Equal(got, content) {
			t.Errorf("encrypt %v: content after the long chunk: %v", encrypt, err)
		}
	}
}

func TestEncryptExisting(t *testing.T) {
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
		{f.uploadChunked(t, actor, []byte("small"), false, nil).ID, []byte("small")},
	}
	encrypted := f.uploadChunked(t, actor, []byte("already"), true, nil)
	broken := f.uploadChunked(t, actor, []byte("broken content"), false, nil)
	_, brokenPath := f.objectPath(t, broken.ID)
	if err := os.WriteFile(brokenPath, []byte("BROKEN content"), 0o600); err != nil {
		t.Fatal(err)
	}

	dry, err := f.files.EncryptExisting(ctx, LocalActor(), true, nil)
	if err != nil || dry.Blobs != 4 || dry.Bytes != int64(len(big))+5+14 {
		t.Fatalf("dry run %+v, %v", dry, err)
	}
	var progress int64
	res, err := f.files.EncryptExisting(ctx, LocalActor(), false, func(done, _ int64) { progress = done })
	if err != nil || res.Blobs != 3 || res.Failed != 1 || progress != 4 {
		t.Fatalf("run %+v, %v (progress %d)", res, err, progress)
	}
	for _, file := range files {
		blob, path := f.objectPath(t, file.id)
		if blob.ServerHeader == nil || blob.StoredSize != encryption.SHC1StoredSize(int64(len(file.content)), encryption.SHC1ChunkSize) {
			t.Errorf("file %d: blob %+v", file.id, blob)
		}
		stored, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var sums []string
		for off := int64(0); off < int64(len(stored)) || off == 0; off += blob.DigestChunkBytes {
			sum := sha256.Sum256(stored[off:min(off+blob.DigestChunkBytes, int64(len(stored)))])
			sums = append(sums, hex.EncodeToString(sum[:]))
		}
		if digest, _ := storage.CombineDigests(sums); digest != blob.StoredDigest {
			t.Errorf("file %d: digest", file.id)
		}
		if got, err := f.readContent(t, actor, file.id, ""); err != nil || !bytes.Equal(got, file.content) {
			t.Errorf("file %d: content after encryption: %v", file.id, err)
		}
	}
	if blob, _ := f.objectPath(t, broken.ID); blob.ServerHeader != nil {
		t.Error("the object that does not match its digest was encrypted")
	}
	if blob, _ := f.objectPath(t, encrypted.ID); blob.ServerHeader == nil {
		t.Error("the encrypted blob lost its header")
	}
	var queued int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM storage_garbage WHERE reason = 'rewritten'`).Scan(&queued); err != nil || queued != 3 {
		t.Errorf("old objects queued: %d, %v", queued, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.dir, filepath.FromSlash(storage.UploadsDir))); len(entries) != 0 {
		t.Errorf("temporary files left: %v", entries)
	}
	if again, err := f.files.EncryptExisting(ctx, LocalActor(), false, nil); err != nil || again.Blobs != 0 || again.Failed != 1 {
		t.Errorf("second run %+v, %v", again, err)
	}
	if n := len(f.actionsOf(t, ActionStorageEncryptExisting)); n != 1 {
		t.Errorf("audit rows %d", n)
	}
}

// actionsOf returns the audit rows of action.
func (f *filesFixture) actionsOf(t *testing.T, action string) []models.AuditLog {
	t.Helper()
	var out []models.AuditLog
	for _, row := range f.auditRows(t) {
		if row.Action == action {
			out = append(out, row)
		}
	}
	return out
}
