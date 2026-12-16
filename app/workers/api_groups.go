package workers

import (
	"net/http"
	"strconv"

	"secure_hands/app/modules/services"
)

// handleLookupGroup serves GET /api/v1/groups/lookup?name=.
func (c *core) handleLookupGroup(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	name := q.str("name")
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	group, err := c.groups.LookupGroup(r.Context(), actorOf(r), name)
	writeResult(w, r, http.StatusOK, group, err)
}

// handleListGroups serves GET /api/v1/groups.
func (c *core) handleListGroups(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	query := services.GroupQuery{
		Deleted: q.boolean("deleted", false), Q: q.str("q"),
		Limit:  int(q.integer("limit", services.DefaultPageLimit)),
		Cursor: q.str("cursor"), WithTotal: q.boolean("with_total", false),
	}
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	page, err := c.groups.ListGroups(r.Context(), actorOf(r), query)
	writeResult(w, r, http.StatusOK, page, err)
}

// handleCreateGroup serves POST /api/v1/groups: 201 with the Location and
// the ETag of the new group.
func (c *core) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in services.GroupCreate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	group, err := c.groups.CreateGroup(r.Context(), actorOf(r), in)
	if err == nil {
		w.Header().Set("Location", c.site.path("/api/v1/groups/"+strconv.FormatInt(group.ID, 10)))
		setETag(w, group.RowVersion)
	}
	writeResult(w, r, http.StatusCreated, group, err)
}

// handleGetGroup serves GET /api/v1/groups/{id} with the ETag of the group.
func (c *core) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	group, err := c.groups.GetGroup(r.Context(), actorOf(r), id)
	writeGroup(w, r, group, err)
}

// handleUpdateGroup serves PATCH /api/v1/groups/{id}.
func (c *core) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	var in services.GroupUpdate
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	group, err := c.groups.UpdateGroup(r.Context(), actorOf(r), id, in, ifMatch(r))
	writeGroup(w, r, group, err)
}

// writeGroup answers r with group and its ETag, or with err.
func writeGroup(w http.ResponseWriter, r *http.Request, group services.GroupDetail, err error) {
	if err == nil {
		setETag(w, group.RowVersion)
	}
	writeResult(w, r, http.StatusOK, group, err)
}

// handleDeleteGroup serves DELETE /api/v1/groups/{id}.
func (c *core) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	q := newQueryParams(r)
	in := services.GroupDelete{
		Items: q.str("items"), ToUserID: q.id("to_user_id"), ToUserEmail: q.str("to_user_email"),
		ToGroupID: q.id("to_group_id"), Received: q.str("received"), AcceptE2ELoss: q.flag("accept_e2e_loss"),
	}
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.groups.DeleteGroup(r.Context(), actorOf(r), id, in, ifMatch(r)))
}

// handleSetGroupPermissions serves PUT /api/v1/groups/{id}/permissions.
func (c *core) handleSetGroupPermissions(w http.ResponseWriter, r *http.Request) {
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
	perms, err := c.groups.SetGroupPermissions(r.Context(), actorOf(r), id, in)
	writeResult(w, r, http.StatusOK, perms, err)
}

// handleListGroupMembers serves GET /api/v1/groups/{id}/members.
func (c *core) handleListGroupMembers(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	q := newQueryParams(r)
	query := services.GroupMemberQuery{
		Limit:  int(q.integer("limit", services.DefaultPageLimit)),
		Cursor: q.str("cursor"), WithTotal: q.boolean("with_total", false),
	}
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	page, err := c.groups.ListGroupMembers(r.Context(), actorOf(r), id, query)
	writeResult(w, r, http.StatusOK, page, err)
}

// handleAddGroupMember serves POST /api/v1/groups/{id}/members.
func (c *core) handleAddGroupMember(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	var in services.GroupMemberAdd
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	member, err := c.groups.AddGroupMember(r.Context(), actorOf(r), id, in)
	writeResult(w, r, http.StatusOK, member, err)
}

// handlePutGroupMember serves PUT /api/v1/groups/{id}/members/{user_id}.
func (c *core) handlePutGroupMember(w http.ResponseWriter, r *http.Request) {
	id, userID, err := groupMemberPath(r)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.groups.PutGroupMember(r.Context(), actorOf(r), id, userID))
}

// handleRemoveGroupMember serves DELETE /api/v1/groups/{id}/members/{user_id}.
func (c *core) handleRemoveGroupMember(w http.ResponseWriter, r *http.Request) {
	id, userID, err := groupMemberPath(r)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	q := newQueryParams(r)
	accept := q.flag("accept_e2e_loss")
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeNoContent(w, r, c.groups.RemoveGroupMember(r.Context(), actorOf(r), id, userID, accept))
}

// groupMemberPath returns the group id and the user id of the path of r.
func groupMemberPath(r *http.Request) (int64, int64, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return 0, 0, err
	}
	userID, err := pathID(r, "user_id")
	return id, userID, err
}

// handleListMyGroups serves GET /api/v1/me/groups.
func (c *core) handleListMyGroups(w http.ResponseWriter, r *http.Request) {
	list, err := c.groups.ListMyGroups(r.Context(), actorOf(r))
	writeResult(w, r, http.StatusOK, list, err)
}
