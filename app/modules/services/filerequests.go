package services

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Limits of the file request links.
const (
	// MaxRequestTitleLength is the longest title of a link, in characters.
	MaxRequestTitleLength = 200
	// MaxRequestNoteLength is the longest note of a link, in characters.
	MaxRequestNoteLength = 2000
	// MaxRequestMembers is the most members (users and groups together) of
	// one link.
	MaxRequestMembers = 50
)

// Values of the status of a link.
const (
	RequestAccepting = "accepting"
	RequestStopped   = "stopped"
	RequestExpired   = "expired"
)

// Target type of the audit rows of links.
const TargetFileRequest = "file_request"

// Audit actions of the links.
const (
	ActionRequestCreate              = "request.create"
	ActionRequestUpdate              = "request.update"
	ActionRequestDelete              = "request.delete"
	ActionRequestRestore             = "request.restore"
	ActionRequestLinkRegenerate      = "request.link_regenerate"
	ActionRequestMoveToShared        = "request.move_to_shared"
	ActionRequestTransfer            = "request.transfer"
	ActionRequestMemberAdd           = "request.member_add"
	ActionRequestMemberRemove        = "request.member_remove"
	ActionRequestUnlockSuspended     = "request.unlock_suspended"
	ActionRequestPurge               = "request.purge"
	ActionRequestUploaderFileUpdate  = "request.uploader_file_update"
	ActionRequestUploaderFileDelete  = "request.uploader_file_delete"
	ActionRequestUploaderFileRestore = "request.uploader_file_restore"
	ActionRequestKeyShare            = "request.key_share"
	ActionRequestKeyRotate           = "request.key_rotate"
)

// PolicyPasswordRequired is params.policy of policy_violation for a link
// without an access password while the settings require one.
const PolicyPasswordRequired = "password_required"

// Members of the bodies of the link operations named in the errors.
const (
	titleField          = "title"
	noteField           = "note"
	maxFilesField       = "max_files"
	unlimitedFilesField = "unlimited_files"
	maxFileBytesField   = "max_file_bytes"
	unlimitedBytesField = "unlimited_file_bytes"
	e2eKeyField         = "e2e_key"
	membersField        = "members"
	receivedField       = "received"
	toUserIDField       = "to_user_id"
)

// FileRequest is a link in the answers of the API.
type FileRequest struct {
	ID                  int64          `json:"id"`
	Title               string         `json:"title"`
	Note                string         `json:"note"`
	URL                 string         `json:"url"`
	OwnerKind           string         `json:"owner_kind"`
	OwnerUser           *UserRef       `json:"owner_user"`
	OwnerGroup          *GroupRef      `json:"owner_group"`
	CreatedByUser       *UserRef       `json:"created_by_user"`
	SharedByUser        *UserRef       `json:"shared_by_user"`
	IsMember            bool           `json:"is_member"`
	HasPassword         bool           `json:"has_password"`
	ServerEncryption    bool           `json:"server_encryption"`
	E2E                 bool           `json:"e2e"`
	E2EKey              *RequestE2EKey `json:"e2e_key"`
	E2ERekeySuggestedAt *i18n.UTCTime  `json:"e2e_rekey_suggested_at"`
	ExpiresAt           *i18n.UTCTime  `json:"expires_at"`
	MaxFiles            *int64         `json:"max_files"`
	MaxFileBytes        *int64         `json:"max_file_bytes"`
	ReceivedCount       int64          `json:"received_count"`
	Status              string         `json:"status"`
	CreatedAt           i18n.UTCTime   `json:"created_at"`
	UpdatedAt           i18n.UTCTime   `json:"updated_at"`
	DeletedAt           *i18n.UTCTime  `json:"deleted_at"`
	// RowVersion is the ETag of the link.
	RowVersion int64 `json:"-"`
}

// FileRequestPage is the answer of GET /file-requests.
type FileRequestPage struct {
	Items      []FileRequest `json:"items"`
	NextCursor *string       `json:"next_cursor"`
	Total      *int64        `json:"total,omitzero"`
}

// FileRequestCreate is the body of POST /file-requests.
type FileRequestCreate struct {
	Title              Optional[string]             `json:"title"`
	Note               Optional[string]             `json:"note"`
	ExpiresAt          Optional[i18n.UTCTime]       `json:"expires_at"`
	ExpiresIn          Optional[int64]              `json:"expires_in"`
	NoExpiry           Optional[bool]               `json:"no_expiry"`
	MaxFiles           Optional[int64]              `json:"max_files"`
	UnlimitedFiles     Optional[bool]               `json:"unlimited_files"`
	MaxFileBytes       Optional[int64]              `json:"max_file_bytes"`
	UnlimitedFileBytes Optional[bool]               `json:"unlimited_file_bytes"`
	ServerEncryption   Optional[bool]               `json:"server_encryption"`
	E2E                Optional[bool]               `json:"e2e"`
	E2EKey             Optional[RequestE2EKeyInput] `json:"e2e_key"`
	Password           Optional[string]             `json:"password"`
	Shared             Optional[bool]               `json:"shared"`
	OwnerGroupID       Optional[int64]              `json:"owner_group_id"`
	MemberUserIDs      Optional[[]int64]            `json:"member_user_ids"`
	MemberEmails       Optional[[]string]           `json:"member_emails"`
	MemberGroupIDs     Optional[[]int64]            `json:"member_group_ids"`
	// OwnerUserID is the owner that the CLI in local mode chooses when it
	// chooses neither the shared area nor a group.
	OwnerUserID int64 `json:"-"`
}

// FileRequestUpdate is the body of PATCH /file-requests/{id}.
type FileRequestUpdate struct {
	Title            Optional[string]             `json:"title"`
	Note             Optional[string]             `json:"note"`
	ExpiresAt        Optional[i18n.UTCTime]       `json:"expires_at"`
	ExpiresIn        Optional[int64]              `json:"expires_in"`
	MaxFiles         Optional[int64]              `json:"max_files"`
	MaxFileBytes     Optional[int64]              `json:"max_file_bytes"`
	ServerEncryption Optional[bool]               `json:"server_encryption"`
	E2E              Optional[bool]               `json:"e2e"`
	E2EKey           Optional[RequestE2EKeyInput] `json:"e2e_key"`
	Password         Optional[string]             `json:"password"`
}

// FileRequestDelete is the query of DELETE /file-requests/{id}: what
// becomes of the received files (Received, "" when absent) and the
// acceptance of end-to-end losses. ReceiverUserID is the user that the CLI
// in local mode moves the received files to.
type FileRequestDelete struct {
	Received       string
	AcceptE2ELoss  bool
	ReceiverUserID int64
}

// FileRequestTransfer is the body of POST /file-requests/{id}/transfer.
type FileRequestTransfer struct {
	OwnerUserID   Optional[int64]  `json:"owner_user_id"`
	OwnerEmail    Optional[string] `json:"owner_email"`
	OwnerGroupID  Optional[int64]  `json:"owner_group_id"`
	AcceptE2ELoss Optional[bool]   `json:"accept_e2e_loss"`
}

// MoveToShared is the body of POST /file-requests/{id}/move-to-shared.
type MoveToShared struct {
	AcceptE2ELoss Optional[bool] `json:"accept_e2e_loss"`
}

// requestRights is what an actor may do with a link. A link that is not
// visible is answered as not found; an operation that is not allowed on a
// visible link is forbidden.
type requestRights struct {
	// visible is the right to see the row of the link and its URL.
	visible bool
	// files is the right to list, download, delete and restore the
	// received files of the link.
	files bool
	// duplicate is the right to copy a received file of the link.
	duplicate bool
	// edit is the right to change the settings of the link.
	edit bool
	// regenerate is the right to give the link a new URL.
	regenerate bool
	// manage is the right to change the members, delete and restore the
	// link.
	manage bool
	// owner is set for the owner of the link, directly or through a group,
	// and member for its members, directly or through a group.
	owner, member bool
}

