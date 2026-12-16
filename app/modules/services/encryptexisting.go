package services

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/storage"
)

// Encryption of the existing blobs.
const (
	// ActionStorageEncryptExisting is the audit action of a run that
	// encrypted blobs; details blobs, bytes and failed.
	ActionStorageEncryptExisting = "storage.encrypt_existing"
	// encryptTempPrefix starts the name of the temporary file of a blob
	// being encrypted below tmp/uploads.
	encryptTempPrefix = "encrypt-"
	// encryptDigestChunks is the number of SHC1 chunks of a piece of the
	// digest of an object encrypted by EncryptExisting.
	encryptDigestChunks = 128
	// encryptPartBytes is the size of the parts in which an encrypted
	// object is sent to S3; an object up to this size is sent whole.
	encryptPartBytes = 64 << 20
)

// EncryptExistingResult is what Files.EncryptExisting did, or would do for
// a dry run: the blobs encrypted, their total content size, and the blobs
// that failed (logged, left as they were).
type EncryptExistingResult struct {
	Blobs  int64 `json:"blobs"`
	Bytes  int64 `json:"bytes"`
	Failed int64 `json:"failed"`
}

// EncryptExisting encrypts on the server, one at a time, the blobs of every
// storage (local and S3) that have no server-side encryption (plain, or
// with the end-to-end layer only), whatever the policy. For each, a new
// object with a new random key receives the SHC1 ciphertext of the stored
// object (the server layer over the end-to-end layer has the chunk size
// 65,552), while the stored object is checked against its digest; then one
// transaction replaces the object key, the server-side encryption columns,
// the stored size and the digest, provided that the blob did not change
// meanwhile. The old object is queued for deletion by the schema trigger.
// It runs while the server runs; the blobs are chosen again on every run,
// so a run that stops continues on the next one. A blob that fails, and
// every blob of a storage that cannot be opened, is logged and counted, and
// the run goes on. A blob whose temporary ciphertext would leave the data
// directory too little free space (checkTempSpace) stops the run with a
// *TempSpaceError, before anything of that blob is written. A dry run only
// counts. A run that encrypted blobs is audited (storage.encrypt_existing),
// also when it stops. progress, when set, receives the blobs done so far
// and the total.
func (s *Files) EncryptExisting(ctx context.Context, actor *Actor, dryRun bool, progress func(done, total int64)) (EncryptExistingResult, error) {
	var out EncryptExistingResult
	rows, err := models.ListStorageBackends(ctx, s.db)
	if err != nil {
		return out, err
	}
	counts := make([]int64, len(rows))
	var total, size int64
	for i := range rows {
		n, bytes, err := models.CountPlainBlobs(ctx, s.db, rows[i].ID)
		if err != nil {
			return out, err
		}
		counts[i], total, size = n, total+n, size+bytes
	}
	if dryRun {
		return EncryptExistingResult{Blobs: total, Bytes: size}, nil
	}
	for i := range rows {
		if counts[i] == 0 {
			continue
		}
		backend, err := s.backends.Get(ctx, rows[i].ID)
		if err != nil {
			slog.Error("failed to open a storage to encrypt its objects", "backend", rows[i].ID, "error", err)
			out.Failed += counts[i]
			continue
		}
		if err := s.encryptBackend(ctx, backend, rows[i].ID, &out, total, progress); err != nil {
			return out, s.finishEncrypt(ctx, actor, &out, err)
		}
	}
	return out, s.finishEncrypt(ctx, actor, &out, nil)
}

// finishEncrypt audits the run of out when it encrypted blobs, also when it
// stops with cause, and returns cause, or the failure to audit.
func (s *Files) finishEncrypt(ctx context.Context, actor *Actor, out *EncryptExistingResult, cause error) error {
	return s.finishBlobRun(ctx, actor, ActionStorageEncryptExisting, out.Blobs,
		map[string]any{"blobs": out.Blobs, "bytes": out.Bytes, "failed": out.Failed}, cause)
}

// encryptBackend encrypts the plain blobs of the storage backend (the row
// backendID) into out, reporting progress against total.
func (s *Files) encryptBackend(ctx context.Context, backend storage.Backend, backendID int64, out *EncryptExistingResult, total int64, progress func(done, total int64)) error {
	var after int64
	for {
		blob, err := models.NextPlainBlob(ctx, s.db, backendID, after)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		after = blob.ID
		done, err := s.encryptBlob(ctx, backend, &blob)
		switch {
		case isTempSpaceError(err):
			return err
		case err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Error("failed to encrypt a stored object", "blob", blob.ID, "error", err)
			out.Failed++
		case done:
			out.Blobs++
			out.Bytes += blob.ContentSize
		}
		if progress != nil {
			progress(out.Blobs+out.Failed, total)
		}
	}
}

