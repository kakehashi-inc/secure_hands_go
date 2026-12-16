package services

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Limits of the user fields and lists.
const (
	// MaxDisplayNameLength is the most characters of a display name.
	MaxDisplayNameLength = 100
	// MaxUserQueryLength is the most characters of the q of GET /users.
	MaxUserQueryLength = 254
	// DefaultPageLimit and MaxPageLimit are the default and the largest
	// page sizes of the lists.
	DefaultPageLimit = 50
	MaxPageLimit     = 200
	// userSortKey is the sort key of the user list.
	userSortKey = "id"
)

// Users runs the operations on accounts: those of the administrators on
// any user and those of each user on the own account. The CLI in local mode
// builds it without sessions, re-authentication and rate limits.
type Users struct {
	db       *sql.DB
	snapshot func(context.Context) *settings.Snapshot
	// sessions, reauth and limits are nil for the CLI in local mode.
	sessions  *Sessions
	reauth    *Reauthenticator
	limits    *AuthLimits
	audit     *Audit
	passwords *security.PasswordPool
	now       func() time.Time
	// UploadsAborted, when set, is told that upload sessions were aborted,
	// so that their temporary files are removed.
	UploadsAborted func()
	// ItemsChanged, when set, is told that files or links were deleted or
	// moved, so that the expiry timer computes its next deadline again.
	ItemsChanged func()
	// Mailer, when set, sends the mails of the account operations; without
	// it the change of the own email address is unavailable.
	Mailer *Mailer
	// Keyring, when set, keys the confirmation codes of the email address
	// changes (encryption.PurposeEmailCode).
	Keyring *encryption.Keyring
	// VerificationsChanged, when set, is told that a pending password reset
	// or email address change was stored or removed, so that the expiry
	// timer computes its next deadline again.
	VerificationsChanged func()
}

// uploadsAborted reports n aborted upload sessions to UploadsAborted.
func (u *Users) uploadsAborted(n int64) {
	if n > 0 && u.UploadsAborted != nil {
		u.UploadsAborted()
	}
}

// itemsChanged reports to ItemsChanged that files or links changed.
func (u *Users) itemsChanged(changed bool) {
	if changed && u.ItemsChanged != nil {
		u.ItemsChanged()
	}
}

// queueNotice sends the notice that build returns in the background when
// Mailer is set and SMTP is set up in the current settings.
func (u *Users) queueNotice(ctx context.Context, build func(snap *settings.Snapshot) Mail) {
	snap := u.snapshot(ctx)
	if u.Mailer != nil && MailAvailable(snap) {
		u.Mailer.Queue(build(snap))
	}
}

// lockNotice sends user, as queueNotice does, the notice that wrong second
// factors blocked the login ID.
func (u *Users) lockNotice(ctx context.Context, user *models.User) {
	u.queueNotice(ctx, func(snap *settings.Snapshot) Mail { return totpLockedMail(snap, user, u.now()) })
}

// NewUsers returns the account operations of db under the settings returned
// by snapshot. sessions, reauth and limits may be nil when the actor is
// always the CLI in local mode.
func NewUsers(db *sql.DB, snapshot func(context.Context) *settings.Snapshot, sessions *Sessions,
	reauth *Reauthenticator, limits *AuthLimits, audit *Audit) *Users {
	return &Users{
		db: db, snapshot: snapshot, sessions: sessions, reauth: reauth, limits: limits, audit: audit,
		passwords: security.UserPasswords, now: time.Now,
	}
}

// ETag returns the ETag of a resource at row_version v: the number in
// double quotes.
func ETag(v int64) string {
	return `"` + strconv.FormatInt(v, 10) + `"`
}

// matchETag checks the If-Match value ifMatch ("" when absent) against the
// row_version v: "*" and the ETag of v match, anything else is
// ErrPreconditionFailed.
func matchETag(ifMatch string, v int64) error {
	if ifMatch == "" || ifMatch == "*" || ifMatch == ETag(v) {
		return nil
	}
	return ErrPreconditionFailed
}

// requireReauth applies the re-authentication of a critical operation
// (Reauthenticator.Require); the CLI in local mode never re-authenticates.
func (u *Users) requireReauth(ctx context.Context, actor *Actor, given *Reauth) error {
	if actor.Local {
		return nil
	}
	return u.reauth.Require(ctx, actor, given)
}

// getUser returns the user with id, deleted or not; ErrNotFound when there
// is none.
func getUser(ctx context.Context, q models.Querier, id int64) (models.User, error) {
	user, err := models.GetUser(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	return user, err
}

// getActiveUser returns the user with id that is not deleted; ErrNotFound
// otherwise.
func getActiveUser(ctx context.Context, q models.Querier, id int64) (models.User, error) {
	user, err := getUser(ctx, q, id)
	if err == nil && user.DeletedAt != nil {
		return models.User{}, ErrNotFound
	}
	return user, err
}

// NormalizeDisplayName returns the form of a display name that is stored:
// NFC, without control characters and surrounding white space. The result
// must have 1 to MaxDisplayNameLength characters (too_short or too_long of
// field).
func NormalizeDisplayName(name, field string) (string, error) {
	name = cleanText(name, nil)
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return "", Invalid(FieldLimit(field, RuleTooShort, 1))
	case n > MaxDisplayNameLength:
		return "", Invalid(FieldLimit(field, RuleTooLong, MaxDisplayNameLength))
	}
	return name, nil
}

