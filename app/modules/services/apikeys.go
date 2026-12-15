package services

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Rules of the API keys.
const (
	// MaxAPIKeyNameLength is the most characters of the name of a key.
	MaxAPIKeyNameLength = 100
	// APIKeyTouchInterval is how often at most the last use of a key (and
	// of its owner) is recorded.
	APIKeyTouchInterval = 5 * time.Minute
	// minAPIKeyLifetime is the shortest expires_in, in seconds (one day).
	minAPIKeyLifetime = 86400
	// apiKeySortKey is the sort key of the key list.
	apiKeySortKey = "id"
)

// States of an API key (ApiKeyStatus).
const (
	APIKeyActive  = "active"
	APIKeyRevoked = "revoked"
	APIKeyExpired = "expired"
)

// apiKeyEncColumn is the table and the column of the encrypted full keys,
// which name their AAD.
const (
	apiKeyTable     = "api_keys"
	apiKeyEncColumn = "key_enc"
)

// APIKeys runs the operations on API keys: their authentication, the list,
// the creation and the changes that only narrow a key. The full key is
// kept as its HMAC (key_mac) and, until the key is revoked or expires,
// encrypted (key_enc) for the CLI in local mode. It uses the database, the
// re-authentication, the audit and the clock of the account operations.
type APIKeys struct {
	users   *Users
	keyring *encryption.Keyring
	// Kick, when set, receives each time at which an expiry or a removal of
	// a key becomes due earlier (the Kick of the expiry timer).
	Kick func(at int64)
	// Recompute, when set, is called after keys were revoked or deleted,
	// so that the expiry timer drops a deadline that no longer exists (the
	// Recompute of the expiry timer).
	Recompute func()
}

// kick passes at to Kick, when set.
func (s *APIKeys) kick(at int64) {
	if s.Kick != nil {
		s.Kick(at)
	}
}

// recompute calls Recompute, when set.
func (s *APIKeys) recompute() {
	if s.Recompute != nil {
		s.Recompute()
	}
}

// rowRemoval returns when the row of a key that ends at end is removed.
func rowRemoval(end int64) int64 {
	return end + int64(APIKeyRowRetention/time.Second)
}

// NewAPIKeys returns the API key operations over the account operations
// users with the keys of keyring (purpose api-key).
func NewAPIKeys(users *Users, keyring *encryption.Keyring) *APIKeys {
	return &APIKeys{users: users, keyring: keyring}
}

// mac returns the HMAC-SHA256 of key with the api-key key of the
// generation gen, as 64 lowercase hex characters.
func (s *APIKeys) mac(gen uint32, key string) (string, error) {
	return apiKeyMAC(s.keyring, gen, key)
}

// apiKeyMAC returns the HMAC-SHA256 of key with the api-key key of the
// generation gen of keyring, as 64 lowercase hex characters.
func apiKeyMAC(keyring *encryption.Keyring, gen uint32, key string) (string, error) {
	secret, err := keyring.DeriveGeneration(gen, encryption.PurposeAPIKey)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(key))
	return hex.EncodeToString(m.Sum(nil)), nil
}

// Authenticate returns the key of the full API key key, which has the right
// form, and its owner. The HMAC of key is computed with every generation of
// the keyring, the rows are read by those values and compared in constant
// time. An unknown key is unauthenticated with reason invalid, a revoked key
// or a key of a deleted user with reason revoked, and a key past its expiry
// with reason expired.
func (s *APIKeys) Authenticate(ctx context.Context, key string) (models.APIKey, models.User, error) {
	gens := s.keyring.Generations()
	macs := make([]string, 0, len(gens))
	for _, gen := range gens {
		m, err := s.mac(gen, key)
		if err != nil {
			return models.APIKey{}, models.User{}, err
		}
		macs = append(macs, m)
	}
	rows, err := models.ListAPIKeysByMACs(ctx, s.users.db, macs)
	if err != nil {
		return models.APIKey{}, models.User{}, err
	}
	i := slices.IndexFunc(rows, func(k models.APIKey) bool {
		return slices.ContainsFunc(macs, func(m string) bool {
			return subtle.ConstantTimeCompare([]byte(k.KeyMAC), []byte(m)) == 1
		})
	})
	if i < 0 {
		return models.APIKey{}, models.User{}, UnauthenticatedKey(ReasonKeyInvalid)
	}
	k := rows[i]
	if k.RevokedAt != nil {
		return models.APIKey{}, models.User{}, UnauthenticatedKey(ReasonKeyRevoked)
	}
	user, err := models.GetUser(ctx, s.users.db, k.UserID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && user.DeletedAt != nil) {
		return models.APIKey{}, models.User{}, UnauthenticatedKey(ReasonKeyRevoked)
	}
	if err != nil {
		return models.APIKey{}, models.User{}, err
	}
	if s.users.now().Unix() >= k.ExpiresAt {
		return models.APIKey{}, models.User{}, UnauthenticatedKey(ReasonKeyExpired)
	}
	return k, user, nil
}

