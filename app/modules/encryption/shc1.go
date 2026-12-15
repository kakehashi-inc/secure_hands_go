package encryption

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Layout of the 64-byte SHC1 header (integers big-endian). The header is
// kept in the database (blobs.server_header, blobs.e2e_header), never in the
// stored object.
//
//	offset  length  content
//	0       4       magic "SHC1"
//	4       1       version (1)
//	5       1       alg (1: AES-256-GCM with a 16-byte tag)
//	6       1       flags (bit 0: layer, 0 server and 1 end-to-end)
//	7       1       reserved (0)
//	8       4       chunk_size (65,536 or 65,552)
//	12      16      salt (random)
//	28      4       nonce_prefix (random)
//	32      32      key_commitment
const (
	// SHC1HeaderSize is the size of an SHC1 header.
	SHC1HeaderSize = 64
	// SHC1ChunkSize is the plaintext chunk of the end-to-end layer and of
	// the server layer over plain content.
	SHC1ChunkSize = 65536
	// SHC1DoubleChunkSize is the plaintext chunk of the server layer over
	// end-to-end ciphertext: one end-to-end chunk with its tag.
	SHC1DoubleChunkSize = SHC1ChunkSize + TagSize
	// SHC1MaxChunks is the largest number of chunks of a stream.
	SHC1MaxChunks = 1<<32 - 1
	// LayerServer and LayerE2E are the layers of flags bit 0.
	LayerServer byte = 0
	LayerE2E    byte = 1

	shc1Magic           = "SHC1"
	shc1Version         = 1
	shc1AlgAES256GCM    = 1
	shc1SaltSize        = 16
	shc1NoncePrefixSize = 4
	shc1CommitmentSize  = 32
	shc1InfoContent     = "secure_hands/shc1/v1/content"
	shc1InfoCommit      = "secure_hands/shc1/v1/commit"
)

// StreamError is a failure kind of an SHC1 stream; its value is the name
// used in the logs and in testdata/shc1_vectors.json.
type StreamError string

// Failure kinds of SHC1 streams.
const (
	// ErrUnsupportedFormat: an unknown magic, version or alg, a reserved
	// byte that is not 0, flags with an undefined bit, or a chunk size that
	// is not allowed.
	ErrUnsupportedFormat StreamError = "unsupported_format"
	// ErrWrongKey: the key commitment does not match the file key.
	ErrWrongKey StreamError = "wrong_key"
	// ErrChunkAuthFailed: a chunk fails its authentication.
	ErrChunkAuthFailed StreamError = "chunk_auth_failed"
	// ErrTruncated: the stream ends without a final chunk, or is too short.
	ErrTruncated StreamError = "truncated"
	// ErrTrailingData: data follows the final chunk.
	ErrTrailingData StreamError = "trailing_data"
	// ErrSizeMismatch: the stored size is not the one the plaintext size
	// gives.
	ErrSizeMismatch StreamError = "size_mismatch"
)

func (e StreamError) Error() string {
	return "SHC1 stream: " + string(e)
}

// ChunkError is a StreamError found at the chunk Index.
type ChunkError struct {
	Index int64
	Err   StreamError
}

func (e *ChunkError) Error() string {
	return fmt.Sprintf("%v at chunk %d", e.Err, e.Index)
}

// Unwrap returns the failure kind.
func (e *ChunkError) Unwrap() error {
	return e.Err
}

// ErrInputLength reports a plaintext input that is shorter or longer than
// the length it was declared with.
var ErrInputLength = errors.New("the plaintext does not have the declared length")

// SHC1Header is a parsed SHC1 header.
type SHC1Header struct {
	raw [SHC1HeaderSize]byte
}

// NewSHC1Header returns a header for a stream of layer with chunkSize, a
// random salt and nonce prefix, and the key commitment of fileKey.
func NewSHC1Header(fileKey []byte, layer byte, chunkSize int64) (*SHC1Header, error) {
	var salt [shc1SaltSize]byte
	var prefix [shc1NoncePrefixSize]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(prefix[:]); err != nil {
		return nil, err
	}
	return newSHC1Header(fileKey, layer, chunkSize, salt[:], prefix[:])
}

// newSHC1Header returns the header of layer, chunkSize, salt and prefix for
// fileKey.
func newSHC1Header(fileKey []byte, layer byte, chunkSize int64, salt, prefix []byte) (*SHC1Header, error) {
	if len(fileKey) != KeySize || len(salt) != shc1SaltSize || len(prefix) != shc1NoncePrefixSize {
		return nil, errors.New("SHC1: invalid key, salt or nonce prefix size")
	}
	if (layer != LayerServer && layer != LayerE2E) || !validChunkSize(chunkSize) {
		return nil, ErrUnsupportedFormat
	}
	commitment, err := hkdf.Key(sha256.New, fileKey, salt, shc1InfoCommit, shc1CommitmentSize)
	if err != nil {
		return nil, err
	}
	h := &SHC1Header{}
	copy(h.raw[0:4], shc1Magic)
	h.raw[4], h.raw[5], h.raw[6] = shc1Version, shc1AlgAES256GCM, layer
	binary.BigEndian.PutUint32(h.raw[8:12], uint32(chunkSize))
	copy(h.raw[12:28], salt)
	copy(h.raw[28:32], prefix)
	copy(h.raw[32:64], commitment)
	return h, nil
}

