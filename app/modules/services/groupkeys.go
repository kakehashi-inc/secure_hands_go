package services

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
)

// Members of the bodies of the group key and link key operations named in
// the errors.
const (
	publicKeyField          = "public_key"
	prevGroupKeyIDField     = "prev_group_key_id"
	prevPrivateWrappedField = "prev_private_wrapped"
	sharesField             = "shares"
	groupKeyIDField         = "group_key_id"
	// MaxKeyShares is the most entries of shares in one request.
	MaxKeyShares = 1000
)

// GroupKeyGeneration is one generation of the key of a group.
type GroupKeyGeneration struct {
	GroupKeyID         int64         `json:"group_key_id"`
	PublicKey          string        `json:"public_key"`
	Fingerprint        string        `json:"fingerprint"`
	PrevGroupKeyID     *int64        `json:"prev_group_key_id"`
	PrevPrivateWrapped *string       `json:"prev_private_wrapped"`
	CreatedAt          i18n.UTCTime  `json:"created_at"`
	RetiredAt          *i18n.UTCTime `json:"retired_at"`
}

// GroupKeyShare is the share of the active generation of a group key for
// the caller.
type GroupKeyShare struct {
	GroupKeyID        int64  `json:"group_key_id"`
	UserKeyID         int64  `json:"user_key_id"`
	WrappedPrivateKey string `json:"wrapped_private_key"`
}

// GroupKeyMemberStatus is a member of a group with the state of its share
// of the group key.
type GroupKeyMemberStatus struct {
	ID            int64   `json:"id"`
	DisplayName   string  `json:"display_name"`
	UserKeyID     *int64  `json:"user_key_id"`
	ECDHPublicKey *string `json:"ecdh_public_key"`
	E2EStatus     string  `json:"e2e_status"`
}

// GroupKeyring is the answer of GET /me/groups/{id}/e2e-keys.
type GroupKeyring struct {
	GroupID             int64                  `json:"group_id"`
	Generations         []GroupKeyGeneration   `json:"generations"`
	MyShare             *GroupKeyShare         `json:"my_share"`
	Members             []GroupKeyMemberStatus `json:"members"`
	E2ERekeySuggestedAt *i18n.UTCTime          `json:"e2e_rekey_suggested_at"`
}

// UserKeyShare is a private key wrapped for the end-to-end key of a user.
type UserKeyShare struct {
	UserID            int64  `json:"user_id"`
	UserKeyID         int64  `json:"user_key_id"`
	WrappedPrivateKey string `json:"wrapped_private_key"`
}

// GroupKeyCreate is the body of POST /me/groups/{id}/e2e-keys.
type GroupKeyCreate struct {
	PublicKey          Optional[string]         `json:"public_key"`
	PrevGroupKeyID     Optional[int64]          `json:"prev_group_key_id"`
	PrevPrivateWrapped Optional[string]         `json:"prev_private_wrapped"`
	Shares             Optional[[]UserKeyShare] `json:"shares"`
}

// GroupKeySharesInput is the body of POST /me/groups/{id}/e2e-key-shares.
type GroupKeySharesInput struct {
	GroupKeyID Optional[int64]          `json:"group_key_id"`
	Shares     Optional[[]UserKeyShare] `json:"shares"`
}

// userShares checks the shares member in: required, 1 to MaxKeyShares
// entries with valid ids, one per user, each wrap 126 bytes. It returns the
// wraps by index.
func userShares(in Optional[[]UserKeyShare], errs *[]FieldError) [][]byte {
	if !in.Present() || len(in.Value) == 0 {
		*errs = append(*errs, Field(sharesField, RuleRequired))
		return nil
	}
	if len(in.Value) > MaxKeyShares {
		*errs = append(*errs, FieldLimit(sharesField, RuleOutOfRange, MaxKeyShares))
		return nil
	}
	wraps := make([][]byte, len(in.Value))
	seen := map[int64]bool{}
	for i, s := range in.Value {
		field := sharesField + "[" + strconv.Itoa(i) + "]"
		if s.UserID < 1 || s.UserKeyID < 1 || seen[s.UserID] {
			*errs = append(*errs, Field(field, RuleInvalidFormat))
			continue
		}
		seen[s.UserID] = true
		wraps[i] = decodeSized(field+".wrapped_private_key", s.WrappedPrivateKey, encryption.E2EECDHWrapSize, errs)
	}
	return wraps
}

