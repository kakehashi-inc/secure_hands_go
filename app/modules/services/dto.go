package services

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
)

// This file holds the values that the operations take and return: the
// request and response bodies of the API (the schemas of the same names in
// app/openapi.json), which the CLI uses as well.

// Optional is a member of a request body that distinguishes an absent
// member (Set false) from null (Null true) and a value.
type Optional[T any] struct {
	Set   bool
	Null  bool
	Value T
}

// UnmarshalJSONFrom reads the member: null or a value of T.
func (o *Optional[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	o.Set = true
	if dec.PeekKind() == 'n' {
		_, err := dec.ReadToken()
		o.Null = true
		return err
	}
	return json.UnmarshalDecode(dec, &o.Value)
}

// MarshalJSONTo writes the member: null or the value. An absent member is
// left out of a body marshaled with json.OmitZeroStructFields (IsZero).
func (o Optional[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if o.Null {
		return enc.WriteToken(jsontext.Null)
	}
	return json.MarshalEncode(enc, o.Value)
}

// IsZero reports whether the member is absent.
func (o Optional[T]) IsZero() bool {
	return !o.Set
}

// Present reports whether the member was sent with a value.
func (o Optional[T]) Present() bool {
	return o.Set && !o.Null
}

// Value returns the member set to v.
func Value[T any](v T) Optional[T] {
	return Optional[T]{Set: true, Value: v}
}

// Null returns the member set to null.
func Null[T any]() Optional[T] {
	return Optional[T]{Set: true, Null: true}
}

// utcTime returns the UNIX seconds at as an API date-time.
func utcTime(at int64) i18n.UTCTime {
	return i18n.NewUTCTime(time.Unix(at, 0))
}

// optionalUTCTime returns the UNIX seconds at as an API date-time, or nil.
func optionalUTCTime(at *int64) *i18n.UTCTime {
	if at == nil {
		return nil
	}
	t := utcTime(*at)
	return &t
}

// LoginInput is the body of POST /auth/login. Remember keeps the login
// after the browser is closed; absent and null are false.
type LoginInput struct {
	Email    Optional[string] `json:"email"`
	Password Optional[string] `json:"password"`
	Remember Optional[bool]   `json:"remember"`
}

// LoginResult is the answer to a login: the state of the new session and
// its CSRF token.
type LoginResult struct {
	State     string `json:"state"`
	CSRFToken string `json:"csrf_token"`
}

// GroupRef is a group in the answers about a user.
type GroupRef struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted,omitzero"`
}

// newGroupRefs returns the references of groups.
func newGroupRefs(groups []models.Group) []GroupRef {
	refs := make([]GroupRef, 0, len(groups))
	for _, g := range groups {
		refs = append(refs, GroupRef{ID: g.ID, Name: g.Name, Deleted: g.DeletedAt != nil})
	}
	return refs
}

// GroupPermissionSet is the permissions a user holds through one group.
type GroupPermissionSet struct {
	GroupID     int64    `json:"group_id"`
	Permissions []string `json:"permissions"`
}

// QuotaBreakdown is the use of the quota by kind, in bytes.
type QuotaBreakdown struct {
	OwnFiles      int64 `json:"own_files"`
	GroupUploads  int64 `json:"group_uploads"`
	SharedUploads int64 `json:"shared_uploads"`
	OpenUploads   int64 `json:"open_uploads"`
}

// Quota is the effective storage limit of a user (nil is unlimited) and its
// use.
type Quota struct {
	LimitBytes *int64         `json:"limit_bytes"`
	UsedBytes  int64          `json:"used_bytes"`
	Breakdown  QuotaBreakdown `json:"breakdown"`
}

// ListPreferences is the display settings of the file lists. An absent
// member takes its default (the four default chips, shortcuts enabled).
type ListPreferences struct {
	Chips            []string `json:"chips,omitzero"`
	ShortcutsEnabled *bool    `json:"shortcuts_enabled,omitzero"`
}

// Me is the account of the user who calls GET /me.
type Me struct {
	ID                   int64                `json:"id"`
	Email                string               `json:"email"`
	DisplayName          string               `json:"display_name"`
	Role                 string               `json:"role"`
	Permissions          []string             `json:"permissions"`
	GroupPermissions     []GroupPermissionSet `json:"group_permissions"`
	EffectivePermissions []string             `json:"effective_permissions"`
	Groups               []GroupRef           `json:"groups"`
	HasRequestAccess     bool                 `json:"has_request_access"`
	Language             string               `json:"language"`
	Timezone             string               `json:"timezone"`
	Theme                string               `json:"theme"`
	TOTPEnabled          bool                 `json:"totp_enabled"`
	// TOTPRequired reports that security.totp_policy requires two-factor
	// authentication of the user.
	TOTPRequired bool `json:"totp_required"`
	// RecoveryCodesRemaining is the number of unused recovery codes.
	RecoveryCodesRemaining int64          `json:"recovery_codes_remaining"`
	MustChangePassword     bool           `json:"must_change_password"`
	UploadLastValues       jsontext.Value `json:"upload_last_values"`
	ListPreferences        jsontext.Value `json:"list_preferences"`
	PendingEmail           *string        `json:"pending_email"`
	PendingEmailExpiresAt  *i18n.UTCTime  `json:"pending_email_expires_at"`
	Quota                  Quota          `json:"quota"`
	// CSRFToken is set for a session only.
	CSRFToken string `json:"csrf_token,omitzero"`
	// RowVersion is the ETag of the account.
	RowVersion int64 `json:"-"`
}

// MeUpdate is the body of PATCH /me.
type MeUpdate struct {
	DisplayName     Optional[string]          `json:"display_name"`
	Language        Optional[string]          `json:"language"`
	Timezone        Optional[string]          `json:"timezone"`
	Theme           Optional[string]          `json:"theme"`
	ListPreferences Optional[ListPreferences] `json:"list_preferences"`
}

// PasswordChange is the body of POST /me/password.
type PasswordChange struct {
	CurrentPassword Optional[string] `json:"current_password"`
	NewPassword     Optional[string] `json:"new_password"`
	Reauth          *Reauth          `json:"reauth"`
}

// EmailChangeInput is the body of POST /me/email-change.
type EmailChangeInput struct {
	Email  Optional[string] `json:"email"`
	Reauth *Reauth          `json:"reauth"`
}

// SessionItem is a browser session in the session lists.
type SessionItem struct {
	ID         int64        `json:"id"`
	CreatedAt  i18n.UTCTime `json:"created_at"`
	LastSeenAt i18n.UTCTime `json:"last_seen_at"`
	ExpiresAt  i18n.UTCTime `json:"expires_at"`
	IP         *string      `json:"ip"`
	UserAgent  *string      `json:"user_agent"`
	Current    bool         `json:"current"`
}

// SessionList is the answer of the session lists.
type SessionList struct {
	Items []SessionItem `json:"items"`
}

// UserLookup is the answer of GET /users/lookup.
type UserLookup struct {
	ID          int64  `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

// UserRef is a user named in an answer. Email is given to administrators and
// to the user named, as null after anonymization, and left out for anyone
// else. Deleted and Anonymized appear only when true.
type UserRef struct {
	ID          int64          `json:"id"`
	Email       jsontext.Value `json:"email,omitzero"`
	DisplayName string         `json:"display_name"`
	Deleted     bool           `json:"deleted,omitzero"`
	Anonymized  bool           `json:"anonymized,omitzero"`
}

// NewUserRef returns the reference to u in an answer to actor.
func NewUserRef(actor *Actor, u models.User) UserRef {
	ref := UserRef{ID: u.ID, DisplayName: u.DisplayName, Deleted: u.DeletedAt != nil, Anonymized: u.AnonymizedAt != nil}
	if actor.IsAdmin() || actor.IsSelf(u.ID) {
		ref.Email = jsontext.Value("null")
		if u.AnonymizedAt == nil {
			ref.Email, _ = jsontext.AppendQuote(nil, u.Email)
		}
	}
	return ref
}

// AdminUser is a user in the user list of the administrators.
type AdminUser struct {
	ID                 int64         `json:"id"`
	Email              *string       `json:"email"`
	DisplayName        string        `json:"display_name"`
	Role               string        `json:"role"`
	Permissions        []string      `json:"permissions"`
	Groups             []GroupRef    `json:"groups"`
	TOTPEnabled        bool          `json:"totp_enabled"`
	MustChangePassword bool          `json:"must_change_password"`
	QuotaBytes         *int64        `json:"quota_bytes"`
	FileCount          int64         `json:"file_count"`
	LastLoginAt        *i18n.UTCTime `json:"last_login_at"`
	CreatedAt          i18n.UTCTime  `json:"created_at"`
	DeletedAt          *i18n.UTCTime `json:"deleted_at"`
	Anonymized         bool          `json:"anonymized"`
}

// AdminUserDetail is one user for the administrators.
type AdminUserDetail struct {
	AdminUser
	Language             string               `json:"language"`
	Timezone             string               `json:"timezone"`
	GroupPermissions     []GroupPermissionSet `json:"group_permissions"`
	EffectivePermissions []string             `json:"effective_permissions"`
	Quota                Quota                `json:"quota"`
	UpdatedAt            i18n.UTCTime         `json:"updated_at"`
	// RowVersion is the ETag of the user.
	RowVersion int64 `json:"-"`
}

// UserCreated is the answer of POST /users: the new user and the generated
// password, when the server generated one.
type UserCreated struct {
	AdminUserDetail
	Password string `json:"password,omitzero"`
}

// AdminUserPage is one page of the user list.
type AdminUserPage struct {
	Items      []AdminUser `json:"items"`
	NextCursor *string     `json:"next_cursor"`
	Total      *int64      `json:"total,omitzero"`
}

// UserQuery is the query of GET /users.
type UserQuery struct {
	// Deleted lists the deleted users only.
	Deleted bool
	// Q is the text contained in the email address or the display name.
	Q string
	// Limit is the page size (1 to MaxPageLimit; DefaultPageLimit when the
	// caller has none), Cursor the next_cursor of the previous page ("" for
	// the first) and WithTotal asks for the total.
	Limit     int
	Cursor    string
	WithTotal bool
}

// UserCreate is the body of POST /users.
type UserCreate struct {
	Email              Optional[string]   `json:"email"`
	DisplayName        Optional[string]   `json:"display_name"`
	Role               Optional[string]   `json:"role"`
	Language           Optional[string]   `json:"language"`
	Timezone           Optional[string]   `json:"timezone"`
	Password           Optional[string]   `json:"password"`
	GeneratePassword   Optional[bool]     `json:"generate_password"`
	MustChangePassword Optional[bool]     `json:"must_change_password"`
	QuotaBytes         Optional[int64]    `json:"quota_bytes"`
	Permissions        Optional[[]string] `json:"permissions"`
	Reauth             *Reauth            `json:"reauth"`
}

// UserUpdate is the body of PATCH /users/{id}.
type UserUpdate struct {
	Email         Optional[string] `json:"email"`
	DisplayName   Optional[string] `json:"display_name"`
	Role          Optional[string] `json:"role"`
	Language      Optional[string] `json:"language"`
	Timezone      Optional[string] `json:"timezone"`
	QuotaBytes    Optional[int64]  `json:"quota_bytes"`
	AcceptE2ELoss Optional[bool]   `json:"accept_e2e_loss"`
	Reauth        *Reauth          `json:"reauth"`
}

// Ways of DELETE /users/{id} and DELETE /groups/{id} to handle what the
// user or the group owns (the query parameters files and items).
const (
	OwnedDelete       = "delete"
	OwnedMoveToShared = "move_to_shared"
	OwnedTransfer     = "transfer"
)

// Ways of DELETE /users/{id} and DELETE /groups/{id} to handle the received
// files of the deleted links (the query parameter received).
const (
	ReceivedDelete = "delete"
	ReceivedMove   = "move"
)

// UserDelete is the query of DELETE /users/{id}. Empty strings and zero ids
// are absent parameters.
type UserDelete struct {
	Files         string
	ToUserID      int64
	ToUserEmail   string
	ToGroupID     int64
	Received      string
	AcceptE2ELoss bool
	// ReceiverUserID is the user that received files move to for the CLI
	// in local mode, which has no user of its own.
	ReceiverUserID int64
}

// PermissionsInput is the body of PUT /users/{id}/permissions and PUT
// /groups/{id}/permissions.
type PermissionsInput struct {
	Permissions Optional[[]string] `json:"permissions"`
	Reauth      *Reauth            `json:"reauth"`
}

// Permissions is the answer of PUT /users/{id}/permissions and PUT
// /groups/{id}/permissions.
type Permissions struct {
	Permissions []string `json:"permissions"`
}

// PasswordReissue is the body of POST /users/{id}/password-reissue.
type PasswordReissue struct {
	Password         Optional[string] `json:"password"`
	GeneratePassword Optional[bool]   `json:"generate_password"`
	Reauth           *Reauth          `json:"reauth"`
}

// GeneratedPassword is the answer of POST /users/{id}/password-reissue: the
// password, when the server generated one.
type GeneratedPassword struct {
	Password string `json:"password,omitzero"`
}

// Group is a group in the group list of the administrators.
type Group struct {
	ID           int64         `json:"id"`
	Name         string        `json:"name"`
	Description  string        `json:"description"`
	Permissions  []string      `json:"permissions"`
	MemberCount  int64         `json:"member_count"`
	FileCount    int64         `json:"file_count"`
	RequestCount int64         `json:"request_count"`
	CreatedAt    i18n.UTCTime  `json:"created_at"`
	DeletedAt    *i18n.UTCTime `json:"deleted_at"`
}

// GroupE2EKey is the active generation of the end-to-end encryption key of
// a group: its id, its public key (base64url without padding) and the
// fingerprint of the public key.
type GroupE2EKey struct {
	GroupKeyID  int64  `json:"group_key_id"`
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
}

// GroupDetail is one group for the administrators.
type GroupDetail struct {
	Group
	TotalSize           int64         `json:"total_size"`
	E2EKey              *GroupE2EKey  `json:"e2e_key"`
	E2EKeyHolders       int64         `json:"e2e_key_holders"`
	E2ERekeySuggestedAt *i18n.UTCTime `json:"e2e_rekey_suggested_at"`
	UpdatedAt           i18n.UTCTime  `json:"updated_at"`
	// RowVersion is the ETag of the group.
	RowVersion int64 `json:"-"`
}

// GroupPage is one page of the group list.
type GroupPage struct {
	Items      []Group `json:"items"`
	NextCursor *string `json:"next_cursor"`
	Total      *int64  `json:"total,omitzero"`
}

// GroupQuery is the query of GET /groups.
type GroupQuery struct {
	// Deleted lists the deleted groups only.
	Deleted bool
	// Q is the text contained in the name, compared in the folded form.
	Q string
	// Limit, Cursor and WithTotal are as in UserQuery.
	Limit     int
	Cursor    string
	WithTotal bool
}

// GroupCreate is the body of POST /groups.
type GroupCreate struct {
	Name          Optional[string]   `json:"name"`
	Description   Optional[string]   `json:"description"`
	Permissions   Optional[[]string] `json:"permissions"`
	MemberUserIDs Optional[[]int64]  `json:"member_user_ids"`
	MemberEmails  Optional[[]string] `json:"member_emails"`
	Reauth        *Reauth            `json:"reauth"`
}

// GroupUpdate is the body of PATCH /groups/{id}.
type GroupUpdate struct {
	Name        Optional[string] `json:"name"`
	Description Optional[string] `json:"description"`
}

// GroupDelete is the query of DELETE /groups/{id}. Empty strings and zero
// ids are absent parameters.
type GroupDelete struct {
	Items         string
	ToUserID      int64
	ToUserEmail   string
	ToGroupID     int64
	Received      string
	AcceptE2ELoss bool
	// ReceiverUserID is the user that received files move to for the CLI
	// in local mode, which has no user of its own.
	ReceiverUserID int64
}

// States of the end-to-end encryption keys of a recipient (e2e_status).
const (
	// E2EReady: the recipient holds a share of the current generation.
	E2EReady = "ready"
	// E2EAwaitingShare: the recipient has an end-to-end key but no share
	// of the current generation yet.
	E2EAwaitingShare = "awaiting_share"
	// E2ENoKey: the recipient has no end-to-end key.
	E2ENoKey = "no_e2e_key"
)

// GroupMember is a member in the member list of a group.
type GroupMember struct {
	ID          int64        `json:"id"`
	Email       *string      `json:"email"`
	DisplayName string       `json:"display_name"`
	Deleted     bool         `json:"deleted,omitzero"`
	AddedAt     i18n.UTCTime `json:"added_at"`
	E2EStatus   string       `json:"e2e_status"`
}

// GroupMemberPage is one page of the member list of a group.
type GroupMemberPage struct {
	Items      []GroupMember `json:"items"`
	NextCursor *string       `json:"next_cursor"`
	Total      *int64        `json:"total,omitzero"`
}

// GroupMemberQuery is the query of GET /groups/{id}/members.
type GroupMemberQuery struct {
	Limit     int
	Cursor    string
	WithTotal bool
}

// GroupMemberAdd is the body of POST /groups/{id}/members: exactly one of
// user_id and email.
type GroupMemberAdd struct {
	UserID Optional[int64]  `json:"user_id"`
	Email  Optional[string] `json:"email"`
	Reauth *Reauth          `json:"reauth"`
}

// GroupLookup is the answer of GET /groups/lookup.
type GroupLookup struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// MemberUser is a member of a group in the answers to its members. Email is
// given to administrators only.
type MemberUser struct {
	ID          int64  `json:"id"`
	Email       string `json:"email,omitzero"`
	DisplayName string `json:"display_name"`
	Deleted     bool   `json:"deleted,omitzero"`
}

// MyGroup is a group of the caller in GET /me/groups.
type MyGroup struct {
	ID                  int64         `json:"id"`
	Name                string        `json:"name"`
	Description         string        `json:"description"`
	Permissions         []string      `json:"permissions"`
	Members             []MemberUser  `json:"members"`
	E2EKey              *GroupE2EKey  `json:"e2e_key"`
	E2EKeyHolders       int64         `json:"e2e_key_holders"`
	E2ERekeySuggestedAt *i18n.UTCTime `json:"e2e_rekey_suggested_at"`
}

// MyGroupList is the answer of GET /me/groups.
type MyGroupList struct {
	Items []MyGroup `json:"items"`
}

// APIVersion is the version of the API: the v1 of /api/v1.
const APIVersion = 1

// SystemInfo is the answer of GET /system/info: the version of the server
// and of its API.
type SystemInfo struct {
	Version    string `json:"version"`
	APIVersion int    `json:"api_version"`
}

// CurrentSystemInfo returns the version of this executable and of its API.
func CurrentSystemInfo() SystemInfo {
	return SystemInfo{Version: modules.AppVersion, APIVersion: APIVersion}
}

// Timezones is the answer of GET /system/timezones: the time zone names that
// the settings and the accounts accept.
type Timezones struct {
	TZDataVersion string   `json:"tzdata_version"`
	Items         []string `json:"items"`
}

// ListTimezones returns the time zone names of the embedded IANA data.
func ListTimezones() Timezones {
	return Timezones{TZDataVersion: i18n.TZDataVersion, Items: i18n.Zones}
}

// APIKey is an API key in an answer; it never holds the full key.
type APIKey struct {
	ID         int64         `json:"id"`
	Name       string        `json:"name"`
	KeyPrefix  string        `json:"key_prefix"`
	Scopes     []string      `json:"scopes"`
	Status     string        `json:"status"`
	User       UserRef       `json:"user"`
	CreatedVia string        `json:"created_via"`
	CreatedAt  i18n.UTCTime  `json:"created_at"`
	ExpiresAt  i18n.UTCTime  `json:"expires_at"`
	LastUsedAt *i18n.UTCTime `json:"last_used_at"`
	RevokedAt  *i18n.UTCTime `json:"revoked_at"`
	// RowVersion is the ETag of the key.
	RowVersion int64 `json:"-"`
}

// APIKeyCreated is the answer of POST /api-keys: the new key and its full
// value, which no other answer contains.
type APIKeyCreated struct {
	APIKey
	Key string `json:"key"`
}

// APIKeyPage is one page of the key list.
type APIKeyPage struct {
	Items      []APIKey `json:"items"`
	NextCursor *string  `json:"next_cursor"`
	Total      *int64   `json:"total,omitzero"`
}

// APIKeyQuery is the query of GET /api-keys. Zero values are absent
// parameters.
type APIKeyQuery struct {
	UserID    int64
	UserEmail string
	All       bool
	// Limit, Cursor and WithTotal are as in UserQuery.
	Limit     int
	Cursor    string
	WithTotal bool
}

// APIKeyCreate is the body of POST /api-keys.
type APIKeyCreate struct {
	Name      Optional[string]       `json:"name"`
	Scopes    Optional[[]string]     `json:"scopes"`
	ExpiresAt Optional[i18n.UTCTime] `json:"expires_at"`
	ExpiresIn Optional[int64]        `json:"expires_in"`
	Reauth    *Reauth                `json:"reauth"`
	// UserID is the owner, an active user, that the CLI in local mode
	// names; it is not a member of the body.
	UserID int64 `json:"-"`
}

// APIKeyUpdate is the body of PATCH /api-keys/{id}.
type APIKeyUpdate struct {
	Name      Optional[string]       `json:"name"`
	Scopes    Optional[[]string]     `json:"scopes"`
	ExpiresAt Optional[i18n.UTCTime] `json:"expires_at"`
}
