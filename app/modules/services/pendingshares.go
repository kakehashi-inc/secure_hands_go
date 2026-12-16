package services

import (
	"context"
	"net/url"
	"slices"

	"secure_hands/app/models"
)

// Paging of GET /me/e2e-key/pending-shares.
const (
	// PendingSharesPage is the most link entries of one page.
	PendingSharesPage = 100
	// pendingScanKeys is the most link keys one page reads; a page that
	// reads them all without filling up ends with a cursor.
	pendingScanKeys = 1000
	pendingSortKey  = "pending"
)

// PendingUser is a user waiting for a share: the active end-to-end key.
type PendingUser struct {
	UserID        int64  `json:"user_id"`
	UserKeyID     int64  `json:"user_key_id"`
	ECDHPublicKey string `json:"ecdh_public_key"`
}

// PendingGroup is a group waiting for a share of a link key: the active
// generation of its key.
type PendingGroup struct {
	GroupID    int64  `json:"group_id"`
	GroupKeyID int64  `json:"group_key_id"`
	PublicKey  string `json:"public_key"`
}

// PendingRequestShares is a key of a link that the caller can open with
// the recipients waiting for a share of it.
type PendingRequestShares struct {
	FileRequestID int64          `json:"file_request_id"`
	Title         string         `json:"title"`
	RequestKeyID  int64          `json:"request_key_id"`
	Users         []PendingUser  `json:"users"`
	Groups        []PendingGroup `json:"groups"`
}

// PendingGroupShares is a group of the caller whose active generation the
// caller holds, with the members waiting for a share of it.
type PendingGroupShares struct {
	GroupID    int64         `json:"group_id"`
	Name       string        `json:"name"`
	GroupKeyID int64         `json:"group_key_id"`
	Users      []PendingUser `json:"users"`
}

// PendingShares is the answer of GET /me/e2e-key/pending-shares.
type PendingShares struct {
	Requests             []PendingRequestShares `json:"requests"`
	Groups               []PendingGroupShares   `json:"groups"`
	GroupsWithoutKey     []GroupRef             `json:"groups_without_key"`
	GroupsWithoutHolders []GroupRef             `json:"groups_without_holders"`
	NextCursor           *string                `json:"next_cursor"`
}

// pendingUsers returns the users among ids that have an active end-to-end
// key and are not in holders.
func pendingUsers(ctx context.Context, q models.Querier, ids, holders []int64) ([]PendingUser, error) {
	var wait []int64
	for _, id := range ids {
		if !slices.Contains(holders, id) {
			wait = append(wait, id)
		}
	}
	keys, err := models.ListActiveUserE2EKeys(ctx, q, wait)
	if err != nil {
		return nil, err
	}
	out := []PendingUser{}
	for _, k := range keys {
		out = append(out, PendingUser{UserID: k.UserID, UserKeyID: k.ID, ECDHPublicKey: b64(k.ECDHPublicKey)})
	}
	return out, nil
}

// ListPendingShares returns what the user of actor can hand on with its
// keys. The first page has the groups of the user: those without an active
// generation, those whose active generation nobody holds, and those whose
// active generation the user holds with the members waiting for it. Every
// page has up to PendingSharesPage keys of links that the user can open
// (models.ListOpenableFileRequestKeys) with the recipients waiting for a
// share; without requests:read there are none. A page reads at most
// pendingScanKeys keys and gives next_cursor while more may follow.
func (u *Users) ListPendingShares(ctx context.Context, actor *Actor, cursor string) (PendingShares, error) {
	if actor.Local {
		return PendingShares{}, errNoAccount
	}
	out := PendingShares{
		Requests: []PendingRequestShares{}, Groups: []PendingGroupShares{}, GroupsWithoutKey: []GroupRef{},
		GroupsWithoutHolders: []GroupRef{},
	}
	var after int64
	if cursor != "" {
		var v struct{}
		id, err := decodeCursor(cursor, pendingSortKey, url.Values{}, &v)
		if err != nil {
			return PendingShares{}, err
		}
		after = id
	} else if err := u.pendingGroups(ctx, actor, &out); err != nil {
		return PendingShares{}, err
	}
	if !actor.HasScope(models.ScopeRequestsRead) {
		return out, nil
	}
	keys, err := models.ListOpenableFileRequestKeys(ctx, u.db, actor.User.ID, after, pendingScanKeys)
	if err != nil {
		return PendingShares{}, err
	}
	last := int64(0)
	for _, k := range keys {
		entry, err := pendingRequest(ctx, u.db, k)
		if err != nil {
			return PendingShares{}, err
		}
		last = k.ID
		if entry != nil {
			out.Requests = append(out.Requests, *entry)
			if len(out.Requests) == PendingSharesPage {
				break
			}
		}
	}
	if last != 0 && (len(keys) == pendingScanKeys || len(out.Requests) == PendingSharesPage) {
		next, err := encodeCursor(pendingSortKey, struct{}{}, last, url.Values{})
		if err != nil {
			return PendingShares{}, err
		}
		out.NextCursor = &next
	}
	return out, nil
}

