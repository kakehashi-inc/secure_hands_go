package workers

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

// Request and response headers of the file routes.
const (
	headerUploadOptions = "X-SH-Upload-Options"
	headerUnlock        = "X-SH-Unlock"
	headerResume        = "X-SH-Resume"
	headerDigest        = "Content-Digest"
	// maxUploadOptionsBytes caps the decoded X-SH-Upload-Options.
	maxUploadOptionsBytes = 8 << 10
	// encryptedName is the download name of end-to-end encrypted content.
	encryptedName = "encrypted.bin"
)

// handleListFiles answers GET /api/v1/files.
func (c *core) handleListFiles(w http.ResponseWriter, r *http.Request) {
	page, err := c.files.ListFiles(r.Context(), actorOf(r), r.URL.Query())
	writeResult(w, r, http.StatusOK, page, err)
}

// handleGetFile answers GET /api/v1/files/{id}.
func (c *core) handleGetFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	f, err := c.files.GetFile(r.Context(), actorOf(r), id)
	c.writeFile(w, r, http.StatusOK, f, err)
}

// writeFile writes the file f with its ETag, or err.
func (c *core) writeFile(w http.ResponseWriter, r *http.Request, status int, f services.File, err error) {
	if err == nil {
		setETag(w, f.RowVersion)
	}
	writeResult(w, r, status, f, err)
}

// fileOp is a file operation that takes a JSON body.
func fileOp[T any](c *core, status int, op func(r *http.Request, a *services.Actor, id int64, in T) (services.File, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		var in T
		if err == nil {
			err = decodeBody(r, &in)
		}
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		f, err := op(r, actorOf(r), id, in)
		c.writeFile(w, r, status, f, err)
	}
}

// handleUpdateFile answers PATCH /api/v1/files/{id}.
func (c *core) handleUpdateFile(w http.ResponseWriter, r *http.Request) {
	fileOp(c, http.StatusOK, func(r *http.Request, a *services.Actor, id int64, in services.FileUpdate) (services.File, error) {
		return c.files.UpdateFile(r.Context(), a, id, in, ifMatch(r))
	})(w, r)
}

// handleDeleteFile answers DELETE /api/v1/files/{id}.
func (c *core) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err == nil {
		err = c.files.DeleteFile(r.Context(), actorOf(r), id, ifMatch(r))
	}
	writeNoContent(w, r, err)
}

// handleRestoreFile answers POST /api/v1/files/{id}/restore.
func (c *core) handleRestoreFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	f, err := c.files.RestoreFile(r.Context(), actorOf(r), id)
	c.writeFile(w, r, http.StatusOK, f, err)
}

// handleDuplicateFile answers POST /api/v1/files/{id}/duplicate.
func (c *core) handleDuplicateFile(w http.ResponseWriter, r *http.Request) {
	fileOp(c, http.StatusCreated, func(r *http.Request, a *services.Actor, id int64, in services.FileDuplicate) (services.File, error) {
		return c.files.DuplicateFile(r.Context(), a, id, in)
	})(w, r)
}

// handleReplaceFile answers POST /api/v1/files/{id}/replace.
func (c *core) handleReplaceFile(w http.ResponseWriter, r *http.Request) {
	fileOp(c, http.StatusOK, func(r *http.Request, a *services.Actor, id int64, in services.FileReplace) (services.File, error) {
		return c.files.ReplaceFile(r.Context(), a, id, in)
	})(w, r)
}

// handleTransferFile answers POST /api/v1/files/{id}/transfer.
func (c *core) handleTransferFile(w http.ResponseWriter, r *http.Request) {
	fileOp(c, http.StatusOK, func(r *http.Request, a *services.Actor, id int64, in services.FileTransfer) (services.File, error) {
		return c.files.TransferFile(r.Context(), a, id, in)
	})(w, r)
}

// handleRegenerateLinks answers POST /api/v1/files/{id}/regenerate-links.
func (c *core) handleRegenerateLinks(w http.ResponseWriter, r *http.Request) {
	fileOp(c, http.StatusOK, func(r *http.Request, a *services.Actor, id int64, in services.RegenerateLinks) (services.File, error) {
		return c.files.RegenerateLinks(r.Context(), a, id, in)
	})(w, r)
}

// handleMoveToShared answers POST /api/v1/files/{id}/move-to-shared.
func (c *core) handleMoveToShared(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	f, err := c.files.MoveToShared(r.Context(), actorOf(r), id)
	c.writeFile(w, r, http.StatusOK, f, err)
}