// Touch records a request made with the key k, which passed every check:
// at most once per APIKeyTouchInterval, the last use of the key and of its
// owner.
func (s *APIKeys) Touch(ctx context.Context, k *models.APIKey) error {
	now := s.users.now().Unix()
	notBefore := now - int64(APIKeyTouchInterval/time.Second)
	if k.LastUsedAt != nil && *k.LastUsedAt > notBefore {
		return nil
	}
	wrote, err := models.TouchAPIKey(ctx, s.users.db, k.ID, now, notBefore)
	if err != nil || !wrote {
		return err
	}
	k.LastUsedAt = &now
	return models.SetUserLastSeen(ctx, s.users.db, k.UserID, now)
}

// apiKeyStatus returns the state of k at now.
func apiKeyStatus(k *models.APIKey, now int64) string {
	switch {
	case k.RevokedAt != nil:
		return APIKeyRevoked
	case now >= k.ExpiresAt:
		return APIKeyExpired
	}
	return APIKeyActive
}

// apiKeyItems returns the answers of keys for actor at now, with their
// scopes and owners read through q.
func apiKeyItems(ctx context.Context, q models.Querier, actor *Actor, keys []models.APIKey, now int64) ([]APIKey, error) {
	ids := make([]int64, 0, len(keys))
	var owners []int64
	for _, k := range keys {
		ids = append(ids, k.ID)
		if !slices.Contains(owners, k.UserID) {
			owners = append(owners, k.UserID)
		}
	}
	scopes, err := models.ListAPIKeysScopes(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	users, err := models.ListUsersByIDs(ctx, q, owners)
	if err != nil {
		return nil, err
	}
	byID := usersByID(users)
	items := make([]APIKey, 0, len(keys))
	for _, k := range keys {
		items = append(items, APIKey{
			ID: k.ID, Name: k.Name, KeyPrefix: k.KeyPrefix, Scopes: nonNil(scopes[k.ID]),
			Status: apiKeyStatus(&k, now), User: NewUserRef(actor, byID[k.UserID]), CreatedVia: k.CreatedVia,
			CreatedAt: utcTime(k.CreatedAt), ExpiresAt: utcTime(k.ExpiresAt),
			LastUsedAt: optionalUTCTime(k.LastUsedAt), RevokedAt: optionalUTCTime(k.RevokedAt),
			RowVersion: k.RowVersion,
		})
	}
	return items, nil
}

// apiKeyItem returns the answer of k for actor.
func (s *APIKeys) apiKeyItem(ctx context.Context, q models.Querier, actor *Actor, k models.APIKey) (APIKey, error) {
	items, err := apiKeyItems(ctx, q, actor, []models.APIKey{k}, s.users.now().Unix())
	if err != nil {
		return APIKey{}, err
	}
	return items[0], nil
}

// getAPIKey returns the key with id; ErrNotFound when there is none.
func getAPIKey(ctx context.Context, q models.Querier, id int64) (models.APIKey, error) {
	k, err := models.GetAPIKey(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) {
		return models.APIKey{}, ErrNotFound
	}
	return k, err
}

// Ways of access to a key of keyAccess.
const (
	// keyOwner: the owner of the key and the CLI in local mode.
	keyOwner = iota
	// keyOwnerOrAdmin: also an administrator.
	keyOwnerOrAdmin
)

// keyAccess returns the key with id read through q if actor may use it in
// the way of access: the key of another user is ErrForbidden for an
// administrator outside keyOwnerOrAdmin and ErrNotFound for anyone else.
func keyAccess(ctx context.Context, q models.Querier, actor *Actor, id int64, access int) (models.APIKey, error) {
	k, err := getAPIKey(ctx, q, id)
	switch {
	case err != nil:
		return models.APIKey{}, err
	case actor.Local || actor.IsSelf(k.UserID) || (access == keyOwnerOrAdmin && actor.IsAdmin()):
		return k, nil
	case actor.IsAdmin():
		return models.APIKey{}, ErrForbidden
	}
	return models.APIKey{}, ErrNotFound
}

// listOwner returns the owner whose keys query lists for actor (0 for every
// user) and the error of a query that actor may not use. Without user_id,
// user_email and all, a user lists the own keys and the CLI in local mode
// every key. Only administrators and the CLI in local mode may name another
// user or all; anyone else naming another user is ErrForbidden. user_id
// and user_email cannot be given together, nor with all.
func (s *APIKeys) listOwner(ctx context.Context, actor *Actor, query APIKeyQuery) (int64, error) {
	switch {
	case query.UserID != 0 && query.UserEmail != "":
		return 0, Invalid(Field("user_email", RuleNotAllowed))
	case query.All && (query.UserID != 0 || query.UserEmail != ""):
		return 0, Invalid(Field("all", RuleNotAllowed))
	case query.UserID != 0:
		if actor.IsSelf(query.UserID) {
			return query.UserID, nil
		}
		if !actor.IsAdmin() {
			return 0, ErrForbidden
		}
		user, err := getUser(ctx, s.users.db, query.UserID)
		return user.ID, err
	case query.UserEmail != "":
		if !actor.IsAdmin() {
			if email, err := mail.NormalizeAddress(query.UserEmail); err != nil || email != actor.User.Email {
				return 0, ErrForbidden
			}
			return actor.User.ID, nil
		}
		user, err := s.users.ResolveEmail(ctx, s.users.db, actor, query.UserEmail)
		return user.ID, err
	case query.All:
		return 0, RequireAdmin(actor)
	case actor.Local:
		return 0, nil
	}
	return actor.User.ID, nil
}

// List returns a page of API keys, the newest first: by default the own
// keys; administrators and the CLI in local mode may name the owner by
// user_id or user_email, or ask for all keys (listOwner).
func (s *APIKeys) List(ctx context.Context, actor *Actor, query APIKeyQuery) (APIKeyPage, error) {
	var errs []FieldError
	checkPageLimit(query.Limit, &errs)
	if len(errs) > 0 {
		return APIKeyPage{}, Invalid(errs...)
	}
	owner, err := s.listOwner(ctx, actor, query)
	if err != nil {
		return APIKeyPage{}, err
	}
	filter := models.APIKeyFilter{UserID: owner}
	conditions := url.Values{"user_id": {strconv.FormatInt(owner, 10)}}
	var before int64
	if query.Cursor != "" {
		var v int64
		id, err := decodeCursor(query.Cursor, apiKeySortKey, conditions, &v)
		if err != nil || v != id || id < 1 {
			return APIKeyPage{}, ErrInvalidCursor
		}
		before = id
	}
	keys, err := models.ListAPIKeys(ctx, s.users.db, filter, before, query.Limit+1)
	if err != nil {
		return APIKeyPage{}, err
	}
	page := APIKeyPage{}
	if len(keys) > query.Limit {
		keys = keys[:query.Limit]
		last := keys[query.Limit-1].ID
		next, err := encodeCursor(apiKeySortKey, last, last, conditions)
		if err != nil {
			return APIKeyPage{}, err
		}
		page.NextCursor = &next
	}
	if page.Items, err = apiKeyItems(ctx, s.users.db, actor, keys, s.users.now().Unix()); err != nil {
		return APIKeyPage{}, err
	}
	if query.WithTotal {
		total, err := models.CountAPIKeys(ctx, s.users.db, filter)
		if err != nil {
			return APIKeyPage{}, err
		}
		page.Total = &total
	}
	return page, nil
}

// Get returns the key with id to its owner, an administrator or the CLI in
// local mode; the key of another user is ErrNotFound for anyone else.
func (s *APIKeys) Get(ctx context.Context, actor *Actor, id int64) (APIKey, error) {
	k, err := keyAccess(ctx, s.users.db, actor, id, keyOwnerOrAdmin)
	if err != nil {
		return APIKey{}, err
	}
	return s.apiKeyItem(ctx, s.users.db, actor, k)
}

// NormalizeAPIKeyName returns the form of a key name that is stored: NFC
// without surrounding white space, with 1 to MaxAPIKeyNameLength characters
// (too_short or too_long of name); a name with a control character is
// invalid_format.
func NormalizeAPIKeyName(name string) (string, error) {
	name = strings.TrimSpace(norm.NFC.String(name))
	switch n := utf8.RuneCountInString(name); {
	case !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		return "", Invalid(Field("name", RuleInvalidFormat))
	case n == 0:
		return "", Invalid(FieldLimit("name", RuleTooShort, 1))
	case n > MaxAPIKeyNameLength:
		return "", Invalid(FieldLimit("name", RuleTooLong, MaxAPIKeyNameLength))
	}
	return name, nil
}

// normalizeScopes checks the scopes of the member scopes and returns them
// without duplicates in the order of models.AllScopes. An empty list is
// too_short and an unknown scope invalid_format.
func normalizeScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return nil, Invalid(FieldLimit("scopes", RuleTooShort, 1))
	}
	for _, s := range scopes {
		if !slices.Contains(models.AllScopes, s) {
			return nil, Invalid(Field("scopes", RuleInvalidFormat))
		}
	}
	out := make([]string, 0, len(scopes))
	for _, s := range models.AllScopes {
		if slices.Contains(scopes, s) {
			out = append(out, s)
		}
	}
	return out, nil
}