// require returns nil when ok, forbidden when the link is visible, and
// not_found otherwise.
func (r requestRights) require(ok bool) error {
	switch {
	case ok:
		return nil
	case r.visible:
		return ErrForbidden
	}
	return ErrNotFound
}

// ownsRequest reports whether actor owns r, directly or through a group.
func ownsRequest(actor *Actor, r *models.FileRequest) bool {
	return (r.OwnerUserID != nil && actor.IsSelf(*r.OwnerUserID)) ||
		(r.OwnerGroupID != nil && slices.Contains(actor.GroupIDs, *r.OwnerGroupID))
}

// sharedRequest reports whether r is in the shared area.
func sharedRequest(r *models.FileRequest) bool {
	return r.OwnerUserID == nil && r.OwnerGroupID == nil
}

// requestRightsOf returns the rights of actor on the link r. The owners
// may do everything; the members see the row, work with the received files
// and edit the settings; shared.view and others.view show the row of a
// shared link and of the link of others, and shared.manage and
// others.manage add editing and a new URL. The user who moved a shared
// link there sees its row. Administrators may do everything.
func requestRightsOf(ctx context.Context, q models.Querier, actor *Actor, r *models.FileRequest) (requestRights, error) {
	var rights requestRights
	if !actor.Local {
		member, err := models.IsFileRequestMember(ctx, q, r.ID, actor.User.ID, actor.GroupIDs)
		if err != nil {
			return rights, err
		}
		rights.member = member
	}
	rights.owner = ownsRequest(actor, r)
	if actor.IsAdmin() || rights.owner {
		rights.visible, rights.files, rights.duplicate, rights.edit = true, true, true, true
		rights.regenerate, rights.manage = true, true
		return rights, nil
	}
	if rights.member {
		rights.visible, rights.files, rights.edit = true, true, true
	}
	if sharedRequest(r) {
		movedBySelf := r.SharedByUserID != nil && actor.IsSelf(*r.SharedByUserID)
		rights.visible = rights.visible || actor.Has(models.PermissionSharedView) || movedBySelf
		rights.edit = rights.edit || actor.Has(models.PermissionSharedManage)
		rights.regenerate = actor.Has(models.PermissionSharedManage)
	} else {
		rights.visible = rights.visible || actor.Has(models.PermissionOthersView)
		rights.edit = rights.edit || actor.Has(models.PermissionOthersManage)
		rights.regenerate = actor.Has(models.PermissionOthersManage)
	}
	return rights, nil
}

// loadRequest reads the link with id that is not in its deletion grace
// period, with the rights of actor; a missing or deleted link and a link
// the actor may not see are not_found.
func loadRequest(ctx context.Context, q models.Querier, actor *Actor, id int64) (models.FileRequest, requestRights, error) {
	r, err := models.GetFileRequest(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && r.DeletedAt != nil) {
		return r, requestRights{}, ErrNotFound
	}
	if err != nil {
		return r, requestRights{}, err
	}
	rights, err := requestRightsOf(ctx, q, actor, &r)
	if err == nil && !rights.visible {
		err = ErrNotFound
	}
	return r, rights, err
}

// requestOwnerKind returns the owner_kind of r.
func requestOwnerKind(r *models.FileRequest) string {
	switch {
	case r.OwnerUserID != nil:
		return OwnerKindUser
	case r.OwnerGroupID != nil:
		return OwnerKindGroup
	}
	return OwnerKindShared
}

// requestOwnerRef returns the owner of r for the audit details: {type, id}.
func requestOwnerRef(r *models.FileRequest) map[string]any {
	switch {
	case r.OwnerUserID != nil:
		return map[string]any{"type": OwnerKindUser, "id": *r.OwnerUserID}
	case r.OwnerGroupID != nil:
		return map[string]any{"type": OwnerKindGroup, "id": *r.OwnerGroupID}
	}
	return map[string]any{"type": OwnerKindShared}
}

// addID returns list with id, which it adds when list does not have it.
func addID(list []int64, id int64) []int64 {
	if !slices.Contains(list, id) {
		list = append(list, id)
	}
	return list
}

// receivedAudience adds to ev the users and the groups that handle the
// received files of the link r: its owner, a user or a group, and its
// members, users and groups.
func receivedAudience(ctx context.Context, q models.Querier, ev *Event, r *models.FileRequest) error {
	if r.OwnerUserID != nil {
		ev.Users = addID(ev.Users, *r.OwnerUserID)
	}
	if r.OwnerGroupID != nil {
		ev.Groups = addID(ev.Groups, *r.OwnerGroupID)
	}
	members, err := models.ListFileRequestMembers(ctx, q, r.ID)
	if err != nil {
		return err
	}
	for _, m := range members {
		ev.Users = addID(ev.Users, m.UserID)
	}
	groups, err := models.ListFileRequestMemberGroups(ctx, q, r.ID)
	if err != nil {
		return err
	}
	for _, g := range groups {
		ev.Groups = addID(ev.Groups, g.GroupID)
	}
	return nil
}

// requestAudience adds to ev the users and the groups that the changes of
// the link r reach: those of its received files (receivedAudience), the
// user who moved it to the shared area, its creator, and those who see
// shared links (a shared link) or the links of others (an owned link).
func requestAudience(ctx context.Context, q models.Querier, ev *Event, r *models.FileRequest) error {
	if err := receivedAudience(ctx, q, ev, r); err != nil {
		return err
	}
	for _, u := range []*int64{r.SharedByUserID, r.CreatedByUserID} {
		if u != nil {
			ev.Users = addID(ev.Users, *u)
		}
	}
	if sharedRequest(r) {
		ev.Shared = true
	} else {
		ev.Owned = true
	}
	return nil
}

// requestEvent returns the request.changed notification of the link r
// (the same link before and after a change).
func requestEvent(ctx context.Context, q models.Querier, links ...*models.FileRequest) (Event, error) {
	ev := Event{Kind: EventRequestChanged}
	for _, r := range links {
		ev.ID = r.ID
		if err := requestAudience(ctx, q, &ev, r); err != nil {
			return ev, err
		}
	}
	return ev, nil
}

// receivedFileEvent returns the file.changed notification of the files
// (the same file before and after a change), adding for a received file
// of a link the audience of its received files (receivedAudience).
func receivedFileEvent(ctx context.Context, q models.Querier, files ...*models.File) (Event, error) {
	ev := fileEvent(files...)
	for _, f := range files {
		if f.FileRequestID == nil {
			continue
		}
		r, err := models.GetFileRequest(ctx, q, *f.FileRequestID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return ev, err
		}
		if err := receivedAudience(ctx, q, &ev, &r); err != nil {
			return ev, err
		}
	}
	return ev, nil
}

// requestStatus returns the status of the link r at now under snap:
// expired once its expiry has come; stopped while it is deleted, the links
// are turned off, the settings require an access password that it does not
// have, or its encryption does not fit the stored policies (server-side
// encryption disabled for a link that asks for it, end-to-end encryption
// required for a link without it or disabled for a link with it);
// accepting otherwise.
func requestStatus(snap *settings.Snapshot, r *models.FileRequest, now int64) string {
	switch {
	case r.ExpiresAt != nil && *r.ExpiresAt <= now:
		return RequestExpired
	case r.DeletedAt != nil, !snap.Bool(settings.RequestsEnabled),
		snap.Bool(settings.RequestsRequirePassword) && r.PasswordHash == nil,
		r.ServerEncryption && snap.String(settings.EncryptionServerPolicy) == settings.PolicyDisabled,
		!r.E2E && snap.String(settings.EncryptionE2EPolicy) == settings.PolicyRequired,
		r.E2E && snap.String(settings.EncryptionE2EPolicy) == settings.PolicyDisabled:
		return RequestStopped
	}
	return RequestAccepting
}