// handleCreateHotlink answers POST /api/v1/files/{id}/hotlink.
func (c *core) handleCreateHotlink(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	h, err := c.files.CreateHotlink(r.Context(), actorOf(r), id)
	writeResult(w, r, http.StatusOK, h, err)
}

// handleDeleteHotlink answers DELETE /api/v1/files/{id}/hotlink.
func (c *core) handleDeleteHotlink(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err == nil {
		err = c.files.DeleteHotlink(r.Context(), actorOf(r), id)
	}
	writeNoContent(w, r, err)
}

// handleBulkFiles answers POST /api/v1/files/bulk.
func (c *core) handleBulkFiles(w http.ResponseWriter, r *http.Request) {
	var in services.BulkAction
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.Bulk(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleCreateArchive answers POST /api/v1/files/archive.
func (c *core) handleCreateArchive(w http.ResponseWriter, r *http.Request) {
	var in services.ArchiveRequest
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	t, err := c.files.CreateArchive(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusCreated, t, err)
}

// handleDownloadArchive answers GET /api/v1/files/archive/{ticket}/content
// with the ZIP archive of the ticket, and HEAD with its headers alone
// without using the ticket. A failure after the headers were sent closes
// the connection.
func (c *core) handleDownloadArchive(w http.ResponseWriter, r *http.Request) {
	if refuseServiceWorker(w, r) {
		return
	}
	if r.Method == http.MethodHead {
		name, err := c.files.ArchiveName(actorOf(r), r.PathValue("ticket"))
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		c.writeArchiveHeaders(w, name)
		return
	}
	a, err := c.files.OpenArchive(r.Context(), actorOf(r), r.PathValue("ticket"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	defer a.Close()
	c.writeArchiveHeaders(w, a.Name)
	if _, err := a.WriteTo(r.Context(), w); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// writeArchiveHeaders writes the status and the headers of a ZIP archive
// named name.
func (c *core) writeArchiveHeaders(w http.ResponseWriter, name string) {
	h := w.Header()
	c.site.applyHeaders(h, headersFileAttachment)
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", security.ContentDisposition("attachment", name))
	w.WriteHeader(http.StatusOK)
}

// handleDownloadFile answers GET /api/v1/files/{id}/content.
func (c *core) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	if refuseServiceWorker(w, r) {
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	d, err := c.files.FileContent(r.Context(), actorOf(r), id, c.publicRequest(r, ""))
	if err != nil {
		c.writeDeliveryError(w, r, err, false)
		return
	}
	c.sendDelivery(w, r, d, headersFileAttachment, "attachment")
}

// handlePreviewFile answers GET /api/v1/files/{id}/preview.
func (c *core) handlePreviewFile(w http.ResponseWriter, r *http.Request) {
	if refuseServiceWorker(w, r) {
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	d, err := c.files.FilePreview(r.Context(), actorOf(r), id)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	c.sendDelivery(w, r, d, headersFileInline, "inline")
}

// handleListUploads answers GET /api/v1/uploads.
func (c *core) handleListUploads(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.ListUploads(r.Context(), actorOf(r))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleCreateUpload answers POST /api/v1/uploads.
func (c *core) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
	var in services.UploadCreate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.CreateUpload(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusCreated, out, err)
}

// handleGetUpload answers GET /api/v1/uploads/{id}.
func (c *core) handleGetUpload(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.GetUpload(r.Context(), actorOf(r), r.PathValue("id"))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleAbortUpload answers DELETE /api/v1/uploads/{id}.
func (c *core) handleAbortUpload(w http.ResponseWriter, r *http.Request) {
	writeNoContent(w, r, c.files.AbortUpload(r.Context(), actorOf(r), r.PathValue("id")))
}

// handlePutChunk answers PUT /api/v1/uploads/{id}/chunks/{index}. The body
// is read up to services.MaxChunkBytes.
func (c *core) handlePutChunk(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.ParseInt(r.PathValue("index"), 10, 64)
	if err != nil {
		writeServiceError(w, r, services.Invalid(services.Field("index", services.RuleInvalidFormat)))
		return
	}
	body, err := chunkBody(r, http.MaxBytesReader(w, r.Body, services.MaxChunkBytes))
	if err == nil {
		err = c.files.PutChunk(r.Context(), actorOf(r), r.PathValue("id"), index, body)
	}
	writeNoContent(w, r, err)
}

// chunkBody returns the body of r read through body, with its declared
// length and the SHA-256 of its Content-Digest.
func chunkBody(r *http.Request, body io.Reader) (services.ChunkBody, error) {
	sum, err := contentDigest(r.Header.Get(headerDigest))
	return services.ChunkBody{Body: body, ContentLength: r.ContentLength, SHA256: sum}, err
}

// contentDigest returns the SHA-256 of a Content-Digest header (RFC 9530),
// nil when the header is empty or has no sha-256 member.
func contentDigest(h string) ([]byte, error) {
	for member := range strings.SplitSeq(h, ",") {
		name, value, ok := strings.Cut(strings.TrimSpace(member), "=")
		if !ok || strings.ToLower(strings.TrimSpace(name)) != "sha-256" {
			continue
		}
		value = strings.TrimSpace(value)
		raw, ok := strings.CutPrefix(value, ":")
		if ok {
			raw, ok = strings.CutSuffix(raw, ":")
		}
		sum, err := base64.StdEncoding.DecodeString(raw)
		if !ok || err != nil || len(sum) != 32 {
			return nil, services.Invalid(services.Field(headerDigest, services.RuleInvalidFormat))
		}
		return sum, nil
	}
	return nil, nil
}

// handleCompleteUpload answers POST /api/v1/uploads/{id}/complete: 201 with
// the new file, or 200 with the file of a completed session.
func (c *core) handleCompleteUpload(w http.ResponseWriter, r *http.Request) {
	f, created, err := c.files.CompleteUpload(r.Context(), actorOf(r), r.PathValue("id"))
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.writeFile(w, r, status, f, err)
}

// handleUploadFile answers POST /api/v1/files: the body is the whole file
// and X-SH-Upload-Options its options.
func (c *core) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	opts, err := uploadOptions(r.Header.Get(headerUploadOptions))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	body, err := chunkBody(r, r.Body)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	f, err := c.files.UploadFile(r.Context(), actorOf(r), opts, r.ContentLength, body)
	c.writeFile(w, r, http.StatusCreated, f, err)
}

// uploadOptions reads the X-SH-Upload-Options header: base64url of a JSON
// object of at most maxUploadOptionsBytes.
func uploadOptions(h string) (services.UploadOptions, error) {
	var opts services.UploadOptions
	if h == "" {
		return opts, services.Invalid(services.Field(headerUploadOptions, services.RuleRequired))
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(h, "="))
	if err != nil || len(raw) > maxUploadOptionsBytes {
		return opts, services.Invalid(services.Field(headerUploadOptions, services.RuleInvalidFormat))
	}
	if err := json.UnmarshalRead(bytes.NewReader(raw), &opts, json.RejectUnknownMembers(true)); err != nil {
		return opts, services.BadRequest("invalid " + headerUploadOptions + ": " + err.Error())
	}
	return opts, nil
}

// handleListSavedFilters answers GET /api/v1/me/saved-filters.
func (c *core) handleListSavedFilters(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.ListSavedFilters(r.Context(), actorOf(r))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleCreateSavedFilter answers POST /api/v1/me/saved-filters.
func (c *core) handleCreateSavedFilter(w http.ResponseWriter, r *http.Request) {
	var in services.SavedFilterInput
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.CreateSavedFilter(r.Context(), actorOf(r), in)
	if err == nil {
		setETag(w, out.RowVersion)
	}
	writeResult(w, r, http.StatusCreated, out, err)
}

// handleUpdateSavedFilter answers PATCH /api/v1/me/saved-filters/{id}.
func (c *core) handleUpdateSavedFilter(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	var in services.SavedFilterInput
	if err == nil {
		err = decodeBody(r, &in)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.UpdateSavedFilter(r.Context(), actorOf(r), id, in, ifMatch(r))
	if err == nil {
		setETag(w, out.RowVersion)
	}
	writeResult(w, r, http.StatusOK, out, err)
}

// handleDeleteSavedFilter answers DELETE /api/v1/me/saved-filters/{id}.
func (c *core) handleDeleteSavedFilter(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err == nil {
		err = c.files.DeleteSavedFilter(r.Context(), actorOf(r), id, ifMatch(r))
	}
	writeNoContent(w, r, err)
}

// publicRequest returns the public request of r for the link token: the
// uploader token is the X-SH-Uploader header, else the uploader cookie of
// the token.
func (c *core) publicRequest(r *http.Request, token string) services.PublicRequest {
	rec := recordOf(r)
	cookie := func(name string) string {
		if ck, err := r.Cookie(name); err == nil {
			return ck.Value
		}
		return ""
	}
	uploader := r.Header.Get(headerUploader)
	if uploader == "" && token != "" {
		uploader = cookie(c.site.uploaderCookieName(token))
	}
	return services.PublicRequest{
		Token: token, IP: rec.ip, UserAgent: r.UserAgent(), Unlock: r.Header.Get(headerUnlock),
		Resume: r.Header.Get(headerResume), Acceptance: r.Header.Get(headerAcceptance), Uploader: uploader,
		Browser: acceptsHTML(r), Head: r.Method == http.MethodHead,
		Range: r.Header.Get("Range"), IfRange: r.Header.Get("If-Range"), Cookie: cookie, Outcome: &rec.outcome,
	}
}

// acceptsHTML reports whether the Accept header of r names text/html.
func acceptsHTML(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept"), ",") {
		mt, _, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(mt), "text/html") {
			return true
		}
	}
	return false
}

// handleGetPublicShare answers GET /api/v1/public/shares/{token}.
func (c *core) handleGetPublicShare(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.GetPublicShare(r.Context(), c.publicRequest(r, r.PathValue("token")))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleUnlockPublicShare answers POST /api/v1/public/shares/{token}/unlock
// with the unlock token, also set as a cookie.
func (c *core) handleUnlockPublicShare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.UnlockShare(r.Context(), c.publicRequest(r, r.PathValue("token")), in.Password)
	if err == nil {
		http.SetCookie(w, c.linkCookie(services.UnlockCookiePrefix, out.FileID, out.UnlockToken, services.UnlockTokenSeconds))
	}
	writeResult(w, r, http.StatusOK, out, err)
}

// linkCookie returns the cookie of prefix for the file or file request link
// with id (services.Files.CookieName): HttpOnly, SameSite=Lax, on the base
// path, Secure over HTTPS.
func (c *core) linkCookie(prefix string, id int64, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: c.files.CookieName(prefix, id), Value: value, Path: c.site.basePath + "/", MaxAge: maxAge,
		Secure: c.site.https, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
}

// handleSharePage answers GET /s/{token} with index.html: 200 for a usable
// file, 404 otherwise, 429 while the IP is limited.
func (c *core) handleSharePage(w http.ResponseWriter, r *http.Request) {
	ok, err := c.files.SharePage(r.Context(), c.publicRequest(r, r.PathValue("token")))
	status := http.StatusOK
	var se *services.Error
	switch {
	case errors.As(err, &se) && se.Code == services.CodeRateLimited:
		w.Header().Set("Retry-After", strconv.Itoa(se.RetryAfter))
		status = http.StatusTooManyRequests
	case err != nil:
		writeServiceError(w, r, err)
		return
	case !ok:
		status = http.StatusNotFound
	}
	c.serveIndex(w, r, r.URL.Path, pageShare, status)
}

// handleDirectDownload answers GET and HEAD /dl/{token}. A browser is sent
// to the download page (303) for a file that is locked, not usable or
// end-to-end encrypted; other clients get JSON errors. A file delivered by
// redirect is answered with 302 to its presigned URL, not stored by caches
// and without a Referer for the storage.
func (c *core) handleDirectDownload(w http.ResponseWriter, r *http.Request) {
	if refuseServiceWorker(w, r) {
		return
	}
	token := r.PathValue("token")
	req := c.publicRequest(r, token)
	d, err := c.files.DownloadShare(r.Context(), req)
	if err != nil {
		var se *services.Error
		redirect := errors.Is(err, services.ErrShareRedirect) || errors.Is(err, services.ErrPasswordRequired) ||
			errors.Is(err, services.ErrNotFound)
		if req.Browser && redirect && !(errors.As(err, &se) && se.Code == services.CodeRateLimited) {
			http.Redirect(w, r, "/s/"+token, http.StatusSeeOther)
			return
		}
		c.writeDeliveryError(w, r, err, false)
		return
	}
	if d.Resume != "" {
		http.SetCookie(w, c.linkCookie(services.ResumeCookiePrefix, d.File.ID, d.Resume, services.ResumeTokenSeconds))
		w.Header().Set(headerResume, d.Resume)
	}
	if d.Redirect != "" {
		d.Close()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, d.Redirect, http.StatusFound)
		return
	}
	c.sendDelivery(w, r, d, headersFileAttachment, "attachment")
}

// handleHotlink answers GET and HEAD /i/{token}: the file inline, or the
// fixed SVG with 404 for any failure about the file and 429 for the limits.
func (c *core) handleHotlink(w http.ResponseWriter, r *http.Request) {
	if refuseServiceWorker(w, r) {
		return
	}
	d, err := c.files.Hotlink(r.Context(), c.publicRequest(r, r.PathValue("token")))
	if err != nil {
		c.writeDeliveryError(w, r, err, true)
		return
	}
	c.sendDelivery(w, r, d, headersFileHotlink, "inline")
}

// brokenImageSVG is the image of a hotlink that cannot be served: a grey
// square with a broken picture, without text.
const brokenImageSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64">` +
	`<rect width="64" height="64" fill="#e0e0e0"/>` +
	`<path d="M18 20h28v24H18z" fill="none" stroke="#9e9e9e" stroke-width="3"/>` +
	`<path d="M18 38l8-8 6 6 4-4 10 10" fill="none" stroke="#9e9e9e" stroke-width="3"/>` +
	`<path d="M40 16l-12 32" stroke="#e0e0e0" stroke-width="4"/></svg>`

// writeDeliveryError answers a failed delivery: 416 with Content-Range for
// a range outside the file (no body for a hotlink), the fixed SVG for a
// hotlink, and the JSON error otherwise.
func (c *core) writeDeliveryError(w http.ResponseWriter, r *http.Request, err error, hotlink bool) {
	var re *services.RangeError
	if errors.As(err, &re) {
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(re.Size, 10))
		if hotlink {
			c.site.applyHeaders(w.Header(), headersFileHotlink)
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		writeServiceError(w, r, re.Answer)
		return
	}
	if !hotlink {
		writeServiceError(w, r, err)
		return
	}
	status := http.StatusNotFound
	var se *services.Error
	if errors.As(err, &se) && (se.Code == services.CodeRateLimited || se.Code == services.CodeConcurrencyLimited) {
		status = http.StatusTooManyRequests
		if se.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(se.RetryAfter))
		}
	} else if !errors.Is(err, services.ErrNotFound) {
		writeServiceError(w, r, err)
		return
	}
	h := w.Header()
	c.site.applyHeaders(h, headersFileHotlink)
	h.Set("Cache-Control", cacheNoStore)
	h.Set("Content-Type", "image/svg+xml")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, brokenImageSVG)
	}
}

// refuseServiceWorker answers 403 without a body to a request made for a
// Service Worker script, and reports whether it did.
func refuseServiceWorker(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Service-Worker") != "script" {
		return false
	}
	w.WriteHeader(http.StatusForbidden)
	return true
}

