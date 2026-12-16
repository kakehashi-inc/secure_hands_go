package services

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
)

// Members of the e2e member of an upload named in the errors.
const (
	e2eHeaderField       = "e2e.header"
	e2eMetaUploadField   = "e2e.meta"
	e2eWrappedKeyField   = "e2e.wrapped_key"
	e2eUserKeyIDField    = "e2e.user_key_id"
	e2eGroupKeyIDField   = "e2e.group_key_id"
	e2eRequestKeyIDField = "e2e.request_key_id"
	e2eUploadComment     = "e2e.comment"
)

// UploadE2E is the e2e member of the creation of an upload: the header of
// the end-to-end layer, the metadata envelope and, optionally, the owner
// envelope of the file key with the key it is wrapped with; on a public
// upload also the comment envelope.
type UploadE2E struct {
	Header       Optional[string] `json:"header"`
	Meta         Optional[string] `json:"meta"`
	WrappedKey   Optional[string] `json:"wrapped_key"`
	UserKeyID    Optional[int64]  `json:"user_key_id"`
	GroupKeyID   Optional[int64]  `json:"group_key_id"`
	RequestKeyID Optional[int64]  `json:"request_key_id"`
	Comment      Optional[string] `json:"comment"`
}

// E2EEnvelope is the owner envelope of a file key: wrapped_key with
// exactly one of the keys it is wrapped with.
type E2EEnvelope struct {
	WrappedKey   string `json:"wrapped_key"`
	UserKeyID    int64  `json:"user_key_id,omitzero"`
	GroupKeyID   int64  `json:"group_key_id,omitzero"`
	RequestKeyID int64  `json:"request_key_id,omitzero"`
}

// e2eUpload is a checked e2e member of an upload.
type e2eUpload struct {
	header, meta, wrapped, comment      []byte
	userKeyID, groupKeyID, requestKeyID *int64
}

// parseUploadE2E checks the e2e member in of an upload; public selects the
// rules of a public upload, where the envelope of the link key and the
// comment envelope are required and the other envelopes not allowed.
func parseUploadE2E(in UploadE2E, public bool, errs *[]FieldError) *e2eUpload {
	*errs = append(*errs, notNullable(nullMember{e2eHeaderField, in.Header.Null}, nullMember{e2eMetaUploadField, in.Meta.Null},
		nullMember{e2eWrappedKeyField, in.WrappedKey.Null}, nullMember{e2eUserKeyIDField, in.UserKeyID.Null},
		nullMember{e2eGroupKeyIDField, in.GroupKeyID.Null}, nullMember{e2eRequestKeyIDField, in.RequestKeyID.Null},
		nullMember{e2eUploadComment, in.Comment.Null})...)
	out := &e2eUpload{}
	out.header = decodeRequired(e2eHeaderField, in.Header, encryption.SHC1HeaderSize, errs)
	if out.header != nil {
		h, err := encryption.ParseSHC1Header(out.header)
		if err != nil || h.Layer() != encryption.LayerE2E || h.ChunkSize() != encryption.SHC1ChunkSize {
			*errs = append(*errs, Field(e2eHeaderField, RuleInvalidFormat))
		}
	}
	out.meta = decodeRequired(e2eMetaUploadField, in.Meta, encryption.E2EMetaEnvelopeSize, errs)
	keys := 0
	for _, k := range []struct {
		field string
		in    Optional[int64]
		to    **int64
		ok    bool
	}{
		{e2eUserKeyIDField, in.UserKeyID, &out.userKeyID, !public},
		{e2eGroupKeyIDField, in.GroupKeyID, &out.groupKeyID, !public},
		{e2eRequestKeyIDField, in.RequestKeyID, &out.requestKeyID, public},
	} {
		switch {
		case !k.in.Present():
		case !k.ok:
			*errs = append(*errs, Field(k.field, RuleNotAllowed))
		case k.in.Value < 1:
			*errs = append(*errs, Field(k.field, RuleInvalidFormat))
		default:
			v := k.in.Value
			*k.to = &v
			keys++
		}
	}
	switch {
	case keys > 1:
		*errs = append(*errs, Field(e2eGroupKeyIDField, RuleNotAllowed))
	case public && keys == 0:
		*errs = append(*errs, Field(e2eRequestKeyIDField, RuleRequired))
	case keys == 1:
		size := encryption.E2EECDHWrapSize
		if out.userKeyID != nil {
			size = encryption.E2EWrapSize
		}
		out.wrapped = decodeRequired(e2eWrappedKeyField, in.WrappedKey, size, errs)
	case in.WrappedKey.Present():
		*errs = append(*errs, Field(e2eWrappedKeyField, RuleNotAllowed))
	}
	switch {
	case public:
		out.comment = decodeRequired(e2eUploadComment, in.Comment, encryption.E2ECommentEnvelopeSize, errs)
	case in.Comment.Present():
		*errs = append(*errs, Field(e2eUploadComment, RuleNotAllowed))
	}
	return out
}