// encryptBlob encrypts the object of blob, stored on backend, into a new
// object and records it, reporting false when the blob changed meanwhile.
// Before writing it checks the free space for the temporary file
// (checkTempSpace). The new object is removed unless the blob points at it.
func (s *Files) encryptBlob(ctx context.Context, backend storage.Backend, blob *models.Blob) (bool, error) {
	chunkSize := int64(encryption.SHC1ChunkSize)
	if blob.E2EHeader != nil {
		chunkSize = encryption.SHC1DoubleChunkSize
	}
	storedSize := encryption.SHC1StoredSize(blob.StoredSize, chunkSize)
	if err := s.checkTempSpace(ctx, storedSize); err != nil {
		return false, err
	}
	dek, err := encryption.NewDataKey()
	if err != nil {
		return false, err
	}
	header, err := encryption.NewSHC1Header(dek, encryption.LayerServer, chunkSize)
	if err != nil {
		return false, err
	}
	c, err := encryption.NewSHC1Cipher(header.Bytes(), dek)
	if err != nil {
		return false, err
	}
	key, err := storage.NewObjectKey()
	if err != nil {
		return false, err
	}
	enc := models.EncryptedBlob{ObjectKey: key, ServerHeader: header.Bytes(), StoredSize: storedSize,
		DigestChunkBytes: encryptDigestChunks * (chunkSize + encryption.TagSize)}
	temp := encryptTempPrefix + key
	if enc.StoredDigest, err = s.writeEncrypted(ctx, backend, blob, c, temp, enc.DigestChunkBytes); err != nil {
		s.removeFile(temp)
		return false, err
	}
	if err := s.placeTemp(ctx, backend, blob.StorageBackendID, temp, key); err != nil {
		s.removeFile(temp)
		return false, err
	}
	done := false
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.keyring.Sync(ctx, tx); err != nil {
			return err
		}
		wrapped, gen, err := s.keyring.WrapDataKey(encryption.DataKeyTableBlobs, blob.ID, dek)
		if err != nil {
			return err
		}
		enc.KEKID, enc.WrappedDEK = gen, wrapped
		done, err = models.SetBlobEncrypted(ctx, tx, blob.ID, blob.ObjectKey, enc)
		return err
	})
	if (err != nil || !done) && s.removeUnusedObject(ctx, backend, blob.StorageBackendID, blob.ID, key) {
		return true, nil
	}
	return done, err
}

// placeTemp makes the temporary file temp of tmp/uploads the object key of
// backend (the row backendID). On the local storage the file is moved; on
// S3 it is sent with one PutObject up to encryptPartBytes, else as a
// multipart upload of parts of encryptPartBytes (larger when more than
// storage.MaxParts parts would be needed), and then removed. A multipart
// upload that fails is aborted.
func (s *Files) placeTemp(ctx context.Context, backend storage.Backend, backendID int64, temp, key string) error {
	remote, ok := backend.(*storage.S3)
	if !ok {
		return s.store.CommitUpload(temp, key)
	}
	f, err := s.store.OpenUpload(temp)
	if err != nil {
		return err
	}
	defer s.removeFile(temp)
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	size := fi.Size()
	if size <= encryptPartBytes {
		return remote.Put(ctx, key, f, size)
	}
	part := max(int64(encryptPartBytes), (size+storage.MaxParts-1)/storage.MaxParts)
	uploadID, err := remote.CreateMultipart(ctx, key)
	if err != nil {
		return err
	}
	var etags []string
	for off, n := int64(0), int32(1); off < size; off, n = off+part, n+1 {
		length := min(part, size-off)
		etag, err := remote.UploadPart(ctx, key, uploadID, n, io.NewSectionReader(f, off, length), length)
		if err != nil {
			s.abortUnused(ctx, remote, backendID, key, uploadID)
			return err
		}
		etags = append(etags, etag)
	}
	if err := remote.CompleteMultipart(ctx, key, uploadID, etags); err != nil {
		s.abortUnused(ctx, remote, backendID, key, uploadID)
		return err
	}
	return nil
}

// writeEncrypted writes to the temporary file temp the SHC1 ciphertext of
// the object of blob on backend with the cipher c, checking the object against
// its size and digest, and returns the digest of the ciphertext in pieces
// of digestChunk bytes.
func (s *Files) writeEncrypted(ctx context.Context, backend storage.Backend, blob *models.Blob, c *encryption.SHC1Cipher, temp string, digestChunk int64) (string, error) {
	obj, err := backend.Open(ctx, blob.ObjectKey)
	if err != nil {
		return "", err
	}
	defer obj.Close()
	if obj.Size() != blob.StoredSize {
		return "", fmt.Errorf("the object has %d bytes, the blob %d", obj.Size(), blob.StoredSize)
	}
	src := &pieceHasher{size: blob.DigestChunkBytes}
	r, err := c.EncryptChunks(io.TeeReader(obj, src), blob.StoredSize, 0, blob.StoredSize)
	if err != nil {
		return "", err
	}
	dst := &pieceHasher{size: digestChunk}
	if err := s.store.CreateUpload(temp); err != nil {
		return "", err
	}
	if _, err := s.store.WriteUpload(temp, 0, io.TeeReader(r, dst)); err != nil {
		return "", err
	}
	if digest, err := src.digest(); err != nil || digest != blob.StoredDigest {
		return "", fmt.Errorf("the object does not match the digest of the blob (%v)", err)
	}
	return dst.digest()
}

// pieceHasher computes the SHA-256 of every piece of size bytes written to
// it, the last piece being shorter.
type pieceHasher struct {
	size int64
	cur  hash.Hash
	n    int64
	sums []string
}

func (p *pieceHasher) Write(b []byte) (int, error) {
	written := len(b)
	for len(b) > 0 {
		if p.cur == nil {
			p.cur, p.n = sha256.New(), 0
		}
		m := min(int64(len(b)), p.size-p.n)
		p.cur.Write(b[:m])
		p.n += m
		b = b[m:]
		if p.n == p.size {
			p.sums = append(p.sums, hex.EncodeToString(p.cur.Sum(nil)))
			p.cur = nil
		}
	}
	return written, nil
}

// digest returns the digest of everything written: the storage digest of
// the pieces (storage.CombineDigests). Nothing written is one empty piece.
func (p *pieceHasher) digest() (string, error) {
	sums := p.sums
	if p.cur != nil || len(sums) == 0 {
		if p.cur == nil {
			p.cur = sha256.New()
		}
		sums = append(sums, hex.EncodeToString(p.cur.Sum(nil)))
	}
	return storage.CombineDigests(sums)
}