// checkProfile checks the language, time zone and theme members of a body,
// each when present, and returns the normalized time zone. Each failure is
// added to errs.
func checkProfile(language, timezone, theme *Optional[string], errs *[]FieldError) string {
	if language != nil && language.Present() && !i18n.IsLanguage(language.Value) {
		*errs = append(*errs, Field("language", RuleInvalidFormat))
	}
	zone := ""
	if timezone != nil && timezone.Present() {
		z, err := i18n.NormalizeTimeZone(timezone.Value)
		if err != nil {
			*errs = append(*errs, Field("timezone", RuleInvalidFormat))
		}
		zone = z
	}
	if theme != nil && theme.Present() {
		switch theme.Value {
		case models.ThemeAuto, models.ThemeLight, models.ThemeDark:
		default:
			*errs = append(*errs, Field("theme", RuleInvalidFormat))
		}
	}
	return zone
}

// checkRole adds an error to errs unless the present role is a role.
func checkRole(role Optional[string], errs *[]FieldError) {
	if role.Present() && role.Value != models.RoleAdmin && role.Value != models.RoleUser {
		*errs = append(*errs, Field("role", RuleInvalidFormat))
	}
}

// fieldErrors turns the error of a single field check into entries of
// params.errors; other errors are returned as they are.
func fieldErrors(err error, errs *[]FieldError) error {
	var se *Error
	if errors.As(err, &se) && se.Code == CodeValidationFailed {
		if fe, ok := se.Params["errors"].([]FieldError); ok {
			*errs = append(*errs, fe...)
			return nil
		}
	}
	return err
}

// passwordError returns the validation_failed error of a password rule
// failure of field.
func passwordError(err error, field string) error {
	var pe *security.PasswordRuleError
	if !errors.As(err, &pe) {
		return err
	}
	if pe.Limit > 0 {
		return Invalid(FieldLimit(field, pe.Rule, int64(pe.Limit)))
	}
	return Invalid(Field(field, pe.Rule))
}

// newPassword returns the password that an administrator sets, from the
// members password and generate_password (exactly one of them), checked
// against the rules for the user with email, and whether it was generated.
func (u *Users) newPassword(ctx context.Context, password Optional[string], generate Optional[bool], email string) (string, bool, error) {
	switch {
	case password.Null:
		return "", false, Invalid(Field("password", RuleNotNullable))
	case generate.Null:
		return "", false, Invalid(Field("generate_password", RuleNotNullable))
	case generate.Set && !generate.Value:
		return "", false, Invalid(Field("generate_password", RuleNotAllowed))
	case password.Set && generate.Set:
		return "", false, Invalid(Field("generate_password", RuleNotAllowed))
	case generate.Set:
		pw, err := security.GeneratePassword(security.GeneratedPasswordLength)
		return pw, true, err
	case !password.Set:
		return "", false, Invalid(Field("password", RuleRequired))
	}
	pw, err := security.NormalizePassword(password.Value)
	if err == nil {
		minLength := int(u.snapshot(ctx).Int(settings.SecurityPasswordMinLength))
		err = security.CheckUserPassword(pw, minLength, email)
	}
	if err != nil {
		return "", false, passwordError(err, "password")
	}
	return pw, false, nil
}

// hashPassword hashes a normalized password under a slot of the password
// pool; a full pool, and a ctx that ends while waiting for a slot, are
// server_busy.
func (u *Users) hashPassword(ctx context.Context, password string) (string, error) {
	hash, err := u.passwords.Hash(ctx, password)
	if err != nil {
		return "", passwordPoolError(err)
	}
	return hash, nil
}

// effectiveQuota returns the storage limit of user: users.quota_bytes, or
// upload.user_quota_bytes when it is NULL; 0 is unlimited (nil).
func effectiveQuota(snap *settings.Snapshot, user *models.User) *int64 {
	limit := snap.Int(settings.UploadUserQuotaBytes)
	if user.QuotaBytes != nil {
		limit = *user.QuotaBytes
	}
	if limit == 0 {
		return nil
	}
	return &limit
}

// quotaOf returns the quota of user: the limit and the use, computed from
// the files and the open upload sessions through q.
func quotaOf(ctx context.Context, q models.Querier, snap *settings.Snapshot, user *models.User) (Quota, error) {
	breakdown, used, err := usage(ctx, q, user.ID)
	if err != nil {
		return Quota{}, err
	}
	return Quota{LimitBytes: effectiveQuota(snap, user), UsedBytes: used, Breakdown: breakdown}, nil
}

