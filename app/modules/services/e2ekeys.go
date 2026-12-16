package services

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// Members of the bodies of the end-to-end key operations named in the
// errors.
const (
	passphraseKDFField      = "passphrase_kdf"
	umkByPassphraseField    = "umk_by_passphrase"
	umkByRecoveryField      = "umk_by_recovery"
	ecdhPrivateWrappedField = "ecdh_private_wrapped"
	ecdhPublicKeyField      = "ecdh_public_key"
	versionField            = "version"
	maxPassphraseKDFLength  = 1024
)

// UserE2EKey is the end-to-end encryption key of the caller.
type UserE2EKey struct {
	UserKeyID          int64        `json:"user_key_id"`
	Version            int64        `json:"version"`
	PassphraseKDF      string       `json:"passphrase_kdf"`
	UMKByPassphrase    string       `json:"umk_by_passphrase"`
	UMKByRecovery      string       `json:"umk_by_recovery"`
	ECDHPrivateWrapped string       `json:"ecdh_private_wrapped"`
	ECDHPublicKey      string       `json:"ecdh_public_key"`
	Fingerprint        string       `json:"fingerprint"`
	CreatedAt          i18n.UTCTime `json:"created_at"`
	UpdatedAt          i18n.UTCTime `json:"updated_at"`
}

// UserE2EKeyCreate is the body of PUT /me/e2e-key.
type UserE2EKeyCreate struct {
	PassphraseKDF      Optional[string] `json:"passphrase_kdf"`
	UMKByPassphrase    Optional[string] `json:"umk_by_passphrase"`
	UMKByRecovery      Optional[string] `json:"umk_by_recovery"`
	ECDHPrivateWrapped Optional[string] `json:"ecdh_private_wrapped"`
	ECDHPublicKey      Optional[string] `json:"ecdh_public_key"`
}

// UserE2EKeyUpdate is the body of PATCH /me/e2e-key.
type UserE2EKeyUpdate struct {
	Version         Optional[int64]  `json:"version"`
	PassphraseKDF   Optional[string] `json:"passphrase_kdf"`
	UMKByPassphrase Optional[string] `json:"umk_by_passphrase"`
	UMKByRecovery   Optional[string] `json:"umk_by_recovery"`
	Reauth          *Reauth          `json:"reauth"`
}

// b64 returns the base64url text without padding of b.
func b64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeSized returns the bytes of the base64url text without padding s of
// the member field, which must be size bytes long (invalid_format
// otherwise).
func decodeSized(field, s string, size int, errs *[]FieldError) []byte {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(b) != size {
		*errs = append(*errs, Field(field, RuleInvalidFormat))
		return nil
	}
	return b
}

// decodeRequired returns decodeSized of the member field, which is
// required.
func decodeRequired(field string, in Optional[string], size int, errs *[]FieldError) []byte {
	if !in.Present() {
		*errs = append(*errs, Field(field, RuleRequired))
		return nil
	}
	return decodeSized(field, in.Value, size, errs)
}

// decodePublicKey returns the 65 bytes of the uncompressed P-256 point in
// the base64url text s of the member field (invalid_format when it is not
// one).
func decodePublicKey(field, s string, errs *[]FieldError) []byte {
	b := decodeSized(field, s, encryption.E2EPublicKeySize, errs)
	if b == nil {
		return nil
	}
	if _, err := encryption.ParseE2EPublicKey(b); err != nil {
		*errs = append(*errs, Field(field, RuleInvalidFormat))
		return nil
	}
	return b
}

// requireE2EAvailable returns nil when end-to-end encryption can be used
// under snap (E2EAvailable): on a site whose public URL is not a secure
// connection state_conflict e2e_requires_https, and under the disabled
// policy policy_violation e2e_unavailable.
func requireE2EAvailable(snap *settings.Snapshot) error {
	if !secureURL(snap) {
		return StateConflict(ReasonE2ERequiresHTTPS, "end-to-end encryption needs a secure public URL", 0)
	}
	if snap.String(settings.EncryptionE2EPolicy) == settings.PolicyDisabled {
		return PolicyViolation(PolicyE2EUnavailable)
	}
	return nil
}

// userE2EKeyDTO returns the answer of k.
func userE2EKeyDTO(k models.UserE2EKey) UserE2EKey {
	return UserE2EKey{
		UserKeyID: k.ID, Version: k.Version, PassphraseKDF: k.PassphraseKDF,
		UMKByPassphrase: b64(k.UMKByPassphrase), UMKByRecovery: b64(k.UMKByRecovery),
		ECDHPrivateWrapped: b64(k.ECDHPrivateWrapped), ECDHPublicKey: b64(k.ECDHPublicKey),
		Fingerprint: security.KeyFingerprint(k.ECDHPublicKey), CreatedAt: utcTime(k.CreatedAt),
		UpdatedAt: utcTime(k.UpdatedAt),
	}
}