// requestURL returns the URL of the upload page of r under base.
func requestURL(base string, r *models.FileRequest) string {
	return base + "/r/" + r.RequestToken
}

// requestDTOs returns the answers of links to actor.
func (s *Files) requestDTOs(ctx context.Context, q models.Querier, actor *Actor, links []models.FileRequest) ([]FileRequest, error) {
	var userIDs, groupIDs, ids []int64
	for _, r := range links {
		for _, id := range []*int64{r.OwnerUserID, r.CreatedByUserID, r.SharedByUserID} {
			if id != nil {
				userIDs = append(userIDs, *id)
			}
		}
		if r.OwnerGroupID != nil {
			groupIDs = append(groupIDs, *r.OwnerGroupID)
		}
		ids = append(ids, r.ID)
	}
	users, err := models.ListUsersByIDs(ctx, q, compactIDs(userIDs))
	if err != nil {
		return nil, err
	}
	groups, err := models.ListGroupsByIDs(ctx, q, compactIDs(groupIDs))
	if err != nil {
		return nil, err
	}
	counts, err := models.CountRequestsReceivedFiles(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	var memberOf []int64
	if !actor.Local {
		if memberOf, err = models.ListMemberFileRequestIDs(ctx, q, ids, actor.User.ID, actor.GroupIDs); err != nil {
			return nil, err
		}
	}
	keys, err := models.ListActiveFileRequestKeys(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	activeKeys := map[int64]*RequestE2EKey{}
	for _, k := range keys {
		activeKeys[*k.FileRequestID] = requestKeyDTO(k)
	}
	userByID := usersByID(users)
	userRef := func(id *int64) *UserRef {
		if id == nil {
			return nil
		}
		u, ok := userByID[*id]
		if !ok {
			return nil
		}
		ref := NewUserRef(actor, u)
		return &ref
	}
	snap := s.snapshot(ctx)
	base := s.publicURL(ctx)
	now := s.now().Unix()
	out := make([]FileRequest, 0, len(links))
	for i := range links {
		r := &links[i]
		d := FileRequest{
			ID: r.ID, Title: r.Title, Note: r.Note, URL: requestURL(base, r), OwnerKind: requestOwnerKind(r),
			OwnerUser: userRef(r.OwnerUserID), CreatedByUser: userRef(r.CreatedByUserID),
			SharedByUser: userRef(r.SharedByUserID), IsMember: slices.Contains(memberOf, r.ID),
			HasPassword: r.PasswordHash != nil, ServerEncryption: r.ServerEncryption, E2E: r.E2E,
			E2EKey: activeKeys[r.ID], E2ERekeySuggestedAt: optionalUTCTime(r.E2ERekeySuggestedAt),
			ExpiresAt: optionalUTCTime(r.ExpiresAt), MaxFiles: r.MaxFiles, MaxFileBytes: r.MaxFileBytes,
			ReceivedCount: counts[r.ID], Status: requestStatus(snap, r, now), CreatedAt: utcTime(r.CreatedAt),
			UpdatedAt: utcTime(r.UpdatedAt), DeletedAt: optionalUTCTime(r.DeletedAt), RowVersion: r.RowVersion,
		}
		if r.OwnerGroupID != nil {
			for _, g := range groups {
				if g.ID == *r.OwnerGroupID {
					d.OwnerGroup = &GroupRef{ID: g.ID, Name: g.Name, Deleted: g.DeletedAt != nil}
				}
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// requestDTO returns the answer of r to actor.
func (s *Files) requestDTO(ctx context.Context, q models.Querier, actor *Actor, r models.FileRequest) (FileRequest, error) {
	out, err := s.requestDTOs(ctx, q, actor, []models.FileRequest{r})
	if err != nil {
		return FileRequest{}, err
	}
	return out[0], nil
}

// GetFileRequest returns the link with id to actor.
func (s *Files) GetFileRequest(ctx context.Context, actor *Actor, id int64) (FileRequest, error) {
	r, _, err := loadRequest(ctx, s.db, actor, id)
	if err != nil {
		return FileRequest{}, err
	}
	return s.requestDTO(ctx, s.db, actor, r)
}

// saveRequest writes r at now; a row changed by another request since it
// was read is precondition_failed.
func saveRequest(ctx context.Context, tx *sql.Tx, r *models.FileRequest, now int64) error {
	ok, err := models.UpdateFileRequest(ctx, tx, r, now)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPreconditionFailed
	}
	return nil
}

// changeRequest runs fn in a write transaction on the link with id, read
// again with the access of actor; fn may add audit events of its own to
// audit and returns the audit event of the change, or an empty Action when
// nothing changed. The answer is the link after the change, and
// request.changed goes to its audience before and after.
func (s *Files) changeRequest(ctx context.Context, actor *Actor, id int64,
	fn func(tx *sql.Tx, audit *auditBatch, r *models.FileRequest, rights requestRights, now int64) (AuditEvent, error)) (FileRequest, error) {
	var out FileRequest
	err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		r, rights, err := loadRequest(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		before := r
		now := s.now().Unix()
		event, err := fn(tx, audit, &r, rights, now)
		if err != nil {
			return err
		}
		if event.Action != "" {
			if err := audit.add(ctx, tx, actor, event); err != nil {
				return err
			}
			ev, err := requestEvent(ctx, tx, &before, &r)
			if err != nil {
				return err
			}
			audit.notify(ev)
		}
		out, err = s.requestDTO(ctx, tx, actor, r)
		return err
	})
	return out, err
}

// requestTitle returns the stored form of a title: NFC, without control
// characters and surrounding white space, 1 to MaxRequestTitleLength
// characters.
func requestTitle(s string, errs *[]FieldError) string {
	s = cleanText(s, nil)
	switch n := utf8.RuneCountInString(s); {
	case n == 0:
		*errs = append(*errs, FieldLimit(titleField, RuleTooShort, 1))
	case n > MaxRequestTitleLength:
		*errs = append(*errs, FieldLimit(titleField, RuleTooLong, MaxRequestTitleLength))
	}
	return s
}

// requestNote returns the stored form of a note: line breaks as "\n", NFC,
// without other control characters and surrounding white space, at most
// MaxRequestNoteLength characters.
func requestNote(s string, errs *[]FieldError) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = cleanText(s, func(r rune) bool { return r == '\n' })
	if utf8.RuneCountInString(s) > MaxRequestNoteLength {
		*errs = append(*errs, FieldLimit(noteField, RuleTooLong, MaxRequestNoteLength))
	}
	return s
}

// requestExpiryAt checks an expiry of a link set at now: a time (at) or
// seconds from now (in), between MinFileExpirySeconds and
// MaxFileExpirySeconds from now; upload.max_expiry_days does not apply.
func requestExpiryAt(at Optional[i18n.UTCTime], in Optional[int64], now int64, errs *[]FieldError) *int64 {
	switch {
	case at.Present():
		v := at.Value.Time().Unix()
		if v < now+MinFileExpirySeconds || v > now+MaxFileExpirySeconds {
			*errs = append(*errs, FieldLimit(expiresAtField, RuleOutOfRange, now+MaxFileExpirySeconds))
			return nil
		}
		return &v
	case in.Present():
		if in.Value < MinFileExpirySeconds || in.Value > MaxFileExpirySeconds {
			*errs = append(*errs, FieldLimit(expiresInField, RuleOutOfRange, MaxFileExpirySeconds))
			return nil
		}
		v := now + in.Value
		return &v
	}
	return nil
}

// requestLimit checks a limit of a link (max_files or max_file_bytes) of
// value v for actor: at least 1, at most hardLimit for everyone (0 for no
// such limit) and at most userLimit for those who are not administrators.
func requestLimit(actor *Actor, field string, v, userLimit, hardLimit int64, errs *[]FieldError) {
	switch {
	case v < 1:
		*errs = append(*errs, FieldLimit(field, RuleOutOfRange, 1))
	case hardLimit > 0 && v > hardLimit:
		*errs = append(*errs, FieldLimit(field, RuleOutOfRange, hardLimit))
	case !actor.IsAdmin() && v > userLimit:
		*errs = append(*errs, FieldLimit(field, RuleOutOfRange, userLimit))
	}
}

// requireRequestsEnabled returns forbidden (feature_disabled) while the
// links are turned off.
func requireRequestsEnabled(snap *settings.Snapshot) error {
	if !snap.Bool(settings.RequestsEnabled) {
		return Forbidden(ReasonFeatureDisabled)
	}
	return nil
}

// requestKeyMember checks the e2e_key member of a link operation: required
// when the operation turns end-to-end encryption on, not_allowed
// otherwise. It returns nil when the member is absent.
func requestKeyMember(on bool, key Optional[RequestE2EKeyInput], errs *[]FieldError) *requestKeyInput {
	if !on {
		if key.Set {
			*errs = append(*errs, Field(e2eKeyField, RuleNotAllowed))
		}
		return nil
	}
	return parseRequestKey(key, true, errs)
}

// e2eRequired reports whether the settings of snap require end-to-end
// encryption for new files and links: the policy is required and
// end-to-end encryption is available (E2EAvailable).
func e2eRequired(snap *settings.Snapshot) bool {
	return snap.String(settings.EncryptionE2EPolicy) == settings.PolicyRequired && E2EAvailable(snap)
}

// CreateFileRequest creates a link of actor (requests.create) owned by
// the actor, a group of the actor (any group for an administrator) or the
// shared area (shared.manage as well), with the members in, all in one
// transaction. Omitted limits take the defaults of the settings; values
// over them and unlimited ones are for administrators only. A link in the
// shared area gets its creator as a member. An end-to-end encrypted link
// (e2e) needs e2e_key, its first key pair, installed after the members
// (installRequestKey).
func (s *Files) CreateFileRequest(ctx context.Context, actor *Actor, in FileRequestCreate) (FileRequest, error) {
	snap := s.snapshot(ctx)
	if err := requireRequestsEnabled(snap); err != nil {
		return FileRequest{}, err
	}
	if !actor.Has(models.PermissionRequestsCreate) {
		return FileRequest{}, ErrForbidden
	}
	now := s.now().Unix()
	errs := notNullable(nullMember{titleField, in.Title.Null}, nullMember{noteField, in.Note.Null},
		nullMember{expiresAtField, in.ExpiresAt.Null}, nullMember{expiresInField, in.ExpiresIn.Null},
		nullMember{noExpiryField, in.NoExpiry.Null}, nullMember{maxFilesField, in.MaxFiles.Null},
		nullMember{unlimitedFilesField, in.UnlimitedFiles.Null}, nullMember{maxFileBytesField, in.MaxFileBytes.Null},
		nullMember{unlimitedBytesField, in.UnlimitedFileBytes.Null}, nullMember{e2eField, in.E2E.Null},
		nullMember{passwordField, in.Password.Null}, nullMember{"member_user_ids", in.MemberUserIDs.Null},
		nullMember{"member_emails", in.MemberEmails.Null}, nullMember{"member_group_ids", in.MemberGroupIDs.Null})
	r := models.FileRequest{CreatedAt: now, UpdatedAt: now}
	if in.Title.Present() {
		r.Title = requestTitle(in.Title.Value, &errs)
	} else if !in.Title.Null {
		errs = append(errs, Field(titleField, RuleRequired))
	}
	if in.Note.Present() {
		r.Note = requestNote(in.Note.Value, &errs)
	}
	noExpiry := in.NoExpiry.Present() && in.NoExpiry.Value
	errs = append(errs, exclusive(presentMember{expiresAtField, in.ExpiresAt.Present()},
		presentMember{expiresInField, in.ExpiresIn.Present()}, presentMember{noExpiryField, noExpiry})...)
	var policyErr error
	switch {
	case noExpiry:
		if !snap.Bool(settings.RequestsAllowNoExpiry) {
			policyErr = PolicyViolation(PolicyUnlimitedNotAllowed)
		}
	case in.ExpiresAt.Present() || in.ExpiresIn.Present():
		r.ExpiresAt = requestExpiryAt(in.ExpiresAt, in.ExpiresIn, now, &errs)
	default:
		if days := snap.Int(settings.RequestsDefaultExpiryDays); days > 0 {
			at := now + days*86400
			r.ExpiresAt = &at
		}
	}
	unlimitedFiles := in.UnlimitedFiles.Present() && in.UnlimitedFiles.Value
	errs = append(errs, exclusive(presentMember{maxFilesField, in.MaxFiles.Present()},
		presentMember{unlimitedFilesField, unlimitedFiles})...)
	switch {
	case unlimitedFiles:
		if !actor.IsAdmin() && policyErr == nil {
			policyErr = PolicyViolation(PolicyUnlimitedNotAllowed)
		}
	case in.MaxFiles.Present():
		requestLimit(actor, maxFilesField, in.MaxFiles.Value, snap.Int(settings.RequestsMaxFiles), 0, &errs)
		r.MaxFiles = &in.MaxFiles.Value
	default:
		n := snap.Int(settings.RequestsMaxFiles)
		r.MaxFiles = &n
	}
	unlimitedBytes := in.UnlimitedFileBytes.Present() && in.UnlimitedFileBytes.Value
	errs = append(errs, exclusive(presentMember{maxFileBytesField, in.MaxFileBytes.Present()},
		presentMember{unlimitedBytesField, unlimitedBytes})...)
	switch {
	case unlimitedBytes:
		if !actor.IsAdmin() && policyErr == nil {
			policyErr = PolicyViolation(PolicyUnlimitedNotAllowed)
		}
	case in.MaxFileBytes.Present():
		requestLimit(actor, maxFileBytesField, in.MaxFileBytes.Value, snap.Int(settings.RequestsMaxFileBytes),
			snap.Int(settings.UploadMaxFileBytes), &errs)
		r.MaxFileBytes = &in.MaxFileBytes.Value
	default:
		n := snap.Int(settings.RequestsMaxFileBytes)
		r.MaxFileBytes = &n
	}
	r.E2E = in.E2E.Present() && in.E2E.Value
	key := requestKeyMember(r.E2E, in.E2EKey, &errs)
	encrypt, err := uploadServerEncryption(snap.String(settings.EncryptionServerPolicy), in.ServerEncryption, &errs)
	if policyErr == nil {
		policyErr = err
	}
	r.ServerEncryption = encrypt
	switch {
	case policyErr != nil:
	case r.E2E:
		policyErr = requireE2EAvailable(snap)
	case e2eRequired(snap):
		policyErr = PolicyViolation(PolicyE2ERequired)
	}
	if policyErr == nil && snap.Bool(settings.RequestsRequirePassword) && !in.Password.Present() {
		policyErr = PolicyViolation(PolicyPasswordRequired)
	}
	members := len(in.MemberUserIDs.Value) + len(in.MemberEmails.Value) + len(in.MemberGroupIDs.Value)
	if members > MaxRequestMembers {
		errs = append(errs, FieldLimit(membersField, RuleOutOfRange, MaxRequestMembers))
	}
	if slices.ContainsFunc(in.MemberUserIDs.Value, func(id int64) bool { return id < 1 }) {
		errs = append(errs, Field("member_user_ids", RuleInvalidFormat))
	}
	if slices.ContainsFunc(in.MemberGroupIDs.Value, func(id int64) bool { return id < 1 }) {
		errs = append(errs, Field("member_group_ids", RuleInvalidFormat))
	}
	hash, err := s.newRequestPassword(ctx, in.Password, &errs)
	if err != nil {
		return FileRequest{}, err
	}
	if len(errs) > 0 {
		return FileRequest{}, Invalid(errs...)
	}
	if policyErr != nil {
		return FileRequest{}, policyErr
	}
	r.PasswordHash = hash
	token, err := security.NewLinkToken()
	if err != nil {
		return FileRequest{}, err
	}
	r.RequestToken = token
	var out FileRequest
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		if !actor.Has(models.PermissionRequestsCreate) {
			return ErrForbidden
		}
		owner, err := chooseOwner(ctx, tx, actor, in.Shared, in.OwnerGroupID, in.OwnerUserID)
		if err != nil {
			return err
		}
		if owner.shared && members > 0 && !actor.IsAdmin() {
			return ErrForbidden
		}
		r.OwnerUserID, r.OwnerGroupID = owner.userID, owner.groupID
		r.CreatedByUserID = uploaderOf(actor, owner)
		if owner.shared {
			r.SharedByUserID = actorUserID(actor)
		}
		userIDs, err := s.resolveRequestMembers(ctx, tx, actor, in.MemberUserIDs.Value, in.MemberEmails.Value)
		if err != nil {
			return err
		}
		if owner.shared && !actor.Local && !slices.Contains(userIDs, actor.User.ID) {
			userIDs = append(userIDs, actor.User.ID)
		}
		groupIDs := compactIDs(slices.Clone(in.MemberGroupIDs.Value))
		if len(userIDs)+len(groupIDs) > MaxRequestMembers {
			return Invalid(FieldLimit(membersField, RuleOutOfRange, MaxRequestMembers))
		}
		if err := models.InsertFileRequest(ctx, tx, &r); err != nil {
			return requestTriggerError(err)
		}
		for _, id := range userIDs {
			if err := s.insertRequestMember(ctx, tx, audit, actor, &r, id, now); err != nil {
				return err
			}
		}
		for _, id := range groupIDs {
			if err := s.insertRequestMemberGroup(ctx, tx, audit, actor, &r, id, now); err != nil {
				return err
			}
		}
		if key != nil {
			if _, err := installRequestKey(ctx, tx, actor, &r, key, now); err != nil {
				return err
			}
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionRequestCreate, TargetType: TargetFileRequest,
			TargetID: r.ID, Details: map[string]any{"owner_kind": requestOwnerKind(&r)}}); err != nil {
			return err
		}
		ev, err := requestEvent(ctx, tx, &r)
		if err != nil {
			return err
		}
		audit.notify(ev)
		out, err = s.requestDTO(ctx, tx, actor, r)
		return err
	})
	if err == nil && r.ExpiresAt != nil {
		s.kick(*r.ExpiresAt)
	}
	return out, err
}