// permissionsOf returns what the user holds directly, through each group,
// and in effect; administrators hold no rows and every permission in
// effect.
func permissionsOf(ctx context.Context, q models.Querier, user *models.User) (direct []string, groups []GroupPermissionSet, effective []string, err error) {
	direct, groups = []string{}, []GroupPermissionSet{}
	if user.Role == models.RoleAdmin {
		return direct, groups, slices.Clone(models.AllPermissions), nil
	}
	rows, err := models.ListUserPermissions(ctx, q, user.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, p := range rows {
		direct = append(direct, p.Permission)
	}
	direct = orderPermissions(direct)
	effective = slices.Clone(direct)
	grouped, err := models.ListUserGroupPermissions(ctx, q, user.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, p := range grouped {
		if n := len(groups); n == 0 || groups[n-1].GroupID != p.GroupID {
			groups = append(groups, GroupPermissionSet{GroupID: p.GroupID, Permissions: []string{}})
		}
		last := &groups[len(groups)-1]
		last.Permissions = append(last.Permissions, p.Permission)
		effective = append(effective, p.Permission)
	}
	for i := range groups {
		groups[i].Permissions = orderPermissions(groups[i].Permissions)
	}
	return direct, groups, orderPermissions(effective), nil
}

// adminUsers returns the list entries of users with their direct
// permissions, groups and numbers of sent files.
func adminUsers(ctx context.Context, q models.Querier, users []models.User) ([]AdminUser, error) {
	ids := make([]int64, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.ID)
	}
	groups, err := models.ListUsersGroups(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	files, err := models.CountUsersSentFiles(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]AdminUser, 0, len(users))
	for i := range users {
		user := &users[i]
		direct := []string{}
		if user.Role != models.RoleAdmin {
			rows, err := models.ListUserPermissions(ctx, q, user.ID)
			if err != nil {
				return nil, err
			}
			for _, p := range rows {
				direct = append(direct, p.Permission)
			}
		}
		var email *string
		if user.AnonymizedAt == nil {
			email = &user.Email
		}
		out = append(out, AdminUser{
			ID: user.ID, Email: email, DisplayName: user.DisplayName, Role: user.Role,
			Permissions: orderPermissions(direct), Groups: newGroupRefs(groups[user.ID]),
			TOTPEnabled: user.TOTPEnabled, MustChangePassword: user.MustChangePassword,
			QuotaBytes: user.QuotaBytes, FileCount: files[user.ID], LastLoginAt: optionalUTCTime(user.LastLoginAt),
			CreatedAt: utcTime(user.CreatedAt), DeletedAt: optionalUTCTime(user.DeletedAt),
			Anonymized: user.AnonymizedAt != nil,
		})
	}
	return out, nil
}

// detail returns the user as administrators see one user.
func (u *Users) detail(ctx context.Context, q models.Querier, user models.User) (AdminUserDetail, error) {
	list, err := adminUsers(ctx, q, []models.User{user})
	if err != nil {
		return AdminUserDetail{}, err
	}
	_, groupPerms, effective, err := permissionsOf(ctx, q, &user)
	if err != nil {
		return AdminUserDetail{}, err
	}
	quota, err := quotaOf(ctx, q, u.snapshot(ctx), &user)
	if err != nil {
		return AdminUserDetail{}, err
	}
	return AdminUserDetail{
		AdminUser: list[0], Language: user.Language, Timezone: user.Timezone,
		GroupPermissions: groupPerms, EffectivePermissions: effective,
		Quota: quota, UpdatedAt: utcTime(user.UpdatedAt), RowVersion: user.RowVersion,
	}, nil
}

// ListUsers returns a page of the users for an administrator: the users
// that are not deleted, or the deleted ones only, whose email address or
// display name contains q (ASCII letters compared in any case), ordered by
// id.
func (u *Users) ListUsers(ctx context.Context, actor *Actor, query UserQuery) (AdminUserPage, error) {
	if err := RequireAdmin(actor); err != nil {
		return AdminUserPage{}, err
	}
	contains := strings.ToLower(norm.NFC.String(strings.TrimSpace(query.Q)))
	var errs []FieldError
	if utf8.RuneCountInString(contains) > MaxUserQueryLength {
		errs = append(errs, FieldLimit("q", RuleTooLong, MaxUserQueryLength))
	}
	limit := query.Limit
	checkPageLimit(limit, &errs)
	if len(errs) > 0 {
		return AdminUserPage{}, Invalid(errs...)
	}
	filter := models.UserFilter{Deleted: query.Deleted, Contains: contains}
	conditions := url.Values{"deleted": {strconv.FormatBool(query.Deleted)}, "q": {contains}}
	var after int64
	if query.Cursor != "" {
		var v int64
		id, err := decodeCursor(query.Cursor, userSortKey, conditions, &v)
		if err != nil || v != id {
			return AdminUserPage{}, ErrInvalidCursor
		}
		after = id
	}
	users, err := models.ListUsers(ctx, u.db, filter, after, limit+1)
	if err != nil {
		return AdminUserPage{}, err
	}
	page := AdminUserPage{}
	if len(users) > limit {
		users = users[:limit]
		last := users[limit-1].ID
		next, err := encodeCursor(userSortKey, last, last, conditions)
		if err != nil {
			return AdminUserPage{}, err
		}
		page.NextCursor = &next
	}
	if page.Items, err = adminUsers(ctx, u.db, users); err != nil {
		return AdminUserPage{}, err
	}
	if query.WithTotal {
		total, err := models.CountUsers(ctx, u.db, filter)
		if err != nil {
			return AdminUserPage{}, err
		}
		page.Total = &total
	}
	return page, nil
}

// GetUser returns the user with id, deleted or not, for an administrator.
func (u *Users) GetUser(ctx context.Context, actor *Actor, id int64) (AdminUserDetail, error) {
	if err := RequireAdmin(actor); err != nil {
		return AdminUserDetail{}, err
	}
	user, err := getUser(ctx, u.db, id)
	if err != nil {
		return AdminUserDetail{}, err
	}
	return u.detail(ctx, u.db, user)
}

// CreateUser creates a user for an administrator (a critical operation).
// Omitted members take their defaults: the part of the address before @ as
// the display name, the role user, the default language and time zone of
// the site, must_change_password true, the quota of the setting and, for
// the role user, users.default_permissions. Exactly one of password and
// generate_password is required; the generated password is returned once.
// No mail is sent.
func (u *Users) CreateUser(ctx context.Context, actor *Actor, in UserCreate) (UserCreated, error) {
	if err := RequireAdmin(actor); err != nil {
		return UserCreated{}, err
	}
	snap := u.snapshot(ctx)
	now := u.now().Unix()
	user := models.User{
		Role: models.RoleUser, Language: snap.String(settings.SiteDefaultLanguage),
		Timezone: snap.String(settings.SiteDefaultTimezone), MustChangePassword: true,
		CreatedAt: now, UpdatedAt: now,
	}
	errs := notNullable(
		nullMember{"email", in.Email.Null}, nullMember{"display_name", in.DisplayName.Null},
		nullMember{"role", in.Role.Null}, nullMember{"language", in.Language.Null},
		nullMember{"timezone", in.Timezone.Null}, nullMember{"must_change_password", in.MustChangePassword.Null},
		nullMember{"quota_bytes", in.QuotaBytes.Null}, nullMember{"permissions", in.Permissions.Null},
	)
	switch email, err := mail.NormalizeAddress(in.Email.Value); {
	case !in.Email.Set:
		errs = append(errs, Field("email", RuleRequired))
	case err != nil && !in.Email.Null:
		errs = append(errs, Field("email", RuleInvalidFormat))
	default:
		user.Email = email
	}
	user.DisplayName, _, _ = strings.Cut(user.Email, "@")
	if in.DisplayName.Present() {
		name, err := NormalizeDisplayName(in.DisplayName.Value, "display_name")
		if err := fieldErrors(err, &errs); err != nil {
			return UserCreated{}, err
		}
		user.DisplayName = name
	}
	checkRole(in.Role, &errs)
	if in.Role.Present() {
		user.Role = in.Role.Value
	}
	if zone := checkProfile(&in.Language, &in.Timezone, nil, &errs); zone != "" {
		user.Timezone = zone
	}
	if in.Language.Present() {
		user.Language = in.Language.Value
	}
	if in.MustChangePassword.Present() {
		user.MustChangePassword = in.MustChangePassword.Value
	}
	if in.QuotaBytes.Present() {
		if in.QuotaBytes.Value < 0 {
			errs = append(errs, FieldLimit("quota_bytes", RuleOutOfRange, 0))
		}
		user.QuotaBytes = &in.QuotaBytes.Value
	}
	perms := snap.DefaultPermissions()
	switch {
	case in.Permissions.Present() && user.Role == models.RoleAdmin:
		errs = append(errs, Field("permissions", RuleNotAllowed))
	case in.Permissions.Present():
		p, err := NormalizePermissions(in.Permissions.Value, "permissions")
		if err := fieldErrors(err, &errs); err != nil {
			return UserCreated{}, err
		}
		perms = p
	}
	if user.Role == models.RoleAdmin {
		perms = nil
	}
	if len(errs) > 0 {
		return UserCreated{}, Invalid(errs...)
	}
	password, generated, err := u.newPassword(ctx, in.Password, in.GeneratePassword, user.Email)
	if err != nil {
		return UserCreated{}, err
	}
	if err := u.requireReauth(ctx, actor, in.Reauth); err != nil {
		return UserCreated{}, err
	}
	if user.PasswordHash, err = u.hashPassword(ctx, password); err != nil {
		return UserCreated{}, err
	}
	user.PasswordChangedAt = &now
	perms = orderPermissions(append(perms, viewsOf(perms)...))
	var out UserCreated
	err = u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		if err := models.InsertUser(ctx, tx, &user); err != nil {
			if models.IsUniqueViolation(err) {
				return ErrEmailTaken
			}
			return err
		}
		for _, p := range perms {
			if err := models.GrantUserPermission(ctx, tx, user.ID, p, now); err != nil {
				return err
			}
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionUserCreate, TargetType: TargetUser, TargetID: user.ID,
			Details: map[string]any{"role": user.Role, "permissions": perms},
		}); err != nil {
			return err
		}
		detail, err := u.detail(ctx, tx, user)
		out.AdminUserDetail = detail
		return err
	})
	if err != nil {
		return UserCreated{}, err
	}
	if generated {
		out.Password = password
	}
	return out, nil
}