// validChunkSize reports whether n is an allowed chunk size.
func validChunkSize(n int64) bool {
	return n == SHC1ChunkSize || n == SHC1DoubleChunkSize
}

// ParseSHC1Header checks b as an SHC1 header; anything but a header of
// version 1 with alg 1, a reserved byte 0, flags with bit 0 only and an
// allowed chunk size is ErrUnsupportedFormat.
func ParseSHC1Header(b []byte) (*SHC1Header, error) {
	if len(b) != SHC1HeaderSize || string(b[0:4]) != shc1Magic || b[4] != shc1Version ||
		b[5] != shc1AlgAES256GCM || b[6]&^1 != 0 || b[7] != 0 ||
		!validChunkSize(int64(binary.BigEndian.Uint32(b[8:12]))) {
		return nil, ErrUnsupportedFormat
	}
	h := &SHC1Header{}
	copy(h.raw[:], b)
	return h, nil
}

// Bytes returns a copy of the 64 bytes of h.
func (h *SHC1Header) Bytes() []byte {
	out := make([]byte, SHC1HeaderSize)
	copy(out, h.raw[:])
	return out
}

// Layer returns LayerServer or LayerE2E.
func (h *SHC1Header) Layer() byte {
	return h.raw[6] & 1
}

// ChunkSize returns the plaintext chunk size.
func (h *SHC1Header) ChunkSize() int64 {
	return int64(binary.BigEndian.Uint32(h.raw[8:12]))
}

// SHC1ChunkCount returns the number of chunks of a plaintext of plainSize
// bytes: max(1, ceil(plainSize / chunkSize)).
func SHC1ChunkCount(plainSize, chunkSize int64) int64 {
	return max(1, (plainSize+chunkSize-1)/chunkSize)
}

// SHC1StoredSize returns the ciphertext size of a plaintext of plainSize
// bytes: plainSize plus a tag per chunk.
func SHC1StoredSize(plainSize, chunkSize int64) int64 {
	return plainSize + TagSize*SHC1ChunkCount(plainSize, chunkSize)
}

// shc1ChunkPlainLen returns the plaintext length of the chunk index of a
// plaintext of plainSize bytes.
func shc1ChunkPlainLen(index, plainSize, chunkSize int64) int64 {
	return min(chunkSize, plainSize-index*chunkSize)
}

// SHC1Cipher seals and opens the chunks of one SHC1 stream: its header and
// the content key derived from the file key.
type SHC1Cipher struct {
	header *SHC1Header
	aead   cipher.AEAD
}

// NewSHC1Cipher returns the cipher of the stream with header for fileKey.
// The header must parse (ErrUnsupportedFormat), and its key commitment must
// be the one of fileKey, compared in constant time (ErrWrongKey).
func NewSHC1Cipher(header, fileKey []byte) (*SHC1Cipher, error) {
	h, err := ParseSHC1Header(header)
	if err != nil {
		return nil, err
	}
	if len(fileKey) != KeySize {
		return nil, ErrWrongKey
	}
	salt := h.raw[12:28]
	commitment, err := hkdf.Key(sha256.New, fileKey, salt, shc1InfoCommit, shc1CommitmentSize)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(commitment, h.raw[32:64]) != 1 {
		return nil, ErrWrongKey
	}
	key, err := hkdf.Key(sha256.New, fileKey, salt, shc1InfoContent, KeySize)
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	return &SHC1Cipher{header: h, aead: aead}, nil
}

// Header returns the header of the stream.
func (c *SHC1Cipher) Header() *SHC1Header {
	return c.header
}

// nonceAndAAD returns the nonce (nonce_prefix || uint64_be(index)) and the
// AAD (header || final) of the chunk index.
func (c *SHC1Cipher) nonceAndAAD(index int64, final bool) ([]byte, []byte) {
	nonce := make([]byte, NonceSize)
	copy(nonce, c.header.raw[28:32])
	binary.BigEndian.PutUint64(nonce[4:], uint64(index))
	aad := make([]byte, SHC1HeaderSize+1)
	copy(aad, c.header.raw[:])
	if final {
		aad[SHC1HeaderSize] = 1
	}
	return nonce, aad
}

// SealChunk appends to dst the ciphertext and tag of plaintext as the chunk
// index, final or not.
func (c *SHC1Cipher) SealChunk(dst, plaintext []byte, index int64, final bool) []byte {
	nonce, aad := c.nonceAndAAD(index, final)
	return c.aead.Seal(dst, nonce, plaintext, aad)
}

