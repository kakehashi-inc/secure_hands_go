package services

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
)

// Limits of the group fields and lists.
const (
	// MaxGroupNameLength is the most characters of a group name, of the q
	// of GET /groups and of the name of GET /groups/lookup.
	MaxGroupNameLength = 64
	// maxGroupNameFoldLength is the most characters of the folded form of
	// a group name.
	maxGroupNameFoldLength = 256
	// MaxGroupDescriptionLength is the most characters of a description.
	MaxGroupDescriptionLength = 500
	// MaxGroupCreateMembers is the most entries of each of the member
	// arrays of POST /groups.
	MaxGroupCreateMembers = 1000
	// groupSortKey and groupMemberSortKey are the sort keys of the group
	// list and the member list.
	groupSortKey       = "name"
	groupMemberSortKey = "user_id"
)

// Groups runs the operations on groups: their management by the
// administrators (each a write that reads the role of the actor again in
// its transaction), the lookup of a group by name and the list of the own
// groups. It uses the database, the re-authentication, the rate limits, the
// audit and the clock of the account operations; the CLI in local mode
// builds it over account operations without re-authentication and rate
// limits.
type Groups struct {
	users *Users
}

// NewGroups returns the group operations over the account operations users.
func NewGroups(users *Users) *Groups {
	return &Groups{users: users}
}

// NormalizeGroupName returns the form of a group name that is stored (NFC,
// without control characters and surrounding white space) and its folded
// form (FoldName). The name must have 1 to MaxGroupNameLength characters
// and its folded form at most 256 (too_short or too_long of field); a
// folded form of ASCII digits only or with "@" is invalid_format, so that
// a name is never taken for an id or an email address.
func NormalizeGroupName(name, field string) (string, string, error) {
	name = cleanText(name, nil)
	fold := FoldName(name)
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return "", "", Invalid(FieldLimit(field, RuleTooShort, 1))
	case n > MaxGroupNameLength || utf8.RuneCountInString(fold) > maxGroupNameFoldLength:
		return "", "", Invalid(FieldLimit(field, RuleTooLong, MaxGroupNameLength))
	case strings.Trim(fold, "0123456789") == "" || strings.Contains(fold, "@"):
		return "", "", Invalid(Field(field, RuleInvalidFormat))
	}
	return name, fold, nil
}

// normalizeGroupDescription returns the form of a description that is
// stored: line breaks as "\n", NFC, without other control characters and
// surrounding white space, at most MaxGroupDescriptionLength characters
// (too_long).
func normalizeGroupDescription(s string) (string, error) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = cleanText(s, func(r rune) bool { return r == '\n' })
	if utf8.RuneCountInString(s) > MaxGroupDescriptionLength {
		return "", Invalid(FieldLimit("description", RuleTooLong, MaxGroupDescriptionLength))
	}
	return s, nil
}

// getGroup returns the group with id, deleted or not; ErrNotFound when there
// is none.
func getGroup(ctx context.Context, q models.Querier, id int64) (models.Group, error) {
	group, err := models.GetGroup(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Group{}, ErrNotFound
	}
	return group, err
}

// getActiveGroup returns the group with id that is not deleted; ErrNotFound
// otherwise.
func getActiveGroup(ctx context.Context, q models.Querier, id int64) (models.Group, error) {
	group, err := getGroup(ctx, q, id)
	if err == nil && group.DeletedAt != nil {
		return models.Group{}, ErrNotFound
	}
	return group, err
}

