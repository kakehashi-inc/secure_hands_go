package services

import (
	"context"
	"database/sql"

	"secure_hands/app/models"
)

// MemberGroup is a group among the members of a link.
type MemberGroup struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	MemberCount int64  `json:"member_count"`
	Deleted     bool   `json:"deleted,omitzero"`
}

// FileRequestMembers is the answer of GET /file-requests/{id}/members.
type FileRequestMembers struct {
	Users  []MemberUser  `json:"users"`
	Groups []MemberGroup `json:"groups"`
}

// FileRequestMemberAdd is the body of POST /file-requests/{id}/members.
type FileRequestMemberAdd struct {
	UserID Optional[int64]  `json:"user_id"`
	Email  Optional[string] `json:"email"`
}

// memberUser returns the member user u in an answer to actor: the email
// address for administrators only.
func memberUser(actor *Actor, u models.User) MemberUser {
	m := MemberUser{ID: u.ID, DisplayName: u.DisplayName, Deleted: u.DeletedAt != nil}
	if actor.IsAdmin() && u.AnonymizedAt == nil {
		m.Email = u.Email
	}
	return m
}

// ListFileRequestMembers returns the members of the link with id, users
// and groups, to those who see the link.
func (s *Files) ListFileRequestMembers(ctx context.Context, actor *Actor, id int64) (FileRequestMembers, error) {
	if _, _, err := loadRequest(ctx, s.db, actor, id); err != nil {
		return FileRequestMembers{}, err
	}
	members, err := models.ListFileRequestMembers(ctx, s.db, id)
	if err != nil {
		return FileRequestMembers{}, err
	}
	ids := make([]int64, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	users, err := models.ListUsersByIDs(ctx, s.db, ids)
	if err != nil {
		return FileRequestMembers{}, err
	}
	out := FileRequestMembers{Users: []MemberUser{}, Groups: []MemberGroup{}}
	byID := usersByID(users)
	for _, id := range ids {
		if u, ok := byID[id]; ok {
			out.Users = append(out.Users, memberUser(actor, u))
		}
	}
	memberGroups, err := models.ListFileRequestMemberGroups(ctx, s.db, id)
	if err != nil {
		return FileRequestMembers{}, err
	}
	groupIDs := make([]int64, 0, len(memberGroups))
	for _, m := range memberGroups {
		groupIDs = append(groupIDs, m.GroupID)
	}
	groups, err := models.ListGroupsByIDs(ctx, s.db, groupIDs)
	if err != nil {
		return FileRequestMembers{}, err
	}
	counts, err := models.CountGroupsMembers(ctx, s.db, groupIDs)
	if err != nil {
		return FileRequestMembers{}, err
	}
	for _, id := range groupIDs {
		for _, g := range groups {
			if g.ID == id {
				out.Groups = append(out.Groups, MemberGroup{ID: g.ID, Name: g.Name, MemberCount: counts[g.ID],
					Deleted: g.DeletedAt != nil})
			}
		}
	}
	return out, nil
}

// checkMemberRoom returns validation_failed (members, out_of_range) when
// the link r has MaxRequestMembers members already.
func checkMemberRoom(ctx context.Context, q models.Querier, r *models.FileRequest) error {
	n, err := models.CountFileRequestMemberRows(ctx, q, r.ID)
	if err != nil {
		return err
	}
	if n >= MaxRequestMembers {
		return Invalid(FieldLimit(membersField, RuleOutOfRange, MaxRequestMembers))
	}
	return nil
}

// memberEvent returns the audit event action (request.member_add or
// request.member_remove) of the member of memberType ("user" or "group")
// with id of the link with linkID.
func memberEvent(action string, linkID int64, memberType string, id int64) AuditEvent {
	return AuditEvent{Action: action, TargetType: TargetFileRequest, TargetID: linkID,
		Details: map[string]any{"member_type": memberType, "id": id}}
}

// insertRequestMember makes the user with userID a member of the link r
// and records request.member_add. The owner of the link is state_conflict
// (owner_cannot_be_member).
func (s *Files) insertRequestMember(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor,
	r *models.FileRequest, userID, now int64) error {
	if r.OwnerUserID != nil && *r.OwnerUserID == userID {
		return StateConflict(ReasonOwnerCannotBeMember, "the owner of the link cannot be its member", 0)
	}
	if err := models.InsertFileRequestMember(ctx, tx, models.FileRequestMember{
		FileRequestID: r.ID, UserID: userID, AddedByUserID: actorUserID(actor), AddedAt: now,
	}); err != nil {
		return requestTriggerError(err)
	}
	return audit.add(ctx, tx, actor, memberEvent(ActionRequestMemberAdd, r.ID, "user", userID))
}

// insertRequestMemberGroup makes the active group with groupID a member of
// the link r and records request.member_add. An unknown or deleted group
// is not_found and the owner group of the link state_conflict
// (owner_cannot_be_member).
func (s *Files) insertRequestMemberGroup(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor,
	r *models.FileRequest, groupID, now int64) error {
	if _, err := getActiveGroup(ctx, tx, groupID); err != nil {
		return err
	}
	if r.OwnerGroupID != nil && *r.OwnerGroupID == groupID {
		return StateConflict(ReasonOwnerCannotBeMember, "the owner of the link cannot be its member", 0)
	}
	if err := models.InsertFileRequestMemberGroup(ctx, tx, models.FileRequestMemberGroup{
		FileRequestID: r.ID, GroupID: groupID, AddedByUserID: actorUserID(actor), AddedAt: now,
	}); err != nil {
		return requestTriggerError(err)
	}
	return audit.add(ctx, tx, actor, memberEvent(ActionRequestMemberAdd, r.ID, "group", groupID))
}

// changeMembers runs fn on the link with id in a write transaction for
// those who manage its members (the owners and the administrators; for a
// shared link the administrators only) and sends request.changed to the
// audience of the link before and after when fn reports a change.
func (s *Files) changeMembers(ctx context.Context, actor *Actor, id int64,
	fn func(tx *sql.Tx, audit *auditBatch, r *models.FileRequest, now int64) (bool, error)) error {
	return s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		r, rights, err := loadRequest(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if err := rights.require(rights.manage); err != nil {
			return err
		}
		before, err := requestEvent(ctx, tx, &r)
		if err != nil {
			return err
		}
		changed, err := fn(tx, audit, &r, s.now().Unix())
		if err != nil || !changed {
			return err
		}
		after, err := requestEvent(ctx, tx, &r)
		if err != nil {
			return err
		}
		audit.notify(before, after)
		return nil
	})
}

