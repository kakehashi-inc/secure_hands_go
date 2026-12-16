package cli

import (
	"context"
	"net/http"
	"net/url"

	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
)

// GetMyE2EKey returns the end-to-end key of the key owner (GET
// /me/e2e-key), or nil for an owner without one.
func (b *RemoteBackend) GetMyE2EKey(ctx context.Context) (*services.UserE2EKey, error) {
	var k *services.UserE2EKey
	err := b.get(ctx, "/me/e2e-key", nil, &k)
	return k, err
}

// CreateMyE2EKey registers a new end-to-end key of the key owner.
func (b *RemoteBackend) CreateMyE2EKey(ctx context.Context, in services.UserE2EKeyCreate) (services.UserE2EKey, error) {
	var k services.UserE2EKey
	_, err := b.do(ctx, client.Request{Method: http.MethodPut, Path: "/me/e2e-key", Body: &in}, &k)
	return k, err
}

// UpdateMyE2EKey changes the passphrase or the recovery key of the
// end-to-end key of the key owner; a new recovery key is an important
// operation and carries the re-authentication in the body.
func (b *RemoteBackend) UpdateMyE2EKey(ctx context.Context, in services.UserE2EKeyUpdate) (services.UserE2EKey, error) {
	var k services.UserE2EKey
	req := client.Request{Method: http.MethodPatch, Path: "/me/e2e-key", Body: &in}
	var err error
	if in.UMKByRecovery.Present() {
		_, err = b.critical(ctx, req, func(r *services.Reauth) { in.Reauth = r }, &k)
	} else {
		_, err = b.do(ctx, req, &k)
	}
	return k, err
}

// ResetMyE2EKey revokes the end-to-end key of the key owner, an important
// operation with the re-authentication in the X-SH-Reauth header.
func (b *RemoteBackend) ResetMyE2EKey(ctx context.Context) error {
	_, err := b.critical(ctx, client.Request{Method: http.MethodDelete, Path: "/me/e2e-key"}, nil, nil)
	return err
}

// ListPendingShares returns the page from cursor ("" for the first) of the
// keys that the key owner can hand to recipients waiting for them.
func (b *RemoteBackend) ListPendingShares(ctx context.Context, cursor string) (services.PendingShares, error) {
	var out services.PendingShares
	var q url.Values
	if cursor != "" {
		q = url.Values{"cursor": {cursor}}
	}
	err := b.get(ctx, "/me/e2e-key/pending-shares", q, &out)
	return out, err
}

// GetMyGroupKeys returns the key of the group with id to its member.
func (b *RemoteBackend) GetMyGroupKeys(ctx context.Context, id int64) (services.GroupKeyring, error) {
	var out services.GroupKeyring
	err := b.get(ctx, idPath("/me/groups", id, "/e2e-keys"), nil, &out)
	return out, err
}

// CreateMyGroupKey registers a new generation of the key of the group with
// id.
func (b *RemoteBackend) CreateMyGroupKey(ctx context.Context, id int64, in services.GroupKeyCreate) (services.GroupKeyGeneration, error) {
	var out services.GroupKeyGeneration
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: idPath("/me/groups", id, "/e2e-keys"), Body: &in}, &out)
	return out, err
}

// ShareMyGroupKey registers shares of the active generation of the key of
// the group with id for its members.
func (b *RemoteBackend) ShareMyGroupKey(ctx context.Context, id int64, in services.GroupKeySharesInput) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: idPath("/me/groups", id, "/e2e-key-shares"), Body: &in}, nil)
	return err
}

// GetFileRequestKeys returns the wraps of the keys of the link with id
// that the key owner can open.
func (b *RemoteBackend) GetFileRequestKeys(ctx context.Context, id int64) (services.RequestKeyWrapList, error) {
	var out services.RequestKeyWrapList
	err := b.get(ctx, idPath("/file-requests", id, "/keys"), nil, &out)
	return out, err
}

// RotateFileRequestKey replaces the key of the link with id with the new
// key pair of in.
func (b *RemoteBackend) RotateFileRequestKey(ctx context.Context, id int64, in services.RequestKeyRotate) (services.FileRequest, error) {
	return b.requestCall(ctx, http.MethodPost, id, "/keys", &in)
}

// ListFileRequestKeyRecipients returns the recipients of the key of the
// link with id with their end-to-end state.
func (b *RemoteBackend) ListFileRequestKeyRecipients(ctx context.Context, id int64) (services.KeyRecipientList, error) {
	var out services.KeyRecipientList
	err := b.get(ctx, idPath("/file-requests", id, "/key-recipients"), nil, &out)
	return out, err
}

// ShareFileRequestKey registers wraps of a key of the link with id for its
// recipients.
func (b *RemoteBackend) ShareFileRequestKey(ctx context.Context, id int64, in services.KeySharesInput) error {
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: idPath("/file-requests", id, "/key-shares"), Body: &in}, nil)
	return err
}

// GetDetachedRequestKey returns the wraps of the detached link key of the
// received file with id that the key owner can open.
func (b *RemoteBackend) GetDetachedRequestKey(ctx context.Context, id int64) (services.DetachedRequestKeyList, error) {
	var out services.DetachedRequestKeyList
	err := b.get(ctx, idPath("/received-files", id, "/request-key"), nil, &out)
	return out, err
}

// GetFileE2EIndex returns the index of the end-to-end encrypted sent files
// that match query (the conditions of GET /files without q and the paging).
func (b *RemoteBackend) GetFileE2EIndex(ctx context.Context, query url.Values) (services.E2EIndex, error) {
	var out services.E2EIndex
	err := b.get(ctx, "/files/e2e-index", query, &out)
	return out, err
}

// GetReceivedE2EIndex returns the index of the end-to-end encrypted
// received files that match query (the conditions of GET /received-files
// without q and the paging).
func (b *RemoteBackend) GetReceivedE2EIndex(ctx context.Context, query url.Values) (services.E2EIndex, error) {
	var out services.E2EIndex
	err := b.get(ctx, "/received-files/e2e-index", query, &out)
	return out, err
}