// requireGroupMember returns the active group with id when the user of
// actor is its member, read through q; a missing group is ErrNotFound and
// one the user does not belong to forbidden not_group_member, for the
// administrators too.
func requireGroupMember(ctx context.Context, q models.Querier, actor *Actor, id int64) (models.Group, error) {
	if actor.Local {
		return models.Group{}, errNoAccount
	}
	group, err := getActiveGroup(ctx, q, id)
	if err != nil {
		return group, err
	}
	if _, err := models.GetGroupMember(ctx, q, id, actor.User.ID); errors.Is(err, sql.ErrNoRows) {
		return group, Forbidden(ReasonNotGroupMember)
	} else if err != nil {
		return group, err
	}
	return group, nil
}

// checkUserShares checks that every share names a member of the group
// (state_conflict e2e_key_changed otherwise) whose active end-to-end key
// is user_key_id (e2e_key_changed otherwise).
func checkUserShares(ctx context.Context, q models.Querier, groupID int64, shares []UserKeyShare) error {
	ids := make([]int64, len(shares))
	for i, s := range shares {
		ids[i] = s.UserID
	}
	keys, err := models.ListActiveUserE2EKeys(ctx, q, ids)
	if err != nil {
		return err
	}
	keyOf := map[int64]int64{}
	for _, k := range keys {
		keyOf[k.UserID] = k.ID
	}
	for _, s := range shares {
		if keyOf[s.UserID] != s.UserKeyID {
			return StateConflict(ReasonE2EKeyChanged, "an end-to-end key changed", 0)
		}
		if groupID == 0 {
			continue
		}
		if _, err := models.GetGroupMember(ctx, q, groupID, s.UserID); errors.Is(err, sql.ErrNoRows) {
			return StateConflict(ReasonE2EKeyChanged, "a user is no longer a member of the group", 0)
		} else if err != nil {
			return err
		}
	}
	return nil
}

// GetMyGroupKeys returns the key of the group with id to one of its
// members: every generation, the share of the caller of the active one,
// the members with their keys and states, and the rekey mark.
func (g *Groups) GetMyGroupKeys(ctx context.Context, actor *Actor, id int64) (GroupKeyring, error) {
	group, err := requireGroupMember(ctx, g.users.db, actor, id)
	if err != nil {
		return GroupKeyring{}, err
	}
	q := g.users.db
	gens, err := models.ListGroupE2EKeys(ctx, q, id)
	if err != nil {
		return GroupKeyring{}, err
	}
	out := GroupKeyring{
		GroupID: id, Generations: make([]GroupKeyGeneration, 0, len(gens)), Members: []GroupKeyMemberStatus{},
		E2ERekeySuggestedAt: optionalUTCTime(group.E2ERekeySuggestedAt),
	}
	var holders []int64
	for i := len(gens) - 1; i >= 0; i-- {
		k := gens[i]
		gen := GroupKeyGeneration{
			GroupKeyID: k.ID, PublicKey: b64(k.PublicKey), Fingerprint: security.KeyFingerprint(k.PublicKey),
			PrevGroupKeyID: k.PrevKeyID, CreatedAt: utcTime(k.CreatedAt), RetiredAt: optionalUTCTime(k.RetiredAt),
		}
		if k.PrevPrivateWrapped != nil {
			gen.PrevPrivateWrapped = new(b64(k.PrevPrivateWrapped))
		}
		out.Generations = append(out.Generations, gen)
		if k.RetiredAt != nil {
			continue
		}
		if holders, err = models.ListGroupE2EKeyHolders(ctx, q, k.ID); err != nil {
			return GroupKeyring{}, err
		}
		mine, err := models.GetGroupE2EKeyShare(ctx, q, k.ID, actor.User.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return GroupKeyring{}, err
		}
		if err == nil {
			own, err := activeUserKey(ctx, q, actor.User.ID)
			if err != nil {
				return GroupKeyring{}, err
			}
			if own != nil {
				out.MyShare = &GroupKeyShare{GroupKeyID: k.ID, UserKeyID: own.ID, WrappedPrivateKey: b64(mine.WrappedPrivateKey)}
			}
		}
	}
	members, err := models.ListGroupMembers(ctx, q, id)
	if err != nil {
		return GroupKeyring{}, err
	}
	ids := make([]int64, len(members))
	for i, m := range members {
		ids[i] = m.UserID
	}
	users, err := models.ListUsersByIDs(ctx, q, ids)
	if err != nil {
		return GroupKeyring{}, err
	}
	keys, err := models.ListActiveUserE2EKeys(ctx, q, ids)
	if err != nil {
		return GroupKeyring{}, err
	}
	keyOf := map[int64]models.UserE2EKey{}
	var withKey []int64
	for _, k := range keys {
		keyOf[k.UserID] = k
		withKey = append(withKey, k.UserID)
	}
	for _, user := range users {
		m := GroupKeyMemberStatus{ID: user.ID, DisplayName: user.DisplayName, E2EStatus: memberE2EStatus(user.ID, holders, withKey)}
		if k, ok := keyOf[user.ID]; ok {
			m.UserKeyID, m.ECDHPublicKey = &k.ID, new(b64(k.ECDHPublicKey))
		}
		out.Members = append(out.Members, m)
	}
	slices.SortFunc(out.Members, func(a, b GroupKeyMemberStatus) int { return int(a.ID - b.ID) })
	return out, nil
}