// createdVia returns the way actor creates a key: cli for the CLI in local
// mode, api for an API key and web for a session.
func createdVia(actor *Actor) string {
	switch {
	case actor.Local:
		return models.CreatedViaCLI
	case actor.APIKey != nil:
		return models.CreatedViaAPI
	}
	return models.CreatedViaWeb
}

// keyExpiry returns the expiry, in UNIX seconds, of a key created at now
// from in under the settings of snap: expires_in seconds (from a day to
// security.api_key_max_days) or expires_at (after now and within
// security.api_key_max_days), at most one of them, and without either
// security.api_key_default_days. A key created with an API key expires no
// later than that key: an explicit later expiry is out_of_range with the
// expiry of that key as the limit, and the default is cut to it. Each
// failure is added to errs.
func keyExpiry(snap *settings.Snapshot, actor *Actor, in *APIKeyCreate, now int64, errs *[]FieldError) int64 {
	const day = 86400
	maxLife := snap.Int(settings.SecurityAPIKeyMaxDays) * day
	expires, field := now+snap.Int(settings.SecurityAPIKeyDefaultDays)*day, ""
	switch {
	case in.ExpiresAt.Present() && in.ExpiresIn.Present():
		*errs = append(*errs, Field("expires_in", RuleNotAllowed))
		return 0
	case in.ExpiresIn.Present():
		switch life := in.ExpiresIn.Value; {
		case life < minAPIKeyLifetime:
			*errs = append(*errs, FieldLimit("expires_in", RuleOutOfRange, minAPIKeyLifetime))
			return 0
		case life > maxLife:
			*errs = append(*errs, FieldLimit("expires_in", RuleOutOfRange, maxLife))
			return 0
		default:
			expires, field = now+life, "expires_in"
		}
	case in.ExpiresAt.Present():
		switch at := in.ExpiresAt.Value.Time().Unix(); {
		case at <= now:
			*errs = append(*errs, FieldLimit("expires_at", RuleOutOfRange, now))
			return 0
		case at > now+maxLife:
			*errs = append(*errs, FieldLimit("expires_at", RuleOutOfRange, now+maxLife))
			return 0
		default:
			expires, field = at, "expires_at"
		}
	}
	if actor.APIKey != nil && expires > actor.APIKey.ExpiresAt {
		if field != "" {
			*errs = append(*errs, FieldLimit(field, RuleOutOfRange, actor.APIKey.ExpiresAt))
			return 0
		}
		expires = actor.APIKey.ExpiresAt
	}
	return expires
}