// viewsOf returns the view permissions that the manage permissions of perms
// come with.
func viewsOf(perms []string) []string {
	var views []string
	for _, p := range perms {
		if view, ok := managedView[p]; ok {
			views = append(views, view)
		}
	}
	return views
}

// UpdateUser changes the user with id for an administrator. Only present
// members change; quota_bytes null returns to the setting. Changing the
// email address or the role is a critical operation; the address changes
// without confirmation and removes the pending email address change and
// password reset of the user, and an administrator cannot change the own
// address here (self_service_required). Promoting to admin removes the permission
// rows; demoting to user grants users.default_permissions. accept_e2e_loss
// is accepted only with a demotion.
func (u *Users) UpdateUser(ctx context.Context, actor *Actor, id int64, in UserUpdate, ifMatch string) (AdminUserDetail, error) {
	if err := RequireAdmin(actor); err != nil {
		return AdminUserDetail{}, err
	}
	current, err := getActiveUser(ctx, u.db, id)
	if err != nil {
		return AdminUserDetail{}, err
	}
	errs := notNullable(
		nullMember{"email", in.Email.Null}, nullMember{"display_name", in.DisplayName.Null},
		nullMember{"role", in.Role.Null}, nullMember{"language", in.Language.Null},
		nullMember{"timezone", in.Timezone.Null}, nullMember{"accept_e2e_loss", in.AcceptE2ELoss.Null},
	)
	email := ""
	if in.Email.Present() {
		if email, err = mail.NormalizeAddress(in.Email.Value); err != nil {
			errs = append(errs, Field("email", RuleInvalidFormat))
		}
	}
	name := ""
	if in.DisplayName.Present() {
		name, err = NormalizeDisplayName(in.DisplayName.Value, "display_name")
		if err := fieldErrors(err, &errs); err != nil {
			return AdminUserDetail{}, err
		}
	}
	checkRole(in.Role, &errs)
	zone := checkProfile(&in.Language, &in.Timezone, nil, &errs)
	if in.QuotaBytes.Present() && in.QuotaBytes.Value < 0 {
		errs = append(errs, FieldLimit("quota_bytes", RuleOutOfRange, 0))
	}
	demotes := in.Role.Present() && in.Role.Value == models.RoleUser && current.Role == models.RoleAdmin
	if in.AcceptE2ELoss.Set && !demotes {
		errs = append(errs, Field("accept_e2e_loss", RuleNotAllowed))
	}
	if len(errs) > 0 {
		return AdminUserDetail{}, Invalid(errs...)
	}
	emailChanges := email != "" && email != current.Email
	if emailChanges && actor.IsSelf(id) {
		return AdminUserDetail{}, Forbidden(ReasonSelfServiceRequired)
	}
	critical := emailChanges || (in.Role.Present() && in.Role.Value != current.Role)
	if critical {
		if err := u.requireReauth(ctx, actor, in.Reauth); err != nil {
			return AdminUserDetail{}, err
		}
	} else if in.Reauth != nil && actor.IsSession() {
		return AdminUserDetail{}, ErrBadReauth
	}
	var out AdminUserDetail
	verifications := false
	err = u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		user, err := getActiveUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, user.RowVersion); err != nil {
			return err
		}
		before := user
		var changed []string
		if name != "" && name != user.DisplayName {
			user.DisplayName = name
			changed = append(changed, "display_name")
		}
		if in.Language.Present() && in.Language.Value != user.Language {
			user.Language = in.Language.Value
			changed = append(changed, "language")
		}
		if zone != "" && zone != user.Timezone {
			user.Timezone = zone
			changed = append(changed, "timezone")
		}
		if in.QuotaBytes.Set && !equalInt64Ptr(quotaInput(in.QuotaBytes), user.QuotaBytes) {
			user.QuotaBytes = quotaInput(in.QuotaBytes)
			changed = append(changed, "quota_bytes")
		}
		emailChanged := email != "" && email != user.Email
		if emailChanged {
			if actor.IsSelf(id) {
				return Forbidden(ReasonSelfServiceRequired)
			}
			user.Email = email
		}
		roleChanged := in.Role.Present() && in.Role.Value != user.Role
		if (emailChanged || roleChanged) && !critical {
			return ErrReauthRequired
		}
		if roleChanged {
			user.Role = in.Role.Value
		}
		if len(changed) == 0 && !emailChanged && !roleChanged {
			out, err = u.detail(ctx, tx, user)
			return err
		}
		if err := u.saveUser(ctx, tx, &user); err != nil {
			return err
		}
		if len(changed) > 0 {
			if err := audit.add(ctx, tx, actor, AuditEvent{
				Action: ActionUserUpdate, TargetType: TargetUser, TargetID: id,
				Details: map[string]any{"changed": changed},
			}); err != nil {
				return err
			}
		}
		if emailChanged {
			if err := models.DeleteEmailChangeRequest(ctx, tx, id); err != nil {
				return err
			}
			if _, err := models.DeletePasswordResetToken(ctx, tx, id); err != nil {
				return err
			}
			verifications = true
			if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionEmailChange, TargetType: TargetUser, TargetID: id}); err != nil {
				return err
			}
		}
		if roleChanged {
			if user.Role == models.RoleUser {
				if err := demoteKeys(ctx, tx, id, in.AcceptE2ELoss.Value, u.now().Unix()); err != nil {
					return err
				}
			}
			if err := u.changeRole(ctx, tx, audit, actor, &user, before.Role); err != nil {
				return err
			}
		}
		out, err = u.detail(ctx, tx, user)
		return err
	})
	if err == nil && verifications {
		u.verificationsChanged()
	}
	return out, err
}