// CreateMyGroupKey registers a new generation of the key of the group
// with id, made by one of its members with an end-to-end key: the public
// key, the shares for the members (the caller among them) and, when the
// group has an active generation that a member holds, that generation's
// private key wrapped with the new public key (prev_group_key_id must then
// be the active generation and the caller must hold it). A request that no
// longer fits the generations is state_conflict group_key_changed. The
// previous generation is retired with its shares removed, and the rekey
// mark of the group is cleared.
func (g *Groups) CreateMyGroupKey(ctx context.Context, actor *Actor, id int64, in GroupKeyCreate) (GroupKeyGeneration, error) {
	errs := notNullable(nullMember{prevGroupKeyIDField, in.PrevGroupKeyID.Null},
		nullMember{prevPrivateWrappedField, in.PrevPrivateWrapped.Null})
	var public, prevWrapped []byte
	if in.PublicKey.Present() {
		public = decodePublicKey(publicKeyField, in.PublicKey.Value, &errs)
	} else {
		errs = append(errs, Field(publicKeyField, RuleRequired))
	}
	switch {
	case in.PrevGroupKeyID.Present() != in.PrevPrivateWrapped.Present():
		errs = append(errs, Field(prevPrivateWrappedField, RuleRequired))
	case in.PrevPrivateWrapped.Present():
		prevWrapped = decodeSized(prevPrivateWrappedField, in.PrevPrivateWrapped.Value, encryption.E2EECDHWrapSize, &errs)
	}
	wraps := userShares(in.Shares, &errs)
	if len(errs) > 0 {
		return GroupKeyGeneration{}, Invalid(errs...)
	}
	if !actor.Local && !slices.ContainsFunc(in.Shares.Value, func(s UserKeyShare) bool { return s.UserID == actor.User.ID }) {
		return GroupKeyGeneration{}, Invalid(Field(sharesField, RuleRequired))
	}
	if err := requireE2EAvailable(g.users.snapshot(ctx)); err != nil {
		return GroupKeyGeneration{}, err
	}
	var out GroupKeyGeneration
	err := g.users.audit.inTx(ctx, g.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		if _, err := requireGroupMember(ctx, tx, actor, id); err != nil {
			return err
		}
		if own, err := activeUserKey(ctx, tx, actor.User.ID); err != nil {
			return err
		} else if own == nil {
			return StateConflict(ReasonE2EKeyRequired, "the caller has no end-to-end key", 0)
		}
		active, holders, err := groupKey(ctx, tx, id)
		if err != nil {
			return err
		}
		switch {
		case active == nil || len(holders) == 0:
			if in.PrevGroupKeyID.Present() {
				return StateConflict(ReasonGroupKeyChanged, "the group key changed", 0)
			}
		case !in.PrevGroupKeyID.Present() || in.PrevGroupKeyID.Value != active.GroupKeyID ||
			!slices.Contains(holders, actor.User.ID):
			return StateConflict(ReasonGroupKeyChanged, "the group key changed", 0)
		}
		if err := checkUserShares(ctx, tx, id, in.Shares.Value); err != nil {
			return err
		}
		now := g.users.now().Unix()
		var prevID *int64
		if active != nil {
			if err := models.RetireGroupE2EKey(ctx, tx, active.GroupKeyID, now); err != nil {
				return err
			}
			if err := models.DeleteGroupE2EKeyShares(ctx, tx, active.GroupKeyID); err != nil {
				return err
			}
			if in.PrevGroupKeyID.Present() {
				prevID = &active.GroupKeyID
			}
		}
		k := models.GroupE2EKey{
			GroupID: id, PublicKey: public, PrevKeyID: prevID, PrevPrivateWrapped: prevWrapped,
			CreatedByUserID: actor.User.ID, CreatedAt: now,
		}
		if prevID == nil {
			k.PrevPrivateWrapped = nil
		}
		if err := models.InsertGroupE2EKey(ctx, tx, &k); err != nil {
			return err
		}
		for i, s := range in.Shares.Value {
			if err := models.InsertGroupE2EKeyShare(ctx, tx, models.GroupE2EKeyShare{
				GroupE2EKeyID: k.ID, UserID: s.UserID, WrappedByUserID: actor.User.ID,
				WrappedPrivateKey: wraps[i], CreatedAt: now,
			}); err != nil {
				return err
			}
		}
		if err := models.SetGroupRekeySuggestion(ctx, tx, id, nil); err != nil {
			return err
		}
		out = GroupKeyGeneration{
			GroupKeyID: k.ID, PublicKey: b64(k.PublicKey), Fingerprint: security.KeyFingerprint(k.PublicKey),
			PrevGroupKeyID: k.PrevKeyID, CreatedAt: utcTime(now),
		}
		if k.PrevPrivateWrapped != nil {
			out.PrevPrivateWrapped = new(b64(k.PrevPrivateWrapped))
		}
		details := map[string]any{"group_key_id": k.ID, "shares": len(in.Shares.Value)}
		if prevID != nil {
			details["prev_group_key_id"] = *prevID
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionGroupE2EKeyCreate, TargetType: TargetGroup, TargetID: id, Details: details,
		})
	})
	return out, err
}

