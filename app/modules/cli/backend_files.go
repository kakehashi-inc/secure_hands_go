package cli

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/storage"
)

// completeWait bounds the wait for the answer of a completion: the server
// finishes the file within services.UploadCompleteTimeout and answers
// after it.
const completeWait = 130 * time.Second

// uploadBackend is the part of a Backend that sends a file in chunks
// through an upload session.
type uploadBackend interface {
	CreateUpload(ctx context.Context, in services.UploadCreate) (services.UploadCreated, error)
	// PutChunk sends the chunk index of the session id: length bytes of
	// body whose SHA-256 is sum.
	PutChunk(ctx context.Context, id string, index int64, body io.Reader, length int64, sum []byte) error
	CompleteUpload(ctx context.Context, id string) (services.File, error)
	GetUpload(ctx context.Context, id string) (services.UploadSession, error)
	AbortUpload(ctx context.Context, id string) error
}

// fileContent is the content of a file read from an offset.
type fileContent struct {
	Body io.ReadCloser
	// Start is the offset of the first byte of Body: the offset asked
	// for, or 0 when the whole content is sent.
	Start int64
	// Size is the size of the whole file.
	Size int64
	// ETag identifies the content, for the next range.
	ETag string
	// Resume is the resume permit of a counted public download; "" for
	// none.
	Resume string
}

// fileOps returns the file operations of the local backend, opening the
// storage of the data directory on the first call.
func (b *LocalBackend) fileOps() (*services.Files, error) {
	if b.files == nil {
		store, err := storage.OpenLocal(b.dataDir)
		if err != nil {
			return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot open the storage of %s: %v", b.dataDir, err)
		}
		b.store = store
		b.files = services.NewFiles(b.users, store, b.keyring)
	}
	return b.files, nil
}

// withFiles runs fn with the file operations of b.
func withFiles[T any](b *LocalBackend, fn func(*services.Files) (T, error)) (T, error) {
	f, err := b.fileOps()
	if err != nil {
		var zero T
		return zero, err
	}
	return fn(f)
}

// changeFiles runs fn, a writing operation, with the file operations of b.
func changeFiles[T any](b *LocalBackend, fn func(*services.Files) (T, error)) (T, error) {
	out, err := withFiles(b, fn)
	return out, b.wrote(err)
}

func (b *LocalBackend) ListFiles(ctx context.Context, query url.Values) (services.FilePage, error) {
	return withFiles(b, func(f *services.Files) (services.FilePage, error) { return f.ListFiles(ctx, b.actor, query) })
}

func (b *LocalBackend) GetFile(ctx context.Context, id int64) (services.File, error) {
	return withFiles(b, func(f *services.Files) (services.File, error) { return f.GetFile(ctx, b.actor, id) })
}

func (b *LocalBackend) UpdateFile(ctx context.Context, id int64, in services.FileUpdate) (services.File, error) {
	return changeFiles(b, func(f *services.Files) (services.File, error) { return f.UpdateFile(ctx, b.actor, id, in, "") })
}

func (b *LocalBackend) DuplicateFile(ctx context.Context, id int64, in services.FileDuplicate) (services.File, error) {
	return changeFiles(b, func(f *services.Files) (services.File, error) { return f.DuplicateFile(ctx, b.actor, id, in) })
}

func (b *LocalBackend) ReplaceFile(ctx context.Context, id int64, in services.FileReplace) (services.File, error) {
	return changeFiles(b, func(f *services.Files) (services.File, error) { return f.ReplaceFile(ctx, b.actor, id, in) })
}

func (b *LocalBackend) TransferFile(ctx context.Context, id int64, in services.FileTransfer) (services.File, error) {
	return changeFiles(b, func(f *services.Files) (services.File, error) { return f.TransferFile(ctx, b.actor, id, in) })
}

func (b *LocalBackend) RegenerateLinks(ctx context.Context, id int64, in services.RegenerateLinks) (services.File, error) {
	return changeFiles(b, func(f *services.Files) (services.File, error) { return f.RegenerateLinks(ctx, b.actor, id, in) })
}

