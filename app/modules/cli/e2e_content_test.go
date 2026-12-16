package cli

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"testing"

	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
)

// cipherBytes returns the whole ciphertext of c, read in pieces of step
// bytes.
func cipherBytes(t *testing.T, c *e2eCiphertext, step int) []byte {
	t.Helper()
	out := make([]byte, 0, c.Size())
	buf := make([]byte, step)
	for off := int64(0); off < c.Size(); {
		n, err := c.ReadAt(buf, off)
		out = append(out, buf[:n]...)
		off += int64(n)
		if err != nil && err != io.EOF {
			t.Fatal(err)
		}
	}
	return out
}

func TestE2ECiphertextRoundTrip(t *testing.T) {
	f, err := newE2EFile()
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, 1, encryption.SHC1ChunkSize - 1, encryption.SHC1ChunkSize, 2*encryption.SHC1ChunkSize + 5} {
		plain := make([]byte, size)
		if _, err := rand.Read(plain); err != nil {
			t.Fatal(err)
		}
		c := f.ciphertext(bytes.NewReader(plain), int64(size))
		if c.Size() != encryption.SHC1StoredSize(int64(size), encryption.SHC1ChunkSize) {
			t.Fatalf("size %d: ciphertext size %d", size, c.Size())
		}
		whole := cipherBytes(t, c, 1<<20)
		if !bytes.Equal(whole, cipherBytes(t, c, 4093)) {
			t.Fatalf("size %d: the ciphertext depends on the reads", size)
		}
		var out bytes.Buffer
		dec, err := f.decrypter(c.Size())
		if err != nil {
			t.Fatal(err)
		}
		dec.out = &out
		for rest := whole; len(rest) > 0; {
			n := min(len(rest), 1000)
			if _, err := dec.Write(rest[:n]); err != nil {
				t.Fatalf("size %d: %v", size, err)
			}
			rest = rest[n:]
		}
		if err := dec.finish(); err != nil || !bytes.Equal(out.Bytes(), plain) || dec.written != int64(size) {
			t.Fatalf("size %d: decrypted %d bytes, %v", size, out.Len(), err)
		}
		dec.reset()
		out.Reset()
		if _, err := dec.Write(whole); err != nil || dec.finish() != nil || !bytes.Equal(out.Bytes(), plain) {
			t.Fatalf("size %d: after reset %v", size, err)
		}
	}
}

// TestE2ECiphertextSealsOnePlaintextPerNonce checks that a chunk read again
// after its plaintext changed is refused instead of sealed under the same
// nonce, and that a released chunk may be sealed anew.
func TestE2ECiphertextSealsOnePlaintextPerNonce(t *testing.T) {
	f, err := newE2EFile()
	if err != nil {
		t.Fatal(err)
	}
	const size = 3*encryption.SHC1ChunkSize + 7
	plain := make([]byte, size)
	c := f.ciphertext(bytes.NewReader(plain), size)
	first := cipherBytes(t, c, 1<<20)
	// The cache holds a few chunks only: changing the plaintext of every
	// chunk and reading again seals them again.
	plain[0], plain[encryption.SHC1ChunkSize+1] = 1, 1
	c.cache = nil
	buf := make([]byte, encryption.SHC1DoubleChunkSize)
	if _, err := c.ReadAt(buf, 0); !errors.Is(err, errSourceChanged) {
		t.Fatalf("read of a changed chunk = %v, want errSourceChanged", err)
	}
	if n, err := c.ReadAt(buf, 2*encryption.SHC1DoubleChunkSize); err != nil || !bytes.Equal(buf[:n], first[2*encryption.SHC1DoubleChunkSize:][:n]) {
		t.Fatalf("read of an unchanged chunk = %d, %v", n, err)
	}
	c.release(0, encryption.SHC1DoubleChunkSize)
	if _, ok := c.sums[0]; ok {
		t.Error("the released chunk keeps its sum")
	}
	if _, ok := c.sums[1]; !ok {
		t.Error("a chunk outside the released bytes lost its sum")
	}
	c.release(encryption.SHC1DoubleChunkSize, c.Size()-encryption.SHC1DoubleChunkSize)
	if len(c.sums) != 0 {
		t.Errorf("sums after releasing everything = %d", len(c.sums))
	}
}

