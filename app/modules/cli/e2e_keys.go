package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
)

// Messages of the end-to-end keys.
const (
	e2eUnlockAsk        = "this operation needs your end-to-end key: pass --passphrase-file or --recovery-key-file, or run it on a terminal"
	e2eNoKeyMessage     = "you have no end-to-end key: create one with \"me e2e init\""
	e2eBadPassphrase    = "the passphrase must be 12 to 256 characters"
	e2eWrongPassphrase  = "the passphrase does not unlock your end-to-end key"
	e2eMistypedRecovery = "the recovery key is mistyped"
	e2eWrongRecovery    = "this recovery key does not unlock your end-to-end key"
	e2eUnlockFlagsBoth  = "give only one of --passphrase-file and --recovery-key-file"
	e2eUnreadableAnswer = "the server sent end-to-end key material that cannot be read"
)

// E2EUnlockFlags give the secret that unlocks the end-to-end key of the API
// key owner: the passphrase or the recovery key, each from a file or, by
// default, the passphrase from the terminal.
type E2EUnlockFlags struct {
	PassphraseFile  *string `name:"passphrase-file" placeholder:"FILE|-" help:"File with the passphrase of your end-to-end key on its first line (default: ask on the terminal)"`
	RecoveryKeyFile *string `name:"recovery-key-file" placeholder:"FILE|-" help:"File with the recovery key of your end-to-end key, used instead of the passphrase"`
}

// files returns the file arguments of the flags.
func (f *E2EUnlockFlags) files() []*string {
	return []*string{f.PassphraseFile, f.RecoveryKeyFile}
}

// given reports whether a file of the flags is given.
func (f *E2EUnlockFlags) given() bool {
	return f.PassphraseFile != nil || f.RecoveryKeyFile != nil
}

// usable reports whether the secret can be read: from a file of the flags
// or from the terminal of env.
func (f *E2EUnlockFlags) usable(env *Env) bool {
	return f.given() || env.Interactive()
}

// decodeB64 returns the bytes of the base64url text without padding s that
// the server sent; text that does not decode is an ExitError with ExitExec.
func decodeB64(s string) ([]byte, error) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
	}
	return b, nil
}

// encodeB64 returns b as base64url text without padding.
func encodeB64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// e2eFailure returns the error of an end-to-end operation on material that
// the server sent and that failed with err: the failure kinds of the
// encryption package become an ExitError with ExitExec that names what,
// other errors are returned as they are.
func e2eFailure(what string, err error) error {
	var kind encryption.E2EError
	if errors.As(err, &kind) || errors.Is(err, encryption.ErrWrongKey) || errors.Is(err, encryption.ErrUnsupportedFormat) {
		return modules.NewExitErrorf(modules.ExitExec, "%s cannot be opened: %v", what, err)
	}
	return err
}

// readNewPassphrase returns a new passphrase from the file at path ("-" for
// the standard input), or else asked twice on the terminal of env. It must
// be 12 to 256 characters after NFKC (ExitArgument otherwise).
func readNewPassphrase(env *Env, path *string, flag string) (string, error) {
	var p string
	switch {
	case path != nil:
		v, err := readPasswordFile(env, *path)
		if err != nil {
			return "", err
		}
		p = v
	case env.Interactive():
		env.Text("Use a sentence of four or more words that differs from your sign-in password.")
		v, err := env.askNewPassword("New passphrase")
		if err != nil {
			return "", err
		}
		p = v
	default:
		return "", argumentErrorf("give %s or run on a terminal", flag)
	}
	if _, err := encryption.NormalizeE2EPassphrase(p); err != nil {
		return "", argumentErrorf("%s", e2eBadPassphrase)
	}
	return p, nil
}

