package encryption

import (
	"crypto/rand"
	"errors"
)

// DataKeySize is the size of the data key of one stored object.
const DataKeySize = 32

// Tables whose wrapped_dek column holds a wrapped data key.
const (
	DataKeyTableBlobs          = "blobs"
	DataKeyTableUploadSessions = "upload_sessions"
	dataKeyColumn              = "wrapped_dek"
)

// ErrDataKey reports a wrapped data key that does not open to a data key.
var ErrDataKey = errors.New("the wrapped data key is not valid")

// NewDataKey returns a random data key.
func NewDataKey() ([]byte, error) {
	key := make([]byte, DataKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// DataKeyAAD returns the AAD of the wrapped data key of the row id of table:
// "<table>/wrapped_dek/<id>".
func DataKeyAAD(table string, id int64) []byte {
	return ColumnAAD(table, dataKeyColumn, id)
}

// WrapDataKey encrypts the data key dek of the row id of table with the
// key of purpose kek of the current generation, in the layout of an
// encrypted value. It returns the wrapped key and its generation (the
// kek_id column).
func (k *Keyring) WrapDataKey(table string, id int64, dek []byte) ([]byte, int64, error) {
	if len(dek) != DataKeySize {
		return nil, 0, ErrDataKey
	}
	wrapped, err := k.Seal(PurposeKEK, DataKeyAAD(table, id), dek)
	if err != nil {
		return nil, 0, err
	}
	gen, err := SealedGeneration(wrapped)
	return wrapped, int64(gen), err
}

// UnwrapDataKey returns the data key wrapped for the row id of table. A
// generation that k does not hold is an *UnknownGenerationError; a value
// that does not open, or that opens to anything but a data key, is
// ErrDataKey.
func (k *Keyring) UnwrapDataKey(table string, id int64, wrapped []byte) ([]byte, error) {
	dek, err := k.Open(PurposeKEK, DataKeyAAD(table, id), wrapped)
	var unknown *UnknownGenerationError
	switch {
	case errors.As(err, &unknown):
		return nil, err
	case err != nil, len(dek) != DataKeySize:
		return nil, ErrDataKey
	}
	return dek, nil
}