func (b *LocalBackend) CreateHotlink(ctx context.Context, id int64) (services.Hotlink, error) {
	return changeFiles(b, func(f *services.Files) (services.Hotlink, error) { return f.CreateHotlink(ctx, b.actor, id) })
}

func (b *LocalBackend) DeleteHotlink(ctx context.Context, id int64) error {
	_, err := changeFiles(b, func(f *services.Files) (struct{}, error) { return struct{}{}, f.DeleteHotlink(ctx, b.actor, id) })
	return err
}

func (b *LocalBackend) BulkFiles(ctx context.Context, in services.BulkAction) (services.BulkResult, error) {
	return changeFiles(b, func(f *services.Files) (services.BulkResult, error) { return f.Bulk(ctx, b.actor, in) })
}

// OpenFileContent opens the content through the operation of GET
// /files/{id}/content, which consumes no download.
func (b *LocalBackend) OpenFileContent(ctx context.Context, id, offset int64, etag string) (*fileContent, error) {
	f, err := b.fileOps()
	if err != nil {
		return nil, err
	}
	req := services.PublicRequest{IfRange: etag}
	if offset > 0 {
		req.Range = "bytes=" + strconv.FormatInt(offset, 10) + "-"
	}
	d, err := f.FileContent(ctx, b.actor, id, req)
	if err != nil {
		return nil, err
	}
	length := max(0, d.Range.End-d.Range.Start+1)
	return &fileContent{
		Body:  &deliveryReader{r: io.NewSectionReader(d.Object, d.Range.Start, length), d: d, want: length},
		Start: d.Range.Start, Size: d.File.SizeBytes, ETag: d.ETag,
	}, nil
}

// ZipFiles writes the archive through the operation of the local mode,
// which needs no ticket.
func (b *LocalBackend) ZipFiles(ctx context.Context, ids []int64, w io.Writer) (int64, error) {
	f, err := b.fileOps()
	if err != nil {
		return 0, err
	}
	a, err := f.LocalArchive(ctx, b.actor, ids)
	if err != nil {
		return 0, err
	}
	defer a.Close()
	_, err = a.WriteTo(ctx, w)
	return a.Files(), err
}

// deliveryReader reads a delivery of the local mode and records the
// transfer when it is closed.
type deliveryReader struct {
	r    io.Reader
	d    *services.Delivery
	want int64
	sent int64
}

// Read reads the content.
func (r *deliveryReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.sent += int64(n)
	return n, err
}

// Close records the bytes read and closes the delivery.
func (r *deliveryReader) Close() error {
	r.d.Finish(r.sent, r.sent == r.want)
	r.d.Close()
	return nil
}

func (b *LocalBackend) CreateUpload(ctx context.Context, in services.UploadCreate) (services.UploadCreated, error) {
	return changeFiles(b, func(f *services.Files) (services.UploadCreated, error) { return f.CreateUpload(ctx, b.actor, in) })
}

func (b *LocalBackend) PutChunk(ctx context.Context, id string, index int64, body io.Reader, length int64, sum []byte) error {
	_, err := withFiles(b, func(f *services.Files) (struct{}, error) {
		return struct{}{}, f.PutChunk(ctx, b.actor, id, index, services.ChunkBody{Body: body, ContentLength: length, SHA256: sum})
	})
	return err
}

func (b *LocalBackend) CompleteUpload(ctx context.Context, id string) (services.File, error) {
	return changeFiles(b, func(f *services.Files) (services.File, error) {
		out, _, err := f.CompleteUpload(ctx, b.actor, id)
		return out, err
	})
}

func (b *LocalBackend) GetUpload(ctx context.Context, id string) (services.UploadSession, error) {
	return withFiles(b, func(f *services.Files) (services.UploadSession, error) { return f.GetUpload(ctx, b.actor, id) })
}

func (b *LocalBackend) AbortUpload(ctx context.Context, id string) error {
	_, err := changeFiles(b, func(f *services.Files) (struct{}, error) { return struct{}{}, f.AbortUpload(ctx, b.actor, id) })
	return err
}

func (b *RemoteBackend) ListFiles(ctx context.Context, query url.Values) (services.FilePage, error) {
	var page services.FilePage
	err := b.get(ctx, "/files", query, &page)
	return page, err
}

