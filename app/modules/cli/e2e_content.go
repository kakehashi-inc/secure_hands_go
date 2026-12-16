package cli

import (
	"crypto/sha256"
	"errors"
	"io"
	"mime"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

// Messages of the end-to-end content.
const (
	e2eLinkNeedsKey    = "the link of an end-to-end encrypted file needs its key: pass the whole link (with #k=...) with --url-file or on the terminal"
	e2eLinkBadKey      = "the key of the link is malformed: the end of the link may be missing; pass the whole link"
	e2eLinkWrongKey    = "the key of the link does not match the file"
	e2eContentDamaged  = "the downloaded content failed the end-to-end check"
	e2eDefaultMIMEType = "application/octet-stream"
	// linkKeyPrefix starts the fragment of a link that carries a file key.
	linkKeyPrefix = "#k="
)

// e2eFile is the end-to-end encryption of one file: its file key, the
// header of its ciphertext and the cipher of both.
type e2eFile struct {
	key    []byte
	header []byte
	cipher *encryption.SHC1Cipher
}

// newE2EFile returns the encryption of a new file with a new file key.
func newE2EFile() (*e2eFile, error) {
	key, err := encryption.NewE2EFileKey()
	if err != nil {
		return nil, err
	}
	h, err := encryption.NewSHC1Header(key, encryption.LayerE2E, encryption.SHC1ChunkSize)
	if err != nil {
		return nil, err
	}
	return openE2EFile(key, h.Bytes())
}

// openE2EFile returns the encryption of the file whose key is key and
// whose ciphertext header is header; a key that does not match the header
// fails with the error of the encryption package.
func openE2EFile(key, header []byte) (*e2eFile, error) {
	c, err := encryption.NewSHC1Cipher(header, key)
	if err != nil {
		return nil, err
	}
	if c.Header().Layer() != encryption.LayerE2E {
		return nil, encryption.ErrUnsupportedFormat
	}
	return &e2eFile{key: key, header: header, cipher: c}, nil
}

// e2eMetaName returns the name that a metadata envelope holds for name:
// the name made safe like the stored names. A name over the limit of the
// envelope is an ExitError with ExitArgument.
func e2eMetaName(name string) (string, error) {
	safe := security.SanitizeFileName(name)
	if len(safe) > encryption.E2EMaxNameBytes {
		return "", argumentErrorf("the name %q is longer than %d bytes", name, encryption.E2EMaxNameBytes)
	}
	return safe, nil
}

// e2eMetaType returns the MIME type of a file named name for its metadata
// envelope: the type of its extension, or application/octet-stream.
func e2eMetaType(name string) string {
	if mt, _, err := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(name))); err == nil && len(mt) <= encryption.E2EMaxTypeBytes {
		return mt
	}
	return e2eDefaultMIMEType
}

// meta returns the metadata envelope of the file named name of plainSize
// bytes.
func (f *e2eFile) meta(name string, plainSize int64) ([]byte, error) {
	safe, err := e2eMetaName(name)
	if err != nil {
		return nil, err
	}
	env, err := encryption.SealE2EFileMeta(f.key, f.header, encryption.E2EFileMeta{Name: safe, Type: e2eMetaType(safe), Size: plainSize})
	if errors.Is(err, encryption.ErrE2ETooLong) {
		return nil, argumentErrorf("the name %q is too long for an end-to-end encrypted file", name)
	}
	return env, err
}

// openMeta returns the content of the metadata envelope env (base64url) of
// the file, with the name made safe.
func (f *e2eFile) openMeta(env string) (encryption.E2EFileMeta, error) {
	raw, err := decodeB64(env)
	if err != nil {
		return encryption.E2EFileMeta{}, err
	}
	m, err := encryption.OpenE2EFileMeta(f.key, f.header, raw)
	if err != nil {
		return m, e2eFailure("the name of the file", err)
	}
	m.Name = security.SanitizeFileName(m.Name)
	return m, nil
}

// comment returns the comment envelope of comment, normalized like the
// comments of the received files first.
func (f *e2eFile) comment(comment string) ([]byte, error) {
	c := normalizeComment(comment)
	if utf8.RuneCountInString(c) > services.MaxCommentLength {
		return nil, argumentErrorf("a comment has at most %d characters", services.MaxCommentLength)
	}
	return encryption.SealE2EComment(f.key, f.header, c)
}