// quotaInput returns the stored form of the member quota_bytes: nil for
// null.
func quotaInput(q Optional[int64]) *int64 {
	if q.Null {
		return nil
	}
	v := q.Value
	return &v
}

// equalInt64Ptr reports whether a and b are both nil or hold the same
// value.
func equalInt64Ptr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// saveUser writes user (models.SaveUser) at the current time. The unique
// address is email_taken and the last active administrator last_admin.
func (u *Users) saveUser(ctx context.Context, tx *sql.Tx, user *models.User) error {
	ok, err := models.SaveUser(ctx, tx, user, u.now().Unix())
	switch {
	case models.IsUniqueViolation(err):
		return ErrEmailTaken
	case models.TriggerReason(err) == models.ReasonLastActiveAdmin:
		return ErrLastAdmin
	case err != nil:
		return err
	case !ok:
		return ErrNotFound
	}
	return nil
}

// demoteKeys removes, at now, the shares of link keys for the user with
// id on the links the user receives as an administrator only (neither
// owner nor member) and marks those links for a new key. End-to-end
// encrypted files that nobody can decrypt any more need accepted
// (state_conflict e2e_loss_not_accepted).
func demoteKeys(ctx context.Context, tx *sql.Tx, id int64, accepted bool, now int64) error {
	loss, err := startE2ELoss(ctx, tx, models.E2EScope{UserIDs: []int64{id}})
	if err != nil {
		return err
	}
	if _, err := models.SuggestRekeyOfNonRecipientLinks(ctx, tx, id, now); err != nil {
		return err
	}
	if _, err := models.DeleteNonRecipientUserShares(ctx, tx, id); err != nil {
		return err
	}
	return loss.confirm(ctx, tx, accepted)
}