// Create creates an API key (a critical operation) and returns it with the
// full key, which no later answer contains. A user needs api_keys.create
// and owns the key; the CLI in local mode names the owner, an active user,
// in in.UserID. A key created with an API key gets a subset of its scopes
// (insufficient_scope naming the first missing one otherwise) and expires
// no later than it (keyExpiry).
func (s *APIKeys) Create(ctx context.Context, actor *Actor, in APIKeyCreate) (APIKeyCreated, error) {
	if !actor.Has(models.PermissionAPIKeysCreate) {
		return APIKeyCreated{}, ErrForbidden
	}
	snap := s.users.snapshot(ctx)
	now := s.users.now().Unix()
	errs := notNullable(
		nullMember{"name", in.Name.Null}, nullMember{"scopes", in.Scopes.Null},
		nullMember{"expires_at", in.ExpiresAt.Null}, nullMember{"expires_in", in.ExpiresIn.Null},
	)
	k := models.APIKey{CreatedVia: createdVia(actor), CreatedAt: now, UserID: actor.User.ID}
	if actor.Local {
		if k.UserID = in.UserID; k.UserID == 0 {
			errs = append(errs, Field("user_id", RuleRequired))
		}
	}
	if !in.Name.Set {
		errs = append(errs, Field("name", RuleRequired))
	} else if in.Name.Present() {
		name, err := NormalizeAPIKeyName(in.Name.Value)
		if err := fieldErrors(err, &errs); err != nil {
			return APIKeyCreated{}, err
		}
		k.Name = name
	}
	var scopes []string
	if !in.Scopes.Set {
		errs = append(errs, Field("scopes", RuleRequired))
	} else if in.Scopes.Present() {
		s, err := normalizeScopes(in.Scopes.Value)
		if err := fieldErrors(err, &errs); err != nil {
			return APIKeyCreated{}, err
		}
		scopes = s
	}
	k.ExpiresAt = keyExpiry(snap, actor, &in, now, &errs)
	if len(errs) > 0 {
		return APIKeyCreated{}, Invalid(errs...)
	}
	if actor.APIKey != nil {
		if i := slices.IndexFunc(scopes, func(s string) bool { return !actor.HasScope(s) }); i >= 0 {
			return APIKeyCreated{}, InsufficientScope(scopes[i])
		}
	}
	if err := s.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return APIKeyCreated{}, err
	}
	key, err := security.NewAPIKey()
	if err != nil {
		return APIKeyCreated{}, err
	}
	k.KeyPrefix = security.ShownAPIKey(key)
	var out APIKeyCreated
	err = s.users.audit.inTx(ctx, s.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := s.keyring.Sync(ctx, tx); err != nil {
			return err
		}
		mac, err := s.mac(s.keyring.Current(), key)
		if err != nil {
			return err
		}
		k.KeyMAC = mac
		if actor.Local {
			if _, err := getActiveUser(ctx, tx, k.UserID); err != nil {
				return err
			}
		} else {
			if err := refreshAccess(ctx, tx, actor); err != nil {
				return err
			}
			if !actor.Has(models.PermissionAPIKeysCreate) {
				return ErrForbidden
			}
		}
		if err := models.InsertAPIKey(ctx, tx, &k); err != nil {
			return err
		}
		enc, err := s.keyring.Seal(encryption.PurposeAPIKey, encryption.ColumnAAD(apiKeyTable, apiKeyEncColumn, k.ID), []byte(key))
		if err != nil {
			return err
		}
		if err := models.SetAPIKeyEncrypted(ctx, tx, k.ID, enc); err != nil {
			return err
		}
		for _, scope := range scopes {
			if err := models.AddAPIKeyScope(ctx, tx, k.ID, scope); err != nil {
				return err
			}
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionAPIKeyCreate, TargetType: TargetAPIKey, TargetID: k.ID,
			Details: map[string]any{
				"scopes": scopes, "expires_at": utcTime(k.ExpiresAt).String(), detailUserID: k.UserID,
			},
		}); err != nil {
			return err
		}
		out.APIKey, err = s.apiKeyItem(ctx, tx, actor, k)
		return err
	})
	if err != nil {
		return APIKeyCreated{}, err
	}
	s.kick(k.ExpiresAt)
	out.Key = key
	return out, nil
}