// activeUserKey returns the active end-to-end key of the user, or nil
// when the user has none.
func activeUserKey(ctx context.Context, q models.Querier, userID int64) (*models.UserE2EKey, error) {
	k, err := models.GetActiveUserE2EKey(ctx, q, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}

// GetMyE2EKey returns the end-to-end key of the user of actor, or nil for
// a user without one.
func (u *Users) GetMyE2EKey(ctx context.Context, actor *Actor) (*UserE2EKey, error) {
	if actor.Local {
		return nil, errNoAccount
	}
	k, err := activeUserKey(ctx, u.db, actor.User.ID)
	if err != nil || k == nil {
		return nil, err
	}
	out := userE2EKeyDTO(*k)
	return &out, nil
}

// passphraseKDF checks the passphrase_kdf member in: required when
// required, at most maxPassphraseKDFLength characters and of the accepted
// form.
func passphraseKDF(in Optional[string], required bool, errs *[]FieldError) string {
	switch {
	case !in.Present():
		if required || in.Null {
			*errs = append(*errs, Field(passphraseKDFField, RuleRequired))
		}
		return ""
	case len(in.Value) > maxPassphraseKDFLength:
		*errs = append(*errs, FieldLimit(passphraseKDFField, RuleTooLong, maxPassphraseKDFLength))
	case encryption.CheckPassphraseKDF(in.Value) != nil:
		*errs = append(*errs, Field(passphraseKDFField, RuleInvalidFormat))
	}
	return in.Value
}

// CreateMyE2EKey registers the end-to-end key of the user of actor: the
// UMK wrapped with the passphrase and with the recovery key, and the ECDH
// key pair with the private key wrapped with the UMK, all made by the
// client. A user with a key is state_conflict; end-to-end encryption must
// be available (requireE2EAvailable).
func (u *Users) CreateMyE2EKey(ctx context.Context, actor *Actor, in UserE2EKeyCreate) (UserE2EKey, error) {
	if actor.Local {
		return UserE2EKey{}, errNoAccount
	}
	var errs []FieldError
	kdf := passphraseKDF(in.PassphraseKDF, true, &errs)
	byPassphrase := decodeRequired(umkByPassphraseField, in.UMKByPassphrase, encryption.E2EWrapSize, &errs)
	byRecovery := decodeRequired(umkByRecoveryField, in.UMKByRecovery, encryption.E2EWrapSize, &errs)
	private := decodeRequired(ecdhPrivateWrappedField, in.ECDHPrivateWrapped, encryption.E2EWrapSize, &errs)
	var public []byte
	if in.ECDHPublicKey.Present() {
		public = decodePublicKey(ecdhPublicKeyField, in.ECDHPublicKey.Value, &errs)
	} else {
		errs = append(errs, Field(ecdhPublicKeyField, RuleRequired))
	}
	if len(errs) > 0 {
		return UserE2EKey{}, Invalid(errs...)
	}
	if err := requireE2EAvailable(u.snapshot(ctx)); err != nil {
		return UserE2EKey{}, err
	}
	var out UserE2EKey
	err := u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		if k, err := activeUserKey(ctx, tx, actor.User.ID); err != nil {
			return err
		} else if k != nil {
			return StateConflict("", "the user already has an end-to-end key", 0)
		}
		now := u.now().Unix()
		k := models.UserE2EKey{
			UserID: actor.User.ID, UMKByPassphrase: byPassphrase, UMKByRecovery: byRecovery,
			ECDHPrivateWrapped: private, PassphraseKDF: kdf, ECDHPublicKey: public, CreatedAt: now, UpdatedAt: now,
		}
		if err := models.InsertUserE2EKey(ctx, tx, &k); err != nil {
			return err
		}
		out = userE2EKeyDTO(k)
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionE2EKeyCreate, TargetType: TargetUser, TargetID: actor.User.ID,
			Details: map[string]any{"user_key_id": k.ID},
		})
	})
	return out, err
}

