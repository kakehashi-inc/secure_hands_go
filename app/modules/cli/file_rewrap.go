package cli

import (
	"context"
	"log/slog"
	"strings"

	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
)

// rewrapUnlockWarning reports that the files keep their envelopes because
// no secret unlocks the end-to-end key.
const rewrapUnlockWarning = "end-to-end encrypted files keep their envelope for the earlier owner: pass --passphrase-file or --recovery-key-file, or run on a terminal, to give the new owner one"

// rewrapTarget is the envelope that end-to-end encrypted files get when
// they move: of the active generation of the key of the new owner group,
// or of the user key of the API key owner when it is the new owner. A
// zero target makes none.
type rewrapTarget struct {
	keys     *e2eKeys
	group    *services.GroupE2EKey
	groupKey []byte
	userKey  int64
}

// newRewrapTarget returns the envelope rule of a move to the owner of in.
// Another user, and an API key owner without an end-to-end key, make none;
// without a secret that unlocks the key of the owner the files keep their
// envelope, which a WARN reports.
func newRewrapTarget(ctx context.Context, keys *e2eKeys, in services.FileTransfer) (*rewrapTarget, error) {
	none := &rewrapTarget{keys: keys}
	rec, err := keys.ownKey(ctx)
	if err != nil || rec == nil {
		return none, err
	}
	t := &rewrapTarget{keys: keys}
	if in.OwnerGroupID.Present() {
		st, err := keys.groupState(ctx, in.OwnerGroupID.Value)
		if err != nil && !lacksScope(err) {
			return nil, err
		}
		if st.active == nil {
			return none, nil
		}
		pub, err := decodeB64(st.active.PublicKey)
		if err != nil {
			return nil, err
		}
		t.group, t.groupKey = st.active, pub
	} else {
		me, ok, err := keys.b.owner(ctx)
		if err != nil {
			return nil, err
		}
		if !ok || !((in.OwnerUserID.Present() && in.OwnerUserID.Value == me.ID) ||
			(in.OwnerEmail.Present() && strings.EqualFold(in.OwnerEmail.Value, me.Email))) {
			return none, nil
		}
		t.userKey = rec.UserKeyID
	}
	if !keys.unlock.usable(keys.env) {
		slog.Warn(rewrapUnlockWarning)
		return none, nil
	}
	return t, nil
}

// possible reports whether the target makes envelopes.
func (t *rewrapTarget) possible() bool {
	return t.group != nil || t.userKey != 0
}

// rewrap returns the envelope of the file key of f for the target, the key
// opened from the current envelope of f.
func (t *rewrapTarget) rewrap(ctx context.Context, f services.File) (services.E2EEnvelope, error) {
	key, err := t.keys.fileKey(ctx, f)
	if err != nil {
		return services.E2EEnvelope{}, err
	}
	if t.group != nil {
		w, err := encryption.SealE2EForPublicKey(encryption.E2EPurposeGroupFileKey, t.groupKey, key)
		if err != nil {
			return services.E2EEnvelope{}, e2eFailure("the key of the group", err)
		}
		return services.E2EEnvelope{WrappedKey: encodeB64(w), GroupKeyID: t.group.GroupKeyID}, nil
	}
	user, err := t.keys.unlocked(ctx)
	if err != nil {
		return services.E2EEnvelope{}, err
	}
	w, err := user.WrapFileKey(key)
	if err != nil {
		return services.E2EEnvelope{}, err
	}
	return services.E2EEnvelope{WrappedKey: encodeB64(w), UserKeyID: t.userKey}, nil
}