// newRequestPassword returns the hash of the access password of a link
// (nil without one); the hashing runs before any write transaction.
func (s *Files) newRequestPassword(ctx context.Context, password Optional[string], errs *[]FieldError) (*string, error) {
	if password.Null {
		return nil, nil
	}
	return s.newFilePassword(ctx, password, passwordField, errs)
}

// resolveRequestMembers returns the users named by ids and emails, sorted
// and without duplicates: an unknown or deleted id is not_found, and the
// addresses resolve with Users.ResolveEmail (counted against the lookup
// limit).
func (s *Files) resolveRequestMembers(ctx context.Context, q models.Querier, actor *Actor, ids []int64, emails []string) ([]int64, error) {
	out := make([]int64, 0, len(ids)+len(emails))
	for _, id := range ids {
		if _, err := getActiveUser(ctx, q, id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	for _, email := range emails {
		user, err := s.users.ResolveEmail(ctx, q, actor, email)
		if err != nil {
			return nil, err
		}
		out = append(out, user.ID)
	}
	return compactIDs(out), nil
}

// requestTriggerError turns the refusals of the schema triggers of the
// links and their members into errors of the API: an owner as a member is
// state_conflict (owner_cannot_be_member), a deleted user or group
// not_found.
func requestTriggerError(err error) error {
	switch models.TriggerReason(err) {
	case models.ReasonOwnerCannotBeMember:
		return StateConflict(ReasonOwnerCannotBeMember, "the owner of the link cannot be its member", 0)
	case models.ReasonUserDeleted:
		return ErrNotFound
	case models.ReasonGroupDeleted:
		return Invalid(Field(ownerGroupField, RuleNotAllowed))
	}
	return err
}

// mergeDetail returns the map m (a new one when m is nil) with key set to
// v.
func mergeDetail(m any, key string, v any) map[string]any {
	out, _ := m.(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	out[key] = v
	return out
}

// UpdateFileRequest changes the settings of the link with id (members left
// out are kept): the title, the note, the expiry (null for none, where the
// settings allow it), the limits (null for unlimited, administrators
// only), the server-side encryption and the access password (null removes
// it). Only the changed members are checked against the settings, from
// now. A change of the password advances password_version, which ends the
// acceptance tokens given before; a change of the encryption revokes the
// open uploads of the link. Turning end-to-end encryption on needs
// e2e_key, the first key pair of the link (installRequestKey); turning it
// off retires the active key.
func (s *Files) UpdateFileRequest(ctx context.Context, actor *Actor, id int64, in FileRequestUpdate, ifMatch string) (FileRequest, error) {
	snap := s.snapshot(ctx)
	errs := notNullable(nullMember{titleField, in.Title.Null}, nullMember{noteField, in.Note.Null},
		nullMember{expiresInField, in.ExpiresIn.Null}, nullMember{encryptionField, in.ServerEncryption.Null},
		nullMember{e2eField, in.E2E.Null})
	if in.ExpiresAt.Set && in.ExpiresIn.Set {
		errs = append(errs, Field(expiresInField, RuleNotAllowed))
	}
	turnOn := in.E2E.Present() && in.E2E.Value
	key := requestKeyMember(turnOn, in.E2EKey, &errs)
	var title, note string
	if in.Title.Present() {
		title = requestTitle(in.Title.Value, &errs)
	}
	if in.Note.Present() {
		note = requestNote(in.Note.Value, &errs)
	}
	var hash *string
	if in.Password.Present() {
		var err error
		if hash, err = s.newFilePassword(ctx, in.Password, passwordField, &errs); err != nil {
			return FileRequest{}, err
		}
	}
	if len(errs) > 0 {
		return FileRequest{}, Invalid(errs...)
	}
	var aborted int64
	out, err := s.changeRequest(ctx, actor, id, func(tx *sql.Tx, _ *auditBatch, r *models.FileRequest, rights requestRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.edit); err != nil {
			return AuditEvent{}, err
		}
		if err := matchETag(ifMatch, r.RowVersion); err != nil {
			return AuditEvent{}, err
		}
		var changed []string
		var errs []FieldError
		if in.Title.Present() && title != r.Title {
			r.Title = title
			changed = append(changed, titleField)
		}
		if in.Note.Present() && note != r.Note {
			r.Note = note
			changed = append(changed, noteField)
		}
		switch {
		case in.ExpiresAt.Null:
			if !snap.Bool(settings.RequestsAllowNoExpiry) {
				return AuditEvent{}, PolicyViolation(PolicyUnlimitedNotAllowed)
			}
			r.ExpiresAt = nil
			changed = append(changed, expiresAtField)
		case in.ExpiresAt.Present() || in.ExpiresIn.Present():
			r.ExpiresAt = requestExpiryAt(in.ExpiresAt, in.ExpiresIn, now, &errs)
			changed = append(changed, expiresAtField)
		}
		for _, l := range []struct {
			field     string
			in        Optional[int64]
			to        **int64
			userLimit int64
			hardLimit int64
		}{
			{maxFilesField, in.MaxFiles, &r.MaxFiles, snap.Int(settings.RequestsMaxFiles), 0},
			{maxFileBytesField, in.MaxFileBytes, &r.MaxFileBytes, snap.Int(settings.RequestsMaxFileBytes),
				snap.Int(settings.UploadMaxFileBytes)},
		} {
			switch {
			case l.in.Null:
				if !actor.IsAdmin() {
					return AuditEvent{}, PolicyViolation(PolicyUnlimitedNotAllowed)
				}
				*l.to = nil
				changed = append(changed, l.field)
			case l.in.Present():
				requestLimit(actor, l.field, l.in.Value, l.userLimit, l.hardLimit, &errs)
				v := l.in.Value
				*l.to = &v
				changed = append(changed, l.field)
			}
		}
		if len(errs) > 0 {
			return AuditEvent{}, Invalid(errs...)
		}
		details := map[string]any{}
		if in.ServerEncryption.Present() {
			var encErrs []FieldError
			encrypt, err := uploadServerEncryption(snap.String(settings.EncryptionServerPolicy), in.ServerEncryption, &encErrs)
			if err != nil {
				return AuditEvent{}, err
			}
			if encrypt != r.ServerEncryption {
				details["before"] = map[string]any{encryptionField: r.ServerEncryption}
				details["after"] = map[string]any{encryptionField: encrypt}
				r.ServerEncryption = encrypt
				changed = append(changed, encryptionField)
				n, err := models.AbortRequestUploadSessions(ctx, tx, []int64{r.ID}, CodeUploadRevoked, now)
				if err != nil {
					return AuditEvent{}, err
				}
				aborted += n
			}
		}
		if in.E2E.Present() && in.E2E.Value != r.E2E {
			switch {
			case in.E2E.Value:
				if err := requireE2EAvailable(snap); err != nil {
					return AuditEvent{}, err
				}
				if _, err := installRequestKey(ctx, tx, actor, r, key, now); err != nil {
					return AuditEvent{}, err
				}
			case e2eRequired(snap):
				return AuditEvent{}, PolicyViolation(PolicyE2ERequired)
			default:
				if err := models.RetireFileRequestKey(ctx, tx, r.ID, now); err != nil {
					return AuditEvent{}, err
				}
			}
			details["before"] = mergeDetail(details["before"], e2eField, r.E2E)
			details["after"] = mergeDetail(details["after"], e2eField, in.E2E.Value)
			r.E2E = in.E2E.Value
			changed = append(changed, e2eField)
			n, err := models.AbortRequestUploadSessions(ctx, tx, []int64{r.ID}, CodeUploadRevoked, now)
			if err != nil {
				return AuditEvent{}, err
			}
			aborted += n
		} else if key != nil {
			return AuditEvent{}, Invalid(Field(e2eKeyField, RuleNotAllowed))
		}
		if in.Password.Set {
			if in.Password.Null && snap.Bool(settings.RequestsRequirePassword) {
				return AuditEvent{}, PolicyViolation(PolicyPasswordRequired)
			}
			if hash != nil || r.PasswordHash != nil {
				r.PasswordHash = hash
				r.PasswordVersion++
				changed = append(changed, passwordField)
			}
		}
		if len(changed) == 0 {
			return AuditEvent{}, nil
		}
		if err := saveRequest(ctx, tx, r, now); err != nil {
			return AuditEvent{}, err
		}
		details["changed"] = changed
		return AuditEvent{Action: ActionRequestUpdate, TargetType: TargetFileRequest, TargetID: r.ID, Details: details}, nil
	})
	if err == nil {
		s.recompute()
		if aborted > 0 {
			s.RequestSweep()
		}
	}
	return out, err
}

// DeleteFileRequest deletes the link with id (its owners and the
// administrators; for a shared link the administrators only): it is hidden
// at once and removed after FileDeleteGrace seconds, until when it can be
// restored. Its open uploads are revoked, and a completing one makes the
// deletion wait (state_conflict upload_finalizing). A link with received
// files needs in.Received: delete gives them the same deletion, and move
// turns them into received files without a link of the user who deletes
// it (in.ReceiverUserID for the CLI in local mode), cut from their
// uploader; the move stays when the deletion is undone.
func (s *Files) DeleteFileRequest(ctx context.Context, actor *Actor, id int64, in FileRequestDelete, ifMatch string) error {
	switch in.Received {
	case "", ReceivedDelete, ReceivedMove:
	default:
		return Invalid(Field(receivedField, RuleInvalidFormat))
	}
	var at, aborted int64
	_, err := s.changeRequest(ctx, actor, id, func(tx *sql.Tx, _ *auditBatch, r *models.FileRequest, rights requestRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.manage); err != nil {
			return AuditEvent{}, err
		}
		if err := matchETag(ifMatch, r.RowVersion); err != nil {
			return AuditEvent{}, err
		}
		ids := []int64{r.ID}
		received, _, err := models.SumRequestsReceivedFiles(ctx, tx, ids)
		if err != nil {
			return AuditEvent{}, err
		}
		if received > 0 && in.Received == "" {
			return AuditEvent{}, Invalid(Field(receivedField, RuleRequired))
		}
		if n, err := models.CountRequestsFinalizingUploads(ctx, tx, ids); err != nil {
			return AuditEvent{}, err
		} else if n > 0 {
			return AuditEvent{}, StateConflict(ReasonUploadFinalizing, "an upload of the link is completing", uploadFinalizingRetryAfter)
		}
		details := map[string]any{"files": received}
		if received > 0 {
			details[receivedField] = in.Received
			loss, err := startE2ELoss(ctx, tx, models.E2EScope{RequestIDs: ids})
			if err != nil {
				return AuditEvent{}, err
			}
			to, err := disposeRequestFiles(ctx, tx, actor, ids, in.Received, in.ReceiverUserID, now)
			if err != nil {
				return AuditEvent{}, err
			}
			if to != 0 {
				details["to"] = map[string]any{"type": OwnerKindUser, "id": to}
				if err := loss.confirm(ctx, tx, in.AcceptE2ELoss); err != nil {
					return AuditEvent{}, err
				}
			}
		}
		if aborted, err = models.AbortRequestUploadSessions(ctx, tx, ids, CodeUploadRevoked, now); err != nil {
			return AuditEvent{}, err
		}
		r.DeletedAt, r.DeletedByUserID, at = &now, actorUserID(actor), now
		if err := saveRequest(ctx, tx, r, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionRequestDelete, TargetType: TargetFileRequest, TargetID: r.ID, Details: details}, nil
	})
	if err == nil {
		s.kick(at + FileDeleteGrace)
		if aborted > 0 {
			s.RequestSweep()
		}
	}
	return err
}

// disposeRequestFiles handles the received files of the links ids that are
// deleted at now: received delete gives them the deletion of the links,
// move gives them to the user of actor (receiverID for the CLI in local
// mode, which must name an active user), with the link keys of their
// envelopes detached for that user (models.DetachRequestKeys), and returns
// that user.
func disposeRequestFiles(ctx context.Context, tx *sql.Tx, actor *Actor, ids []int64, received string, receiverID, now int64) (int64, error) {
	if received == ReceivedDelete {
		_, err := models.DeleteRequestFiles(ctx, tx, ids, actorUserID(actor), now)
		return 0, err
	}
	to, err := receiverOf(ctx, tx, actor, receiverID)
	if err != nil {
		return 0, err
	}
	if err := models.DetachRequestKeys(ctx, tx, ids, to, now); err != nil {
		return 0, err
	}
	_, err = models.MoveRequestFiles(ctx, tx, ids, to, now)
	return to, err
}

// receiverOf returns the user that received files move to: the user of
// actor, or for the CLI in local mode the active user receiverID
// (to_user_id is required and must name one).
func receiverOf(ctx context.Context, q models.Querier, actor *Actor, receiverID int64) (int64, error) {
	if !actor.Local {
		return actor.User.ID, nil
	}
	if receiverID == 0 {
		return 0, Invalid(Field(toUserIDField, RuleRequired))
	}
	if _, err := getActiveUser(ctx, q, receiverID); err != nil {
		return 0, Invalid(Field(toUserIDField, RuleNotAllowed))
	}
	return receiverID, nil
}

// RestoreFileRequest restores the link with id within its grace period,
// with the received files deleted together with it: the user who deleted
// it, or anyone who may delete it. After the grace period the link is
// not_found; a link whose owner was deleted cannot come back
// (state_conflict owner_deleted).
func (s *Files) RestoreFileRequest(ctx context.Context, actor *Actor, id int64) (FileRequest, error) {
	var out FileRequest
	err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		r, err := models.GetFileRequest(ctx, tx, id)
		now := s.now().Unix()
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (r.DeletedAt == nil || *r.DeletedAt+FileDeleteGrace <= now)) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		rights, err := requestRightsOf(ctx, tx, actor, &r)
		if err != nil {
			return err
		}
		deleter := r.DeletedByUserID != nil && actor.IsSelf(*r.DeletedByUserID)
		if !deleter && !rights.manage {
			return rights.require(false)
		}
		if deleted, err := ownerDeleted(ctx, tx, r.OwnerUserID, r.OwnerGroupID); err != nil {
			return err
		} else if deleted {
			return StateConflict(ReasonOwnerDeleted, "the owner of the link was deleted", 0)
		}
		deletedAt := *r.DeletedAt
		r.DeletedAt, r.DeletedByUserID = nil, nil
		if err := saveRequest(ctx, tx, &r, now); err != nil {
			return err
		}
		if _, err := models.RestoreRequestFiles(ctx, tx, r.ID, deletedAt, now); err != nil {
			return err
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionRequestRestore, TargetType: TargetFileRequest,
			TargetID: r.ID}); err != nil {
			return err
		}
		ev, err := requestEvent(ctx, tx, &r)
		if err != nil {
			return err
		}
		audit.notify(ev)
		out, err = s.requestDTO(ctx, tx, actor, r)
		return err
	})
	if err == nil {
		s.recompute()
	}
	return out, err
}

