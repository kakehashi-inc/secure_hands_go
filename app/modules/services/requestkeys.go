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

// Sources of a recipient of a link key (KeyRecipient.source).
const (
	KeySourceOwner       = "owner"
	KeySourceOwnerGroup  = "owner_group"
	KeySourceMember      = "member"
	KeySourceMemberGroup = "member_group"
	KeySourceAdmin       = "admin"
	// E2ENoGroupKey: the group recipient has no active generation.
	E2ENoGroupKey     = "no_group_key"
	requestKeyIDField = "request_key_id"
)

// RequestE2EKey is the active key of a link (FileRequest.e2e_key).
type RequestE2EKey struct {
	RequestKeyID int64  `json:"request_key_id"`
	PublicKey    string `json:"public_key"`
	Fingerprint  string `json:"fingerprint"`
}

// KeyShare is a private key wrapped for a user (UserID with UserKeyID) or
// for a group (GroupID with GroupKeyID).
type KeyShare struct {
	UserID            int64  `json:"user_id,omitzero"`
	UserKeyID         int64  `json:"user_key_id,omitzero"`
	GroupID           int64  `json:"group_id,omitzero"`
	GroupKeyID        int64  `json:"group_key_id,omitzero"`
	WrappedPrivateKey string `json:"wrapped_private_key"`
}

// RequestE2EKeyInput is the e2e_key member of the link operations: a new
// key pair of the link made by the client, with its private key wrapped
// for the recipients.
type RequestE2EKeyInput struct {
	PublicKey Optional[string]     `json:"public_key"`
	Shares    Optional[[]KeyShare] `json:"shares"`
}

// RequestKeyRotate is the body of POST /file-requests/{id}/keys.
type RequestKeyRotate struct {
	E2EKey Optional[RequestE2EKeyInput] `json:"e2e_key"`
}

// KeySharesInput is the body of POST /file-requests/{id}/key-shares.
type KeySharesInput struct {
	RequestKeyID Optional[int64]      `json:"request_key_id"`
	Shares       Optional[[]KeyShare] `json:"shares"`
}

// RequestKeyWrap is a wrap of a key of a link that the caller can open.
type RequestKeyWrap struct {
	RequestKeyID      int64         `json:"request_key_id"`
	PublicKey         string        `json:"public_key"`
	RetiredAt         *i18n.UTCTime `json:"retired_at"`
	UserID            int64         `json:"user_id,omitzero"`
	UserKeyID         int64         `json:"user_key_id,omitzero"`
	GroupID           int64         `json:"group_id,omitzero"`
	GroupKeyID        int64         `json:"group_key_id,omitzero"`
	WrappedPrivateKey string        `json:"wrapped_private_key"`
}

// RequestKeyWrapList is the answer of GET /file-requests/{id}/keys.
type RequestKeyWrapList struct {
	Items []RequestKeyWrap `json:"items"`
}

// DetachedRequestKey is a wrap of the detached link key of a received file
// without a link for the caller or a group of the caller, with the public
// key of that link key.
type DetachedRequestKey struct {
	RequestKeyID      int64  `json:"request_key_id"`
	PublicKey         string `json:"public_key"`
	UserID            int64  `json:"user_id,omitzero"`
	GroupID           int64  `json:"group_id,omitzero"`
	GroupKeyID        int64  `json:"group_key_id,omitzero"`
	WrappedPrivateKey string `json:"wrapped_private_key"`
}

// DetachedRequestKeyList is the answer of GET
// /received-files/{id}/request-key.
type DetachedRequestKeyList struct {
	Items []DetachedRequestKey `json:"items"`
}

// KeyRecipient is a recipient of the key of a link.
type KeyRecipient struct {
	Kind      string    `json:"kind"`
	User      *UserRef  `json:"user,omitempty"`
	Group     *GroupRef `json:"group,omitempty"`
	Source    string    `json:"source"`
	E2EStatus string    `json:"e2e_status"`
}

// KeyRecipientList is the answer of GET /file-requests/{id}/key-recipients.
type KeyRecipientList struct {
	Items []KeyRecipient `json:"items"`
}

// linkRecipients are the recipients of the key of a link with their
// sources: the owning user, the member users and the administrators, and
// the owning group and the member groups.
type linkRecipients struct {
	users  []int64
	source map[int64]string
	groups []int64
	gsrc   map[int64]string
}