// groupItems returns the list entries of groups with their permissions and
// the numbers of members, sent files and links.
func groupItems(ctx context.Context, q models.Querier, groups []models.Group) ([]Group, error) {
	ids := make([]int64, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
	}
	perms, err := models.ListGroupsPermissions(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	members, err := models.CountGroupsMembers(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	files, err := models.CountGroupsSentFiles(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	requests, err := models.CountGroupsFileRequests(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Group, 0, len(groups))
	for _, g := range groups {
		out = append(out, Group{
			ID: g.ID, Name: g.Name, Description: g.Description, Permissions: orderPermissions(perms[g.ID]),
			MemberCount: members[g.ID], FileCount: files[g.ID], RequestCount: requests[g.ID],
			CreatedAt: utcTime(g.CreatedAt), DeletedAt: optionalUTCTime(g.DeletedAt),
		})
	}
	return out, nil
}

// groupKey returns the active generation of the key of the group (nil when
// it has none) and the ids of the members holding a share of it.
func groupKey(ctx context.Context, q models.Querier, groupID int64) (*GroupE2EKey, []int64, error) {
	key, err := models.GetActiveGroupE2EKey(ctx, q, groupID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	holders, err := models.ListGroupE2EKeyHolders(ctx, q, key.ID)
	if err != nil {
		return nil, nil, err
	}
	return &GroupE2EKey{
		GroupKeyID: key.ID, PublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey),
		Fingerprint: security.KeyFingerprint(key.PublicKey),
	}, holders, nil
}

// groupDetail returns the group as administrators see one group.
func groupDetail(ctx context.Context, q models.Querier, group models.Group) (GroupDetail, error) {
	items, err := groupItems(ctx, q, []models.Group{group})
	if err != nil {
		return GroupDetail{}, err
	}
	size, err := models.SumGroupSentFileSizes(ctx, q, group.ID)
	if err != nil {
		return GroupDetail{}, err
	}
	key, holders, err := groupKey(ctx, q, group.ID)
	if err != nil {
		return GroupDetail{}, err
	}
	return GroupDetail{
		Group: items[0], TotalSize: size, E2EKey: key, E2EKeyHolders: int64(len(holders)),
		E2ERekeySuggestedAt: optionalUTCTime(group.E2ERekeySuggestedAt), UpdatedAt: utcTime(group.UpdatedAt),
		RowVersion: group.RowVersion,
	}, nil
}

// ListGroups returns a page of the groups for an administrator: the groups
// that are not deleted, or the deleted ones only, whose folded name
// contains the folded q, ordered by the folded name and id.
func (g *Groups) ListGroups(ctx context.Context, actor *Actor, query GroupQuery) (GroupPage, error) {
	if err := RequireAdmin(actor); err != nil {
		return GroupPage{}, err
	}
	text := cleanText(query.Q, nil)
	var errs []FieldError
	if utf8.RuneCountInString(text) > MaxGroupNameLength {
		errs = append(errs, FieldLimit("q", RuleTooLong, MaxGroupNameLength))
	}
	checkPageLimit(query.Limit, &errs)
	if len(errs) > 0 {
		return GroupPage{}, Invalid(errs...)
	}
	limit := query.Limit
	filter := models.GroupFilter{Deleted: query.Deleted, Contains: FoldName(text)}
	conditions := url.Values{"deleted": {strconv.FormatBool(query.Deleted)}, "q": {filter.Contains}}
	var afterName string
	var afterID int64
	if query.Cursor != "" {
		id, err := decodeCursor(query.Cursor, groupSortKey, conditions, &afterName)
		if err != nil || id < 1 {
			return GroupPage{}, ErrInvalidCursor
		}
		afterID = id
	}
	db := g.users.db
	groups, err := models.ListGroups(ctx, db, filter, afterName, afterID, limit+1)
	if err != nil {
		return GroupPage{}, err
	}
	page := GroupPage{}
	if len(groups) > limit {
		groups = groups[:limit]
		last := groups[limit-1]
		next, err := encodeCursor(groupSortKey, last.NameFold, last.ID, conditions)
		if err != nil {
			return GroupPage{}, err
		}
		page.NextCursor = &next
	}
	if page.Items, err = groupItems(ctx, db, groups); err != nil {
		return GroupPage{}, err
	}
	if query.WithTotal {
		total, err := models.CountGroups(ctx, db, filter)
		if err != nil {
			return GroupPage{}, err
		}
		page.Total = &total
	}
	return page, nil
}

// GetGroup returns the group with id, deleted or not, for an administrator.
func (g *Groups) GetGroup(ctx context.Context, actor *Actor, id int64) (GroupDetail, error) {
	if err := RequireAdmin(actor); err != nil {
		return GroupDetail{}, err
	}
	group, err := getGroup(ctx, g.users.db, id)
	if err != nil {
		return GroupDetail{}, err
	}
	return groupDetail(ctx, g.users.db, group)
}

// CreateGroup creates a group for an administrator (a critical operation)
// with the given permissions (none when omitted; a manage permission comes
// with its view permission) and members. The members are named by
// member_user_ids and member_emails together, a user named twice counts
// once, and every one must be an active user (ErrNotFound otherwise). A
// name that another group that is not deleted has in the folded form is
// group_name_taken.
func (g *Groups) CreateGroup(ctx context.Context, actor *Actor, in GroupCreate) (GroupDetail, error) {
	if err := RequireAdmin(actor); err != nil {
		return GroupDetail{}, err
	}
	errs := notNullable(
		nullMember{"name", in.Name.Null}, nullMember{"description", in.Description.Null},
		nullMember{"permissions", in.Permissions.Null}, nullMember{"member_user_ids", in.MemberUserIDs.Null},
		nullMember{"member_emails", in.MemberEmails.Null},
	)
	var group models.Group
	switch {
	case !in.Name.Set:
		errs = append(errs, Field("name", RuleRequired))
	case in.Name.Present():
		name, fold, err := NormalizeGroupName(in.Name.Value, "name")
		if err := fieldErrors(err, &errs); err != nil {
			return GroupDetail{}, err
		}
		group.Name, group.NameFold = name, fold
	}
	if in.Description.Present() {
		description, err := normalizeGroupDescription(in.Description.Value)
		if err := fieldErrors(err, &errs); err != nil {
			return GroupDetail{}, err
		}
		group.Description = description
	}
	perms := []string{}
	if in.Permissions.Present() {
		p, err := NormalizePermissions(in.Permissions.Value, "permissions")
		if err := fieldErrors(err, &errs); err != nil {
			return GroupDetail{}, err
		}
		perms = p
	}
	if len(in.MemberUserIDs.Value) > MaxGroupCreateMembers {
		errs = append(errs, FieldLimit("member_user_ids", RuleTooLong, MaxGroupCreateMembers))
	}
	if slices.ContainsFunc(in.MemberUserIDs.Value, func(id int64) bool { return id < 1 }) {
		errs = append(errs, Field("member_user_ids", RuleInvalidFormat))
	}
	if len(in.MemberEmails.Value) > MaxGroupCreateMembers {
		errs = append(errs, FieldLimit("member_emails", RuleTooLong, MaxGroupCreateMembers))
	}
	if len(errs) > 0 {
		return GroupDetail{}, Invalid(errs...)
	}
	if err := g.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return GroupDetail{}, err
	}
	now := g.users.now().Unix()
	group.CreatedAt, group.UpdatedAt = now, now
	var out GroupDetail
	err := g.users.audit.inTx(ctx, g.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		members, err := g.resolveMembers(ctx, tx, actor, in.MemberUserIDs.Value, in.MemberEmails.Value)
		if err != nil {
			return err
		}
		if err := models.InsertGroup(ctx, tx, &group); err != nil {
			if models.IsUniqueViolation(err) {
				return ErrGroupNameTaken
			}
			return err
		}
		for _, p := range perms {
			if err := models.GrantGroupPermission(ctx, tx, group.ID, p, now); err != nil {
				return err
			}
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionGroupCreate, TargetType: TargetGroup, TargetID: group.ID,
			Details: map[string]any{"permissions": perms, "members": len(members)},
		}); err != nil {
			return err
		}
		for _, userID := range members {
			if err := g.insertMember(ctx, tx, audit, actor, group.ID, userID, now); err != nil {
				return err
			}
		}
		out, err = groupDetail(ctx, tx, group)
		return err
	})
	return out, err
}