// openComment returns the comment of the comment envelope env (base64url),
// normalized again.
func (f *e2eFile) openComment(env string) (string, error) {
	raw, err := decodeB64(env)
	if err != nil {
		return "", err
	}
	c, err := encryption.OpenE2EComment(f.key, f.header, raw)
	if err != nil {
		return "", e2eFailure("the comment of the file", err)
	}
	return normalizeComment(c), nil
}

// normalizeComment returns s in the stored form of a comment: valid UTF-8
// in NFC, CRLF and CR as LF, without the control characters other than LF
// and without the bidirectional embedding, override and isolate
// characters.
func normalizeComment(s string) string {
	s = norm.NFC.String(strings.ToValidUTF8(s, ""))
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.Map(func(r rune) rune {
		if (unicode.Is(unicode.Cc, r) && r != '\n') || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, s)
}

// sealedCacheSize is the number of sealed chunks that an e2eCiphertext
// keeps, so that the parallel senders read each chunk sealed once.
const sealedCacheSize = 2 * maxParallel

// sealedChunk is a chunk of an e2eCiphertext with its index.
type sealedChunk struct {
	index int64
	data  []byte
}

// errSourceChanged reports a chunk whose plaintext differs from the one
// sealed before under the same nonce: the file changed while it was read.
var errSourceChanged = errors.New("the file changed while it was read")

// e2eCiphertext is the end-to-end ciphertext of plain bytes of a
// plaintext read from src, readable at any offset by several goroutines:
// chunk i of the ciphertext is the sealed chunk i of the plaintext,
// computed when read. A chunk sealed again (read a second time) must have
// the same plaintext, so that its nonce never seals two plaintexts.
type e2eCiphertext struct {
	f      *e2eFile
	src    io.ReaderAt
	plain  int64
	chunks int64
	mu     sync.Mutex
	cache  []sealedChunk
	// sums holds the SHA-256 of the plaintext of each chunk sealed and not
	// released.
	sums map[int64][sha256.Size]byte
}

// ciphertext returns the ciphertext of the plaintext of src of plain
// bytes.
func (f *e2eFile) ciphertext(src io.ReaderAt, plain int64) *e2eCiphertext {
	return &e2eCiphertext{f: f, src: src, plain: plain, chunks: encryption.SHC1ChunkCount(plain, encryption.SHC1ChunkSize),
		sums: map[int64][sha256.Size]byte{}}
}

// Size returns the size of the ciphertext.
func (c *e2eCiphertext) Size() int64 {
	return encryption.SHC1StoredSize(c.plain, encryption.SHC1ChunkSize)
}

// sealed returns the sealed chunk i. A plaintext shorter than declared is
// encryption.ErrInputLength, and a plaintext that differs from the one of
// an earlier seal of the chunk is errSourceChanged: the file changed while
// it was read.
func (c *e2eCiphertext) sealed(i int64) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.cache {
		if s.index == i {
			return s.data, nil
		}
	}
	want := min(int64(encryption.SHC1ChunkSize), c.plain-i*encryption.SHC1ChunkSize)
	plain := make([]byte, want)
	got, err := c.src.ReadAt(plain, i*encryption.SHC1ChunkSize)
	if int64(got) < want {
		if err == nil || errors.Is(err, io.EOF) {
			err = encryption.ErrInputLength
		}
		return nil, err
	}
	sum := sha256.Sum256(plain)
	if prev, ok := c.sums[i]; ok && prev != sum {
		return nil, errSourceChanged
	}
	c.sums[i] = sum
	data := c.f.cipher.SealChunk(nil, plain, i, i == c.chunks-1)
	if len(c.cache) == sealedCacheSize {
		c.cache = c.cache[1:]
	}
	c.cache = append(c.cache, sealedChunk{index: i, data: data})
	return data, nil
}

// release forgets the plaintext sums of the chunks that lie wholly in the
// n bytes of the ciphertext at off, which the server accepted and which are
// not read again.
func (c *e2eCiphertext) release(off, n int64) {
	const sealedSize = encryption.SHC1DoubleChunkSize
	size := c.Size()
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := (off + sealedSize - 1) / sealedSize; i < c.chunks && min((i+1)*sealedSize, size) <= off+n; i++ {
		delete(c.sums, i)
	}
}