func TestE2EDecrypterRejects(t *testing.T) {
	f, err := newE2EFile()
	if err != nil {
		t.Fatal(err)
	}
	plain := bytes.Repeat([]byte("x"), encryption.SHC1ChunkSize+10)
	c := f.ciphertext(bytes.NewReader(plain), int64(len(plain)))
	whole := cipherBytes(t, c, 1<<20)
	decrypt := func(data []byte, size int64) error {
		dec, err := f.decrypter(size)
		if err != nil {
			return err
		}
		dec.out = io.Discard
		if _, err := dec.Write(data); err != nil {
			return err
		}
		return dec.finish()
	}
	changed := bytes.Clone(whole)
	changed[10] ^= 1
	for name, err := range map[string]error{
		"changed":   decrypt(changed, c.Size()),
		"truncated": decrypt(whole[:len(whole)-1], c.Size()),
		"trailing":  decrypt(append(bytes.Clone(whole), 0), c.Size()),
		"cut":       decrypt(whole[:encryption.SHC1DoubleChunkSize], encryption.SHC1DoubleChunkSize),
		"tiny":      decrypt(nil, 3),
	} {
		if modules.ExitCodeOf(err) != modules.ExitExec {
			t.Errorf("%s = %v, want ExitExec", name, err)
		}
	}
	other, err := newE2EFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openE2EFile(other.key, f.header); err == nil {
		t.Error("another key opened the file")
	}
	short := f.ciphertext(bytes.NewReader(plain[:5]), int64(len(plain)))
	if _, err := short.ReadAt(make([]byte, 100), 0); err == nil {
		t.Error("a shorter file was encrypted")
	}
}

func TestE2EMetaAndComment(t *testing.T) {
	f, err := newE2EFile()
	if err != nil {
		t.Fatal(err)
	}
	meta, err := f.meta("report\u202e.pdf", 42)
	if err != nil {
		t.Fatal(err)
	}
	m, err := f.openMeta(encodeB64(meta))
	if err != nil || m.Name != "report.pdf" || m.Type != "application/pdf" || m.Size != 42 {
		t.Fatalf("meta = %+v %v", m, err)
	}
	if _, err := f.meta(strings.Repeat("a", 300), 1); err != nil {
		t.Errorf("a long name is cut like the stored names: %v", err)
	}
	if got := e2eMetaType("data.unknownext"); got != e2eDefaultMIMEType {
		t.Errorf("type of an unknown extension = %q", got)
	}
	note, err := f.comment("one\r\ntwo\u2066\x00")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := f.openComment(encodeB64(note)); err != nil || c != "one\ntwo" {
		t.Errorf("comment = %q %v", c, err)
	}
	if _, err := f.comment(strings.Repeat("a", 1001)); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("long comment = %v", err)
	}
	other, err := newE2EFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.openMeta(encodeB64(meta)); modules.ExitCodeOf(err) != modules.ExitExec {
		t.Errorf("meta of another file = %v", err)
	}
}

func TestKeyLink(t *testing.T) {
	key := bytes.Repeat([]byte{7}, encryption.E2EFileKeySize)
	page := "https://files.example.org/s/" + linkToken
	link := keyLink(page, key)
	base, got, err := splitKeyLink(link)
	if err != nil || base != page || !bytes.Equal(got, key) {
		t.Fatalf("split %s = %s %x %v", link, base, got, err)
	}
	if base, got, err := splitKeyLink(page); err != nil || base != page || got != nil {
		t.Errorf("link without a key = %s %x %v", base, got, err)
	}
	for _, bad := range []string{page + "#k=short", page + "#top", link[:len(link)-1]} {
		if _, _, err := splitKeyLink(bad); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("%s = %v", bad, err)
		}
	}
	f, err := newE2EFile()
	if err != nil {
		t.Fatal(err)
	}
	header := encodeB64(f.header)
	if _, err := openLinkedFile(f.key, &header); err != nil {
		t.Errorf("own key = %v", err)
	}
	if _, err := openLinkedFile(key, &header); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("wrong key = %v", err)
	}
}