// resolveMembers returns the ids, without duplicates and in ascending
// order, of the active users that ids and emails name; ErrNotFound when one
// of them names no active user.
func (g *Groups) resolveMembers(ctx context.Context, q models.Querier, actor *Actor, ids []int64, emails []string) ([]int64, error) {
	out := make([]int64, 0, len(ids)+len(emails))
	for _, id := range ids {
		if _, err := getActiveUser(ctx, q, id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	for _, email := range emails {
		user, err := g.users.ResolveEmail(ctx, q, actor, email)
		if err != nil {
			return nil, err
		}
		out = append(out, user.ID)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// insertMember adds the user to the group and records group.member_add.
func (g *Groups) insertMember(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, groupID, userID, now int64) error {
	m := models.GroupMember{GroupID: groupID, UserID: userID, AddedAt: now}
	if !actor.Local {
		m.AddedByUserID = &actor.User.ID
	}
	if err := models.InsertGroupMember(ctx, tx, m); err != nil {
		switch models.TriggerReason(err) {
		case models.ReasonUserDeleted, models.ReasonGroupDeleted:
			return ErrNotFound
		}
		return err
	}
	return audit.add(ctx, tx, actor, AuditEvent{
		Action: ActionGroupMemberAdd, TargetType: TargetGroup, TargetID: groupID,
		Details: map[string]any{"user_id": userID},
	})
}

// UpdateGroup changes the name and the description of the group with id
// for an administrator; only present members change and null is not
// allowed. A deleted group is ErrNotFound and a name taken by another group
// group_name_taken.
func (g *Groups) UpdateGroup(ctx context.Context, actor *Actor, id int64, in GroupUpdate, ifMatch string) (GroupDetail, error) {
	if err := RequireAdmin(actor); err != nil {
		return GroupDetail{}, err
	}
	errs := notNullable(nullMember{"name", in.Name.Null}, nullMember{"description", in.Description.Null})
	var name, fold, description string
	if in.Name.Present() {
		var err error
		name, fold, err = NormalizeGroupName(in.Name.Value, "name")
		if err := fieldErrors(err, &errs); err != nil {
			return GroupDetail{}, err
		}
	}
	if in.Description.Present() {
		var err error
		description, err = normalizeGroupDescription(in.Description.Value)
		if err := fieldErrors(err, &errs); err != nil {
			return GroupDetail{}, err
		}
	}
	if len(errs) > 0 {
		return GroupDetail{}, Invalid(errs...)
	}
	var out GroupDetail
	err := g.users.audit.inTx(ctx, g.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		group, err := getActiveGroup(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, group.RowVersion); err != nil {
			return err
		}
		var changed []string
		if name != "" && name != group.Name {
			group.Name, group.NameFold = name, fold
			changed = append(changed, "name")
		}
		if in.Description.Present() && description != group.Description {
			group.Description = description
			changed = append(changed, "description")
		}
		if len(changed) > 0 {
			ok, err := models.SaveGroup(ctx, tx, &group, g.users.now().Unix())
			switch {
			case models.IsUniqueViolation(err):
				return ErrGroupNameTaken
			case err != nil:
				return err
			case !ok:
				return ErrNotFound
			}
			if err := audit.add(ctx, tx, actor, AuditEvent{
				Action: ActionGroupUpdate, TargetType: TargetGroup, TargetID: id,
				Details: map[string]any{"changed": changed},
			}); err != nil {
				return err
			}
		}
		out, err = groupDetail(ctx, tx, group)
		return err
	})
	return out, err
}

// DeleteGroup deletes the group with id for an administrator (a critical
// operation): the row stays with deleted_at set and cannot be restored. In
// one transaction, after If-Match: a completing upload that creates a file
// of the group or replaces one is state_conflict (upload_finalizing, with
// Retry-After) and changes nothing; the open uploads of the group are
// aborted (upload_revoked); the links whose key is wrapped for the group
// are marked for a new key; deleted_at is set, upon which the schema
// triggers remove the members, the permissions, the link memberships and
// the key shares of the group and retire its key; the generations of its
// key that nothing points to are removed.
//
// The query names how to handle the files and the links that the group
// owns (disposeOwned, in the same transaction before deleted_at is set);
// it is required when there are any and recorded in group.delete, with the
// user that received files moved to as to.
func (g *Groups) DeleteGroup(ctx context.Context, actor *Actor, id int64, in GroupDelete, ifMatch string) error {
	if err := RequireAdmin(actor); err != nil {
		return err
	}
	details, to, err := g.deleteDetails(ctx, actor, id, in)
	if err != nil {
		return err
	}
	if _, err := getActiveGroup(ctx, g.users.db, id); err != nil {
		return err
	}
	if err := g.users.requireReauth(ctx, actor, nil); err != nil {
		return err
	}
	var aborted int64
	changed := false
	err = g.users.audit.inTx(ctx, g.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		group, err := getActiveGroup(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, group.RowVersion); err != nil {
			return err
		}
		if n, err := models.CountGroupFinalizingUploads(ctx, tx, id); err != nil {
			return err
		} else if n > 0 {
			return StateConflict(ReasonUploadFinalizing, "an upload of the group is completing", uploadFinalizingRetryAfter)
		}
		now := g.users.now().Unix()
		if aborted, err = models.AbortGroupUploadSessions(ctx, tx, id, 0, CodeUploadRevoked, now); err != nil {
			return err
		}
		loss, err := startE2ELoss(ctx, tx, models.E2EScope{GroupIDs: []int64{id}})
		if err != nil {
			return err
		}
		owned, err := disposeOwned(ctx, tx, audit, actor, models.ItemOwner{GroupID: id},
			ownedChoice{how: in.Items, field: "items", received: in.Received, to: to, receiver: in.ReceiverUserID}, now)
		if err != nil {
			return err
		}
		aborted, changed = aborted+owned.aborted, owned.changed
		if owned.receiver != 0 {
			details["to"] = map[string]any{"type": OwnerKindUser, "id": owned.receiver}
		}
		if _, err := models.SuggestRekeyOfGroupRecipientLinks(ctx, tx, id, now); err != nil {
			return err
		}
		if err := models.MarkGroupDeleted(ctx, tx, id, now); err != nil {
			if models.TriggerReason(err) == models.ReasonGroupInUse {
				return ErrGroupInUse
			}
			return err
		}
		if err := models.DeleteDeletedGroupE2EKeys(ctx, tx, id); err != nil {
			return err
		}
		if err := loss.confirm(ctx, tx, in.AcceptE2ELoss); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionGroupDelete, TargetType: TargetGroup, TargetID: id, Details: details})
	})
	if err == nil {
		g.users.uploadsAborted(aborted)
		g.users.itemsChanged(changed)
	}
	return err
}

