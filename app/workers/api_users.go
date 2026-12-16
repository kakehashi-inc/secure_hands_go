package workers

import (
	"net/http"
	"strconv"

	"secure_hands/app/modules/services"
)

// handleLookupUser serves GET /api/v1/users/lookup?email=.
func (c *core) handleLookupUser(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	email := q.str("email")
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	user, err := c.users.Lookup(r.Context(), actorOf(r), email)
	writeResult(w, r, http.StatusOK, user, err)
}

// handleListUsers serves GET /api/v1/users.
func (c *core) handleListUsers(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	query := services.UserQuery{
		Deleted: q.boolean("deleted", false), Q: q.str("q"),
		Limit:  int(q.integer("limit", services.DefaultPageLimit)),
		Cursor: q.str("cursor"), WithTotal: q.boolean("with_total", false),
	}
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	page, err := c.users.ListUsers(r.Context(), actorOf(r), query)
	writeResult(w, r, http.StatusOK, page, err)
}

// handleCreateUser serves POST /api/v1/users: 201 with the Location and the
// ETag of the new user.
func (c *core) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in services.UserCreate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	user, err := c.users.CreateUser(r.Context(), actorOf(r), in)
	if err == nil {
		w.Header().Set("Location", c.site.path("/api/v1/users/"+strconv.FormatInt(user.ID, 10)))
		setETag(w, user.RowVersion)
	}
	writeResult(w, r, http.StatusCreated, user, err)
}

// handleGetUser serves GET /api/v1/users/{id} with the ETag of the user.
func (c *core) handleGetUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	user, err := c.users.GetUser(r.Context(), actorOf(r), id)
	writeUser(w, r, user, err)
}

// handleUpdateUser serves PATCH /api/v1/users/{id}.
func (c *core) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	var in services.UserUpdate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	user, err := c.users.UpdateUser(r.Context(), actorOf(r), id, in, ifMatch(r))
	writeUser(w, r, user, err)
}

// writeUser answers r with user and its ETag, or with err.
func writeUser(w http.ResponseWriter, r *http.Request, user services.AdminUserDetail, err error) {
	if err == nil {
		setETag(w, user.RowVersion)
	}
	writeResult(w, r, http.StatusOK, user, err)
}

// handleDeleteUser serves DELETE /api/v1/users/{id}.
func (c *core) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	q := newQueryParams(r)
	in := services.UserDelete{
		Files: q.str("files"), ToUserID: q.id("to_user_id"), ToUserEmail: q.str("to_user_email"),
		ToGroupID: q.id("to_group_id"), Received: q.str("received"), AcceptE2ELoss: q.flag("accept_e2e_loss"),
	}
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.users.DeleteUser(r.Context(), actorOf(r), id, in, ifMatch(r)))
}

// handleAnonymizeUser serves POST /api/v1/users/{id}/anonymize.
func (c *core) handleAnonymizeUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	user, err := c.users.AnonymizeUser(r.Context(), actorOf(r), id)
	writeUser(w, r, user, err)
}

// handleSetUserPermissions serves PUT /api/v1/users/{id}/permissions.
func (c *core) handleSetUserPermissions(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	var in services.PermissionsInput
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	perms, err := c.users.SetPermissions(r.Context(), actorOf(r), id, in)
	writeResult(w, r, http.StatusOK, perms, err)
}

// handleReissuePassword serves POST /api/v1/users/{id}/password-reissue.
func (c *core) handleReissuePassword(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	var in services.PasswordReissue
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	password, err := c.users.ReissuePassword(r.Context(), actorOf(r), id, in)
	writeResult(w, r, http.StatusOK, password, err)
}

// handleListUserSessions serves GET /api/v1/users/{id}/sessions.
func (c *core) handleListUserSessions(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	list, err := c.users.ListUserSessions(r.Context(), actorOf(r), id)
	writeResult(w, r, http.StatusOK, list, err)
}

// handleRevokeUserSessions serves DELETE /api/v1/users/{id}/sessions.
func (c *core) handleRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	current, err := c.users.RevokeUserSessions(r.Context(), actorOf(r), id)
	c.revoked(w, r, current, err)
}

// handleSystemInfo serves GET /api/v1/system/info.
func (c *core) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	writeAPI(w, r, http.StatusOK, services.CurrentSystemInfo())
}

// handleListTimezones serves GET /api/v1/system/timezones.
func (c *core) handleListTimezones(w http.ResponseWriter, r *http.Request) {
	writeAPI(w, r, http.StatusOK, services.ListTimezones())
}

// handleSystemConfig serves GET /api/v1/system/config with the values of
// the current settings for the scheme of the public URL read at start, and
// the URL of the logo.
func (c *core) handleSystemConfig(w http.ResponseWriter, r *http.Request) {
	writeAPI(w, r, http.StatusOK,
		services.NewSystemConfig(c.settings.Snapshot(r.Context()), c.site.https, c.logoURL(r.Context())))
}