// ownerDeleted reports whether the owner user or the owner group (either
// may be nil) is deleted.
func ownerDeleted(ctx context.Context, q models.Querier, userID, groupID *int64) (bool, error) {
	if userID != nil {
		u, err := models.GetUser(ctx, q, *userID)
		if err != nil {
			return false, err
		}
		return u.DeletedAt != nil, nil
	}
	if groupID != nil {
		g, err := models.GetGroup(ctx, q, *groupID)
		if err != nil {
			return false, err
		}
		return g.DeletedAt != nil, nil
	}
	return false, nil
}

// RegenerateFileRequestLink gives the link with id a new token: the URL
// given out before stops working and the open uploads of the link are
// revoked.
func (s *Files) RegenerateFileRequestLink(ctx context.Context, actor *Actor, id int64) (FileRequest, error) {
	var aborted int64
	out, err := s.changeRequest(ctx, actor, id, func(tx *sql.Tx, _ *auditBatch, r *models.FileRequest, rights requestRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.regenerate); err != nil {
			return AuditEvent{}, err
		}
		token, err := security.NewLinkToken()
		if err != nil {
			return AuditEvent{}, err
		}
		r.RequestToken = token
		if aborted, err = models.AbortRequestUploadSessions(ctx, tx, []int64{r.ID}, CodeUploadRevoked, now); err != nil {
			return AuditEvent{}, err
		}
		if err := saveRequest(ctx, tx, r, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionRequestLinkRegenerate, TargetType: TargetFileRequest, TargetID: r.ID}, nil
	})
	if err == nil && aborted > 0 {
		s.RequestSweep()
	}
	return out, err
}