// Update changes the key with id of its owner (or of anyone for the CLI in
// local mode) in the ways that only narrow it: a new name, a subset of the
// scopes (a scope it lacks is not_allowed) and an earlier expiry (after now
// and not later than the current one, out_of_range otherwise). An
// administrator cannot change the key of another user (ErrForbidden).
// Nothing is written when nothing changes.
func (s *APIKeys) Update(ctx context.Context, actor *Actor, id int64, in APIKeyUpdate, ifMatch string) (APIKey, error) {
	errs := notNullable(
		nullMember{"name", in.Name.Null}, nullMember{"scopes", in.Scopes.Null}, nullMember{"expires_at", in.ExpiresAt.Null},
	)
	var name string
	if in.Name.Present() {
		n, err := NormalizeAPIKeyName(in.Name.Value)
		if err := fieldErrors(err, &errs); err != nil {
			return APIKey{}, err
		}
		name = n
	}
	var scopes []string
	if in.Scopes.Present() {
		sc, err := normalizeScopes(in.Scopes.Value)
		if err := fieldErrors(err, &errs); err != nil {
			return APIKey{}, err
		}
		scopes = sc
	}
	if len(errs) > 0 {
		return APIKey{}, Invalid(errs...)
	}
	var out APIKey
	err := s.users.audit.inTx(ctx, s.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		k, err := keyAccess(ctx, tx, actor, id, keyOwner)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, k.RowVersion); err != nil {
			return err
		}
		current, err := models.ListAPIKeyScopes(ctx, tx, k.ID)
		if err != nil {
			return err
		}
		var changed []string
		details := map[string]any{detailUserID: k.UserID}
		if in.Name.Present() && name != k.Name {
			k.Name = name
			changed = append(changed, "name")
		}
		after := current
		if in.Scopes.Present() {
			if slices.ContainsFunc(scopes, func(s string) bool { return !slices.Contains(current, s) }) {
				return Invalid(Field("scopes", RuleNotAllowed))
			}
			if len(scopes) != len(current) {
				after = scopes
				details["removed"] = slices.DeleteFunc(slices.Clone(current), func(s string) bool { return slices.Contains(scopes, s) })
				changed = append(changed, "scopes")
			}
		}
		if in.ExpiresAt.Present() {
			now := s.users.now().Unix()
			switch at := in.ExpiresAt.Value.Time().Unix(); {
			case at > k.ExpiresAt:
				return Invalid(FieldLimit("expires_at", RuleOutOfRange, k.ExpiresAt))
			case at <= now:
				return Invalid(FieldLimit("expires_at", RuleOutOfRange, now))
			case at != k.ExpiresAt:
				k.ExpiresAt = at
				details["expires_at"] = utcTime(at).String()
				changed = append(changed, "expires_at")
			}
		}
		if len(changed) > 0 {
			ok, err := models.SaveAPIKey(ctx, tx, &k, after)
			if err != nil {
				return err
			}
			if !ok {
				return ErrPreconditionFailed
			}
			details["changed"] = changed
			if err := audit.add(ctx, tx, actor, AuditEvent{
				Action: ActionAPIKeyUpdate, TargetType: TargetAPIKey, TargetID: k.ID, Details: details,
			}); err != nil {
				return err
			}
		}
		out, err = s.apiKeyItem(ctx, tx, actor, k)
		return err
	})
	if err == nil && in.ExpiresAt.Present() {
		s.kick(out.ExpiresAt.Time().Unix())
	}
	return out, err
}

