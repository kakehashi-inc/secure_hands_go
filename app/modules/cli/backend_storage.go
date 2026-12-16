package cli

import (
	"context"
	"net/http"
	"time"

	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
)

// storageWait bounds the wait for the answer of an operation that runs the
// connection check of a storage: the server answers after the check, which
// lasts up to services.StorageCheckTimeout.
const storageWait = services.StorageCheckTimeout + 10*time.Second

// storageBackend is the part of a Backend that manages the storages.
type storageBackend interface {
	StorageStatus(ctx context.Context) (services.StorageBackends, error)
	TestStorage(ctx context.Context, in services.StorageTarget) (services.StorageTestResult, error)
	SetStorage(ctx context.Context, in services.StorageTarget) (services.StorageBackend, error)
	UpdateStorage(ctx context.Context, id int64, in services.StorageUpdate) (services.StorageBackend, error)
}

// storageOps returns the management of the storages of the local backend.
func (b *LocalBackend) storageOps() (*services.Storage, error) {
	f, err := b.fileOps()
	if err != nil {
		return nil, err
	}
	return services.NewStorage(f), nil
}

func (b *LocalBackend) StorageStatus(ctx context.Context) (services.StorageBackends, error) {
	s, err := b.storageOps()
	if err != nil {
		return services.StorageBackends{}, err
	}
	return s.Status(ctx, b.actor)
}

func (b *LocalBackend) TestStorage(ctx context.Context, in services.StorageTarget) (services.StorageTestResult, error) {
	s, err := b.storageOps()
	if err != nil {
		return services.StorageTestResult{}, err
	}
	return s.Test(ctx, b.actor, in)
}

func (b *LocalBackend) SetStorage(ctx context.Context, in services.StorageTarget) (services.StorageBackend, error) {
	s, err := b.storageOps()
	if err != nil {
		return services.StorageBackend{}, err
	}
	row, err := s.Set(ctx, b.actor, in)
	return row, b.wrote(err)
}

func (b *LocalBackend) UpdateStorage(ctx context.Context, id int64, in services.StorageUpdate) (services.StorageBackend, error) {
	s, err := b.storageOps()
	if err != nil {
		return services.StorageBackend{}, err
	}
	row, err := s.Update(ctx, b.actor, id, in)
	return row, b.wrote(err)
}

// DeleteStorage removes the storage row id.
func (b *LocalBackend) DeleteStorage(ctx context.Context, id int64) error {
	s, err := b.storageOps()
	if err != nil {
		return err
	}
	return b.wrote(s.Delete(ctx, b.actor, id))
}

// EncryptExisting encrypts on the server the stored files that have no
// server-side encryption (only counts them with dryRun), reporting the
// progress to progress.
func (b *LocalBackend) EncryptExisting(ctx context.Context, dryRun bool, progress func(done, total int64)) (services.EncryptExistingResult, error) {
	f, err := b.fileOps()
	if err != nil {
		return services.EncryptExistingResult{}, err
	}
	out, err := f.EncryptExisting(ctx, b.actor, dryRun, progress)
	if out.Blobs > 0 {
		b.changed = true
	}
	return out, err
}

// MoveStorage moves the stored files from the storage from (0 for every
// other storage) to the storage to (0 for the storage of new uploads), or
// only counts them with dryRun, reporting the progress to progress.
func (b *LocalBackend) MoveStorage(ctx context.Context, to, from int64, dryRun bool, progress func(done, total int64)) (services.StorageMoveResult, error) {
	f, err := b.fileOps()
	if err != nil {
		return services.StorageMoveResult{}, err
	}
	out, err := f.MoveStorage(ctx, b.actor, to, from, dryRun, progress)
	if out.Blobs > 0 {
		b.changed = true
	}
	return out, err
}

func (b *RemoteBackend) StorageStatus(ctx context.Context) (services.StorageBackends, error) {
	var out services.StorageBackends
	err := b.get(ctx, "/system/storage", nil, &out)
	return out, err
}

func (b *RemoteBackend) TestStorage(ctx context.Context, in services.StorageTarget) (services.StorageTestResult, error) {
	var out services.StorageTestResult
	err := b.checked(ctx, client.Request{Method: http.MethodPost, Path: "/system/storage/test", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &out)
	return out, err
}

func (b *RemoteBackend) SetStorage(ctx context.Context, in services.StorageTarget) (services.StorageBackend, error) {
	var out services.StorageBackend
	err := b.checked(ctx, client.Request{Method: http.MethodPut, Path: "/system/storage", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &out)
	return out, err
}

func (b *RemoteBackend) UpdateStorage(ctx context.Context, id int64, in services.StorageUpdate) (services.StorageBackend, error) {
	var out services.StorageBackend
	err := b.checked(ctx, client.Request{Method: http.MethodPatch, Path: idPath("/system/storage", id, ""), Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &out)
	return out, err
}

// checked sends req, an important operation that runs the connection check
// of a storage, with the re-authentication (read first, so that the
// questions do not count against the wait) and waits up to storageWait for
// the answer.
func (b *RemoteBackend) checked(ctx context.Context, req client.Request, setBody func(*services.Reauth), out any) error {
	if _, err := b.reauthentication(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, storageWait)
	defer cancel()
	_, err := b.critical(ctx, req, setBody, out)
	return err
}