// deleteDetails checks the query of the deletion of the group with id and
// returns the details of group.delete (items, the destination of transfer
// ({type: user|group, id}) and received, each when given) and the
// destination. The destination is accepted with items=transfer only, and
// then exactly one is required; it must be an active user or another
// active group.
func (g *Groups) deleteDetails(ctx context.Context, actor *Actor, id int64, in GroupDelete) (map[string]any, models.ItemOwner, error) {
	details := map[string]any{}
	var none models.ItemOwner
	switch in.Items {
	case "":
	case OwnedDelete, OwnedMoveToShared, OwnedTransfer:
		details["items"] = in.Items
	default:
		return nil, none, Invalid(Field("items", RuleInvalidFormat))
	}
	switch in.Received {
	case "":
	case ReceivedDelete, ReceivedMove:
		details["received"] = in.Received
	default:
		return nil, none, Invalid(Field("received", RuleInvalidFormat))
	}
	given := 0
	for _, set := range []bool{in.ToUserID != 0, in.ToUserEmail != "", in.ToGroupID != 0} {
		if set {
			given++
		}
	}
	switch {
	case in.Items != OwnedTransfer && given > 0:
		return nil, none, Invalid(Field("items", RuleNotAllowed))
	case in.Items == OwnedTransfer && given == 0:
		return nil, none, Invalid(Field("to_user_id", RuleRequired))
	case given > 1:
		return nil, none, Invalid(Field("to_user_id", RuleNotAllowed))
	case in.ToGroupID == id:
		return nil, none, Invalid(Field("to_group_id", RuleNotAllowed))
	case in.ToGroupID != 0:
		to, err := getActiveGroup(ctx, g.users.db, in.ToGroupID)
		if err != nil {
			return nil, none, err
		}
		details["to"] = map[string]any{"type": "group", "id": to.ID}
		return details, models.ItemOwner{GroupID: to.ID}, nil
	case in.ToUserEmail != "":
		to, err := g.users.ResolveEmail(ctx, g.users.db, actor, in.ToUserEmail)
		if err != nil {
			return nil, none, err
		}
		details["to"] = map[string]any{"type": "user", "id": to.ID}
		return details, models.ItemOwner{UserID: to.ID}, nil
	case in.ToUserID != 0:
		to, err := getActiveUser(ctx, g.users.db, in.ToUserID)
		if err != nil {
			return nil, none, err
		}
		details["to"] = map[string]any{"type": "user", "id": to.ID}
		return details, models.ItemOwner{UserID: to.ID}, nil
	}
	return details, none, nil
}