// changeRole applies the permission rows of the new role of user, whose
// role was before: a promotion removes them and a demotion grants
// users.default_permissions. It records user.role_change and, when rows
// changed, user.permissions_change.
func (u *Users) changeRole(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, user *models.User, before string) error {
	if err := audit.add(ctx, tx, actor, AuditEvent{
		Action: ActionUserRoleChange, TargetType: TargetUser, TargetID: user.ID,
		Details: map[string]any{"before": before, "after": user.Role},
	}); err != nil {
		return err
	}
	var added, removed []string
	if user.Role == models.RoleAdmin {
		var err error
		if removed, err = models.DeleteUserPermissions(ctx, tx, user.ID); err != nil {
			return err
		}
		removed = orderPermissions(removed)
	} else {
		defaults := u.snapshot(ctx).DefaultPermissions()
		added = orderPermissions(append(defaults, viewsOf(defaults)...))
		for _, p := range added {
			if err := models.GrantUserPermission(ctx, tx, user.ID, p, u.now().Unix()); err != nil {
				return err
			}
		}
	}
	if len(added) == 0 && len(removed) == 0 {
		return nil
	}
	return audit.add(ctx, tx, actor, AuditEvent{
		Action: ActionUserPermissions, TargetType: TargetUser, TargetID: user.ID,
		Details: map[string]any{"added": nonNil(added), "removed": nonNil(removed)},
	})
}

// nonNil returns s, or an empty slice for nil.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// SetPermissions replaces the permissions granted to the user with id
// directly (a critical operation of an administrator) and returns them
// normalized: a manage permission comes with its view permission. An
// administrator holds no rows, so any list for one is validation_failed
// (not_allowed).
func (u *Users) SetPermissions(ctx context.Context, actor *Actor, id int64, in PermissionsInput) (Permissions, error) {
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
	target, err := getActiveUser(ctx, u.db, id)
	if err != nil {
		return Permissions{}, err
	}
	if target.Role == models.RoleAdmin {
		return Permissions{}, Invalid(Field("permissions", RuleNotAllowed))
	}
	if err := u.requireReauth(ctx, actor, in.Reauth); err != nil {
		return Permissions{}, err
	}
	err = u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		user, err := getActiveUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if user.Role == models.RoleAdmin {
			return Invalid(Field("permissions", RuleNotAllowed))
		}
		rows, err := models.ListUserPermissions(ctx, tx, id)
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
			if err := models.RevokeUserPermission(ctx, tx, id, p); err != nil {
				return err
			}
		}
		for _, p := range added {
			if err := models.GrantUserPermission(ctx, tx, id, p, u.now().Unix()); err != nil {
				return err
			}
		}
		if len(added) == 0 && len(removed) == 0 {
			return nil
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionUserPermissions, TargetType: TargetUser, TargetID: id,
			Details: map[string]any{"added": added, "removed": orderPermissions(removed)},
		})
	})
	if err != nil {
		return Permissions{}, err
	}
	return Permissions{Permissions: perms}, nil
}

// isView reports whether perm is the view permission of a manage
// permission.
func isView(perm string) bool {
	for _, view := range managedView {
		if perm == view {
			return true
		}
	}
	return false
}

// boolOrder orders false before true.
func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// ReissuePassword sets a new password of the user with id for an
// administrator (a critical operation): the given one or, with
// generate_password, a generated one that is returned once. The user must
// change it at the next login, the pending password reset of the user is
// removed, and every session of the user is removed; the API keys stay. An
// administrator cannot reissue the own password (self_service_required).
func (u *Users) ReissuePassword(ctx context.Context, actor *Actor, id int64, in PasswordReissue) (GeneratedPassword, error) {
	if err := RequireAdmin(actor); err != nil {
		return GeneratedPassword{}, err
	}
	if actor.IsSelf(id) {
		return GeneratedPassword{}, Forbidden(ReasonSelfServiceRequired)
	}
	target, err := getActiveUser(ctx, u.db, id)
	if err != nil {
		return GeneratedPassword{}, err
	}
	password, generated, err := u.newPassword(ctx, in.Password, in.GeneratePassword, target.Email)
	if err != nil {
		return GeneratedPassword{}, err
	}
	if err := u.requireReauth(ctx, actor, in.Reauth); err != nil {
		return GeneratedPassword{}, err
	}
	hash, err := u.hashPassword(ctx, password)
	if err != nil {
		return GeneratedPassword{}, err
	}
	resetRemoved := false
	err = u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		user, err := getActiveUser(ctx, tx, id)
		if err != nil {
			return err
		}
		now := u.now().Unix()
		user.PasswordHash, user.MustChangePassword, user.PasswordChangedAt = hash, true, &now
		if err := u.saveUser(ctx, tx, &user); err != nil {
			return err
		}
		if resetRemoved, err = models.DeletePasswordResetToken(ctx, tx, id); err != nil {
			return err
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionUserPasswordReissue, TargetType: TargetUser, TargetID: id}); err != nil {
			return err
		}
		_, err = revokeSessions(ctx, tx, audit, actor, id, 0, RevokeAdmin)
		return err
	})
	if err != nil {
		return GeneratedPassword{}, err
	}
	u.sessions.recompute()
	if resetRemoved {
		u.verificationsChanged()
	}
	if generated {
		return GeneratedPassword{Password: password}, nil
	}
	return GeneratedPassword{}, nil
}

// revokeSessions removes the sessions of the user except the one with
// exceptID (0 removes all), records session.revoke with reason for each, and
// returns their ids.
func revokeSessions(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, userID, exceptID int64, reason string) ([]int64, error) {
	ids, err := models.DeleteUserSessions(ctx, tx, userID, exceptID)
	if err != nil {
		return nil, err
	}
	for _, sid := range ids {
		if err := audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionSessionRevoke, TargetType: TargetSession, TargetID: sid,
			Details: map[string]any{"reason": reason},
		}); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// sessionItems returns the sessions in use (not waiting for a second factor
