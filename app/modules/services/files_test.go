package services

import (
	"context"
	"encoding/json/v2"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/storage"
)

// filesFixture runs the file services over the account fixture with the
// local storage of its data directory and its clock.
type filesFixture struct {
	*accountFixture
	files *Files
}

func newFilesFixture(t *testing.T) *filesFixture {
	t.Helper()
	f := newAccountFixture(t)
	store, err := storage.OpenLocal(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	keyring, err := encryption.Generate(f.clock.t)
	if err != nil {
		t.Fatal(err)
	}
	files := NewFiles(f.users, store, keyring)
	files.now = f.clock.now
	return &filesFixture{accountFixture: f, files: files}
}

// upload uploads content named name for actor with the options opts, which
// get an expiry of one hour and unlimited downloads unless they set them.
func (f *filesFixture) upload(t *testing.T, actor *Actor, name, content string, opts UploadOptions) File {
	t.Helper()
	opts.Name = Value(name)
	if !opts.ExpiresIn.Present() && !opts.NoExpiry.Present() {
		opts.ExpiresIn = Value[int64](3600)
	}
	if !opts.DownloadsRemaining.Present() && !opts.UnlimitedDownloads.Present() {
		opts.UnlimitedDownloads = Value(true)
	}
	file, err := f.files.UploadFile(context.Background(), actor, opts, int64(len(content)), ChunkBody{Body: strings.NewReader(content)})
	if err != nil {
		t.Fatalf("upload %s: %v", name, err)
	}
	return file
}

// blobFiles returns the names of the objects in the blob directory.
func (f *filesFixture) blobFiles(t *testing.T) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(filepath.Join(f.dir, "blobs"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, d.Name())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestUploadRulesAndLastValues(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	user := f.addUser(t, "user@example.test", models.RoleUser)
	actor := f.session(t, user)

	// The expiry and the download limit are required.
	_, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("a.txt"), Size: Value[int64](3)})
	if errCode(err) != CodeValidationFailed {
		t.Errorf("without limits: %v", err)
	}

	// The chunk size grows with the file so that it has at most
	// TargetChunkCount chunks, in whole MiB.
	if got := ChunkSize(1<<20, 100<<30); got != 11<<20 {
		t.Errorf("chunk size of 100 GiB = %d", got)
	}
	if got := ChunkSize(8<<20, 10); got != 8<<20 {
		t.Errorf("chunk size of 10 bytes = %d", got)
	}

	file := f.upload(t, actor, "a.txt", "abc", UploadOptions{DownloadsRemaining: Value[int64](3)})
	if file.Size != 3 || file.ContentType != "text/plain" || file.Downloads == nil || *file.Downloads != 3 {
		t.Errorf("file = %+v", file)
	}
	row, err := models.GetUser(ctx, f.db, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	var last map[string]any
	if err := json.Unmarshal([]byte(row.UploadLastValues), &last); err != nil {
		t.Fatal(err)
	}
	if last["downloads"] == nil || last["expiry"] == nil || last["shared"] != false || last["server_encryption"] != true {
		t.Errorf("last values = %v", last)
	}

	// An upload that is not completed expires after an hour without
	// activity; its chunks are then refused.
	created, err := f.files.CreateUpload(ctx, actor, UploadCreate{Name: Value("b.txt"), Size: Value[int64](3),
		FileLimits: FileLimits{ExpiresIn: Value[int64](3600), UnlimitedDownloads: Value(true)}})
	if err != nil {
		t.Fatal(err)
	}
	f.clock.t = f.clock.t.Add(UploadIdleSeconds*time.Second + time.Second)
	expiry := &filesExpiry{s: f.files}
	at, ok, err := expiry.next(ctx, f.clock.t.Unix())
	if err != nil || !ok || at > f.clock.t.Unix() {
		t.Fatalf("next = %d %v %v", at, ok, err)
	}
	if err := expiry.run(ctx, f.clock.t.Unix()); err != nil {
		t.Fatal(err)
	}
	err = f.files.PutChunk(ctx, actor, created.ID, 0, ChunkBody{Body: strings.NewReader("abc"), ContentLength: 3})
	if errCode(err) != CodeUploadExpired {
		t.Errorf("chunk of an expired upload: %v", err)
	}
}

func TestFilesExpiry(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	expiring := f.upload(t, actor, "short.txt", "short", UploadOptions{ExpiresIn: Value[int64](MinFileExpirySeconds)})
	if want := f.clock.t.Unix() + MinFileExpirySeconds + models.FilePurgeDelay; expiring.PurgeAt == nil ||
		expiring.PurgeAt.Time().Unix() != want {
		t.Errorf("purge_at = %v, want %d", expiring.PurgeAt, want)
	}
	deleted := f.upload(t, actor, "deleted.txt", "deleted", UploadOptions{})
	kept := f.upload(t, actor, "kept.txt", "kept", UploadOptions{})
	if got := len(f.blobFiles(t)); got != 3 {
		t.Fatalf("%d objects after the uploads", got)
	}
	if err := f.files.DeleteFile(ctx, actor, deleted.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.GetFile(ctx, actor, deleted.ID); errCode(err) != CodeNotFound {
		t.Errorf("deleted file: %v", err)
	}

	expiry := &filesExpiry{s: f.files}
	start := f.clock.t.Unix()
	at, ok, err := expiry.next(ctx, start)
	if err != nil || !ok || at != start+FileDeleteGrace {
		t.Errorf("next = %d %v %v, want %d", at, ok, err, start+FileDeleteGrace)
	}
	f.clock.t = f.clock.t.Add(2 * time.Minute)
	if err := expiry.run(ctx, f.clock.t.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetFile(ctx, f.db, expiring.ID); err != nil {
		t.Errorf("expired file before the purge delay: %v", err)
	}
	f.clock.t = f.clock.t.Add(models.FilePurgeDelay * time.Second)
	if err := expiry.run(ctx, f.clock.t.Unix()); err != nil {
		t.Fatal(err)
	}
	// The database queues the objects with its own clock.
	if err := f.files.deleteGarbage(ctx, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{expiring.ID, deleted.ID} {
		if _, err := models.GetFile(ctx, f.db, id); err == nil {
			t.Errorf("file %d is still there", id)
		}
	}
	if _, err := f.files.GetFile(ctx, actor, kept.ID); err != nil {
		t.Errorf("kept file: %v", err)
	}
	if got := len(f.blobFiles(t)); got != 1 {
		t.Errorf("%d objects after the expiry", got)
	}
	if !slices.Contains(f.actions(t), ActionFilePurge) {
		t.Errorf("actions = %v", f.actions(t))
	}
}

// TestExhaustedFilePurge checks that a file whose last download was
// consumed is removed models.FilePurgeDelay after that download, and not
// before.
func TestExhaustedFilePurge(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	file := f.upload(t, actor, "once.txt", "once", UploadOptions{NoExpiry: Value(true), DownloadsRemaining: Value[int64](1)})
	if file.PurgeAt != nil {
		t.Errorf("purge_at of a file without expiry and with downloads left = %v", file.PurgeAt)
	}
	_, token, _ := strings.Cut(*file.ShareURL, "/s/")
	f.clock.t = f.clock.t.Add(time.Hour)
	d, err := f.files.DownloadShare(ctx, PublicRequest{Token: token, IP: netip.MustParseAddr("198.51.100.1")})
	if err != nil {
		t.Fatal(err)
	}
	d.Finish(4, true)
	d.Close()
	downloaded := f.clock.t.Unix()
	row, err := models.GetFile(ctx, f.db, file.ID)
	if err != nil || row.LastDownloadedAt == nil || *row.LastDownloadedAt != downloaded || !models.FileExhausted(&row) {
		t.Fatalf("file after the last download = %+v, %v", row, err)
	}
	if got, err := f.files.GetFile(ctx, actor, file.ID); err != nil || got.PurgeAt == nil ||
		got.PurgeAt.Time().Unix() != downloaded+models.FilePurgeDelay {
		t.Errorf("purge_at after the last download = %v, %v", got.PurgeAt, err)
	}

	expiry := &filesExpiry{s: f.files}
	at, ok, err := expiry.next(ctx, downloaded)
	if err != nil || !ok || at != downloaded+models.FilePurgeDelay {
		t.Errorf("next = %d %v %v, want %d", at, ok, err, downloaded+models.FilePurgeDelay)
	}
	f.clock.t = time.Unix(downloaded+models.FilePurgeDelay-1, 0)
	if err := expiry.run(ctx, f.clock.t.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetFile(ctx, f.db, file.ID); err != nil {
		t.Errorf("exhausted file before the purge delay: %v", err)
	}
	f.clock.t = time.Unix(downloaded+models.FilePurgeDelay, 0)
	if err := expiry.run(ctx, f.clock.t.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetFile(ctx, f.db, file.ID); err == nil {
		t.Error("exhausted file after the purge delay is still there")
	}
}

func TestListFilesAndSavedFilters(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	other := f.session(t, f.addUser(t, "other@example.test", models.RoleUser))
	for _, name := range []string{"Report 2026.pdf", "report-draft.txt"} {
		f.upload(t, actor, name, name, UploadOptions{})
	}
	f.upload(t, actor, "photo.png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", UploadOptions{})
	f.upload(t, other, "report-other.txt", "x", UploadOptions{})

	names := func(query string) []string {
		t.Helper()
		q, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		page, err := f.files.ListFiles(ctx, actor, q)
		if err != nil {
			t.Fatalf("list %q: %v", query, err)
		}
		var out []string
		for _, item := range page.Items {
			out = append(out, item.Name)
		}
		slices.Sort(out)
		return out
	}
	if got := names(""); !slices.Equal(got, []string{"Report 2026.pdf", "photo.png", "report-draft.txt"}) {
		t.Errorf("all = %v", got)
	}
	if got := names("q=REPORT"); !slices.Equal(got, []string{"Report 2026.pdf", "report-draft.txt"}) {
		t.Errorf("keyword = %v", got)
	}
	if got := names("q=report+draft"); !slices.Equal(got, []string{"report-draft.txt"}) {
		t.Errorf("two keywords = %v", got)
	}
	if got := names("type=image"); !slices.Equal(got, []string{"photo.png"}) {
		t.Errorf("type = %v", got)
	}
	if _, err := f.files.ListFiles(ctx, actor, url.Values{"scope": {"nowhere"}}); errCode(err) != CodeValidationFailed {
		t.Errorf("unknown scope: %v", err)
	}

	// The pages follow the cursor without repeating a file.
	q := url.Values{"limit": {"2"}}
	first, err := f.files.ListFiles(ctx, actor, q)
	if err != nil || len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	q.Set("cursor", *first.NextCursor)
	second, err := f.files.ListFiles(ctx, actor, q)
	if err != nil || len(second.Items) != 1 || second.NextCursor != nil || second.Items[0].ID == first.Items[0].ID {
		t.Errorf("second page = %+v, %v", second, err)
	}

	// Saved filters belong to their user.
	saved, err := f.files.CreateSavedFilter(ctx, actor, SavedFilterInput{Name: Value("Reports"), Query: Value("q=report")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.CreateSavedFilter(ctx, actor, SavedFilterInput{Name: Value("Reports"), Query: Value("q=x")}); err == nil {
		t.Error("a second filter with the same name was saved")
	}
	if _, err := f.files.UpdateSavedFilter(ctx, other, saved.ID, SavedFilterInput{Name: Value("Mine")}, ""); errCode(err) != CodeNotFound {
		t.Errorf("update by another user: %v", err)
	}
	if _, err := f.files.UpdateSavedFilter(ctx, actor, saved.ID, SavedFilterInput{Name: Value("All reports")}, ""); err != nil {
		t.Errorf("rename: %v", err)
	}
	list, err := f.files.ListSavedFilters(ctx, actor)
	if err != nil || len(list.Items) != 1 || list.Items[0].Name != "All reports" {
		t.Errorf("saved filters = %+v, %v", list, err)
	}
	if err := f.files.DeleteSavedFilter(ctx, actor, saved.ID, ""); err != nil {
		t.Errorf("delete: %v", err)
	}
}