// addMember makes the user that resolve finds a member of the link with
// id, unless it is one already, and returns the user.
func (s *Files) addMember(ctx context.Context, actor *Actor, id int64,
	resolve func(tx *sql.Tx) (models.User, error)) (models.User, error) {
	var user models.User
	err := s.changeMembers(ctx, actor, id, func(tx *sql.Tx, audit *auditBatch, r *models.FileRequest, now int64) (bool, error) {
		var err error
		if user, err = resolve(tx); err != nil {
			return false, err
		}
		member, err := models.IsFileRequestMember(ctx, tx, r.ID, user.ID, nil)
		if err != nil || member {
			return false, err
		}
		if err := checkMemberRoom(ctx, tx, r); err != nil {
			return false, err
		}
		return true, s.insertRequestMember(ctx, tx, audit, actor, r, user.ID, now)
	})
	return user, err
}

// AddFileRequestMember makes the user of in (exactly one of user_id and
// email) a member of the link with id and returns the user. An address
// resolves with Users.ResolveEmail, counted against the lookup limit.
func (s *Files) AddFileRequestMember(ctx context.Context, actor *Actor, id int64, in FileRequestMemberAdd) (MemberUser, error) {
	errs := notNullable(nullMember{"user_id", in.UserID.Null}, nullMember{"email", in.Email.Null})
	switch {
	case in.UserID.Set && in.Email.Set:
		errs = append(errs, Field("email", RuleNotAllowed))
	case !in.UserID.Set && !in.Email.Set:
		errs = append(errs, Field("user_id", RuleRequired))
	case in.UserID.Present() && in.UserID.Value < 1:
		errs = append(errs, Field("user_id", RuleInvalidFormat))
	}
	if len(errs) > 0 {
		return MemberUser{}, Invalid(errs...)
	}
	user, err := s.addMember(ctx, actor, id, func(tx *sql.Tx) (models.User, error) {
		if in.Email.Set {
			return s.users.ResolveEmail(ctx, tx, actor, in.Email.Value)
		}
		return getActiveUser(ctx, tx, in.UserID.Value)
	})
	if err != nil {
		return MemberUser{}, err
	}
	return memberUser(actor, user), nil
}