// e2eKeys opens the end-to-end keys of the API key owner through the remote
// backend for one command: the user key once unlocked, the generations of
// the group keys it holds and the keys of the links it can open. The keys
// stay in memory only.
type e2eKeys struct {
	b      *RemoteBackend
	env    *Env
	unlock *E2EUnlockFlags
	// record is the active end-to-end key of the owner once read; nil
	// with recordRead set means none.
	record     *services.UserE2EKey
	recordRead bool
	user       *encryption.E2EUserKey
	unlockErr  error
	rings      map[int64]services.GroupKeyring
	groups     map[int64]map[int64]*encryption.E2EKeyPair
	requests   map[int64]*encryption.E2EKeyPair
	myGroups   *services.MyGroupList
}

// newE2EKeys returns the keys of the owner of the API key of b, unlocked
// with the secret of unlock.
func newE2EKeys(env *Env, b *RemoteBackend, unlock *E2EUnlockFlags) *e2eKeys {
	if unlock == nil {
		unlock = &E2EUnlockFlags{}
	}
	return &e2eKeys{
		b: b, env: env, unlock: unlock, rings: map[int64]services.GroupKeyring{},
		groups: map[int64]map[int64]*encryption.E2EKeyPair{}, requests: map[int64]*encryption.E2EKeyPair{},
	}
}

// ownKey returns the active end-to-end key of the owner, or nil when the
// owner has none. The request is auxiliary: it serves the unlocking.
func (k *e2eKeys) ownKey(ctx context.Context) (*services.UserE2EKey, error) {
	if !k.recordRead {
		rec, err := k.b.GetMyE2EKey(client.Auxiliary(ctx))
		if err != nil {
			return nil, err
		}
		k.record = rec
		k.recordRead = true
	}
	return k.record, nil
}

// me returns the account of the owner (GET /me, auxiliary); a key without
// me:read is an ExitError with ExitArgument, since the shares name the
// owner.
func (k *e2eKeys) me(ctx context.Context) (services.Me, error) {
	me, ok, err := k.b.owner(ctx)
	if err == nil && !ok {
		err = argumentErrorf("end-to-end encryption needs an API key with the scope me:read")
	}
	return me, err
}

// userRecord returns the stored form of the end-to-end key rec.
func userRecord(rec *services.UserE2EKey) (*encryption.E2EUserKeyRecord, error) {
	out := &encryption.E2EUserKeyRecord{PassphraseKDF: rec.PassphraseKDF}
	for _, f := range []struct {
		dst *[]byte
		src string
	}{
		{&out.UMKByPassphrase, rec.UMKByPassphrase}, {&out.UMKByRecovery, rec.UMKByRecovery},
		{&out.ECDHPrivateWrapped, rec.ECDHPrivateWrapped}, {&out.ECDHPublicKey, rec.ECDHPublicKey},
	} {
		b, err := decodeB64(f.src)
		if err != nil {
			return nil, err
		}
		*f.dst = b
	}
	return out, nil
}

// unlocked returns the user key of the owner, unlocking it on the first
// call with the recovery key of --recovery-key-file, the passphrase of
// --passphrase-file, or the passphrase asked on the terminal. An owner
// without a key, a missing secret and a secret that does not unlock the
// key are ExitErrors with ExitArgument.
func (k *e2eKeys) unlocked(ctx context.Context) (*encryption.E2EUserKey, error) {
	if k.user == nil && k.unlockErr == nil {
		k.user, k.unlockErr = k.unlockOnce(ctx)
	}
	return k.user, k.unlockErr
}