// and not expired) of a list; current marks the session of the request.
func sessionItems(sessions []models.Session, current *models.Session, now int64) SessionList {
	list := SessionList{Items: []SessionItem{}}
	for _, s := range sessions {
		if s.State == models.SessionMFAPending || s.IdleExpiresAt <= now {
			continue
		}
		list.Items = append(list.Items, SessionItem{
			ID: s.ID, CreatedAt: utcTime(s.CreatedAt), LastSeenAt: utcTime(s.LastSeenAt),
			ExpiresAt: utcTime(min(s.IdleExpiresAt, s.AbsoluteExpiresAt)), IP: s.IP, UserAgent: s.UserAgent,
			Current: current != nil && current.ID == s.ID,
		})
	}
	return list
}

// ListUserSessions returns the sessions of the user with id for an
// administrator.
func (u *Users) ListUserSessions(ctx context.Context, actor *Actor, id int64) (SessionList, error) {
	if err := RequireAdmin(actor); err != nil {
		return SessionList{}, err
	}
	if _, err := getActiveUser(ctx, u.db, id); err != nil {
		return SessionList{}, err
	}
	sessions, err := models.ListUserSessions(ctx, u.db, id)
	if err != nil {
		return SessionList{}, err
	}
	return sessionItems(sessions, actor.Session, u.now().Unix()), nil
}

// RevokeUserSessions removes every session of the user with id for an
// administrator and reports whether the session of the request was one of
// them.
func (u *Users) RevokeUserSessions(ctx context.Context, actor *Actor, id int64) (bool, error) {
	if err := RequireAdmin(actor); err != nil {
		return false, err
	}
	var ids []int64
	err := u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		if _, err := getActiveUser(ctx, tx, id); err != nil {
			return err
		}
		var err error
		ids, err = revokeSessions(ctx, tx, audit, actor, id, 0, RevokeAdmin)
		return err
	})
	if err == nil {
		u.sessions.recompute()
	}
	return actor.Session != nil && slices.Contains(ids, actor.Session.ID), err
}

// RevokeAllSessions removes, for the CLI in local mode, the sessions of
// every user, records session.revoke (reason admin) for each and returns how
// many it removed.
func (u *Users) RevokeAllSessions(ctx context.Context, actor *Actor) (int, error) {
	if !actor.Local {
		return 0, ErrForbidden
	}
	var n int
	err := u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		ids, err := models.DeleteAllSessions(ctx, tx)
		if err != nil {
			return err
		}
		for _, sid := range ids {
			if err := audit.add(ctx, tx, actor, AuditEvent{
				Action: ActionSessionRevoke, TargetType: TargetSession, TargetID: sid,
				Details: map[string]any{"reason": RevokeAdmin},
			}); err != nil {
				return err
			}
		}
		n = len(ids)
		return nil
	})
	if err == nil {
		u.sessions.recompute()
	}
	return n, err
}

// DeleteUser deletes the user with id for an administrator (a critical
// operation): the row stays with deleted_at set and cannot be restored. In
// the same transaction, before deleted_at is set, the active end-to-end key
// of the user is revoked (its wrapped columns dropped), the saved filters
// are deleted, the open uploads are aborted, every session is removed and
// the groups whose key the user holds a share of and the links whose key is
// wrapped for the user are marked for a new key;
// the schema triggers then revoke the API keys and remove the group and link
// memberships, the key shares, the pending password reset and the pending
// email change. An administrator cannot delete the own account
// (cannot_delete_self) and the last active administrator stays (last_admin).
//
// The query names how to handle the files and the links that the user
// owns (disposeOwned, in the same transaction before deleted_at is set);
// it is required when there are any and recorded in user.delete, with the
// user that received files moved to as to. End-to-end encrypted files that
// nobody can decrypt after the deletion need in.AcceptE2ELoss
// (state_conflict e2e_loss_not_accepted).
func (u *Users) DeleteUser(ctx context.Context, actor *Actor, id int64, in UserDelete, ifMatch string) error {
	if err := RequireAdmin(actor); err != nil {
		return err
	}
	if actor.IsSelf(id) {
		return Forbidden(ReasonCannotDeleteSelf)
	}
	details, to, err := u.deleteDetails(ctx, actor, id, in)
	if err != nil {
		return err
	}
	if _, err := getActiveUser(ctx, u.db, id); err != nil {
		return err
	}
	if err := u.requireReauth(ctx, actor, nil); err != nil {
		return err
	}
	var aborted int64
	changed := false
	err = u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		user, err := getActiveUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, user.RowVersion); err != nil {
			return err
		}
		now := u.now().Unix()
		loss, err := startE2ELoss(ctx, tx, models.E2EScope{UserIDs: []int64{id}})
		if err != nil {
			return err
		}
		if _, err := revokeSessions(ctx, tx, audit, actor, id, 0, RevokeUserDeleted); err != nil {
			return err
		}
		if err := models.RevokeUserE2EKeys(ctx, tx, id, now); err != nil {
			return err
		}
		if err := models.DeleteUnusedRevokedUserE2EKeys(ctx, tx, id); err != nil {
			return err
		}
		if err := models.DeleteUserSavedFilters(ctx, tx, id); err != nil {
			return err
		}
		if aborted, err = models.AbortUserUploadSessions(ctx, tx, id, now); err != nil {
			return err
		}
		owned, err := disposeOwned(ctx, tx, audit, actor, models.ItemOwner{UserID: id},
			ownedChoice{how: in.Files, field: "files", received: in.Received, to: to, receiver: in.ReceiverUserID}, now)
		if err != nil {
			return err
		}
		aborted += owned.aborted
		if changed = owned.changed; changed {
			audit.notify(Event{Kind: EventResync})
		}
		if owned.receiver != 0 {
			details["to"] = map[string]any{"type": OwnerKindUser, "id": owned.receiver}
		}
		if _, err := models.SuggestRekeyOfMemberGroups(ctx, tx, id, 0, now); err != nil {
			return err
		}
		if _, err := models.SuggestRekeyOfUserRecipientLinks(ctx, tx, id, now); err != nil {
			return err
		}
		if err := models.MarkUserDeleted(ctx, tx, id, now); err != nil {
			if models.TriggerReason(err) == models.ReasonLastActiveAdmin {
				return ErrLastAdmin
			}
			return err
		}
		if err := loss.confirm(ctx, tx, in.AcceptE2ELoss); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionUserDelete, TargetType: TargetUser, TargetID: id, Details: details})
	})
	if err == nil {
		// The sessions are removed and, by the schema triggers, the API
		// keys revoked.
		u.sessions.recompute()
		u.uploadsAborted(aborted)
		u.itemsChanged(changed)
	}
	return err
}