// SetGroupPermissions replaces the permissions of the group with id (a
// critical operation of an administrator) and returns them normalized: a
// manage permission comes with its view permission. Only the seven
// permission names are accepted; the role admin cannot be given to a group
// (invalid_format).
func (g *Groups) SetGroupPermissions(ctx context.Context, actor *Actor, id int64, in PermissionsInput) (Permissions, error) {
	if err := RequireAdmin(actor); err != nil {
		return Permissions{}, err
	}
	switch {
	case in.Permissions.Null:
		return Permissions{}, Invalid(Field("permissions", RuleNotNullable))
	case !in.Permissions.Set:
		return Permissions{}, Invalid(Field("permissions", RuleRequired))
	}
	perms, err := NormalizePermissions(in.Permissions.Value, "permissions")
	if err != nil {
		return Permissions{}, err
	}
	if _, err := getActiveGroup(ctx, g.users.db, id); err != nil {
		return Permissions{}, err
	}
	if err := g.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return Permissions{}, err
	}
	err = g.users.audit.inTx(ctx, g.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		if _, err := getActiveGroup(ctx, tx, id); err != nil {
			return err
		}
		rows, err := models.ListGroupPermissions(ctx, tx, id)
		if err != nil {
			return err
		}
		var before []string
		for _, p := range rows {
			before = append(before, p.Permission)
		}
		added, removed := permissionChanges(before, perms)
		// Manage permissions go before their view permissions when removed,
		// and after them when granted.
		slices.SortStableFunc(removed, func(a, b string) int { return boolOrder(isView(a), isView(b)) })
		for _, p := range removed {
			if err := models.RevokeGroupPermission(ctx, tx, id, p); err != nil {
				return err
			}
		}
		now := g.users.now().Unix()
		for _, p := range added {
			if err := models.GrantGroupPermission(ctx, tx, id, p, now); err != nil {
				return err
			}
		}
		if len(added) == 0 && len(removed) == 0 {
			return nil
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionGroupPermissions, TargetType: TargetGroup, TargetID: id,
			Details: map[string]any{"added": added, "removed": orderPermissions(removed)},
		})
	})
	if err != nil {
		return Permissions{}, err
	}
	return Permissions{Permissions: perms}, nil
}