// unlockOnce reads the secret and unlocks the user key (unlocked).
func (k *e2eKeys) unlockOnce(ctx context.Context) (*encryption.E2EUserKey, error) {
	if k.unlock.PassphraseFile != nil && k.unlock.RecoveryKeyFile != nil {
		return nil, argumentErrorf("%s", e2eUnlockFlagsBoth)
	}
	rec, err := k.ownKey(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, argumentErrorf("%s", e2eNoKeyMessage)
	}
	stored, err := userRecord(rec)
	if err != nil {
		return nil, err
	}
	var user *encryption.E2EUserKey
	switch {
	case k.unlock.RecoveryKeyFile != nil:
		key, err := readFirstLine(k.env, *k.unlock.RecoveryKeyFile)
		if err != nil {
			return nil, err
		}
		user, err = encryption.UnlockE2EWithRecoveryKey(stored, key)
		if err != nil {
			return nil, unlockFailure(err, true)
		}
	default:
		var passphrase string
		if k.unlock.PassphraseFile != nil {
			passphrase, err = readPasswordFile(k.env, *k.unlock.PassphraseFile)
		} else if k.env.Interactive() {
			passphrase, err = k.env.askSecret("Passphrase of your end-to-end key (this may take a few seconds): ")
			err = cancelled(err)
		} else {
			err = argumentErrorf("%s", e2eUnlockAsk)
		}
		if err != nil {
			return nil, err
		}
		user, err = encryption.UnlockE2EWithPassphrase(stored, passphrase)
		if err != nil {
			return nil, unlockFailure(err, false)
		}
	}
	return user, nil
}

// unlockFailure returns the error of an unlocking that failed with err,
// with the recovery key when recovery.
func unlockFailure(err error, recovery bool) error {
	switch {
	case errors.Is(err, encryption.ErrE2EInvalidPassphrase):
		return argumentErrorf("%s", e2eBadPassphrase)
	case errors.Is(err, encryption.ErrE2EInvalidRecoveryKey):
		return argumentErrorf("%s", e2eMistypedRecovery)
	case errors.Is(err, encryption.ErrE2EOpenFailed) && recovery:
		return argumentErrorf("%s", e2eWrongRecovery)
	case errors.Is(err, encryption.ErrE2EOpenFailed):
		return argumentErrorf("%s", e2eWrongPassphrase)
	}
	return e2eFailure("your end-to-end key", err)
}

// myGroupList returns the groups of the owner (GET /me/groups, auxiliary,
// once).
func (k *e2eKeys) myGroupList(ctx context.Context) (services.MyGroupList, error) {
	if k.myGroups == nil {
		list, err := k.b.ListMyGroups(client.Auxiliary(ctx))
		if err != nil {
			return list, err
		}
		k.myGroups = &list
	}
	return *k.myGroups, nil
}

// groupState is what an upload needs to know of the key of a group:
// whether the owner is its member, and its active generation (nil for
// none).
type groupState struct {
	member bool
	active *services.GroupE2EKey
}

// groupState returns the state of the key of the group with id: from the
// groups of the owner, or for a group the owner does not belong to from
// GET /groups/{id}.
func (k *e2eKeys) groupState(ctx context.Context, id int64) (groupState, error) {
	list, err := k.myGroupList(ctx)
	if err != nil && !lacksScope(err) {
		return groupState{}, err
	}
	for _, g := range list.Items {
		if g.ID == id {
			return groupState{member: true, active: g.E2EKey}, nil
		}
	}
	g, err := k.b.GetGroup(ctx, id)
	if err != nil {
		return groupState{}, err
	}
	return groupState{active: g.E2EKey}, nil
}

// ring returns the key of the group with id (GET /me/groups/{id}/e2e-keys,
// once unless fresh).
func (k *e2eKeys) ring(ctx context.Context, id int64, fresh bool) (services.GroupKeyring, error) {
	if r, ok := k.rings[id]; ok && !fresh {
		return r, nil
	}
	r, err := k.b.GetMyGroupKeys(ctx, id)
	if err != nil {
		return r, err
	}
	k.rings[id] = r
	return r, nil
}

// activeGeneration returns the active generation of ring, nil for none.
func activeGeneration(ring services.GroupKeyring) *services.GroupKeyGeneration {
	for i := range ring.Generations {
		if ring.Generations[i].RetiredAt == nil {
			return &ring.Generations[i]
		}
	}
	return nil
}