// Revoke revokes the key with id for its owner, an administrator or the CLI
// in local mode, dropping its encrypted value, and returns it. A revoked
// key is returned as it is.
func (s *APIKeys) Revoke(ctx context.Context, actor *Actor, id int64) (APIKey, error) {
	var out APIKey
	err := s.users.audit.inTx(ctx, s.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		k, err := keyAccess(ctx, tx, actor, id, keyOwnerOrAdmin)
		if err != nil {
			return err
		}
		if k.RevokedAt == nil {
			if err := s.revoke(ctx, tx, audit, actor, &k); err != nil {
				return err
			}
		}
		out, err = s.apiKeyItem(ctx, tx, actor, k)
		return err
	})
	if err == nil {
		s.kick(rowRemoval(out.RevokedAt.Time().Unix()))
		s.recompute()
	}
	return out, err
}

// revoke revokes the key k, which is not revoked, and records it.
func (s *APIKeys) revoke(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, k *models.APIKey) error {
	now := s.users.now().Unix()
	ok, err := models.RevokeAPIKey(ctx, tx, k.ID, now)
	if err != nil || !ok {
		return err
	}
	k.RevokedAt, k.KeyEnc = &now, nil
	k.RowVersion++
	return audit.add(ctx, tx, actor, AuditEvent{
		Action: ActionAPIKeyRevoke, TargetType: TargetAPIKey, TargetID: k.ID,
		Details: map[string]any{detailUserID: k.UserID},
	})
}

