package workers

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"secure_hands/app/modules/services"
)

// Request and response headers of the file request link routes.
const (
	headerAcceptance  = "X-SH-Acceptance-Token"
	headerUploader    = "X-SH-Uploader"
	headerUploadToken = "X-SH-Upload-Token"
)

// writeRequest writes the link out with its ETag, or err.
func writeRequest(w http.ResponseWriter, r *http.Request, status int, out services.FileRequest, err error) {
	if err == nil {
		setETag(w, out.RowVersion)
	}
	writeResult(w, r, status, out, err)
}

// requestOp is a link operation that takes a JSON body, answered with the
// link.
func requestOp[T any](op func(r *http.Request, a *services.Actor, id int64, in T) (services.FileRequest, error)) http.HandlerFunc {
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
		out, err := op(r, actorOf(r), id, in)
		writeRequest(w, r, http.StatusOK, out, err)
	}
}

// requestAction is a link operation without a body, answered with the
// link.
func requestAction(op func(r *http.Request, a *services.Actor, id int64) (services.FileRequest, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		out, err := op(r, actorOf(r), id)
		writeRequest(w, r, http.StatusOK, out, err)
	}
}

// memberAction is an operation on one member (user_id) or member group
// (group_id) of a link, answered with 204.
func memberAction(param string, op func(r *http.Request, a *services.Actor, id, memberID int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		var member int64
		if err == nil {
			member, err = pathID(r, param)
		}
		if err == nil {
			err = op(r, actorOf(r), id, member)
		}
		writeNoContent(w, r, err)
	}
}

// handleListFileRequests answers GET /api/v1/file-requests.
func (c *core) handleListFileRequests(w http.ResponseWriter, r *http.Request) {
	page, err := c.files.ListFileRequests(r.Context(), actorOf(r), r.URL.Query())
	writeResult(w, r, http.StatusOK, page, err)
}

// handleCreateFileRequest answers POST /api/v1/file-requests.
func (c *core) handleCreateFileRequest(w http.ResponseWriter, r *http.Request) {
	var in services.FileRequestCreate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.CreateFileRequest(r.Context(), actorOf(r), in)
	writeRequest(w, r, http.StatusCreated, out, err)
}

// handleGetFileRequest answers GET /api/v1/file-requests/{id}.
func (c *core) handleGetFileRequest(w http.ResponseWriter, r *http.Request) {
	requestAction(func(r *http.Request, a *services.Actor, id int64) (services.FileRequest, error) {
		return c.files.GetFileRequest(r.Context(), a, id)
	})(w, r)
}

// handleUpdateFileRequest answers PATCH /api/v1/file-requests/{id}.
func (c *core) handleUpdateFileRequest(w http.ResponseWriter, r *http.Request) {
	requestOp(func(r *http.Request, a *services.Actor, id int64, in services.FileRequestUpdate) (services.FileRequest, error) {
		return c.files.UpdateFileRequest(r.Context(), a, id, in, ifMatch(r))
	})(w, r)
}

// handleDeleteFileRequest answers DELETE /api/v1/file-requests/{id}: the
// query received names how to handle the received files.
func (c *core) handleDeleteFileRequest(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	q := newQueryParams(r)
	in := services.FileRequestDelete{Received: q.str("received"), AcceptE2ELoss: q.flag("accept_e2e_loss")}
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.files.DeleteFileRequest(r.Context(), actorOf(r), id, in, ifMatch(r)))
}

// handleRestoreFileRequest answers POST /api/v1/file-requests/{id}/restore.
func (c *core) handleRestoreFileRequest(w http.ResponseWriter, r *http.Request) {
	requestAction(func(r *http.Request, a *services.Actor, id int64) (services.FileRequest, error) {
		return c.files.RestoreFileRequest(r.Context(), a, id)
	})(w, r)
}