// groupGenerations returns the key pairs of the generations of the key of
// the group with id that the owner opens: the active one through the share
// of the owner, and the earlier ones through the chain of generations. An
// owner without a share is an ExitError with ExitArgument.
func (k *e2eKeys) groupGenerations(ctx context.Context, id int64) (map[int64]*encryption.E2EKeyPair, error) {
	if pairs, ok := k.groups[id]; ok {
		return pairs, nil
	}
	ring, err := k.ring(ctx, id, false)
	if err != nil {
		return nil, err
	}
	if ring.MyShare == nil {
		return nil, argumentErrorf("you hold no share of the key of group %d: a member who holds it hands it over with \"me share-keys\"", id)
	}
	user, err := k.unlocked(ctx)
	if err != nil {
		return nil, err
	}
	gens := make([]encryption.E2EGroupGeneration, 0, len(ring.Generations))
	var public []byte
	for _, g := range ring.Generations {
		pub, err := decodeB64(g.PublicKey)
		if err != nil {
			return nil, err
		}
		gen := encryption.E2EGroupGeneration{ID: g.GroupKeyID, PublicKey: pub}
		if g.PrevGroupKeyID != nil && g.PrevPrivateWrapped != nil {
			if gen.PrevPrivateWrapped, err = decodeB64(*g.PrevPrivateWrapped); err != nil {
				return nil, err
			}
			gen.PrevID = *g.PrevGroupKeyID
		}
		if g.GroupKeyID == ring.MyShare.GroupKeyID {
			public = pub
		}
		gens = append(gens, gen)
	}
	wrapped, err := decodeB64(ring.MyShare.WrappedPrivateKey)
	if err != nil {
		return nil, err
	}
	pair, err := user.KeyPair.OpenKeyPair(encryption.E2EPurposeGroupKeyShare, wrapped, public)
	if err != nil {
		return nil, e2eFailure(fmt.Sprintf("your share of the key of group %d", id), err)
	}
	pairs, err := encryption.UnwrapE2EGroupGenerations(gens, ring.MyShare.GroupKeyID, pair)
	if err != nil {
		if pairs == nil {
			return nil, e2eFailure(fmt.Sprintf("the key of group %d", id), err)
		}
		slog.Warn(fmt.Sprintf("an earlier generation of the key of group %d cannot be opened", id), "error", err.Error())
	}
	k.groups[id] = pairs
	return pairs, nil
}

// groupGeneration returns the key pair of the generation gen of the key of
// the group with id; one the owner cannot open is an ExitError with
// ExitArgument.
func (k *e2eKeys) groupGeneration(ctx context.Context, id, gen int64) (*encryption.E2EKeyPair, error) {
	pairs, err := k.groupGenerations(ctx, id)
	if err != nil {
		return nil, err
	}
	pair, ok := pairs[gen]
	if !ok {
		return nil, argumentErrorf("you cannot open generation %d of the key of group %d", gen, id)
	}
	return pair, nil
}