// UpdateMyE2EKey changes the passphrase (passphrase_kdf and
// umk_by_passphrase together) or the recovery key (umk_by_recovery, which
// re-authentication guards) of the end-to-end key of the user of actor.
// version must be the version of the key, which then advances; another is
// state_conflict e2e_key_version_mismatch. A user without a key is
// ErrNotFound.
func (u *Users) UpdateMyE2EKey(ctx context.Context, actor *Actor, in UserE2EKeyUpdate) (UserE2EKey, error) {
	if actor.Local {
		return UserE2EKey{}, errNoAccount
	}
	errs := notNullable(nullMember{versionField, in.Version.Null},
		nullMember{umkByPassphraseField, in.UMKByPassphrase.Null}, nullMember{umkByRecoveryField, in.UMKByRecovery.Null})
	if !in.Version.Present() && !in.Version.Null {
		errs = append(errs, Field(versionField, RuleRequired))
	} else if in.Version.Present() && in.Version.Value < 1 {
		errs = append(errs, Field(versionField, RuleOutOfRange))
	}
	var kdf string
	var byPassphrase, byRecovery []byte
	if in.PassphraseKDF.Set || in.UMKByPassphrase.Present() {
		kdf = passphraseKDF(in.PassphraseKDF, true, &errs)
		byPassphrase = decodeRequired(umkByPassphraseField, in.UMKByPassphrase, encryption.E2EWrapSize, &errs)
	}
	if in.UMKByRecovery.Present() {
		byRecovery = decodeSized(umkByRecoveryField, in.UMKByRecovery.Value, encryption.E2EWrapSize, &errs)
	}
	if len(errs) == 0 && byPassphrase == nil && byRecovery == nil {
		errs = append(errs, Field(umkByPassphraseField, RuleRequired))
	}
	if len(errs) > 0 {
		return UserE2EKey{}, Invalid(errs...)
	}
	if byRecovery != nil {
		if err := u.requireReauth(ctx, actor, in.Reauth); err != nil {
			return UserE2EKey{}, err
		}
	} else if in.Reauth != nil {
		return UserE2EKey{}, ErrBadReauth
	}
	var out UserE2EKey
	err := u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		k, err := activeUserKey(ctx, tx, actor.User.ID)
		if err != nil {
			return err
		}
		if k == nil {
			return ErrNotFound
		}
		if k.Version != in.Version.Value {
			return StateConflict(ReasonE2EKeyVersionMismatch, "the end-to-end key changed", 0)
		}
		if byPassphrase != nil {
			k.PassphraseKDF, k.UMKByPassphrase = kdf, byPassphrase
		}
		if byRecovery != nil {
			k.UMKByRecovery = byRecovery
		}
		now := u.now().Unix()
		if ok, err := models.UpdateUserE2EKey(ctx, tx, k, now); err != nil {
			return err
		} else if !ok {
			return StateConflict(ReasonE2EKeyVersionMismatch, "the end-to-end key changed", 0)
		}
		out = userE2EKeyDTO(*k)
		for _, a := range []struct {
			action string
			done   bool
		}{{ActionE2EKeyPassphraseChange, byPassphrase != nil}, {ActionE2EKeyRecoveryRotate, byRecovery != nil}} {
			if !a.done {
				continue
			}
			if err := audit.add(ctx, tx, actor, AuditEvent{
				Action: a.action, TargetType: TargetUser, TargetID: actor.User.ID,
				Details: map[string]any{"user_key_id": k.ID},
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// ResetMyE2EKey revokes the end-to-end key of the user of actor (a
// critical operation) and removes, in the same transaction, the shares of
// group keys and link keys wrapped for it: what only that key could open
// is lost, and the user waits for new shares once a new key exists. A
// user without a key changes nothing.
func (u *Users) ResetMyE2EKey(ctx context.Context, actor *Actor) error {
	if actor.Local {
		return errNoAccount
	}
	if err := u.requireReauth(ctx, actor, nil); err != nil {
		return err
	}
	return u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		k, err := activeUserKey(ctx, tx, actor.User.ID)
		if err != nil || k == nil {
			return err
		}
		now := u.now().Unix()
		if err := models.RevokeUserE2EKeys(ctx, tx, actor.User.ID, now); err != nil {
			return err
		}
		if err := models.DeleteUnusedRevokedUserE2EKeys(ctx, tx, actor.User.ID); err != nil {
			return err
		}
		groupShares, err := models.DeleteUserGroupE2EKeyShares(ctx, tx, actor.User.ID)
		if err != nil {
			return err
		}
		requestShares, err := models.DeleteUserFileRequestKeyShares(ctx, tx, actor.User.ID)
		if err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{
			Action: ActionE2EKeyReset, TargetType: TargetUser, TargetID: actor.User.ID,
			Details: map[string]any{
				"user_key_id": k.ID, "group_key_shares_removed": groupShares,
				"request_key_shares_removed": requestShares,
			},
		})
	})
}