// RevokeAll revokes, for the CLI in local mode, every key that is neither
// revoked nor expired, of the user with userID or, when userID is 0, of
// every user, and returns how many it revoked. Each key is recorded as a
// revocation of its own.
func (s *APIKeys) RevokeAll(ctx context.Context, actor *Actor, userID int64) (int, error) {
	if !actor.Local {
		return 0, ErrForbidden
	}
	var n int
	err := s.users.audit.inTx(ctx, s.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if userID != 0 {
			if _, err := getUser(ctx, tx, userID); err != nil {
				return err
			}
		}
		keys, err := models.ListActiveAPIKeys(ctx, tx, userID, s.users.now().Unix())
		if err != nil {
			return err
		}
		for i := range keys {
			if err := s.revoke(ctx, tx, audit, actor, &keys[i]); err != nil {
				return err
			}
		}
		n = len(keys)
		return nil
	})
	if err == nil && n > 0 {
		s.kick(rowRemoval(s.users.now().Unix()))
		s.recompute()
	}
	return n, err
}

// Delete deletes the key with id of its owner (or of anyone for the CLI in
// local mode) with its scopes. An administrator cannot delete the key of
// another user (ErrForbidden); the audit log keeps the id and the prefix.
func (s *APIKeys) Delete(ctx context.Context, actor *Actor, id int64, ifMatch string) error {
	err := s.users.audit.inTx(ctx, s.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		k, err := keyAccess(ctx, tx, actor, id, keyOwner)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, k.RowVersion); err != nil {
			return err
		}
		if err := models.DeleteAPIKey(ctx, tx, k.ID); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionAPIKeyDelete, TargetType: TargetAPIKey, TargetID: k.ID,
			Details: map[string]any{detailUserID: k.UserID},
		})
	})
	if err == nil {
		s.recompute()
	}
	return err
}

// Show returns the full key with id for the CLI in local mode only
// (ErrForbidden otherwise) and records that it was shown. A key that is
// revoked or expired no longer has it (ErrAPIKeyNotStored).
func (s *APIKeys) Show(ctx context.Context, actor *Actor, id int64) (string, error) {
	if !actor.Local {
		return "", ErrForbidden
	}
	var key string
	err := s.users.audit.inTx(ctx, s.users.db, func(tx *sql.Tx, audit *auditBatch) error {
		k, err := getAPIKey(ctx, tx, id)
		if err != nil {
			return err
		}
		if k.KeyEnc == nil || apiKeyStatus(&k, s.users.now().Unix()) != APIKeyActive {
			return ErrAPIKeyNotStored
		}
		plain, err := s.keyring.Open(encryption.PurposeAPIKey, encryption.ColumnAAD(apiKeyTable, apiKeyEncColumn, k.ID), k.KeyEnc)
		if err != nil {
			return err
		}
		key = string(plain)
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionAPIKeyShowFull, TargetType: TargetAPIKey, TargetID: k.ID,
			Details: map[string]any{detailUserID: k.UserID},
		})
	})
	return key, err
}