// MoveFileRequestToShared moves the link with id to the shared area: it
// needs shared.manage, and others.manage for a link of another user or
// group. The user who moved it is recorded (none for the CLI in local
// mode) and becomes a member of the link (request.member_add), even when
// the link has MaxRequestMembers members.
func (s *Files) MoveFileRequestToShared(ctx context.Context, actor *Actor, id int64, in MoveToShared) (FileRequest, error) {
	if errs := notNullable(nullMember{"accept_e2e_loss", in.AcceptE2ELoss.Null}); len(errs) > 0 {
		return FileRequest{}, Invalid(errs...)
	}
	return s.changeRequest(ctx, actor, id, func(tx *sql.Tx, audit *auditBatch, r *models.FileRequest, rights requestRights, now int64) (AuditEvent, error) {
		if sharedRequest(r) {
			return AuditEvent{}, nil
		}
		ok := actor.Has(models.PermissionSharedManage) &&
			(rights.owner || actor.IsAdmin() || actor.Has(models.PermissionOthersManage))
		if err := rights.require(ok); err != nil {
			return AuditEvent{}, err
		}
		loss, err := startE2ELoss(ctx, tx, models.E2EScope{RequestIDs: []int64{r.ID}})
		if err != nil {
			return AuditEvent{}, err
		}
		from := requestOwnerRef(r)
		r.OwnerUserID, r.OwnerGroupID, r.SharedByUserID = nil, nil, actorUserID(actor)
		if err := saveRequest(ctx, tx, r, now); err != nil {
			return AuditEvent{}, err
		}
		if !actor.Local {
			member, err := models.IsFileRequestMember(ctx, tx, r.ID, actor.User.ID, nil)
			if err != nil {
				return AuditEvent{}, err
			}
			if !member {
				if err := s.insertRequestMember(ctx, tx, audit, actor, r, actor.User.ID, now); err != nil {
					return AuditEvent{}, err
				}
			}
		}
		if err := ownerChangeKeys(ctx, tx, actor, r, loss, in.AcceptE2ELoss.Value, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionRequestMoveToShared, TargetType: TargetFileRequest, TargetID: r.ID,
			Details: map[string]any{"from": from}}, nil
	})
}