// recipientsOf returns the recipients of the key of r.
func recipientsOf(ctx context.Context, q models.Querier, r *models.FileRequest) (linkRecipients, error) {
	rc := linkRecipients{source: map[int64]string{}, gsrc: map[int64]string{}}
	addUser := func(id int64, source string) {
		if _, ok := rc.source[id]; !ok {
			rc.users = append(rc.users, id)
			rc.source[id] = source
		}
	}
	if r.OwnerUserID != nil {
		addUser(*r.OwnerUserID, KeySourceOwner)
	}
	members, err := models.ListFileRequestMembers(ctx, q, r.ID)
	if err != nil {
		return rc, err
	}
	for _, m := range members {
		addUser(m.UserID, KeySourceMember)
	}
	admins, err := models.ListActiveAdminIDs(ctx, q)
	if err != nil {
		return rc, err
	}
	for _, id := range admins {
		addUser(id, KeySourceAdmin)
	}
	if r.OwnerGroupID != nil {
		rc.groups = append(rc.groups, *r.OwnerGroupID)
		rc.gsrc[*r.OwnerGroupID] = KeySourceOwnerGroup
	}
	memberGroups, err := models.ListFileRequestMemberGroups(ctx, q, r.ID)
	if err != nil {
		return rc, err
	}
	for _, m := range memberGroups {
		if _, ok := rc.gsrc[m.GroupID]; !ok {
			rc.groups = append(rc.groups, m.GroupID)
			rc.gsrc[m.GroupID] = KeySourceMemberGroup
		}
	}
	return rc, nil
}

// keyShares checks the shares member of field in: 1 to MaxKeyShares
// entries, each for exactly one user (with user_key_id) or one group (with
// group_key_id), one per recipient, each wrap 126 bytes. It returns the
// wraps by index.
func keyShares(field string, in Optional[[]KeyShare], required bool, errs *[]FieldError) [][]byte {
	if !in.Present() || len(in.Value) == 0 {
		if required || in.Set {
			*errs = append(*errs, Field(field, RuleRequired))
		}
		return nil
	}
	if len(in.Value) > MaxKeyShares {
		*errs = append(*errs, FieldLimit(field, RuleOutOfRange, MaxKeyShares))
		return nil
	}
	wraps := make([][]byte, len(in.Value))
	users, groups := map[int64]bool{}, map[int64]bool{}
	for i, s := range in.Value {
		name := field + "[" + strconv.Itoa(i) + "]"
		user := s.UserID > 0 && s.UserKeyID > 0 && s.GroupID == 0 && s.GroupKeyID == 0 && !users[s.UserID]
		group := s.GroupID > 0 && s.GroupKeyID > 0 && s.UserID == 0 && s.UserKeyID == 0 && !groups[s.GroupID]
		if !user && !group {
			*errs = append(*errs, Field(name, RuleInvalidFormat))
			continue
		}
		if user {
			users[s.UserID] = true
		} else {
			groups[s.GroupID] = true
		}
		wraps[i] = decodeSized(name+".wrapped_private_key", s.WrappedPrivateKey, encryption.E2EECDHWrapSize, errs)
	}
	return wraps
}

// requestKeyInput is a checked e2e_key member.
type requestKeyInput struct {
	publicKey []byte
	shares    []KeyShare
	wraps     [][]byte
}

// parseRequestKey checks the e2e_key member in, which required makes
// required; it returns nil when the member is absent.
func parseRequestKey(in Optional[RequestE2EKeyInput], required bool, errs *[]FieldError) *requestKeyInput {
	if !in.Present() {
		if required || in.Null {
			*errs = append(*errs, Field(e2eKeyField, RuleRequired))
		}
		return nil
	}
	out := &requestKeyInput{shares: in.Value.Shares.Value}
	if in.Value.PublicKey.Present() {
		out.publicKey = decodePublicKey(e2eKeyField+".public_key", in.Value.PublicKey.Value, errs)
	} else {
		*errs = append(*errs, Field(e2eKeyField+".public_key", RuleRequired))
	}
	out.wraps = keyShares(e2eKeyField+".shares", in.Value.Shares, true, errs)
	return out
}