// OpenChunk appends to dst the plaintext of the chunk index, final or not;
// a failed authentication is ErrChunkAuthFailed.
func (c *SHC1Cipher) OpenChunk(dst, sealed []byte, index int64, final bool) ([]byte, error) {
	nonce, aad := c.nonceAndAAD(index, final)
	out, err := c.aead.Open(dst, nonce, sealed, aad)
	if err != nil {
		return nil, ErrChunkAuthFailed
	}
	return out, nil
}

// EncryptChunks returns a reader of the ciphertext of plainLen bytes read
// from src, which are the plaintext from the chunk first of a stream of
// plainSize plaintext bytes. The part must start at a chunk boundary and
// end at one or at the end of the plaintext; the chunk that ends the
// plaintext is sealed as final. The reader fails with ErrInputLength when
// src ends early or holds more than plainLen bytes.
func (c *SHC1Cipher) EncryptChunks(src io.Reader, plainSize, first, plainLen int64) (io.Reader, error) {
	cs := c.header.ChunkSize()
	n := SHC1ChunkCount(plainSize, cs)
	start := first * cs
	if n > SHC1MaxChunks || first < 0 || plainLen < 0 || start+plainLen > plainSize || (start >= plainSize && plainSize > 0) {
		return nil, errors.New("SHC1: the part is outside the plaintext")
	}
	end := n
	if start+plainLen < plainSize {
		if plainLen%cs != 0 {
			return nil, errors.New("SHC1: the part does not end at a chunk boundary")
		}
		end = first + plainLen/cs
	}
	return &encryptReader{c: c, src: src, plainSize: plainSize, last: n - 1, next: first, end: end,
		buf: make([]byte, cs)}, nil
}

// encryptReader is the reader of EncryptChunks.
type encryptReader struct {
	c         *SHC1Cipher
	src       io.Reader
	plainSize int64
	last      int64
	next, end int64
	buf, out  []byte
	err       error
}

func (r *encryptReader) Read(p []byte) (int, error) {
	for len(r.out) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		if r.next == r.end {
			var one [1]byte
			if n, _ := io.ReadFull(r.src, one[:]); n > 0 {
				r.err = ErrInputLength
			} else {
				r.err = io.EOF
			}
			continue
		}
		want := shc1ChunkPlainLen(r.next, r.plainSize, r.c.header.ChunkSize())
		if _, err := io.ReadFull(r.src, r.buf[:want]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				err = ErrInputLength
			}
			r.err = err
			continue
		}
		r.out = r.c.SealChunk(r.out[:0], r.buf[:want], r.next, r.next == r.last)
		r.next++
	}
	n := copy(p, r.out)
	r.out = r.out[n:]
	return n, nil
}

// DecryptStream writes to dst the plaintext of the ciphertext of size bytes
// read from src, whose number of chunks follows from size alone
// (ceil(size / (chunk_size + 16))). Every chunk but the last one by size
// must open as a chunk that is not final, and the last one as final. A
// chunk that fails is classified by opening it with the other final mark:
// a chunk before the last one that opens as final is ErrTrailingData, a
// last chunk that opens as not final is ErrTruncated, and anything else is
// ErrChunkAuthFailed. A size below 16 or a last chunk shorter than a tag is
// ErrTruncated. It returns the plaintext bytes written; the errors of the
// stream are *ChunkError.
func (c *SHC1Cipher) DecryptStream(dst io.Writer, src io.Reader, size int64) (int64, error) {
	sealedChunk := c.header.ChunkSize() + TagSize
	if size < TagSize {
		return 0, &ChunkError{Index: 0, Err: ErrTruncated}
	}
	n := (size + sealedChunk - 1) / sealedChunk
	if n > SHC1MaxChunks {
		return 0, &ChunkError{Index: 0, Err: ErrChunkAuthFailed}
	}
	buf := make([]byte, sealedChunk)
	var plain []byte
	var written int64
	for i := range n {
		last := i == n-1
		length := sealedChunk
		if last {
			length = size - i*sealedChunk
		}
		if length < TagSize {
			return written, &ChunkError{Index: i, Err: ErrTruncated}
		}
		if _, err := io.ReadFull(src, buf[:length]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return written, &ChunkError{Index: i, Err: ErrTruncated}
			}
			return written, err
		}
		var err error
		plain, err = c.OpenChunk(plain[:0], buf[:length], i, last)
		if err != nil {
			kind := ErrChunkAuthFailed
			if _, other := c.OpenChunk(nil, buf[:length], i, !last); other == nil {
				kind = ErrTrailingData
				if last {
					kind = ErrTruncated
				}
			}
			return written, &ChunkError{Index: i, Err: kind}
		}
		m, err := dst.Write(plain)
		written += int64(m)
		if err != nil {
			return written, err
		}
	}
	return written, nil
}