// validE2ESize reports whether size is the length of an end-to-end
// ciphertext: 16 for an empty file, or more than 16 with a last chunk of at
// least 17 bytes (one plaintext byte and the tag).
func validE2ESize(size int64) bool {
	rest := size % encryption.SHC1DoubleChunkSize
	return size == encryption.TagSize || (size > encryption.TagSize && (rest == 0 || rest > encryption.TagSize))
}

// e2eBodyChunk returns the body chunk of an end-to-end upload whose plain
// chunk is plain: whole end-to-end chunks with their tags.
func e2eBodyChunk(plain int64) int64 {
	return plain / encryption.SHC1ChunkSize * encryption.SHC1DoubleChunkSize
}

// e2ePlainChunk returns the plain chunk of an end-to-end upload whose body
// chunk is body.
func e2ePlainChunk(body int64) int64 {
	return body / encryption.SHC1DoubleChunkSize * encryption.SHC1ChunkSize
}

// checkOwnerEnvelope checks the owner envelope e of a file that ownerGroupID
// (nil for none) owns, uploaded by the user of actor: for a group with an
// active generation the envelope of that generation is required
// (validation_failed e2e.group_key_id, or state_conflict group_key_changed
// for another generation), and without one no group envelope is allowed;
// for any other owner only the active end-to-end key of the uploader may
// wrap it (state_conflict e2e_key_changed otherwise).
func checkOwnerEnvelope(ctx context.Context, q models.Querier, actor *Actor, ownerGroupID *int64, e *e2eUpload) error {
	if ownerGroupID != nil {
		if e.userKeyID != nil {
			return Invalid(Field(e2eUserKeyIDField, RuleNotAllowed))
		}
		active, err := models.GetActiveGroupE2EKey(ctx, q, *ownerGroupID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if e.groupKeyID != nil {
				return StateConflict(ReasonGroupKeyChanged, "the group key changed", 0)
			}
			return nil
		case err != nil:
			return err
		case e.groupKeyID == nil:
			return Invalid(Field(e2eGroupKeyIDField, RuleRequired))
		case *e.groupKeyID != active.ID:
			return StateConflict(ReasonGroupKeyChanged, "the group key changed", 0)
		}
		return nil
	}
	if e.groupKeyID != nil {
		return Invalid(Field(e2eGroupKeyIDField, RuleNotAllowed))
	}
	if e.userKeyID == nil {
		return nil
	}
	if actor.Local {
		return Invalid(Field(e2eUserKeyIDField, RuleNotAllowed))
	}
	own, err := activeUserKey(ctx, q, actor.User.ID)
	if err != nil {
		return err
	}
	if own == nil || own.ID != *e.userKeyID {
		return StateConflict(ReasonE2EKeyChanged, "the end-to-end key changed", 0)
	}
	return nil
}