// deleteDetails checks the query of the deletion of the user with id and
// returns the details of user.delete (files, the destination of transfer
// ({type: user|group, id}) and received, each when given) and the
// destination. The destination is accepted with files=transfer only, and
// then exactly one is required; it must be another active user or an
// active group.
func (u *Users) deleteDetails(ctx context.Context, actor *Actor, id int64, in UserDelete) (map[string]any, models.ItemOwner, error) {
	details := map[string]any{}
	var none models.ItemOwner
	switch in.Files {
	case "":
	case OwnedDelete, OwnedMoveToShared, OwnedTransfer:
		details["files"] = in.Files
	default:
		return nil, none, Invalid(Field("files", RuleInvalidFormat))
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
	case in.Files != OwnedTransfer && given > 0:
		return nil, none, Invalid(Field("files", RuleNotAllowed))
	case in.Files == OwnedTransfer && given == 0:
		return nil, none, Invalid(Field("to_user_id", RuleRequired))
	case given > 1:
		return nil, none, Invalid(Field("to_user_id", RuleNotAllowed))
	case in.ToGroupID != 0:
		group, err := models.GetGroup(ctx, u.db, in.ToGroupID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && group.DeletedAt != nil) {
			return nil, none, ErrNotFound
		}
		if err != nil {
			return nil, none, err
		}
		details["to"] = map[string]any{"type": "group", "id": group.ID}
		return details, models.ItemOwner{GroupID: group.ID}, nil
	case given == 1:
		to, err := u.destinationUser(ctx, actor, in)
		if err != nil {
			return nil, none, err
		}
		if to.ID == id {
			return nil, none, Invalid(Field("to_user_id", RuleNotAllowed))
		}
		details["to"] = map[string]any{"type": "user", "id": to.ID}
		return details, models.ItemOwner{UserID: to.ID}, nil
	}
	return details, none, nil
}

// destinationUser returns the active user named by to_user_id or
// to_user_email of in.
func (u *Users) destinationUser(ctx context.Context, actor *Actor, in UserDelete) (models.User, error) {
	if in.ToUserEmail != "" {
		return u.ResolveEmail(ctx, u.db, actor, in.ToUserEmail)
	}
	return getActiveUser(ctx, u.db, in.ToUserID)
}

// ResolveEmail returns the active user that an API field names by the email
// address email, compared after normalization. A malformed, unknown or
// deleted address is ErrNotFound. Administrators and the CLI in local mode
// may always use addresses; other actors only when CanLookup allows them
// (ErrForbidden otherwise), and each resolution counts against the lookup
// limit. The own address may always be used and does not count.
func (u *Users) ResolveEmail(ctx context.Context, q models.Querier, actor *Actor, email string) (models.User, error) {
	normalized, err := mail.NormalizeAddress(email)
	if err == nil && !actor.Local && normalized == actor.User.Email {
		return actor.User, nil
	}
	if !actor.IsAdmin() {
		ok, err := CanLookup(ctx, q, actor)
		if err != nil {
			return models.User{}, err
		}
		if !ok {
			return models.User{}, ErrForbidden
		}
		if err := u.limits.TakeLookup(actor.User.ID, 1); err != nil {
			return models.User{}, err
		}
	}
	if normalized == "" {
		return models.User{}, ErrNotFound
	}
	user, err := models.GetActiveUserByEmail(ctx, q, normalized)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	return user, err
}

// Lookup returns the active user with the email address for GET
// /users/lookup: who may call it is CanLookup, and every call except one
// for the own address counts against the lookup limit of the caller.
func (u *Users) Lookup(ctx context.Context, actor *Actor, email string) (UserLookup, error) {
	if email == "" {
		return UserLookup{}, Invalid(Field("email", RuleRequired))
	}
	normalized, _ := mail.NormalizeAddress(email)
	if actor.Local || normalized != actor.User.Email {
		ok, err := CanLookup(ctx, u.db, actor)
		if err != nil {
			return UserLookup{}, err
		}
		if !ok {
			return UserLookup{}, ErrForbidden
		}
		if !actor.Local {
			if err := u.limits.TakeLookup(actor.User.ID, 1); err != nil {
				return UserLookup{}, err
			}
		}
	}
	if normalized == "" {
		return UserLookup{}, ErrNotFound
	}
	user, err := models.GetActiveUserByEmail(ctx, u.db, normalized)
	if errors.Is(err, sql.ErrNoRows) {
		return UserLookup{}, ErrNotFound
	}
	if err != nil {
		return UserLookup{}, err
	}
	return UserLookup{ID: user.ID, Email: user.Email, DisplayName: user.DisplayName}, nil
}