// sendDelivery sends the content of d with the headers of kind: the whole
// file (200) or its range (206), named for disposition. The transfer is
// recorded when it ends; an error after the headers closes the
// connection.
func (c *core) sendDelivery(w http.ResponseWriter, r *http.Request, d *services.Delivery, kind headerKind, disposition string) {
	defer d.Close()
	h := w.Header()
	c.site.applyHeaders(h, kind)
	if kind == headersFileHotlink && d.MaxAge > 0 {
		h.Set("Cache-Control", "public, max-age="+strconv.FormatInt(d.MaxAge, 10))
	}
	name := d.File.Name
	if d.File.E2EMeta != nil {
		name = encryptedName
	}
	h.Set("Content-Type", d.ContentType)
	h.Set("Content-Disposition", security.ContentDisposition(disposition, name))
	h.Set("ETag", d.ETag)
	h.Set("Accept-Ranges", "bytes")
	size := d.File.SizeBytes
	length := max(0, d.Range.End-d.Range.Start+1)
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	status := http.StatusOK
	if d.Range.Partial {
		status = http.StatusPartialContent
		h.Set("Content-Range", "bytes "+strconv.FormatInt(d.Range.Start, 10)+"-"+
			strconv.FormatInt(d.Range.End, 10)+"/"+strconv.FormatInt(size, 10))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	n, err := io.Copy(w, io.NewSectionReader(d.Object, d.Range.Start, length))
	d.Finish(n, err == nil && n == length)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
}