// handleRegenerateFileRequestLink answers POST
// /api/v1/file-requests/{id}/regenerate-link.
func (c *core) handleRegenerateFileRequestLink(w http.ResponseWriter, r *http.Request) {
	requestAction(func(r *http.Request, a *services.Actor, id int64) (services.FileRequest, error) {
		return c.files.RegenerateFileRequestLink(r.Context(), a, id)
	})(w, r)
}

// handleMoveFileRequestToShared answers POST
// /api/v1/file-requests/{id}/move-to-shared.
func (c *core) handleMoveFileRequestToShared(w http.ResponseWriter, r *http.Request) {
	requestOp(func(r *http.Request, a *services.Actor, id int64, in services.MoveToShared) (services.FileRequest, error) {
		return c.files.MoveFileRequestToShared(r.Context(), a, id, in)
	})(w, r)
}

// handleTransferFileRequest answers POST /api/v1/file-requests/{id}/transfer.
func (c *core) handleTransferFileRequest(w http.ResponseWriter, r *http.Request) {
	requestOp(func(r *http.Request, a *services.Actor, id int64, in services.FileRequestTransfer) (services.FileRequest, error) {
		return c.files.TransferFileRequest(r.Context(), a, id, in)
	})(w, r)
}

// handleListFileRequestMembers answers GET /api/v1/file-requests/{id}/members.
func (c *core) handleListFileRequestMembers(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.ListFileRequestMembers(r.Context(), actorOf(r), id)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleAddFileRequestMember answers POST /api/v1/file-requests/{id}/members.
func (c *core) handleAddFileRequestMember(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	var in services.FileRequestMemberAdd
	if err == nil {
		err = decodeBody(r, &in)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.AddFileRequestMember(r.Context(), actorOf(r), id, in)
	writeResult(w, r, http.StatusOK, out, err)
}

// handlePutFileRequestMember answers PUT
// /api/v1/file-requests/{id}/members/{user_id}.
func (c *core) handlePutFileRequestMember(w http.ResponseWriter, r *http.Request) {
	memberAction("user_id", func(r *http.Request, a *services.Actor, id, userID int64) error {
		return c.files.PutFileRequestMember(r.Context(), a, id, userID)
	})(w, r)
}

// handleRemoveFileRequestMember answers DELETE
// /api/v1/file-requests/{id}/members/{user_id}.
func (c *core) handleRemoveFileRequestMember(w http.ResponseWriter, r *http.Request) {
	memberAction("user_id", func(r *http.Request, a *services.Actor, id, userID int64) error {
		return c.files.RemoveFileRequestMember(r.Context(), a, id, userID)
	})(w, r)
}

// handlePutFileRequestMemberGroup answers PUT
// /api/v1/file-requests/{id}/member-groups/{group_id}.
func (c *core) handlePutFileRequestMemberGroup(w http.ResponseWriter, r *http.Request) {
	memberAction("group_id", func(r *http.Request, a *services.Actor, id, groupID int64) error {
		return c.files.PutFileRequestMemberGroup(r.Context(), a, id, groupID)
	})(w, r)
}

// handleRemoveFileRequestMemberGroup answers DELETE
// /api/v1/file-requests/{id}/member-groups/{group_id}.
func (c *core) handleRemoveFileRequestMemberGroup(w http.ResponseWriter, r *http.Request) {
	memberAction("group_id", func(r *http.Request, a *services.Actor, id, groupID int64) error {
		return c.files.RemoveFileRequestMemberGroup(r.Context(), a, id, groupID)
	})(w, r)
}

// handleListFileRequestFiles answers GET /api/v1/file-requests/{id}/files.
func (c *core) handleListFileRequestFiles(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	page, err := c.files.ListFileRequestFiles(r.Context(), actorOf(r), id, r.URL.Query())
	writeResult(w, r, http.StatusOK, page, err)
}

// handleCreateFileRequestArchive answers POST
// /api/v1/file-requests/{id}/archive.
func (c *core) handleCreateFileRequestArchive(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	var in services.ArchiveRequest
	if err == nil {
		err = decodeBody(r, &in)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	t, err := c.files.CreateFileRequestArchive(r.Context(), actorOf(r), id, in)
	writeResult(w, r, http.StatusCreated, t, err)
}

// handleListReceivedFiles answers GET /api/v1/received-files.
func (c *core) handleListReceivedFiles(w http.ResponseWriter, r *http.Request) {
	page, err := c.files.ListReceivedFiles(r.Context(), actorOf(r), r.URL.Query())
	writeResult(w, r, http.StatusOK, page, err)
}

// acceptanceCookie returns the acceptance cookie of the link with id
// holding value: linkCookie with SameSite=Strict, kept until exp (UNIX
// seconds) through Max-Age and Expires; exp 0 deletes the cookie.
func (c *core) acceptanceCookie(id int64, value string, exp int64) *http.Cookie {
	ck := c.linkCookie(services.AcceptanceCookiePrefix, id, value, -1)
	ck.SameSite = http.SameSiteStrictMode
	if exp > 0 {
		ck.MaxAge, ck.Expires = int(max(exp-timeNow().Unix(), 1)), time.Unix(exp, 0)
	}
	return ck
}

// writeAcceptance sends what a public request of a link did to its
// acceptance token: after a success, the renewed token in
// X-SH-Acceptance-Token and in the acceptance cookie; and the deletion of
// an acceptance cookie that holds a token that is not valid.
func (c *core) writeAcceptance(w http.ResponseWriter, r *http.Request, err error) {
	o := &recordOf(r).outcome
	switch {
	case o.AcceptanceStale:
		http.SetCookie(w, c.acceptanceCookie(o.FileRequestID, "", 0))
	case err == nil && o.Acceptance != "":
		w.Header().Set(headerAcceptance, o.Acceptance)
		http.SetCookie(w, c.acceptanceCookie(o.FileRequestID, o.Acceptance, o.AcceptanceExpires))
	}
}

// writePublic writes the answer of a public route of a link with what the
// request did to the acceptance token (writeAcceptance).
func (c *core) writePublic(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	c.writeAcceptance(w, r, err)
	writeResult(w, r, status, v, err)
}

// handleGetPublicRequest answers GET /api/v1/public/requests/{token}.
func (c *core) handleGetPublicRequest(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.GetPublicRequest(r.Context(), c.publicRequest(r, r.PathValue("token")))
	c.writePublic(w, r, http.StatusOK, out, err)
}

// handleUnlockPublicRequest answers POST
// /api/v1/public/requests/{token}/unlock with an acceptance token, also
// set as the acceptance cookie of the link.
func (c *core) handleUnlockPublicRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.UnlockRequest(r.Context(), c.publicRequest(r, r.PathValue("token")), in.Password)
	if err == nil {
		http.SetCookie(w, c.acceptanceCookie(out.FileRequestID, out.AcceptanceToken, out.ExpiresAt.Time().Unix()))
	}
	writeResult(w, r, http.StatusOK, out, err)
}

// handleCreatePublicUpload answers POST
// /api/v1/public/requests/{token}/uploads with 201 and the session, and
// sets the uploader cookie of the link again on every success.
func (c *core) handleCreatePublicUpload(w http.ResponseWriter, r *http.Request) {
	var in services.PublicUploadCreate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	token := r.PathValue("token")
	out, uploader, err := c.files.CreatePublicUpload(r.Context(), c.publicRequest(r, token), in)
	if err == nil {
		http.SetCookie(w, c.site.uploaderCookie(token, uploader))
	}
	c.writePublic(w, r, http.StatusCreated, out, err)
}

// handleListMyFiles answers GET /api/v1/public/requests/{token}/my-files.
func (c *core) handleListMyFiles(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.ListMyFiles(r.Context(), c.publicRequest(r, r.PathValue("token")), r.URL.Query().Get("cursor"))
	c.writePublic(w, r, http.StatusOK, out, err)
}

// handleDownloadMyFile answers GET
// /api/v1/public/requests/{token}/my-files/{id}/content as an attachment.
func (c *core) handleDownloadMyFile(w http.ResponseWriter, r *http.Request) {
	if refuseServiceWorker(w, r) {
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	d, err := c.files.DownloadMyFile(r.Context(), c.publicRequest(r, r.PathValue("token")), id)
	if err != nil {
		c.writeDeliveryError(w, r, err, false)
		return
	}
	c.sendDelivery(w, r, d, headersFileAttachment, "attachment")
}

// handleUpdateMyFile answers PATCH
// /api/v1/public/requests/{token}/my-files/{id}.
func (c *core) handleUpdateMyFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	var in services.MyFileUpdate
	if err == nil {
		err = decodeBody(r, &in)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.UpdateMyFile(r.Context(), c.publicRequest(r, r.PathValue("token")), id, in, ifMatch(r))
	c.writePublic(w, r, http.StatusOK, out, err)
}

// handleDeleteMyFile answers DELETE
// /api/v1/public/requests/{token}/my-files/{id}.
func (c *core) handleDeleteMyFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err == nil {
		err = c.files.DeleteMyFile(r.Context(), c.publicRequest(r, r.PathValue("token")), id)
	}
	c.writeAcceptance(w, r, err)
	writeNoContent(w, r, err)
}

// handleRestoreMyFile answers POST
// /api/v1/public/requests/{token}/my-files/{id}/restore.
func (c *core) handleRestoreMyFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.RestoreMyFile(r.Context(), c.publicRequest(r, r.PathValue("token")), id)
	c.writePublic(w, r, http.StatusOK, out, err)
}

// handleGetPublicUpload answers GET /api/v1/public/uploads/{id}.
func (c *core) handleGetPublicUpload(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.GetPublicUpload(r.Context(), c.publicRequest(r, ""), r.PathValue("id"),
		r.Header.Get(headerUploadToken))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleAbortPublicUpload answers DELETE /api/v1/public/uploads/{id}.
func (c *core) handleAbortPublicUpload(w http.ResponseWriter, r *http.Request) {
	writeNoContent(w, r, c.files.AbortPublicUpload(r.Context(), c.publicRequest(r, ""), r.PathValue("id"),
		r.Header.Get(headerUploadToken)))
}

// handlePutPublicChunk answers PUT /api/v1/public/uploads/{id}/chunks/{index}.
func (c *core) handlePutPublicChunk(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.ParseInt(r.PathValue("index"), 10, 64)
	if err != nil {
		writeServiceError(w, r, services.Invalid(services.Field("index", services.RuleInvalidFormat)))
		return
	}
	body, err := chunkBody(r, http.MaxBytesReader(w, r.Body, services.MaxChunkBytes))
	if err == nil {
		err = c.files.PutPublicChunk(r.Context(), c.publicRequest(r, ""), r.PathValue("id"),
			r.Header.Get(headerUploadToken), index, body)
	}
	writeNoContent(w, r, err)
}

// handleCompletePublicUpload answers POST /api/v1/public/uploads/{id}/complete:
// 201 with the new file, or 200 with the file of a completed session.
func (c *core) handleCompletePublicUpload(w http.ResponseWriter, r *http.Request) {
	out, created, err := c.files.CompletePublicUpload(r.Context(), c.publicRequest(r, ""), r.PathValue("id"),
		r.Header.Get(headerUploadToken))
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeResult(w, r, status, out, err)
}

// handleRequestPage answers GET /r/{token} with index.html: 200 for a link
// that accepts files, 404 otherwise, 429 while the IP is limited.
func (c *core) handleRequestPage(w http.ResponseWriter, r *http.Request) {
	ok, err := c.files.RequestPage(r.Context(), c.publicRequest(r, r.PathValue("token")))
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
	c.serveIndex(w, r, r.URL.Path, pageRequest, status)
}