// memberE2EStatus returns the e2e_status of the member userID of a group:
// ready with a share of the active generation of the group key (holders),
// awaiting_share with an end-to-end key of its own (withKey) and no share,
// no_e2e_key without one.
func memberE2EStatus(userID int64, holders, withKey []int64) string {
	switch {
	case slices.Contains(holders, userID):
		return E2EReady
	case slices.Contains(withKey, userID):
		return E2EAwaitingShare
	}
	return E2ENoKey
}

// groupMembers returns the entries of the member list for members of the
// group with groupID.
func groupMembers(ctx context.Context, q models.Querier, groupID int64, members []models.GroupMember) ([]GroupMember, error) {
	ids := make([]int64, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	users, err := models.ListUsersByIDs(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	_, holders, err := groupKey(ctx, q, groupID)
	if err != nil {
		return nil, err
	}
	withKey, err := models.ListUsersWithActiveE2EKey(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	byID := usersByID(users)
	out := make([]GroupMember, 0, len(members))
	for _, m := range members {
		user, ok := byID[m.UserID]
		if !ok {
			continue
		}
		item := GroupMember{
			ID: user.ID, DisplayName: user.DisplayName, Deleted: user.DeletedAt != nil,
			AddedAt: utcTime(m.AddedAt), E2EStatus: memberE2EStatus(user.ID, holders, withKey),
		}
		if user.AnonymizedAt == nil {
			item.Email = &user.Email
		}
		out = append(out, item)
	}
	return out, nil
}

// usersByID returns users by id.
func usersByID(users []models.User) map[int64]models.User {
	out := make(map[int64]models.User, len(users))
	for _, u := range users {
		out[u.ID] = u
	}
	return out
}

// ListGroupMembers returns a page of the members of the group with id,
// deleted or not, for an administrator, ordered by user id.
func (g *Groups) ListGroupMembers(ctx context.Context, actor *Actor, id int64, query GroupMemberQuery) (GroupMemberPage, error) {
	if err := RequireAdmin(actor); err != nil {
		return GroupMemberPage{}, err
	}
	var errs []FieldError
	checkPageLimit(query.Limit, &errs)
	if len(errs) > 0 {
		return GroupMemberPage{}, Invalid(errs...)
	}
	db := g.users.db
	if _, err := getGroup(ctx, db, id); err != nil {
		return GroupMemberPage{}, err
	}
	conditions := url.Values{"group_id": {strconv.FormatInt(id, 10)}}
	var after int64
	if query.Cursor != "" {
		var v int64
		last, err := decodeCursor(query.Cursor, groupMemberSortKey, conditions, &v)
		if err != nil || v != last {
			return GroupMemberPage{}, ErrInvalidCursor
		}
		after = last
	}
	limit := query.Limit
	members, err := models.ListGroupMembersAfter(ctx, db, id, after, limit+1)
	if err != nil {
		return GroupMemberPage{}, err
	}
	page := GroupMemberPage{}
	if len(members) > limit {
		members = members[:limit]
		last := members[limit-1].UserID
		next, err := encodeCursor(groupMemberSortKey, last, last, conditions)
		if err != nil {
			return GroupMemberPage{}, err
		}
		page.NextCursor = &next
	}
	if page.Items, err = groupMembers(ctx, db, id, members); err != nil {
		return GroupMemberPage{}, err
	}
	if query.WithTotal {
		counts, err := models.CountGroupsMembers(ctx, db, []int64{id})
		if err != nil {
			return GroupMemberPage{}, err
		}
		total := counts[id]
		page.Total = &total
	}
	return page, nil
}

// AddGroupMember adds the active user named by user_id or email (exactly
// one) to the group with id for an administrator (a critical operation)
// and returns the member. A user already in the group is returned as it is,
// without a change. Groups have users as members only.
func (g *Groups) AddGroupMember(ctx context.Context, actor *Actor, id int64, in GroupMemberAdd) (GroupMember, error) {
	if err := RequireAdmin(actor); err != nil {
		return GroupMember{}, err
	}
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
		return GroupMember{}, Invalid(errs...)
	}
	return g.addMember(ctx, actor, id, in.Reauth, func(tx *sql.Tx) (models.User, error) {
		if in.Email.Set {
			return g.users.ResolveEmail(ctx, tx, actor, in.Email.Value)
		}
		return getActiveUser(ctx, tx, in.UserID.Value)
	})
}

// PutGroupMember adds the active user with userID to the group with id for
// an administrator (a critical operation); a user already in the group
// stays as it is.
func (g *Groups) PutGroupMember(ctx context.Context, actor *Actor, id, userID int64) error {
	if err := RequireAdmin(actor); err != nil {
		return err
	}
	_, err := g.addMember(ctx, actor, id, nil, func(tx *sql.Tx) (models.User, error) {
		return getActiveUser(ctx, tx, userID)
	})
	return err
}

// addMember adds the user that resolve finds in the transaction to the
// active group with id after the re-authentication given (or that of the
// request), records group.member_add when it was not a member, and returns
// the member.
func (g *Groups) addMember(ctx context.Context, actor *Actor, id int64, given *Reauth,
	resolve func(tx *sql.Tx) (models.User, error)) (GroupMember, error) {
	if _, err := getActiveGroup(ctx, g.users.db, id); err != nil {
		return GroupMember{}, err
	}
	if err := g.users.requireReauth(ctx, actor, given); err != nil {
		return GroupMember{}, err
	}
	var out GroupMember
	err := g.users.audit.inTx(ctx, g.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		if _, err := getActiveGroup(ctx, tx, id); err != nil {
			return err
		}
		user, err := resolve(tx)
		if err != nil {
			return err
		}
		member, err := models.GetGroupMember(ctx, tx, id, user.ID)
		if errors.Is(err, sql.ErrNoRows) {
			if err := g.insertMember(ctx, tx, audit, actor, id, user.ID, g.users.now().Unix()); err != nil {
				return err
			}
			member, err = models.GetGroupMember(ctx, tx, id, user.ID)
		}
		if err != nil {
			return err
		}
		items, err := groupMembers(ctx, tx, id, []models.GroupMember{member})
		if err != nil {
			return err
		}
		out = items[0]
		return nil
	})
	return out, err
}

// RemoveGroupMember removes the user with userID from the group with id for
// an administrator (a critical operation); a user that is not a member is
// ErrNotFound. In the same transaction the open uploads of the user that
// create a file owned by the group or replace a file of the group are
// aborted (upload_revoked), and when the user held a share of the group key
// the group is marked for a new key before the schema trigger removes the
// shares. What the group owns stays with the group. End-to-end encrypted
// files that nobody can decrypt after the removal need acceptE2ELoss
// (state_conflict e2e_loss_not_accepted).
func (g *Groups) RemoveGroupMember(ctx context.Context, actor *Actor, id, userID int64, acceptE2ELoss bool) error {
	if err := RequireAdmin(actor); err != nil {
		return err
	}
	if _, err := getActiveGroup(ctx, g.users.db, id); err != nil {
		return err
	}
	if err := g.users.requireReauth(ctx, actor, nil); err != nil {
		return err
	}
	var aborted int64
	err := g.users.audit.inTx(ctx, g.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		if _, err := getActiveGroup(ctx, tx, id); err != nil {
			return err
		}
		if _, err := models.GetGroupMember(ctx, tx, id, userID); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		now := g.users.now().Unix()
		n, err := models.AbortGroupUploadSessions(ctx, tx, id, userID, CodeUploadRevoked, now)
		if err != nil {
			return err
		}
		aborted = n
		loss, err := startE2ELoss(ctx, tx, models.E2EScope{GroupIDs: []int64{id}})
		if err != nil {
			return err
		}
		marked, err := models.SuggestRekeyOfMemberGroups(ctx, tx, userID, id, now)
		if err != nil {
			return err
		}
		if err := models.DeleteGroupMember(ctx, tx, id, userID); err != nil {
			return err
		}
		if err := loss.confirm(ctx, tx, acceptE2ELoss); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionGroupMemberRemove, TargetType: TargetGroup, TargetID: id,
			Details: map[string]any{"user_id": userID, "key_shares_removed": marked > 0},
		})
	})
	if err == nil {
		g.users.uploadsAborted(aborted)
	}
	return err
}