// PutFileRequestMember makes the active user with userID a member of the
// link with id; a member stays as it is.
func (s *Files) PutFileRequestMember(ctx context.Context, actor *Actor, id, userID int64) error {
	_, err := s.addMember(ctx, actor, id, func(tx *sql.Tx) (models.User, error) {
		return getActiveUser(ctx, tx, userID)
	})
	return err
}

// removeRequestMember removes the user (memberType "user") or the group
// ("group") with id from the members of the link with linkID and records
// request.member_remove; it reports whether it was a member, and leaves a
// user or group that was not one as it is.
func removeRequestMember(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor,
	linkID int64, memberType string, id int64) (bool, error) {
	var removed bool
	var err error
	if memberType == "group" {
		removed, err = models.DeleteFileRequestMemberGroup(ctx, tx, linkID, id)
	} else {
		removed, err = models.DeleteFileRequestMember(ctx, tx, linkID, id)
	}
	if err != nil || !removed {
		return false, err
	}
	return true, audit.add(ctx, tx, actor, memberEvent(ActionRequestMemberRemove, linkID, memberType, id))
}

// removeMemberKeys removes the member (memberType "user" or "group") with
// id from the link r like removeRequestMember and, in the same
// transaction, the shares of the key of the link for whoever stopped being
// a recipient (pruneRequestShares). A removal that leaves end-to-end
// encrypted files nobody can decrypt is state_conflict last_key_holder.
func removeMemberKeys(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor,
	r *models.FileRequest, memberType string, id, now int64) (bool, error) {
	loss, err := startE2ELoss(ctx, tx, models.E2EScope{RequestIDs: []int64{r.ID}})
	if err != nil {
		return false, err
	}
	removed, err := removeRequestMember(ctx, tx, audit, actor, r.ID, memberType, id)
	if err != nil || !removed {
		return false, err
	}
	if err := pruneRequestShares(ctx, tx, r, now); err != nil {
		return false, err
	}
	return true, loss.refuse(ctx, tx)
}

// RemoveFileRequestMember removes the user with userID from the members
// of the link with id (removeMemberKeys); a user who is not a member is
// left as it is.
func (s *Files) RemoveFileRequestMember(ctx context.Context, actor *Actor, id, userID int64) error {
	return s.changeMembers(ctx, actor, id, func(tx *sql.Tx, audit *auditBatch, r *models.FileRequest, now int64) (bool, error) {
		return removeMemberKeys(ctx, tx, audit, actor, r, "user", userID, now)
	})
}

// PutFileRequestMemberGroup makes the active group with groupID a member
// of the link with id; a member stays as it is.
func (s *Files) PutFileRequestMemberGroup(ctx context.Context, actor *Actor, id, groupID int64) error {
	return s.changeMembers(ctx, actor, id, func(tx *sql.Tx, audit *auditBatch, r *models.FileRequest, now int64) (bool, error) {
		member, err := models.IsFileRequestMember(ctx, tx, r.ID, 0, []int64{groupID})
		if err != nil || member {
			return false, err
		}
		if err := checkMemberRoom(ctx, tx, r); err != nil {
			return false, err
		}
		return true, s.insertRequestMemberGroup(ctx, tx, audit, actor, r, groupID, now)
	})
}

// RemoveFileRequestMemberGroup removes the group with groupID from the
// members of the link with id (removeMemberKeys); a group that is not a
// member is left as it is.
func (s *Files) RemoveFileRequestMemberGroup(ctx context.Context, actor *Actor, id, groupID int64) error {
	return s.changeMembers(ctx, actor, id, func(tx *sql.Tx, audit *auditBatch, r *models.FileRequest, now int64) (bool, error) {
		return removeMemberKeys(ctx, tx, audit, actor, r, "group", groupID, now)
	})
}
