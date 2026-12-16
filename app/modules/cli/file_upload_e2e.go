package cli

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
)

// Warnings of the links of end-to-end encrypted files.
const (
	e2eLinkOnceWarning  = "this link cannot be shown again; store it now"
	e2eGroupOnceWarning = "the group has no group key yet: other members cannot show this link again; store it now"
)

// E2EUploadFlags are the arguments of an end-to-end encrypted upload.
type E2EUploadFlags struct {
	E2E         bool           `name:"e2e" help:"Encrypt the files end to end on this device; the link with its key is shown at the end (remote mode only)"`
	NoOwnerCopy bool           `name:"no-owner-copy" help:"With --e2e, keep no envelope of the file key for the owner: the link cannot be shown again"`
	URLOut      *string        `name:"url-out" placeholder:"PATH" help:"With --e2e, write the links with their keys to this file (readable by you only) instead of the standard output"`
	Unlock      E2EUnlockFlags `embed:""`
}

// check rejects the end-to-end arguments without --e2e, and --e2e outside
// the remote mode.
func (f *E2EUploadFlags) check(remote bool) error {
	if !f.E2E {
		if f.NoOwnerCopy || f.URLOut != nil || f.Unlock.given() {
			return argumentErrorf("--no-owner-copy, --url-out, --passphrase-file and --recovery-key-file can be used only with --e2e")
		}
		return nil
	}
	if !remote {
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	return nil
}

// e2eOwnerCopy is how the files of an end-to-end upload get the envelope
// of their file key for their owner: with the user key of the API key
// owner, with the active generation of the key of the owner group, or
// none.
type e2eOwnerCopy struct {
	user      *encryption.E2EUserKey
	userKeyID int64
	group     *services.GroupE2EKey
	groupKey  []byte
}

// ownerCopy returns the owner envelope rule of an upload owned by
// the group groupID (nil for the API key owner or the shared area),
// unlocking the user key or making the first generation of the group key
// when needed. Without an envelope it reports, before anything is sent,
// that the links are shown only once.
func (f *E2EUploadFlags) ownerCopy(ctx context.Context, keys *e2eKeys, groupID *int64) (*e2eOwnerCopy, error) {
	if groupID != nil {
		key, err := groupKeyFor(ctx, keys, *groupID, !f.NoOwnerCopy)
		if err != nil {
			return nil, err
		}
		if key == nil {
			slog.Warn(e2eGroupOnceWarning)
			return &e2eOwnerCopy{}, nil
		}
		return groupCopy(key)
	}
	if f.NoOwnerCopy {
		slog.Warn(e2eLinkOnceWarning)
		return &e2eOwnerCopy{}, nil
	}
	rec, err := keys.ownKey(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		slog.Warn(e2eLinkOnceWarning)
		return &e2eOwnerCopy{}, nil
	}
	user, err := keys.unlocked(ctx)
	if err != nil {
		return nil, err
	}
	return &e2eOwnerCopy{user: user, userKeyID: rec.UserKeyID}, nil
}

// groupKeyFor returns the active generation of the key of the group with
// id, made first (firstGeneration) when makeFirst is set and the API key
// owner is a member with an end-to-end key; nil when the group has none.
func groupKeyFor(ctx context.Context, keys *e2eKeys, id int64, makeFirst bool) (*services.GroupE2EKey, error) {
	st, err := keys.groupState(ctx, id)
	if err != nil {
		return nil, err
	}
	if st.active != nil || !makeFirst || !st.member {
		return st.active, nil
	}
	rec, err := keys.ownKey(ctx)
	if err != nil || rec == nil {
		return nil, err
	}
	g, err := keys.firstGeneration(ctx, id)
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// groupCopy returns the owner envelope rule of the generation key of a
// group key.
func groupCopy(key *services.GroupE2EKey) (*e2eOwnerCopy, error) {
	pub, err := decodeB64(key.PublicKey)
	if err != nil {
		return nil, err
	}
	return &e2eOwnerCopy{group: key, groupKey: pub}, nil
}

// seal returns the owner envelope of the file key key, or nil for the rule
// without one.
func (o *e2eOwnerCopy) seal(key []byte) (*services.E2EEnvelope, error) {
	switch {
	case o.user != nil:
		w, err := o.user.WrapFileKey(key)
		if err != nil {
			return nil, err
		}
		return &services.E2EEnvelope{WrappedKey: encodeB64(w), UserKeyID: o.userKeyID}, nil
	case o.group != nil:
		w, err := encryption.SealE2EForPublicKey(encryption.E2EPurposeGroupFileKey, o.groupKey, key)
		if err != nil {
			return nil, e2eFailure("the key of the group", err)
		}
		return &services.E2EEnvelope{WrappedKey: encodeB64(w), GroupKeyID: o.group.GroupKeyID}, nil
	}
	return nil, nil
}

// envelope sets the owner envelope of the file key of f in e.
func (o *e2eOwnerCopy) envelope(f *e2eFile, e *services.UploadE2E) error {
	env, err := o.seal(f.key)
	if err != nil || env == nil {
		return err
	}
	e.WrappedKey = services.Value(env.WrappedKey)
	if env.UserKeyID != 0 {
		e.UserKeyID = services.Value(env.UserKeyID)
	} else {
		e.GroupKeyID = services.Value(env.GroupKeyID)
	}
	return nil
}

// copyEnvelope returns the owner envelope of the file key key of a copy
// owned by the group groupID (nil for the API key owner or the shared
// area): of the active generation of the group key, made first when the
// API key owner is a member with an end-to-end key, or of the user key of
// the API key owner. A copy that can get none is an ExitError with
// ExitArgument: an end-to-end encrypted copy needs one.
func copyEnvelope(ctx context.Context, keys *e2eKeys, groupID *int64, key []byte) (services.E2EEnvelope, error) {
	var o *e2eOwnerCopy
	if groupID != nil {
		g, err := groupKeyFor(ctx, keys, *groupID, true)
		if err != nil {
			return services.E2EEnvelope{}, err
		}
		if g == nil {
			return services.E2EEnvelope{}, argumentErrorf("group %d has no group key yet: an end-to-end encrypted copy needs one, which a member with an end-to-end key makes", *groupID)
		}
		if o, err = groupCopy(g); err != nil {
			return services.E2EEnvelope{}, err
		}
	} else {
		rec, err := keys.ownKey(ctx)
		if err != nil {
			return services.E2EEnvelope{}, err
		}
		if rec == nil {
			return services.E2EEnvelope{}, argumentErrorf("%s", e2eNoKeyMessage)
		}
		user, err := keys.unlocked(ctx)
		if err != nil {
			return services.E2EEnvelope{}, err
		}
		o = &e2eOwnerCopy{user: user, userKeyID: rec.UserKeyID}
	}
	env, err := o.seal(key)
	if err != nil {
		return services.E2EEnvelope{}, err
	}
	return *env, nil
}

// sendE2ESource encrypts the file of src on this device with a new file
// key and sends it (sendE2EFile). It returns the file and its file key.
func sendE2ESource(ctx context.Context, s *chunkSender[services.File], src uploadSource, in services.UploadCreate, o *e2eOwnerCopy) (services.File, []byte, error) {
	f, err := newE2EFile()
	if err != nil {
		return services.File{}, nil, err
	}
	return sendE2EFile(ctx, s, src, in, o, f)
}

// sendE2EFile encrypts the file of src on this device with the encryption
// f and sends the ciphertext with the options of in, the metadata envelope
// (the name src.name, or the name of in) and the owner envelope of o. It
// returns the file and its file key.
func sendE2EFile(ctx context.Context, s *chunkSender[services.File], src uploadSource, in services.UploadCreate, o *e2eOwnerCopy, f *e2eFile) (services.File, []byte, error) {
	file, err := os.Open(src.path)
	if err != nil {
		return services.File{}, nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", src.path, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return services.File{}, nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", src.path, err)
	}
	name := src.name
	if in.Name.Present() {
		name = in.Name.Value
	}
	meta, err := f.meta(name, info.Size())
	if err != nil {
		return services.File{}, nil, err
	}
	e := services.UploadE2E{Header: services.Value(encodeB64(f.header)), Meta: services.Value(encodeB64(meta))}
	if err := o.envelope(f, &e); err != nil {
		return services.File{}, nil, err
	}
	ct := f.ciphertext(file, info.Size())
	in.Name, in.ContentType, in.E2E = services.Optional[string]{}, services.Optional[string]{}, services.Value(e)
	in.Size = services.Value(ct.Size())
	out, err := s.send(ctx, in, ct, ct.Size())
	return out, f.key, err
}

// e2eUploaded is a file of an end-to-end upload in the result: the file
// with the link that carries its key (null when it was written to
// --url-out).
type e2eUploaded struct {
	services.File
	KeyURL *string `json:"key_url"`
}

// keyLinks collects the links with their keys of an upload and writes
// them, one per line, to --url-out after each file.
type keyLinks struct {
	path  *string
	lines []string
}

// add records link and rewrites the file of --url-out when given.
func (k *keyLinks) add(link string) error {
	if k.path == nil {
		return nil
	}
	k.lines = append(k.lines, link)
	return writePrivateFile(*k.path, []byte(strings.Join(k.lines, "\n")+"\n"))
}

// e2eFileLabel names an uploaded end-to-end encrypted file in a message.
func e2eFileLabel(name string, id int64) string {
	return fmt.Sprintf("%s (ID %d)", localFileName(name), id)
}
