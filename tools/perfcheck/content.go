package main

import (
	"crypto/sha256"
	"encoding/binary"
	"io"
	"math/rand/v2"
)

// blockSize is the size of the blocks that the content is made of.
const blockSize = 1 * mib

// contentReader reads the bytes off to end of the content of a seed: a
// stream of pseudo-random bytes (ChaCha8), made of 1 MiB blocks that each
// depend only on the seed and their number, so that any range can be made
// again without the bytes before it. The content does not compress.
type contentReader struct {
	seed     uint64
	off, end int64
	block    []byte
	blockNum int64
}

// newContentReader returns the reader of the n bytes of the content of seed
// from offset off.
func newContentReader(seed uint64, off, n int64) *contentReader {
	return &contentReader{seed: seed, off: off, end: off + n, blockNum: -1}
}

func (r *contentReader) Read(p []byte) (int, error) {
	if r.off >= r.end {
		return 0, io.EOF
	}
	num := r.off / blockSize
	if num != r.blockNum {
		if r.block == nil {
			r.block = make([]byte, blockSize)
		}
		var s [32]byte
		binary.LittleEndian.PutUint64(s[0:], r.seed)
		binary.LittleEndian.PutUint64(s[8:], uint64(num))
		_, _ = rand.NewChaCha8(s).Read(r.block)
		r.blockNum = num
	}
	start := r.off % blockSize
	stop := min(int64(blockSize), start+r.end-r.off)
	n := copy(p, r.block[start:stop])
	r.off += int64(n)
	return n, nil
}

// contentSHA256 returns the SHA-256 of the size bytes of the content of seed.
func contentSHA256(seed uint64, size int64) [32]byte {
	h := sha256.New()
	_, _ = io.CopyBuffer(h, newContentReader(seed, 0, size), make([]byte, 256*kib))
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}