// checkShareTargets checks shares against the recipients rc of a link:
// every share must name a recipient (validation_failed field, rule
// not_allowed), a user share the active end-to-end key of its user
// (state_conflict e2e_key_changed) and a group share the active generation
// of its group (state_conflict group_key_changed).
func checkShareTargets(ctx context.Context, q models.Querier, field string, rc linkRecipients, shares []KeyShare) error {
	var userIDs []int64
	for _, s := range shares {
		switch {
		case s.UserID != 0 && !slices.Contains(rc.users, s.UserID),
			s.GroupID != 0 && !slices.Contains(rc.groups, s.GroupID):
			return Invalid(Field(field, RuleNotAllowed))
		case s.UserID != 0:
			userIDs = append(userIDs, s.UserID)
		}
	}
	keys, err := models.ListActiveUserE2EKeys(ctx, q, userIDs)
	if err != nil {
		return err
	}
	keyOf := map[int64]int64{}
	for _, k := range keys {
		keyOf[k.UserID] = k.ID
	}
	for _, s := range shares {
		if s.UserID != 0 && keyOf[s.UserID] != s.UserKeyID {
			return StateConflict(ReasonE2EKeyChanged, "an end-to-end key changed", 0)
		}
		if s.GroupID == 0 {
			continue
		}
		active, err := models.GetActiveGroupE2EKey(ctx, q, s.GroupID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && active.ID != s.GroupKeyID) {
			return StateConflict(ReasonGroupKeyChanged, "the group key changed", 0)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// installRequestKey makes in the active key of the link r for actor at
// now: the caller needs an end-to-end key (state_conflict
// e2e_key_required), the shares must fit the recipients
// (checkShareTargets), and a caller that is a user recipient must wrap the
// key for itself (validation_failed e2e_key.shares, rule required). The
// active key before it is retired with its shares kept, and the rekey mark
// of the link is cleared in r.
func installRequestKey(ctx context.Context, tx *sql.Tx, actor *Actor, r *models.FileRequest, in *requestKeyInput, now int64) (int64, error) {
	if actor.Local {
		return 0, errNoAccount
	}
	if own, err := activeUserKey(ctx, tx, actor.User.ID); err != nil {
		return 0, err
	} else if own == nil {
		return 0, StateConflict(ReasonE2EKeyRequired, "the caller has no end-to-end key", 0)
	}
	rc, err := recipientsOf(ctx, tx, r)
	if err != nil {
		return 0, err
	}
	if err := checkShareTargets(ctx, tx, e2eKeyField+".shares", rc, in.shares); err != nil {
		return 0, err
	}
	if slices.Contains(rc.users, actor.User.ID) &&
		!slices.ContainsFunc(in.shares, func(s KeyShare) bool { return s.UserID == actor.User.ID }) {
		return 0, Invalid(Field(e2eKeyField+".shares", RuleRequired))
	}
	if err := models.RetireFileRequestKey(ctx, tx, r.ID, now); err != nil {
		return 0, err
	}
	k := models.FileRequestKey{FileRequestID: &r.ID, PublicKey: in.publicKey, CreatedByUserID: actor.User.ID, CreatedAt: now}
	if err := models.InsertFileRequestKey(ctx, tx, &k); err != nil {
		return 0, err
	}
	if err := insertKeyShares(ctx, tx, actor, k.ID, in.shares, in.wraps, now); err != nil {
		return 0, err
	}
	r.E2ERekeySuggestedAt = nil
	return k.ID, nil
}

// insertKeyShares adds the shares with their wraps to the link key keyID,
// wrapped by the user of actor at now.
func insertKeyShares(ctx context.Context, tx *sql.Tx, actor *Actor, keyID int64, shares []KeyShare, wraps [][]byte, now int64) error {
	for i, s := range shares {
		row := models.FileRequestKeyShare{
			FileRequestKeyID: keyID, WrappedByUserID: actor.User.ID, WrappedPrivateKey: wraps[i], CreatedAt: now,
		}
		if s.UserID != 0 {
			row.UserID = &s.UserID
		} else {
			row.GroupID, row.GroupKeyID = &s.GroupID, &s.GroupKeyID
		}
		if err := models.InsertFileRequestKeyShare(ctx, tx, &row); err != nil {
			return err
		}
	}
	return nil
}

// pruneRequestShares removes, at now, the shares of every key of the link
// r for users and groups that are no longer its recipients, and marks the
// link for a new key (in r too) when it removed any.
func pruneRequestShares(ctx context.Context, tx *sql.Tx, r *models.FileRequest, now int64) error {
	rc, err := recipientsOf(ctx, tx, r)
	if err != nil {
		return err
	}
	n, err := models.DeleteRequestKeySharesOutside(ctx, tx, r.ID, rc.users, rc.groups)
	if err != nil || n == 0 {
		return err
	}
	r.E2ERekeySuggestedAt = &now
	return models.SetFileRequestRekeySuggestion(ctx, tx, r.ID, &now)
}

// canOpenRequestKey reports whether the user of actor can open the link
// key keyID: through a share for the user, or a share for a group of the
// user whose active generation the user holds.
func canOpenRequestKey(ctx context.Context, q models.Querier, actor *Actor, keyID int64) (bool, error) {
	shares, err := models.ListFileRequestKeyShares(ctx, q, keyID)
	if err != nil {
		return false, err
	}
	held, err := models.ListUserGroupE2EKeyIDs(ctx, q, actor.User.ID, actor.GroupIDs)
	if err != nil {
		return false, err
	}
	for _, s := range shares {
		if s.UserID != nil && *s.UserID == actor.User.ID {
			return true, nil
		}
		if s.GroupID != nil && slices.Contains(actor.GroupIDs, *s.GroupID) {
			active, err := models.GetActiveGroupE2EKey(ctx, q, *s.GroupID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return false, err
			}
			if err == nil && slices.Contains(held, active.ID) {
				return true, nil
			}
		}
	}
	return false, nil
}

// RotateFileRequestKey gives the end-to-end encrypted link with id a new
// key pair (the owners and the administrators): the key before it is
// retired and keeps its shares for the files received with it.
func (s *Files) RotateFileRequestKey(ctx context.Context, actor *Actor, id int64, in RequestKeyRotate) (FileRequest, error) {
	var errs []FieldError
	key := parseRequestKey(in.E2EKey, true, &errs)
	if len(errs) > 0 {
		return FileRequest{}, Invalid(errs...)
	}
	if err := requireE2EAvailable(s.snapshot(ctx)); err != nil {
		return FileRequest{}, err
	}
	return s.changeRequest(ctx, actor, id, func(tx *sql.Tx, _ *auditBatch, r *models.FileRequest, rights requestRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.owner || actor.IsAdmin()); err != nil {
			return AuditEvent{}, err
		}
		if !r.E2E {
			return AuditEvent{}, StateConflict("", "the link is not end-to-end encrypted", 0)
		}
		keyID, err := installRequestKey(ctx, tx, actor, r, key, now)
		if err != nil {
			return AuditEvent{}, err
		}
		if err := saveRequest(ctx, tx, r, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionRequestKeyRotate, TargetType: TargetFileRequest, TargetID: r.ID,
			Details: map[string]any{"request_key_id": keyID}}, nil
	})
}

// GetFileRequestKeys returns the wraps of every key of the link with id
// that the caller can open: the shares for the caller and for the groups
// of the caller, with the keys' public keys.
func (s *Files) GetFileRequestKeys(ctx context.Context, actor *Actor, id int64) (RequestKeyWrapList, error) {
	if actor.Local {
		return RequestKeyWrapList{}, errNoAccount
	}
	r, rights, err := loadRequest(ctx, s.db, actor, id)
	if err != nil {
		return RequestKeyWrapList{}, err
	}
	if err := rights.require(rights.files); err != nil {
		return RequestKeyWrapList{}, err
	}
	keys, err := models.ListFileRequestKeys(ctx, s.db, r.ID)
	if err != nil {
		return RequestKeyWrapList{}, err
	}
	own, err := activeUserKey(ctx, s.db, actor.User.ID)
	if err != nil {
		return RequestKeyWrapList{}, err
	}
	out := RequestKeyWrapList{Items: []RequestKeyWrap{}}
	for _, k := range keys {
		shares, err := models.ListFileRequestKeyShares(ctx, s.db, k.ID)
		if err != nil {
			return RequestKeyWrapList{}, err
		}
		for _, sh := range shares {
			w := RequestKeyWrap{RequestKeyID: k.ID, PublicKey: b64(k.PublicKey), RetiredAt: optionalUTCTime(k.RetiredAt),
				WrappedPrivateKey: b64(sh.WrappedPrivateKey)}
			switch {
			case sh.UserID != nil && *sh.UserID == actor.User.ID && own != nil:
				w.UserID, w.UserKeyID = *sh.UserID, own.ID
			case sh.GroupID != nil && slices.Contains(actor.GroupIDs, *sh.GroupID):
				w.GroupID, w.GroupKeyID = *sh.GroupID, *sh.GroupKeyID
			default:
				continue
			}
			out.Items = append(out.Items, w)
		}
	}
	return out, nil
}

// ListFileRequestKeyRecipients returns the recipients of the key of the
// end-to-end encrypted link with id with the state of their shares of the
// active key. Users are named to administrators; others see themselves,
// the owner, the member users and the members of their groups, and the
// other rows without a user.
func (s *Files) ListFileRequestKeyRecipients(ctx context.Context, actor *Actor, id int64) (KeyRecipientList, error) {
	r, rights, err := loadRequest(ctx, s.db, actor, id)
	if err != nil {
		return KeyRecipientList{}, err
	}
	if err := rights.require(rights.files); err != nil {
		return KeyRecipientList{}, err
	}
	out := KeyRecipientList{Items: []KeyRecipient{}}
	if !r.E2E {
		return out, nil
	}
	q := s.db
	rc, err := recipientsOf(ctx, q, &r)
	if err != nil {
		return out, err
	}
	var shares []models.FileRequestKeyShare
	active, err := models.GetActiveFileRequestKey(ctx, q, r.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err == nil {
		if shares, err = models.ListFileRequestKeyShares(ctx, q, active.ID); err != nil {
			return out, err
		}
	}
	withKey, err := models.ListUsersWithActiveE2EKey(ctx, q, rc.users)
	if err != nil {
		return out, err
	}
	users, err := models.ListUsersByIDs(ctx, q, rc.users)
	if err != nil {
		return out, err
	}
	byID := usersByID(users)
	var peers []int64
	if !actor.IsAdmin() {
		for _, g := range actor.GroupIDs {
			members, err := models.ListGroupMembers(ctx, q, g)
			if err != nil {
				return out, err
			}
			for _, m := range members {
				peers = append(peers, m.UserID)
			}
		}
	}
	for _, uid := range rc.users {
		row := KeyRecipient{Kind: OwnerKindUser, Source: rc.source[uid], E2EStatus: E2ENoKey}
		switch {
		case slices.ContainsFunc(shares, func(s models.FileRequestKeyShare) bool { return s.UserID != nil && *s.UserID == uid }):
			row.E2EStatus = E2EReady
		case slices.Contains(withKey, uid):
			row.E2EStatus = E2EAwaitingShare
		}
		if actor.IsAdmin() || actor.IsSelf(uid) || row.Source != KeySourceAdmin || slices.Contains(peers, uid) {
			if u, ok := byID[uid]; ok {
				ref := NewUserRef(actor, u)
				row.User = &ref
			}
		}
		out.Items = append(out.Items, row)
	}
	groups, err := models.ListGroupsByIDs(ctx, q, rc.groups)
	if err != nil {
		return out, err
	}
	for _, gid := range rc.groups {
		row := KeyRecipient{Kind: OwnerKindGroup, Source: rc.gsrc[gid], E2EStatus: E2ENoGroupKey}
		for _, g := range groups {
			if g.ID == gid {
				row.Group = &GroupRef{ID: g.ID, Name: g.Name, Deleted: g.DeletedAt != nil}
			}
		}
		switch {
		case slices.ContainsFunc(shares, func(s models.FileRequestKeyShare) bool { return s.GroupID != nil && *s.GroupID == gid }):
			row.E2EStatus = E2EReady
		default:
			if _, err := models.GetActiveGroupE2EKey(ctx, q, gid); err == nil {
				row.E2EStatus = E2EAwaitingShare
			} else if !errors.Is(err, sql.ErrNoRows) {
				return out, err
			}
		}
		out.Items = append(out.Items, row)
	}
	return out, nil
}

// ShareFileRequestKey registers wraps of the key request_key_id of the
// link with id for recipients waiting for one, by a user who can open that
// key (forbidden e2e_key_unavailable otherwise). The key must belong to the
// link (state_conflict request_key_changed otherwise) and the shares must
// fit the recipients (checkShareTargets); recipients that already have a
// share of the key are skipped.
func (s *Files) ShareFileRequestKey(ctx context.Context, actor *Actor, id int64, in KeySharesInput) error {
	errs := notNullable(nullMember{requestKeyIDField, in.RequestKeyID.Null})
	if !in.RequestKeyID.Present() && !in.RequestKeyID.Null {
		errs = append(errs, Field(requestKeyIDField, RuleRequired))
	}
	wraps := keyShares(sharesField, in.Shares, true, &errs)
	if len(errs) > 0 {
		return Invalid(errs...)
	}
	if actor.Local {
		return errNoAccount
	}
	return s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		r, rights, err := loadRequest(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if err := rights.require(rights.files); err != nil {
			return err
		}
		key, err := models.GetFileRequestKey(ctx, tx, in.RequestKeyID.Value)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (key.FileRequestID == nil || *key.FileRequestID != r.ID)) {
			return StateConflict(ReasonRequestKeyChanged, "the link key changed", 0)
		}
		if err != nil {
			return err
		}
		if ok, err := canOpenRequestKey(ctx, tx, actor, key.ID); err != nil {
			return err
		} else if !ok {
			return Forbidden(ReasonE2EKeyUnavailable)
		}
		rc, err := recipientsOf(ctx, tx, &r)
		if err != nil {
			return err
		}
		if err := checkShareTargets(ctx, tx, sharesField, rc, in.Shares.Value); err != nil {
			return err
		}
		existing, err := models.ListFileRequestKeyShares(ctx, tx, key.ID)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		for i, sh := range in.Shares.Value {
			if slices.ContainsFunc(existing, func(e models.FileRequestKeyShare) bool {
				return (sh.UserID != 0 && e.UserID != nil && *e.UserID == sh.UserID) ||
					(sh.GroupID != 0 && e.GroupID != nil && *e.GroupID == sh.GroupID)
			}) {
				continue
			}
			if err := insertKeyShares(ctx, tx, actor, key.ID, []KeyShare{sh}, [][]byte{wraps[i]}, now); err != nil {
				return err
			}
			details := map[string]any{"request_key_id": key.ID}
			if sh.UserID != 0 {
				details["recipient"] = map[string]any{"type": OwnerKindUser, "id": sh.UserID}
			} else {
				details["recipient"] = map[string]any{"type": OwnerKindGroup, "id": sh.GroupID}
				details["group_key_id"] = sh.GroupKeyID
			}
			if err := audit.add(ctx, tx, actor, AuditEvent{
				Action: ActionRequestKeyShare, TargetType: TargetFileRequest, TargetID: r.ID, Details: details,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetDetachedRequestKey returns the wraps of the detached link key of the
// received file without a link with id that the caller can open: the share
// for the caller and the shares for the groups of the caller. A file
// without such a key is ErrNotFound.
func (s *Files) GetDetachedRequestKey(ctx context.Context, actor *Actor, id int64) (DetachedRequestKeyList, error) {
	if actor.Local {
		return DetachedRequestKeyList{}, errNoAccount
	}
	f, rights, err := loadFile(ctx, s.db, actor, id)
	if err != nil {
		return DetachedRequestKeyList{}, err
	}
	if !rights.download {
		return DetachedRequestKeyList{}, ErrForbidden
	}
	if !f.Received || f.FileRequestID != nil || f.E2ERequestKeyID == nil {
		return DetachedRequestKeyList{}, ErrNotFound
	}
	key, err := models.GetFileRequestKey(ctx, s.db, *f.E2ERequestKeyID)
	if err != nil {
		return DetachedRequestKeyList{}, err
	}
	shares, err := models.ListFileRequestKeyShares(ctx, s.db, key.ID)
	if err != nil {
		return DetachedRequestKeyList{}, err
	}
	out := DetachedRequestKeyList{Items: []DetachedRequestKey{}}
	for _, sh := range shares {
		d := DetachedRequestKey{RequestKeyID: sh.FileRequestKeyID, PublicKey: b64(key.PublicKey), WrappedPrivateKey: b64(sh.WrappedPrivateKey)}
		switch {
		case sh.UserID != nil && *sh.UserID == actor.User.ID:
			d.UserID = *sh.UserID
		case sh.GroupID != nil && slices.Contains(actor.GroupIDs, *sh.GroupID):
			d.GroupID, d.GroupKeyID = *sh.GroupID, *sh.GroupKeyID
		default:
			continue
		}
		out.Items = append(out.Items, d)
	}
	return out, nil
}

// requestKeyDTO returns the e2e_key of a link with the active key k.
func requestKeyDTO(k models.FileRequestKey) *RequestE2EKey {
	return &RequestE2EKey{RequestKeyID: k.ID, PublicKey: b64(k.PublicKey), Fingerprint: security.KeyFingerprint(k.PublicKey)}
}