func (b *RemoteBackend) GetFile(ctx context.Context, id int64) (services.File, error) {
	var f services.File
	err := b.get(ctx, idPath("/files", id, ""), nil, &f)
	return f, err
}

// fileCall sends a request on the file with id that answers a file.
func (b *RemoteBackend) fileCall(ctx context.Context, method string, id int64, suffix string, body any) (services.File, error) {
	var f services.File
	_, err := b.do(ctx, client.Request{Method: method, Path: idPath("/files", id, suffix), Body: body}, &f)
	return f, err
}

func (b *RemoteBackend) UpdateFile(ctx context.Context, id int64, in services.FileUpdate) (services.File, error) {
	return b.fileCall(ctx, http.MethodPatch, id, "", &in)
}

func (b *RemoteBackend) DuplicateFile(ctx context.Context, id int64, in services.FileDuplicate) (services.File, error) {
	return b.fileCall(ctx, http.MethodPost, id, "/duplicate", &in)
}

func (b *RemoteBackend) ReplaceFile(ctx context.Context, id int64, in services.FileReplace) (services.File, error) {
	return b.fileCall(ctx, http.MethodPost, id, "/replace", &in)
}

func (b *RemoteBackend) TransferFile(ctx context.Context, id int64, in services.FileTransfer) (services.File, error) {
	return b.fileCall(ctx, http.MethodPost, id, "/transfer", &in)
}

func (b *RemoteBackend) RegenerateLinks(ctx context.Context, id int64, in services.RegenerateLinks) (services.File, error) {
	return b.fileCall(ctx, http.MethodPost, id, "/regenerate-links", &in)
}

func (b *RemoteBackend) CreateHotlink(ctx context.Context, id int64) (services.Hotlink, error) {
	var h services.Hotlink
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: idPath("/files", id, "/hotlink")}, &h)
	return h, err
}

func (b *RemoteBackend) DeleteHotlink(ctx context.Context, id int64) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: idPath("/files", id, "/hotlink")}, nil)
	return err
}

func (b *RemoteBackend) BulkFiles(ctx context.Context, in services.BulkAction) (services.BulkResult, error) {
	var out services.BulkResult
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: "/files/bulk", Body: &in}, &out)
	return out, err
}

// OpenFileContent opens GET /files/{id}/content, which consumes no
// download.
func (b *RemoteBackend) OpenFileContent(ctx context.Context, id, offset int64, etag string) (*fileContent, error) {
	return openRange(ctx, b.client, client.Request{Method: http.MethodGet, Path: idPath("/files", id, "/content")}, offset, etag)
}

// openRange sends req, a GET of content, asking for the bytes from offset
// when it is not 0 (with If-Range etag), and returns the content of the
// answer: the range (206) or the whole content (200).
func openRange(ctx context.Context, c *client.Client, req client.Request, offset int64, etag string) (*fileContent, error) {
	if req.Header == nil {
		req.Header = http.Header{}
	}
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
		if etag != "" {
			req.Header.Set("If-Range", etag)
		}
	}
	s, err := c.Stream(ctx, req)
	if err != nil {
		return nil, err
	}
	out := &fileContent{Body: s.Body, Size: s.ContentLength, ETag: s.Header.Get("ETag"), Resume: s.Header.Get("X-SH-Resume")}
	if s.Status == http.StatusPartialContent {
		start, size, ok := parseContentRange(s.Header.Get("Content-Range"))
		if !ok {
			s.Body.Close()
			return nil, modules.NewExitError(modules.ExitExec, "the server sent a range that cannot be read")
		}
		out.Start, out.Size = start, size
	}
	return out, nil
}

// parseContentRange reads "bytes START-END/SIZE".
func parseContentRange(h string) (start, size int64, ok bool) {
	rest, found := strings.CutPrefix(h, "bytes ")
	if !found {
		return 0, 0, false
	}
	span, total, found := strings.Cut(rest, "/")
	first, _, found2 := strings.Cut(span, "-")
	if !found || !found2 {
		return 0, 0, false
	}
	start, err1 := strconv.ParseInt(first, 10, 64)
	size, err2 := strconv.ParseInt(total, 10, 64)
	return start, size, err1 == nil && err2 == nil && start >= 0 && start < size
}