// ShareMyGroupKey registers shares of the active generation of the key of
// the group with id for members waiting for one, by a member that holds
// it. group_key_id must be the active generation (state_conflict
// group_key_changed otherwise); shares for users that already hold one are
// skipped.
func (g *Groups) ShareMyGroupKey(ctx context.Context, actor *Actor, id int64, in GroupKeySharesInput) error {
	errs := notNullable(nullMember{groupKeyIDField, in.GroupKeyID.Null})
	if !in.GroupKeyID.Present() && !in.GroupKeyID.Null {
		errs = append(errs, Field(groupKeyIDField, RuleRequired))
	}
	wraps := userShares(in.Shares, &errs)
	if len(errs) > 0 {
		return Invalid(errs...)
	}
	return g.users.audit.inTx(ctx, g.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		if _, err := requireGroupMember(ctx, tx, actor, id); err != nil {
			return err
		}
		active, holders, err := groupKey(ctx, tx, id)
		if err != nil {
			return err
		}
		if active == nil || active.GroupKeyID != in.GroupKeyID.Value {
			return StateConflict(ReasonGroupKeyChanged, "the group key changed", 0)
		}
		if !slices.Contains(holders, actor.User.ID) {
			return Forbidden(ReasonE2EKeyUnavailable)
		}
		if err := checkUserShares(ctx, tx, id, in.Shares.Value); err != nil {
			return err
		}
		now := g.users.now().Unix()
		added := 0
		for i, s := range in.Shares.Value {
			if slices.Contains(holders, s.UserID) {
				continue
			}
			if err := models.InsertGroupE2EKeyShare(ctx, tx, models.GroupE2EKeyShare{
				GroupE2EKeyID: active.GroupKeyID, UserID: s.UserID, WrappedByUserID: actor.User.ID,
				WrappedPrivateKey: wraps[i], CreatedAt: now,
			}); err != nil {
				return err
			}
			added++
		}
		if added == 0 {
			return nil
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionGroupE2EKeyShare, TargetType: TargetGroup, TargetID: id,
			Details: map[string]any{"group_key_id": active.GroupKeyID, "shares": added},
		})
	})
}