// TransferFileRequest changes the owner of the link with id to the user or
// the group of in (exactly one of owner_user_id, owner_email and
// owner_group_id) under the table of owner changes of the files; the new
// owner stops being a member of the link (request.member_remove).
func (s *Files) TransferFileRequest(ctx context.Context, actor *Actor, id int64, in FileRequestTransfer) (FileRequest, error) {
	errs := notNullable(nullMember{ownerUserField, in.OwnerUserID.Null}, nullMember{"owner_email", in.OwnerEmail.Null},
		nullMember{ownerGroupField, in.OwnerGroupID.Null}, nullMember{"accept_e2e_loss", in.AcceptE2ELoss.Null})
	if countTrue(in.OwnerUserID.Present(), in.OwnerEmail.Present(), in.OwnerGroupID.Present()) == 0 {
		errs = append(errs, Field(ownerUserField, RuleRequired))
	}
	errs = append(errs, exclusive(presentMember{ownerUserField, in.OwnerUserID.Present()},
		presentMember{"owner_email", in.OwnerEmail.Present()}, presentMember{ownerGroupField, in.OwnerGroupID.Present()})...)
	if len(errs) > 0 {
		return FileRequest{}, Invalid(errs...)
	}
	return s.changeRequest(ctx, actor, id, func(tx *sql.Tx, audit *auditBatch, r *models.FileRequest, rights requestRights, now int64) (AuditEvent, error) {
		var userID, groupID *int64
		switch {
		case in.OwnerGroupID.Present():
			if err := checkGroupTarget(ctx, tx, actor, in.OwnerGroupID.Value, ownerGroupField); err != nil {
				return AuditEvent{}, err
			}
			groupID = &in.OwnerGroupID.Value
		default:
			uid := in.OwnerUserID.Value
			if in.OwnerEmail.Present() {
				u, err := s.users.ResolveEmail(ctx, tx, actor, in.OwnerEmail.Value)
				if err != nil {
					return AuditEvent{}, err
				}
				uid = u.ID
			}
			if _, err := getActiveUser(ctx, tx, uid); err != nil {
				return AuditEvent{}, Invalid(Field(ownerUserField, RuleNotAllowed))
			}
			userID = &uid
		}
		if err := checkRequestTransfer(actor, r, rights, userID, groupID); err != nil {
			return AuditEvent{}, err
		}
		if (userID != nil && r.OwnerUserID != nil && *userID == *r.OwnerUserID) ||
			(groupID != nil && r.OwnerGroupID != nil && *groupID == *r.OwnerGroupID) {
			return AuditEvent{}, nil
		}
		loss, err := startE2ELoss(ctx, tx, models.E2EScope{RequestIDs: []int64{r.ID}})
		if err != nil {
			return AuditEvent{}, err
		}
		memberType, memberID := "user", userID
		if groupID != nil {
			memberType, memberID = "group", groupID
		}
		if _, err := removeRequestMember(ctx, tx, audit, actor, r.ID, memberType, *memberID); err != nil {
			return AuditEvent{}, err
		}
		from := requestOwnerRef(r)
		r.OwnerUserID, r.OwnerGroupID, r.SharedByUserID = userID, groupID, nil
		if err := saveRequest(ctx, tx, r, now); err != nil {
			return AuditEvent{}, requestTriggerError(err)
		}
		if err := ownerChangeKeys(ctx, tx, actor, r, loss, in.AcceptE2ELoss.Value, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionRequestTransfer, TargetType: TargetFileRequest, TargetID: r.ID,
			Details: map[string]any{"from": from, "to": requestOwnerRef(r)}}, nil
	})
}