// newGeneration registers a new generation of the key of the group with id
// whose key is ring: wrapped for every member with an end-to-end key, and
// with the private key of prev (the active generation with its id) wrapped
// for it unless prev is nil. The owner must be a member with an unlocked
// key. It returns the new generation; its key pair joins those of the
// group.
func (k *e2eKeys) newGeneration(ctx context.Context, id int64, ring services.GroupKeyring, prevID int64, prev *encryption.E2EKeyPair) (services.GroupKeyGeneration, error) {
	user, err := k.unlocked(ctx)
	if err != nil {
		return services.GroupKeyGeneration{}, err
	}
	next, prevWrapped, err := encryption.NewE2EGroupGeneration(prev)
	if err != nil {
		return services.GroupKeyGeneration{}, err
	}
	var shares []services.UserKeyShare
	for _, m := range ring.Members {
		if m.UserKeyID == nil || m.ECDHPublicKey == nil {
			continue
		}
		pub, err := decodeB64(*m.ECDHPublicKey)
		if err != nil {
			return services.GroupKeyGeneration{}, err
		}
		wrapped, err := next.SealFor(encryption.E2EPurposeGroupKeyShare, pub)
		if err != nil {
			return services.GroupKeyGeneration{}, e2eFailure(fmt.Sprintf("the end-to-end key of user %d", m.ID), err)
		}
		shares = append(shares, services.UserKeyShare{UserID: m.ID, UserKeyID: *m.UserKeyID, WrappedPrivateKey: encodeB64(wrapped)})
	}
	if rec, _ := k.ownKey(ctx); rec != nil && !slices.ContainsFunc(shares, func(s services.UserKeyShare) bool { return s.UserKeyID == rec.UserKeyID }) {
		wrapped, err := next.SealFor(encryption.E2EPurposeGroupKeyShare, user.KeyPair.PublicKey())
		if err != nil {
			return services.GroupKeyGeneration{}, err
		}
		me, err := k.me(ctx)
		if err != nil {
			return services.GroupKeyGeneration{}, err
		}
		shares = append(shares, services.UserKeyShare{UserID: me.ID, UserKeyID: rec.UserKeyID, WrappedPrivateKey: encodeB64(wrapped)})
	}
	in := services.GroupKeyCreate{PublicKey: services.Value(encodeB64(next.PublicKey())), Shares: services.Value(shares)}
	if prev != nil {
		in.PrevGroupKeyID = services.Value(prevID)
		in.PrevPrivateWrapped = services.Value(encodeB64(prevWrapped))
	}
	gen, err := k.b.CreateMyGroupKey(ctx, id, in)
	if err != nil {
		return gen, err
	}
	pairs := map[int64]*encryption.E2EKeyPair{gen.GroupKeyID: next}
	if prev != nil {
		for gid, p := range k.groups[id] {
			pairs[gid] = p
		}
	}
	k.groups[id] = pairs
	delete(k.rings, id)
	return gen, nil
}

// firstGeneration makes the first generation of the key of the group with
// id, which the owner belongs to with an end-to-end key, after unlocking
// that key. A generation that another member made in the meantime is
// used instead. It returns the active generation.
func (k *e2eKeys) firstGeneration(ctx context.Context, id int64) (services.GroupE2EKey, error) {
	if _, err := k.unlocked(ctx); err != nil {
		return services.GroupE2EKey{}, err
	}
	for attempt := 0; ; attempt++ {
		ring, err := k.ring(ctx, id, true)
		if err != nil {
			return services.GroupE2EKey{}, err
		}
		if g := activeGeneration(ring); g != nil {
			return services.GroupE2EKey{GroupKeyID: g.GroupKeyID, PublicKey: g.PublicKey, Fingerprint: g.Fingerprint}, nil
		}
		gen, err := k.newGeneration(ctx, id, ring, 0, nil)
		if err == nil {
			return services.GroupE2EKey{GroupKeyID: gen.GroupKeyID, PublicKey: gen.PublicKey, Fingerprint: gen.Fingerprint}, nil
		}
		if _, _, reason, _, _ := failureOf(err); reason != services.ReasonGroupKeyChanged || attempt > 0 {
			return services.GroupE2EKey{}, err
		}
	}
}