// uploadPath returns the path of the upload session id with suffix.
func uploadPath(id, suffix string) string {
	return "/uploads/" + url.PathEscape(id) + suffix
}

func (b *RemoteBackend) CreateUpload(ctx context.Context, in services.UploadCreate) (services.UploadCreated, error) {
	var out services.UploadCreated
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: "/uploads", Body: &in}, &out)
	return out, err
}

func (b *RemoteBackend) PutChunk(ctx context.Context, id string, index int64, body io.Reader, length int64, sum []byte) error {
	req := client.Request{
		Method: http.MethodPut, Path: uploadPath(id, "/chunks/"+strconv.FormatInt(index, 10)),
		Raw: body, RawLength: length,
		Header: http.Header{"Content-Digest": {"sha-256=:" + base64.StdEncoding.EncodeToString(sum) + ":"}},
	}
	_, err := b.do(ctx, req, nil)
	return err
}

// CompleteUpload waits up to completeWait for the answer.
func (b *RemoteBackend) CompleteUpload(ctx context.Context, id string) (services.File, error) {
	ctx, cancel := context.WithTimeout(ctx, completeWait)
	defer cancel()
	var f services.File
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: uploadPath(id, "/complete")}, &f)
	return f, err
}

func (b *RemoteBackend) GetUpload(ctx context.Context, id string) (services.UploadSession, error) {
	var out services.UploadSession
	err := b.get(ctx, uploadPath(id, ""), nil, &out)
	return out, err
}

func (b *RemoteBackend) AbortUpload(ctx context.Context, id string) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: uploadPath(id, "")}, nil)
	return err
}

// ListUploads lists the open and completing upload sessions of the key
// owner.
func (b *RemoteBackend) ListUploads(ctx context.Context) (services.UploadSessionList, error) {
	var out services.UploadSessionList
	err := b.get(ctx, "/uploads", nil, &out)
	return out, err
}

// ZipFiles asks for the ticket of the archive (POST /files/archive), then
// copies the archive of the ticket to w.
func (b *RemoteBackend) ZipFiles(ctx context.Context, ids []int64, w io.Writer) (int64, error) {
	in := services.ArchiveRequest{FileIDs: services.Value(ids)}
	var ticket services.ArchiveTicket
	if _, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: "/files/archive", Body: &in}, &ticket); err != nil {
		return 0, err
	}
	s, err := b.client.Stream(ctx, client.Request{Method: http.MethodGet,
		Path: "/files/archive/" + url.PathEscape(ticket.Ticket) + "/content"})
	if err != nil {
		return 0, err
	}
	defer s.Body.Close()
	_, err = io.Copy(w, s.Body)
	return ticket.Files, err
}

// ListSavedFilters lists the saved filters of the key owner.
func (b *RemoteBackend) ListSavedFilters(ctx context.Context) (services.SavedFilterList, error) {
	var out services.SavedFilterList
	err := b.get(ctx, "/me/saved-filters", nil, &out)
	return out, err
}

// CreateSavedFilter saves a filter.
func (b *RemoteBackend) CreateSavedFilter(ctx context.Context, in services.SavedFilterInput) (services.SavedFilter, error) {
	var out services.SavedFilter
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: "/me/saved-filters", Body: &in}, &out)
	return out, err
}

// UpdateSavedFilter changes the saved filter with id whose ETag is etag.
func (b *RemoteBackend) UpdateSavedFilter(ctx context.Context, id int64, in services.SavedFilterInput, etag string) (services.SavedFilter, error) {
	var out services.SavedFilter
	_, err := b.do(ctx, client.Request{Method: http.MethodPatch, Path: idPath("/me/saved-filters", id, ""), Body: &in, IfMatch: etag}, &out)
	return out, err
}

// DeleteSavedFilter deletes the saved filter with id whose ETag is etag.
func (b *RemoteBackend) DeleteSavedFilter(ctx context.Context, id int64, etag string) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: idPath("/me/saved-filters", id, ""), IfMatch: etag}, nil)
	return err
}
