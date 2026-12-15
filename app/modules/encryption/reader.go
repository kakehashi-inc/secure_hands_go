package encryption

import (
	"errors"
	"io"
	"sync"
)

// SHC1Reader reads the plaintext of an SHC1 ciphertext of a known plaintext
// size at any position: only the chunks that hold the bytes asked for are
// read and opened, and the last opened chunk is kept for the next read.
// The final mark of every chunk follows from the plaintext size, so a
// chunk moved, cut or altered fails its authentication. ReadAt is safe for
// concurrent use; Read and Seek share one position.
type SHC1Reader struct {
	c         *SHC1Cipher
	src       io.ReaderAt
	plainSize int64
	chunks    int64
	// OnFailure, when set, is called once, with the chunk and the error,
	// for the first chunk that fails its authentication or cannot be read
	// whole.
	OnFailure func(chunk int64, err error)

	mu      sync.Mutex
	cached  int64
	plain   []byte
	sealed  []byte
	failure error
	pos     int64
}

// NewSHC1Reader returns the reader of the plaintext of plainSize bytes
// whose ciphertext of storedSize bytes is read from src. A stored size that
// is not the one of plainSize is ErrSizeMismatch, found before anything is
// read.
func NewSHC1Reader(c *SHC1Cipher, src io.ReaderAt, storedSize, plainSize int64) (*SHC1Reader, error) {
	cs := c.header.ChunkSize()
	n := SHC1ChunkCount(plainSize, cs)
	if plainSize < 0 || n > SHC1MaxChunks || storedSize != SHC1StoredSize(plainSize, cs) {
		return nil, ErrSizeMismatch
	}
	return &SHC1Reader{c: c, src: src, plainSize: plainSize, chunks: n, cached: -1}, nil
}

// Size returns the plaintext size.
func (r *SHC1Reader) Size() int64 {
	return r.plainSize
}

// Check opens the chunk that holds the plaintext offset off (the last chunk
// when off is at or past the end) and returns its error.
func (r *SHC1Reader) Check(off int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := min(max(off, 0)/r.c.header.ChunkSize(), r.chunks-1)
	_, err := r.chunk(index)
	return err
}

// chunk returns the plaintext of the chunk index; r.mu must be held. The
// returned slice is valid until the next call.
func (r *SHC1Reader) chunk(index int64) ([]byte, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	if index == r.cached {
		return r.plain, nil
	}
	cs := r.c.header.ChunkSize()
	length := shc1ChunkPlainLen(index, r.plainSize, cs) + TagSize
	if cap(r.sealed) < int(cs+TagSize) {
		r.sealed = make([]byte, cs+TagSize)
	}
	buf := r.sealed[:length]
	n, err := r.src.ReadAt(buf, index*(cs+TagSize))
	if n < len(buf) {
		if err == nil || errors.Is(err, io.EOF) {
			return nil, r.fail(index, &ChunkError{Index: index, Err: ErrTruncated})
		}
		return nil, err
	}
	plain, err := r.c.OpenChunk(r.plain[:0], buf, index, index == r.chunks-1)
	if err != nil {
		return nil, r.fail(index, &ChunkError{Index: index, Err: ErrChunkAuthFailed})
	}
	r.plain, r.cached = plain, index
	return plain, nil
}

// fail records the failure err of the chunk index, reports it once and
// returns it.
func (r *SHC1Reader) fail(index int64, err error) error {
	r.failure = err
	r.cached = -1
	if r.OnFailure != nil {
		r.OnFailure(index, err)
		r.OnFailure = nil
	}
	return err
}

// ReadAt reads len(p) plaintext bytes from the offset off. For an empty
// plaintext it opens the one empty chunk, so that reading it to its end
// authenticates it as for any other size.
func (r *SHC1Reader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("SHC1Reader.ReadAt: negative offset")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.plainSize == 0 {
		if _, err := r.chunk(0); err != nil {
			return 0, err
		}
	}
	cs := r.c.header.ChunkSize()
	n := 0
	for n < len(p) && off < r.plainSize {
		index := off / cs
		plain, err := r.chunk(index)
		if err != nil {
			return n, err
		}
		m := copy(p[n:], plain[off-index*cs:])
		n += m
		off += int64(m)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// Read reads plaintext from the current position.
func (r *SHC1Reader) Read(p []byte) (int, error) {
	n, err := r.ReadAt(p, r.pos)
	r.pos += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

// Seek sets the position of Read.
func (r *SHC1Reader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += r.pos
	case io.SeekEnd:
		offset += r.plainSize
	default:
		return 0, errors.New("SHC1Reader.Seek: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("SHC1Reader.Seek: negative position")
	}
	r.pos = offset
	return offset, nil
}