// requestKeyPair returns the key pair of the key requestKeyID of the link
// with id, opened through the share of the owner or of a group of the
// owner (GET /file-requests/{id}/keys).
func (k *e2eKeys) requestKeyPair(ctx context.Context, id, requestKeyID int64) (*encryption.E2EKeyPair, error) {
	if pair, ok := k.requests[requestKeyID]; ok {
		return pair, nil
	}
	list, err := k.b.GetFileRequestKeys(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, w := range list.Items {
		if w.RequestKeyID != requestKeyID {
			continue
		}
		pub, err := decodeB64(w.PublicKey)
		if err != nil {
			return nil, err
		}
		pair, err := k.openRequestShare(ctx, w.UserID, w.GroupID, w.GroupKeyID, w.WrappedPrivateKey, pub)
		if err != nil {
			slog.Warn(fmt.Sprintf("a share of the key of link %d cannot be used", id), "error", err.Error())
			continue
		}
		k.requests[requestKeyID] = pair
		return pair, nil
	}
	return nil, argumentErrorf("you hold no share of the key of link %d that the file needs", id)
}

// detachedKeyPair returns the key pair of the detached link key
// requestKeyID of the received file with id (GET
// /received-files/{id}/request-key).
func (k *e2eKeys) detachedKeyPair(ctx context.Context, id, requestKeyID int64) (*encryption.E2EKeyPair, error) {
	if pair, ok := k.requests[requestKeyID]; ok {
		return pair, nil
	}
	list, err := k.b.GetDetachedRequestKey(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, w := range list.Items {
		if w.RequestKeyID != requestKeyID {
			continue
		}
		pub, err := decodeB64(w.PublicKey)
		if err != nil {
			return nil, err
		}
		pair, err := k.openRequestShare(ctx, w.UserID, w.GroupID, w.GroupKeyID, w.WrappedPrivateKey, pub)
		if err != nil {
			slog.Warn(fmt.Sprintf("a share of the link key of file %d cannot be used", id), "error", err.Error())
			continue
		}
		k.requests[requestKeyID] = pair
		return pair, nil
	}
	return nil, argumentErrorf("you hold no share of the link key of file %d", id)
}

// openRequestShare opens a wrapped private key of a link whose public key
// is publicKey: for the owner (userID) with the user key, or for the group
// groupID with its generation groupKeyID.
func (k *e2eKeys) openRequestShare(ctx context.Context, userID, groupID, groupKeyID int64, wrapped string, publicKey []byte) (*encryption.E2EKeyPair, error) {
	env, err := decodeB64(wrapped)
	if err != nil {
		return nil, err
	}
	var opener *encryption.E2EKeyPair
	purpose := encryption.E2EPurposeRequestKeyShare
	switch {
	case userID != 0:
		user, err := k.unlocked(ctx)
		if err != nil {
			return nil, err
		}
		opener = user.KeyPair
	case groupID != 0:
		if opener, err = k.groupGeneration(ctx, groupID, groupKeyID); err != nil {
			return nil, err
		}
		purpose = encryption.E2EPurposeRequestKeyGroupShare
	default:
		return nil, modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
	}
	pair, err := opener.OpenKeyPair(purpose, env, publicKey)
	return pair, e2eFailure("the key of the link", err)
}

// fileKey returns the file key of the end-to-end encrypted file f from its
// owner envelope: wrapped with the user key of the owner, with a group key
// generation, or with a link key (of its link, or detached). The key must
// match the header of the content. A file without an envelope that the
// owner can open is an ExitError with ExitArgument.
func (k *e2eKeys) fileKey(ctx context.Context, f services.File) ([]byte, error) {
	if f.E2EEnvelope == nil || f.E2EHeader == nil {
		return nil, noEnvelope(f)
	}
	e := f.E2EEnvelope
	wrapped, err := decodeB64(e.WrappedKey)
	if err != nil {
		return nil, err
	}
	header, err := decodeB64(*f.E2EHeader)
	if err != nil {
		return nil, err
	}
	var key []byte
	switch {
	case e.UserKeyID != 0:
		rec, err := k.ownKey(ctx)
		if err != nil {
			return nil, err
		}
		if rec == nil || rec.UserKeyID != e.UserKeyID {
			return nil, argumentErrorf("the link of file %d cannot be shown again: an earlier end-to-end key protects it", f.ID)
		}
		user, err := k.unlocked(ctx)
		if err != nil {
			return nil, err
		}
		key, err = user.UnwrapFileKey(wrapped)
		if err != nil {
			return nil, e2eFailure(fmt.Sprintf("the envelope of file %d", f.ID), err)
		}
	case e.GroupKeyID != 0:
		if f.OwnerGroup == nil {
			return nil, modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
		}
		pair, err := k.groupGeneration(ctx, f.OwnerGroup.ID, e.GroupKeyID)
		if err != nil {
			return nil, err
		}
		if key, err = pair.Open(encryption.E2EPurposeGroupFileKey, wrapped); err != nil {
			return nil, e2eFailure(fmt.Sprintf("the envelope of file %d", f.ID), err)
		}
	case e.RequestKeyID != 0:
		var pair *encryption.E2EKeyPair
		if f.FileRequestID != nil {
			pair, err = k.requestKeyPair(ctx, *f.FileRequestID, e.RequestKeyID)
		} else {
			pair, err = k.detachedKeyPair(ctx, f.ID, e.RequestKeyID)
		}
		if err != nil {
			return nil, err
		}
		if key, err = pair.Open(encryption.E2EPurposeRequestFileKey, wrapped); err != nil {
			return nil, e2eFailure(fmt.Sprintf("the envelope of file %d", f.ID), err)
		}
	default:
		return nil, modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
	}
	if err := encryption.VerifyE2EFileKey(header, key); err != nil {
		return nil, e2eFailure(fmt.Sprintf("the key of file %d", f.ID), err)
	}
	return key, nil
}

// noEnvelope returns the error of the end-to-end encrypted file f whose
// owner envelope the API key owner cannot use, chosen by the kind of key
// that wraps the envelope (e2e_envelope_kind): a group the owner is not a
// member of, a link key the owner holds no share of, the key of another
// user, or no envelope at all. Each is an ExitError with ExitArgument.
func noEnvelope(f services.File) error {
	kind := ""
	if f.E2EEnvelopeKind != nil {
		kind = *f.E2EEnvelopeKind
	}
	switch {
	case kind == services.EnvelopeKindGroup && f.OwnerGroup != nil:
		return argumentErrorf("you hold no share of the key of group %d: only its members receive it", f.OwnerGroup.ID)
	case kind == services.EnvelopeKindRequest && f.FileRequestID != nil:
		return argumentErrorf("you hold no share of the key of link %d that the file needs", *f.FileRequestID)
	case kind == services.EnvelopeKindRequest:
		return argumentErrorf("you hold no share of the link key of file %d", f.ID)
	case kind == services.EnvelopeKindUser:
		return argumentErrorf("the key of file %d is wrapped with the end-to-end key of another user: only that user can open it", f.ID)
	}
	return argumentErrorf("file %d has no envelope of its key that you can open: its link was shown only once", f.ID)
}

// openLinkKeys opens every wrap of the keys of the link with id that the
// owner holds (GET /file-requests/{id}/keys) into the keys of the links;
// wraps that do not open are left out.
func (k *e2eKeys) openLinkKeys(ctx context.Context, id int64) error {
	list, err := k.b.GetFileRequestKeys(ctx, id)
	if err != nil {
		return err
	}
	for _, w := range list.Items {
		if _, ok := k.requests[w.RequestKeyID]; ok {
			continue
		}
		pub, err := decodeB64(w.PublicKey)
		if err != nil {
			return err
		}
		pair, err := k.openRequestShare(ctx, w.UserID, w.GroupID, w.GroupKeyID, w.WrappedPrivateKey, pub)
		if err != nil {
			if k.unlockErr != nil {
				return err
			}
			continue
		}
		k.requests[w.RequestKeyID] = pair
	}
	return nil
}

// openMyGroupKeys opens the generations of the keys of the groups of the
// owner that the owner holds a share of; groups without one are left out.
// It returns the key pairs by generation.
func (k *e2eKeys) openMyGroupKeys(ctx context.Context) (map[int64]*encryption.E2EKeyPair, error) {
	out := map[int64]*encryption.E2EKeyPair{}
	list, err := k.myGroupList(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range list.Items {
		if g.E2EKey == nil {
			continue
		}
		pairs, err := k.groupGenerations(ctx, g.ID)
		if err != nil {
			if k.unlockErr != nil {
				return nil, err
			}
			continue
		}
		for id, p := range pairs {
			out[id] = p
		}
	}
	return out, nil
}

// envelopeKey returns the file key of the owner envelope env of a file
// whose header is header, opened with the user key or with the key pairs
// already opened (groups, the generations of the group keys; the links,
// those of k); nil when none of them opens it.
func (k *e2eKeys) envelopeKey(ctx context.Context, env *services.E2EEnvelope, header []byte, groups map[int64]*encryption.E2EKeyPair) ([]byte, error) {
	if env == nil {
		return nil, nil
	}
	wrapped, err := decodeB64(env.WrappedKey)
	if err != nil {
		return nil, err
	}
	var key []byte
	switch {
	case env.UserKeyID != 0:
		rec, err := k.ownKey(ctx)
		if err != nil || rec == nil || rec.UserKeyID != env.UserKeyID {
			return nil, err
		}
		user, err := k.unlocked(ctx)
		if err != nil {
			return nil, err
		}
		key, err = user.UnwrapFileKey(wrapped)
		if err != nil {
			return nil, nil
		}
	case env.GroupKeyID != 0 && groups[env.GroupKeyID] != nil:
		if key, err = groups[env.GroupKeyID].Open(encryption.E2EPurposeGroupFileKey, wrapped); err != nil {
			return nil, nil
		}
	case env.RequestKeyID != 0 && k.requests[env.RequestKeyID] != nil:
		if key, err = k.requests[env.RequestKeyID].Open(encryption.E2EPurposeRequestFileKey, wrapped); err != nil {
			return nil, nil
		}
	default:
		return nil, nil
	}
	if encryption.VerifyE2EFileKey(header, key) != nil {
		return nil, nil
	}
	return key, nil
}

// groupRecipient is a group that receives the key of a link: its id with
// the active generation of its key.
type groupRecipient struct {
	id  int64
	key services.GroupE2EKey
}

// linkKeyShares returns the shares of the private key of a new link key
// pair: for the owner with its end-to-end key rec when self, and for each
// group of groups.
func linkKeyShares(pair *encryption.E2EKeyPair, selfID int64, rec *services.UserE2EKey, self bool, groups []groupRecipient) ([]services.KeyShare, error) {
	var shares []services.KeyShare
	if self {
		pub, err := decodeB64(rec.ECDHPublicKey)
		if err != nil {
			return nil, err
		}
		wrapped, err := pair.SealFor(encryption.E2EPurposeRequestKeyShare, pub)
		if err != nil {
			return nil, e2eFailure("your end-to-end key", err)
		}
		shares = append(shares, services.KeyShare{UserID: selfID, UserKeyID: rec.UserKeyID, WrappedPrivateKey: encodeB64(wrapped)})
	}
	for _, g := range groups {
		pub, err := decodeB64(g.key.PublicKey)
		if err != nil {
			return nil, err
		}
		wrapped, err := pair.SealFor(encryption.E2EPurposeRequestKeyGroupShare, pub)
		if err != nil {
			return nil, e2eFailure(fmt.Sprintf("the key of group %d", g.id), err)
		}
		shares = append(shares, services.KeyShare{GroupID: g.id, GroupKeyID: g.key.GroupKeyID, WrappedPrivateKey: encodeB64(wrapped)})
	}
	return shares, nil
}

// pendingSharesAll returns every page of the pending shares of the owner.
func (k *e2eKeys) pendingSharesAll(ctx context.Context) (services.PendingShares, error) {
	var out services.PendingShares
	cursor := ""
	for {
		page, err := k.b.ListPendingShares(ctx, cursor)
		if err != nil {
			return out, err
		}
		out.Requests = append(out.Requests, page.Requests...)
		out.Groups = append(out.Groups, page.Groups...)
		out.GroupsWithoutKey = append(out.GroupsWithoutKey, page.GroupsWithoutKey...)
		out.GroupsWithoutHolders = append(out.GroupsWithoutHolders, page.GroupsWithoutHolders...)
		if page.NextCursor == nil {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}