// LookupGroup returns the active group whose folded name equals the folded
// name, for GET /groups/lookup. A group of the caller is returned at once;
// otherwise who may call it is CanLookup (ErrForbidden), every call counts
// against the lookup limit of the caller (not for the CLI in local mode),
// and a name that no active group has is ErrNotFound.
func (g *Groups) LookupGroup(ctx context.Context, actor *Actor, name string) (GroupLookup, error) {
	text := cleanText(name, nil)
	switch n := utf8.RuneCountInString(text); {
	case n == 0:
		return GroupLookup{}, Invalid(Field("name", RuleRequired))
	case n > MaxGroupNameLength:
		return GroupLookup{}, Invalid(FieldLimit("name", RuleTooLong, MaxGroupNameLength))
	}
	db := g.users.db
	group, err := models.GetActiveGroupByNameFold(ctx, db, FoldName(text))
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return GroupLookup{}, err
	}
	if found && slices.Contains(actor.GroupIDs, group.ID) {
		return GroupLookup{ID: group.ID, Name: group.Name}, nil
	}
	ok, err := CanLookup(ctx, db, actor)
	if err != nil {
		return GroupLookup{}, err
	}
	if !ok {
		return GroupLookup{}, ErrForbidden
	}
	if !actor.Local {
		if err := g.users.limits.TakeLookup(actor.User.ID, 1); err != nil {
			return GroupLookup{}, err
		}
	}
	if !found {
		return GroupLookup{}, ErrNotFound
	}
	return GroupLookup{ID: group.ID, Name: group.Name}, nil
}

