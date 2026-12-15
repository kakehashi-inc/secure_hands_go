package workers

import (
	"net/http"

	"secure_hands/app/modules/services"
)

// handleListStorage serves GET /api/v1/system/storage.
func (c *core) handleListStorage(w http.ResponseWriter, r *http.Request) {
	out, err := c.storages.Status(r.Context(), actorOf(r))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleSetStorageTarget serves PUT /api/v1/system/storage.
func (c *core) handleSetStorageTarget(w http.ResponseWriter, r *http.Request) {
	var in services.StorageTarget
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.storages.Set(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleTestStorage serves POST /api/v1/system/storage/test.
func (c *core) handleTestStorage(w http.ResponseWriter, r *http.Request) {
	var in services.StorageTarget
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.storages.Test(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleUpdateStorage serves PATCH /api/v1/system/storage/{id}.
func (c *core) handleUpdateStorage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	var in services.StorageUpdate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.storages.Update(r.Context(), actorOf(r), id, in)
	writeResult(w, r, http.StatusOK, out, err)
}
