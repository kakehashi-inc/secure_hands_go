package workers

import (
	"net/http"
	"strconv"

	"secure_hands/app/modules/services"
)

// handleListAPIKeys serves GET /api/v1/api-keys.
func (c *core) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	query := services.APIKeyQuery{
		UserID: q.id("user_id"), UserEmail: q.str("user_email"), All: q.flag("all"),
		Limit:  int(q.integer("limit", services.DefaultPageLimit)),
		Cursor: q.str("cursor"), WithTotal: q.boolean("with_total", false),
	}
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	page, err := c.keys.List(r.Context(), actorOf(r), query)
	writeResult(w, r, http.StatusOK, page, err)
}

// handleCreateAPIKey serves POST /api/v1/api-keys: 201 with the Location and
// the ETag of the new key.
func (c *core) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var in services.APIKeyCreate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	key, err := c.keys.Create(r.Context(), actorOf(r), in)
	if err == nil {
		w.Header().Set("Location", c.site.path("/api/v1/api-keys/"+strconv.FormatInt(key.ID, 10)))
		setETag(w, key.RowVersion)
	}
	writeResult(w, r, http.StatusCreated, key, err)
}

// handleGetAPIKey serves GET /api/v1/api-keys/{id} with the ETag of the key.
func (c *core) handleGetAPIKey(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	key, err := c.keys.Get(r.Context(), actorOf(r), id)
	writeAPIKey(w, r, key, err)
}

// handleUpdateAPIKey serves PATCH /api/v1/api-keys/{id}.
func (c *core) handleUpdateAPIKey(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	var in services.APIKeyUpdate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	key, err := c.keys.Update(r.Context(), actorOf(r), id, in, ifMatch(r))
	writeAPIKey(w, r, key, err)
}

// handleRevokeAPIKey serves POST /api/v1/api-keys/{id}/revoke.
func (c *core) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	key, err := c.keys.Revoke(r.Context(), actorOf(r), id)
	writeAPIKey(w, r, key, err)
}

// handleDeleteAPIKey serves DELETE /api/v1/api-keys/{id}.
func (c *core) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.keys.Delete(r.Context(), actorOf(r), id, ifMatch(r)))
}

// writeAPIKey answers r with key and its ETag, or with err.
func writeAPIKey(w http.ResponseWriter, r *http.Request, key services.APIKey, err error) {
	if err == nil {
		setETag(w, key.RowVersion)
	}
	writeResult(w, r, http.StatusOK, key, err)
}