// ListMyGroups returns the groups of the user of actor, ordered by the
// folded name, with their permissions, members and keys. The members carry
// their email addresses for administrators only.
func (g *Groups) ListMyGroups(ctx context.Context, actor *Actor) (MyGroupList, error) {
	if actor.Local {
		return MyGroupList{}, errNoAccount
	}
	db := g.users.db
	byUser, err := models.ListUsersGroups(ctx, db, []int64{actor.User.ID})
	if err != nil {
		return MyGroupList{}, err
	}
	groups := byUser[actor.User.ID]
	ids := make([]int64, 0, len(groups))
	for _, group := range groups {
		ids = append(ids, group.ID)
	}
	perms, err := models.ListGroupsPermissions(ctx, db, ids)
	if err != nil {
		return MyGroupList{}, err
	}
	members, err := models.ListGroupsMembers(ctx, db, ids)
	if err != nil {
		return MyGroupList{}, err
	}
	var userIDs []int64
	for _, list := range members {
		for _, m := range list {
			userIDs = append(userIDs, m.UserID)
		}
	}
	slices.Sort(userIDs)
	users, err := models.ListUsersByIDs(ctx, db, slices.Compact(userIDs))
	if err != nil {
		return MyGroupList{}, err
	}
	byID := usersByID(users)
	out := MyGroupList{Items: make([]MyGroup, 0, len(groups))}
	for _, group := range groups {
		key, holders, err := groupKey(ctx, db, group.ID)
		if err != nil {
			return MyGroupList{}, err
		}
		item := MyGroup{
			ID: group.ID, Name: group.Name, Description: group.Description,
			Permissions: orderPermissions(perms[group.ID]), Members: []MemberUser{}, E2EKey: key,
			E2EKeyHolders: int64(len(holders)), E2ERekeySuggestedAt: optionalUTCTime(group.E2ERekeySuggestedAt),
		}
		for _, m := range members[group.ID] {
			user, ok := byID[m.UserID]
			if !ok {
				continue
			}
			member := MemberUser{ID: user.ID, DisplayName: user.DisplayName, Deleted: user.DeletedAt != nil}
			if actor.IsAdmin() && user.AnonymizedAt == nil {
				member.Email = user.Email
			}
			item.Members = append(item.Members, member)
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}
