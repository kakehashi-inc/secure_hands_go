package workers

import (
	"net/http"

	"secure_hands/app/modules/services"
)

// handleGetMyE2EKey serves GET /api/v1/me/e2e-key.
func (c *core) handleGetMyE2EKey(w http.ResponseWriter, r *http.Request) {
	out, err := c.users.GetMyE2EKey(r.Context(), actorOf(r))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleCreateMyE2EKey serves PUT /api/v1/me/e2e-key.
func (c *core) handleCreateMyE2EKey(w http.ResponseWriter, r *http.Request) {
	var in services.UserE2EKeyCreate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.users.CreateMyE2EKey(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusCreated, out, err)
}

// handleUpdateMyE2EKey serves PATCH /api/v1/me/e2e-key.
func (c *core) handleUpdateMyE2EKey(w http.ResponseWriter, r *http.Request) {
	var in services.UserE2EKeyUpdate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.users.UpdateMyE2EKey(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleResetMyE2EKey serves DELETE /api/v1/me/e2e-key.
func (c *core) handleResetMyE2EKey(w http.ResponseWriter, r *http.Request) {
	writeNoContent(w, r, c.users.ResetMyE2EKey(r.Context(), actorOf(r)))
}

// handleListPendingShares serves GET /api/v1/me/e2e-key/pending-shares.
func (c *core) handleListPendingShares(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	cursor := q.str("cursor")
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.users.ListPendingShares(r.Context(), actorOf(r), cursor)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleGetMyGroupKeys serves GET /api/v1/me/groups/{id}/e2e-keys.
func (c *core) handleGetMyGroupKeys(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.groups.GetMyGroupKeys(r.Context(), actorOf(r), id)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleCreateMyGroupKey serves POST /api/v1/me/groups/{id}/e2e-keys.
func (c *core) handleCreateMyGroupKey(w http.ResponseWriter, r *http.Request) {
	var in services.GroupKeyCreate
	id, err := pathID(r, "id")
	if err == nil {
		err = decodeBody(r, &in)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.groups.CreateMyGroupKey(r.Context(), actorOf(r), id, in)
	writeResult(w, r, http.StatusCreated, out, err)
}

// handleShareMyGroupKey serves POST /api/v1/me/groups/{id}/e2e-key-shares.
func (c *core) handleShareMyGroupKey(w http.ResponseWriter, r *http.Request) {
	var in services.GroupKeySharesInput
	id, err := pathID(r, "id")
	if err == nil {
		err = decodeBody(r, &in)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.groups.ShareMyGroupKey(r.Context(), actorOf(r), id, in))
}

// handleGetFileE2EIndex serves GET /api/v1/files/e2e-index.
func (c *core) handleGetFileE2EIndex(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.GetFileE2EIndex(r.Context(), actorOf(r), r.URL.Query())
	writeResult(w, r, http.StatusOK, out, err)
}

// handleGetReceivedE2EIndex serves GET /api/v1/received-files/e2e-index.
func (c *core) handleGetReceivedE2EIndex(w http.ResponseWriter, r *http.Request) {
	out, err := c.files.GetReceivedE2EIndex(r.Context(), actorOf(r), r.URL.Query())
	writeResult(w, r, http.StatusOK, out, err)
}

// handleGetDetachedRequestKey serves GET
// /api/v1/received-files/{id}/request-key.
func (c *core) handleGetDetachedRequestKey(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.GetDetachedRequestKey(r.Context(), actorOf(r), id)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleGetFileRequestKeys serves GET /api/v1/file-requests/{id}/keys.
func (c *core) handleGetFileRequestKeys(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.GetFileRequestKeys(r.Context(), actorOf(r), id)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleRotateFileRequestKey serves POST /api/v1/file-requests/{id}/keys.
func (c *core) handleRotateFileRequestKey(w http.ResponseWriter, r *http.Request) {
	requestOp(func(r *http.Request, a *services.Actor, id int64, in services.RequestKeyRotate) (services.FileRequest, error) {
		return c.files.RotateFileRequestKey(r.Context(), a, id, in)
	})(w, r)
}

// handleListFileRequestKeyRecipients serves GET
// /api/v1/file-requests/{id}/key-recipients.
func (c *core) handleListFileRequestKeyRecipients(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.files.ListFileRequestKeyRecipients(r.Context(), actorOf(r), id)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleShareFileRequestKey serves POST /api/v1/file-requests/{id}/key-shares.
func (c *core) handleShareFileRequestKey(w http.ResponseWriter, r *http.Request) {
	var in services.KeySharesInput
	id, err := pathID(r, "id")
	if err == nil {
		err = decodeBody(r, &in)
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.files.ShareFileRequestKey(r.Context(), actorOf(r), id, in))
}