// ownerChangeKeys removes, after an owner change of the link r at now,
// the shares of its key for whoever stopped being a recipient
// (pruneRequestShares) and checks loss: end-to-end encrypted files that
// nobody can decrypt any more are state_conflict last_key_holder, and for
// administrators e2e_loss_not_accepted unless accepted.
func ownerChangeKeys(ctx context.Context, tx *sql.Tx, actor *Actor, r *models.FileRequest, loss *e2eLoss,
	accepted bool, now int64) error {
	if err := pruneRequestShares(ctx, tx, r, now); err != nil {
		return err
	}
	if actor.IsAdmin() {
		return loss.confirm(ctx, tx, accepted)
	}
	return loss.refuse(ctx, tx)
}

// checkRequestTransfer applies the table of owner changes to a move of the
// link r by actor to the user userID or the group groupID; the group
// membership of the target was checked before. Administrators move any
// link; others move their own links to a group they belong to, the links
// of a group to another group they belong to as well, and a shared link
// they moved there back to themselves.
func checkRequestTransfer(actor *Actor, r *models.FileRequest, rights requestRights, userID, groupID *int64) error {
	if actor.IsAdmin() {
		return nil
	}
	switch {
	case userID != nil && actor.IsSelf(*userID):
		movedBySelf := sharedRequest(r) && r.SharedByUserID != nil && actor.IsSelf(*r.SharedByUserID)
		if movedBySelf || (r.OwnerUserID != nil && actor.IsSelf(*r.OwnerUserID)) {
			return nil
		}
	case groupID != nil:
		if rights.owner {
			return nil
		}
	}
	return rights.require(false)
}

// fileRequestQuery is a parsed query of GET /file-requests.
type fileRequestQuery struct {
	filter     models.FileRequestFilter
	sort       string
	desc       bool
	limit      int
	cursor     string
	withTotal  bool
	conditions url.Values
}

// Names and values of the query of GET /file-requests.
const (
	qRekeySuggested   = "rekey_suggested"
	requestScopeNames = "all,mine,group,member,shared,others"
	requestSortNames  = "created,expires,title"
)

// parseFileRequestQuery reads the query of GET /file-requests. Values that
// do not parse are validation_failed.
func parseFileRequestQuery(query url.Values) (fileRequestQuery, error) {
	var errs []FieldError
	p := fileRequestQuery{sort: models.FileRequestSortCreated, limit: DefaultPageLimit, conditions: url.Values{}}
	p.filter.Scope = models.FileRequestScopeAll
	get := func(name string) string { return strings.TrimSpace(query.Get(name)) }
	if v := get(qScope); v != "" {
		if !slices.Contains(strings.Split(requestScopeNames, ","), v) {
			errs = append(errs, Field(qScope, RuleInvalidFormat))
		} else {
			p.filter.Scope = v
		}
	}
	if v := get(qSort); v != "" {
		if !slices.Contains(strings.Split(requestSortNames, ","), v) {
			errs = append(errs, Field(qSort, RuleInvalidFormat))
		} else {
			p.sort = v
		}
	}
	switch v := get(qOrder); v {
	case "":
		p.desc = p.sort == models.FileRequestSortCreated
	case orderAsc, orderDesc:
		p.desc = v == orderDesc
	default:
		errs = append(errs, Field(qOrder, RuleInvalidFormat))
	}
	if v := get(qOwnerGroup); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			errs = append(errs, Field(qOwnerGroup, RuleInvalidFormat))
		}
		p.filter.OwnerGroupID = n
	}
	switch get(qRekeySuggested) {
	case "":
	case booleanTrue:
		p.filter.RekeySuggested = true
	default:
		errs = append(errs, Field(qRekeySuggested, RuleInvalidFormat))
	}
	if v := get(qLimit); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			n = 0
		}
		checkPageLimit(n, &errs)
		p.limit = n
	}
	switch get(qWithTotal) {
	case "", booleanFalse:
	case booleanTrue:
		p.withTotal = true
	default:
		errs = append(errs, Field(qWithTotal, RuleInvalidFormat))
	}
	p.cursor = get(qCursor)
	for _, name := range []string{qScope, qOwnerGroup, qRekeySuggested, qSort, qOrder} {
		if v := get(name); v != "" {
			p.conditions.Set(name, v)
		}
	}
	if len(errs) > 0 {
		return p, Invalid(errs...)
	}
	return p, nil
}

// requestCursorValue is the sort value of a link list cursor.
type requestCursorValue struct {
	Part int    `json:"p,omitzero"`
	N    int64  `json:"n,omitzero"`
	S    string `json:"s,omitzero"`
}

// ListFileRequests returns a page of the links that actor sees under
// query; the scope narrows what the actor sees.
func (s *Files) ListFileRequests(ctx context.Context, actor *Actor, query url.Values) (FileRequestPage, error) {
	p, err := parseFileRequestQuery(query)
	if err != nil {
		return FileRequestPage{}, err
	}
	f := &p.filter
	v := models.FileViewer{
		GroupIDs: actor.GroupIDs, SharedView: actor.Has(models.PermissionSharedView),
		OthersView: actor.Has(models.PermissionOthersView), Unrestricted: actor.IsAdmin(),
	}
	if !actor.Local {
		v.UserID = actor.User.ID
	}
	f.Viewer = v
	page := models.FilePage{Sort: p.sort, Desc: p.desc, Limit: p.limit + 1}
	if p.cursor != "" {
		var cv requestCursorValue
		id, err := decodeCursor(p.cursor, p.sort, p.conditions, &cv)
		if err != nil {
			return FileRequestPage{}, err
		}
		after := models.FileCursor{Part: cv.Part, ID: id, Value: cv.N}
		if p.sort == models.FileRequestSortTitle {
			after.Value = cv.S
		}
		page.After = &after
	}
	links, err := models.ListFileRequests(ctx, s.db, *f, page)
	if err != nil {
		return FileRequestPage{}, err
	}
	out := FileRequestPage{}
	if len(links) > p.limit {
		links = links[:p.limit]
		last := models.FileRequestCursorOf(&links[p.limit-1], p.sort)
		cv := requestCursorValue{Part: last.Part}
		switch x := last.Value.(type) {
		case int64:
			cv.N = x
		case string:
			cv.S = x
		}
		next, err := encodeCursor(p.sort, cv, last.ID, p.conditions)
		if err != nil {
			return FileRequestPage{}, err
		}
		out.NextCursor = &next
	}
	if out.Items, err = s.requestDTOs(ctx, s.db, actor, links); err != nil {
		return FileRequestPage{}, err
	}
	if p.withTotal {
		n, err := models.CountFileRequests(ctx, s.db, *f)
		if err != nil {
			return FileRequestPage{}, err
		}
		out.Total = &n
	}
	return out, nil
}