// setSessionE2E copies e to the end-to-end columns of sess.
func setSessionE2E(sess *models.UploadSession, e *e2eUpload) {
	sess.E2EHeader, sess.E2EMeta, sess.E2EWrappedKey, sess.E2EComment = e.header, e.meta, e.wrapped, e.comment
	sess.E2EUserKeyID, sess.E2EGroupKeyID, sess.E2ERequestKeyID = e.userKeyID, e.groupKeyID, e.requestKeyID
}

// setFileE2E copies the end-to-end columns of sess to f; a session without
// them clears those of f.
func setFileE2E(f *models.File, sess *models.UploadSession) {
	f.E2EMeta, f.E2EWrappedKey, f.E2EComment = sess.E2EMeta, sess.E2EWrappedKey, sess.E2EComment
	f.E2EUserKeyID, f.E2EGroupKeyID, f.E2ERequestKeyID = sess.E2EUserKeyID, sess.E2EGroupKeyID, sess.E2ERequestKeyID
	if f.E2EMeta != nil {
		f.Name, f.NameFold = "", ""
	}
}

// fileEnvelope returns the owner envelope of f to actor, or nil when f has
// none or actor cannot use it: an envelope of a user key for that user, of
// a group key for the members of the group, and of a link key for the
// users with a share of it (directly or for one of their groups).
func fileEnvelope(ctx context.Context, q models.Querier, actor *Actor, f *models.File) (*E2EEnvelope, error) {
	if f.E2EWrappedKey == nil || actor.Local {
		return nil, nil
	}
	out := &E2EEnvelope{WrappedKey: b64(f.E2EWrappedKey)}
	switch {
	case f.E2EUserKeyID != nil:
		k, err := models.GetUserE2EKey(ctx, q, *f.E2EUserKeyID)
		if err != nil || k.UserID != actor.User.ID {
			return nil, ignoreNoRows(err)
		}
		out.UserKeyID = k.ID
	case f.E2EGroupKeyID != nil:
		k, err := models.GetGroupE2EKey(ctx, q, *f.E2EGroupKeyID)
		if err != nil || !slices.Contains(actor.GroupIDs, k.GroupID) {
			return nil, ignoreNoRows(err)
		}
		out.GroupKeyID = k.ID
	case f.E2ERequestKeyID != nil:
		shares, err := models.ListFileRequestKeyShares(ctx, q, *f.E2ERequestKeyID)
		if err != nil {
			return nil, err
		}
		ok := false
		for _, s := range shares {
			if (s.UserID != nil && *s.UserID == actor.User.ID) || (s.GroupID != nil && slices.Contains(actor.GroupIDs, *s.GroupID)) {
				ok = true
			}
		}
		if !ok {
			return nil, nil
		}
		out.RequestKeyID = *f.E2ERequestKeyID
	}
	return out, nil
}

// The kinds of key that wrap the owner envelope of a file (the
// e2e_envelope_kind of a file).
const (
	EnvelopeKindUser    = "user"
	EnvelopeKindGroup   = "group"
	EnvelopeKindRequest = "request"
)

// envelopeKind returns the kind of key that wraps the owner envelope of f,
// or nil when f has none.
func envelopeKind(f *models.File) *string {
	var kind string
	switch {
	case f.E2EWrappedKey == nil:
		return nil
	case f.E2EUserKeyID != nil:
		kind = EnvelopeKindUser
	case f.E2EGroupKeyID != nil:
		kind = EnvelopeKindGroup
	case f.E2ERequestKeyID != nil:
		kind = EnvelopeKindRequest
	default:
		return nil
	}
	return &kind
}

// ignoreNoRows returns err, or nil for sql.ErrNoRows.
func ignoreNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// e2eContentType is the content type of every end-to-end encrypted file:
// the server never sees the real one.
const e2eContentType = security.OctetStream
