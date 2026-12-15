// Package storage keeps the stored objects of blobs and the temporary files
// of the uploads in progress.
package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
)

// ObjectKeyLength is the length of an object key: 16 random bytes in
// lower-case hexadecimal.
const ObjectKeyLength = 32

// Errors of the storage.
var (
	// ErrNotExist is returned for an object or an upload file that does
	// not exist.
	ErrNotExist = errors.New("storage: object does not exist")
	// ErrNoSpace is returned when the disk is full.
	ErrNoSpace = errors.New("storage: no space left on the device")
	// ErrUnavailable is matched by the failures to reach an S3 service.
	ErrUnavailable = errors.New("storage: the storage service is not available")
)

// Object is an opened stored object.
type Object interface {
	io.ReadSeekCloser
	io.ReaderAt
	// Size returns the stored size of the object in bytes.
	Size() int64
}

// Backend is the place where the objects of blobs are kept.
type Backend interface {
	// Open opens the object with key for reading, or returns ErrNotExist.
	Open(ctx context.Context, key string) (Object, error)
	// Delete removes the object with key; a missing object is not an error.
	Delete(ctx context.Context, key string) error
}

// NewObjectKey returns a random object key.
func NewObjectKey() (string, error) {
	var b [ObjectKeyLength / 2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// ValidObjectKey reports whether key is ObjectKeyLength characters of
// lower-case hexadecimal.
func ValidObjectKey(key string) bool {
	if len(key) != ObjectKeyLength {
		return false
	}
	for i := range len(key) {
		c := key[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ObjectPath returns the path of the object with key below the object
// directory: "<k[0:2]>/<k[2:4]>/<k>" with "/" as the separator.
func ObjectPath(key string) string {
	return key[0:2] + "/" + key[2:4] + "/" + key
}

// CombineDigests returns the digest of a stored object from the SHA-256 of
// each of its consecutive pieces, given in lower-case hexadecimal: the
// SHA-256, in lower-case hexadecimal, of the 32-byte digests one after the
// other.
func CombineDigests(sums []string) (string, error) {
	h := sha256.New()
	for _, s := range sums {
		b, err := hex.DecodeString(s)
		if err != nil || len(b) != sha256.Size {
			return "", errors.New("storage: invalid piece digest")
		}
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