// ReadAt reads the ciphertext at off.
func (c *e2eCiphertext) ReadAt(p []byte, off int64) (int, error) {
	const sealedSize = encryption.SHC1DoubleChunkSize
	size := c.Size()
	n := 0
	for n < len(p) && off < size {
		i := off / sealedSize
		data, err := c.sealed(i)
		if err != nil {
			return n, err
		}
		m := copy(p[n:], data[off-i*sealedSize:])
		n += m
		off += int64(m)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// e2eDecrypter writes the plaintext of end-to-end ciphertext of a known
// size to out as the ciphertext arrives, opening each chunk once it is
// complete; the last chunk by size must be the final one.
type e2eDecrypter struct {
	f       *e2eFile
	out     io.Writer
	size    int64
	chunks  int64
	next    int64
	buf     []byte
	plain   []byte
	written int64
}

// decrypter returns the decrypter of ciphertext of size bytes into out; a
// size below one tag is an ExitError with ExitExec.
func (f *e2eFile) decrypter(size int64) (*e2eDecrypter, error) {
	if size < encryption.TagSize {
		return nil, modules.NewExitErrorf(modules.ExitExec, "%s: %v", e2eContentDamaged, encryption.ErrTruncated)
	}
	const sealed = encryption.SHC1DoubleChunkSize
	return &e2eDecrypter{f: f, size: size, chunks: (size + sealed - 1) / sealed, buf: make([]byte, 0, sealed)}, nil
}

// chunkLen returns the ciphertext length of the chunk i.
func (d *e2eDecrypter) chunkLen(i int64) int64 {
	const sealed = encryption.SHC1DoubleChunkSize
	return min(sealed, d.size-i*sealed)
}

// Write takes the next bytes of the ciphertext. A failure to write out is a
// *writeError; a chunk that does not open, and bytes after the last chunk,
// are ExitErrors with ExitExec.
func (d *e2eDecrypter) Write(p []byte) (int, error) {
	taken := 0
	for len(p) > 0 {
		if d.next >= d.chunks {
			return taken, modules.NewExitErrorf(modules.ExitExec, "%s: %v", e2eContentDamaged, encryption.ErrTrailingData)
		}
		want := d.chunkLen(d.next)
		m := min(int64(len(p)), want-int64(len(d.buf)))
		d.buf = append(d.buf, p[:m]...)
		p = p[m:]
		taken += int(m)
		if int64(len(d.buf)) < want {
			continue
		}
		plain, err := d.f.cipher.OpenChunk(d.plain[:0], d.buf, d.next, d.next == d.chunks-1)
		if err != nil {
			return taken, modules.NewExitErrorf(modules.ExitExec, "%s: %v", e2eContentDamaged, err)
		}
		d.plain = plain
		if _, err := d.out.Write(plain); err != nil {
			return taken, &writeError{err: err}
		}
		d.written += int64(len(plain))
		d.next++
		d.buf = d.buf[:0]
	}
	return taken, nil
}

// reset starts the ciphertext again from its beginning.
func (d *e2eDecrypter) reset() {
	d.next, d.written, d.buf = 0, 0, d.buf[:0]
}

// finish checks that every chunk was opened.
func (d *e2eDecrypter) finish() error {
	if d.next != d.chunks {
		return modules.NewExitErrorf(modules.ExitExec, "%s: %v", e2eContentDamaged, encryption.ErrTruncated)
	}
	return nil
}

// keyLink returns the link of a download page with the file key in its
// fragment.
func keyLink(page string, key []byte) string {
	return page + linkKeyPrefix + encryption.EncodeLinkKey(key)
}

// splitKeyLink returns link without its fragment and the file key of a
// fragment #k=<key>; a link without a fragment has a nil key. Another
// fragment, or a key of the wrong form, is an ExitError with ExitArgument.
func splitKeyLink(link string) (string, []byte, error) {
	base, fragment, found := strings.Cut(link, "#")
	if !found {
		return link, nil, nil
	}
	value, ok := strings.CutPrefix(fragment, linkKeyPrefix[1:])
	if !ok {
		return "", nil, argumentErrorf("%s", e2eLinkBadKey)
	}
	key, err := encryption.ParseLinkKey(value)
	if err != nil {
		return "", nil, argumentErrorf("%s", e2eLinkBadKey)
	}
	return base, key, nil
}

// openLinkedFile returns the encryption of the file of a download page
// whose header (base64url) the page gives, with the key of its link; a
// key that does not match is an ExitError with ExitArgument.
func openLinkedFile(key []byte, header *string) (*e2eFile, error) {
	if header == nil {
		return nil, modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
	}
	h, err := decodeB64(*header)
	if err != nil {
		return nil, err
	}
	f, err := openE2EFile(key, h)
	if errors.Is(err, encryption.ErrWrongKey) {
		return nil, argumentErrorf("%s", e2eLinkWrongKey)
	}
	return f, e2eFailure("the file", err)
}