// pendingRequest returns the entry of the link key k, or nil when no
// recipient waits for a share of it.
func pendingRequest(ctx context.Context, q models.Querier, k models.FileRequestKey) (*PendingRequestShares, error) {
	r, err := models.GetFileRequest(ctx, q, *k.FileRequestID)
	if err != nil {
		return nil, err
	}
	rc, err := recipientsOf(ctx, q, &r)
	if err != nil {
		return nil, err
	}
	shares, err := models.ListFileRequestKeyShares(ctx, q, k.ID)
	if err != nil {
		return nil, err
	}
	var users, groups []int64
	for _, s := range shares {
		if s.UserID != nil {
			users = append(users, *s.UserID)
		} else {
			groups = append(groups, *s.GroupID)
		}
	}
	entry := PendingRequestShares{FileRequestID: r.ID, Title: r.Title, RequestKeyID: k.ID, Groups: []PendingGroup{}}
	if entry.Users, err = pendingUsers(ctx, q, rc.users, users); err != nil {
		return nil, err
	}
	for _, gid := range rc.groups {
		if slices.Contains(groups, gid) {
			continue
		}
		active, _, err := groupKey(ctx, q, gid)
		if err != nil {
			return nil, err
		}
		if active != nil {
			entry.Groups = append(entry.Groups, PendingGroup{GroupID: gid, GroupKeyID: active.GroupKeyID, PublicKey: active.PublicKey})
		}
	}
	if len(entry.Users) == 0 && len(entry.Groups) == 0 {
		return nil, nil
	}
	return &entry, nil
}

// pendingGroups fills the group lists of out for the groups of actor.
func (u *Users) pendingGroups(ctx context.Context, actor *Actor, out *PendingShares) error {
	groups, err := models.ListGroupsByIDs(ctx, u.db, actor.GroupIDs)
	if err != nil {
		return err
	}
	slices.SortFunc(groups, func(a, b models.Group) int { return int(a.ID - b.ID) })
	for _, g := range groups {
		if g.DeletedAt != nil {
			continue
		}
		ref := GroupRef{ID: g.ID, Name: g.Name}
		active, holders, err := groupKey(ctx, u.db, g.ID)
		if err != nil {
			return err
		}
		switch {
		case active == nil:
			out.GroupsWithoutKey = append(out.GroupsWithoutKey, ref)
			continue
		case len(holders) == 0:
			out.GroupsWithoutHolders = append(out.GroupsWithoutHolders, ref)
			continue
		case !slices.Contains(holders, actor.User.ID):
			continue
		}
		members, err := models.ListGroupMembers(ctx, u.db, g.ID)
		if err != nil {
			return err
		}
		ids := make([]int64, len(members))
		for i, m := range members {
			ids[i] = m.UserID
		}
		users, err := pendingUsers(ctx, u.db, ids, holders)
		if err != nil {
			return err
		}
		if len(users) > 0 {
			out.Groups = append(out.Groups, PendingGroupShares{GroupID: g.ID, Name: g.Name, GroupKeyID: active.GroupKeyID, Users: users})
		}
	}
	return nil
}
