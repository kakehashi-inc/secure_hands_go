package encryption

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

// shc1Vectors is the content of testdata/shc1_vectors.json.
type shc1Vectors struct {
	Valid []struct {
		Name           string `json:"name"`
		FileKeyHex     string `json:"file_key_hex"`
		SaltHex        string `json:"salt_hex"`
		NoncePrefixHex string `json:"nonce_prefix_hex"`
		ChunkSize      int64  `json:"chunk_size"`
		Flags          byte   `json:"flags"`
		Plaintext      struct {
			Hex          *string `json:"hex"`
			Pattern      string  `json:"pattern"`
			Length       int     `json:"length"`
			CiphertextOf string  `json:"ciphertext_of"`
		} `json:"plaintext"`
		HeaderHex           string `json:"header_hex"`
		CiphertextLength    int64  `json:"ciphertext_length"`
		CiphertextSHA256Hex string `json:"ciphertext_sha256_hex"`
		CiphertextHex       string `json:"ciphertext_hex"`
	} `json:"valid"`
	Double []struct {
		Name   string `json:"name"`
		E2E    string `json:"e2e"`
		Server string `json:"server"`
	} `json:"double"`
	Invalid []struct {
		Name        string `json:"name"`
		Base        string `json:"base"`
		Mutation    string `json:"mutation"`
		ExpectError string `json:"expect_error"`
	} `json:"invalid"`
}

// shc1Stream is a valid vector built by the Go code.
type shc1Stream struct {
	key, header, plaintext, ciphertext []byte
}

// loadSHC1Vectors reads testdata/shc1_vectors.json and encrypts every valid
// vector with the Go code, checking the header and the ciphertext against
// the vector.
func loadSHC1Vectors(t *testing.T) (shc1Vectors, map[string]shc1Stream) {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/shc1_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v shc1Vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	streams := map[string]shc1Stream{}
	for _, e := range v.Valid {
		var plain []byte
		switch {
		case e.Plaintext.Hex != nil:
			plain = unhex(t, *e.Plaintext.Hex)
		case e.Plaintext.Pattern == "i%251":
			plain = patternBytes(e.Plaintext.Length)
		case e.Plaintext.CiphertextOf != "":
			plain = streams[e.Plaintext.CiphertextOf].ciphertext
		default:
			t.Fatalf("%s: unknown plaintext form", e.Name)
		}
		key := unhex(t, e.FileKeyHex)
		h, err := newSHC1Header(key, e.Flags, e.ChunkSize, unhex(t, e.SaltHex), unhex(t, e.NoncePrefixHex))
		if err != nil {
			t.Fatalf("%s: header: %v", e.Name, err)
		}
		if hex.EncodeToString(h.Bytes()) != e.HeaderHex {
			t.Fatalf("%s: header %x, want %s", e.Name, h.Bytes(), e.HeaderHex)
		}
		ct := encryptAll(t, key, h.Bytes(), plain)
		sum := sha256.Sum256(ct)
		if int64(len(ct)) != e.CiphertextLength || hex.EncodeToString(sum[:]) != e.CiphertextSHA256Hex ||
			(e.CiphertextHex != "" && hex.EncodeToString(ct) != e.CiphertextHex) {
			t.Fatalf("%s: ciphertext of %d bytes and SHA-256 %x differ from the vector", e.Name, len(ct), sum)
		}
		if SHC1StoredSize(int64(len(plain)), e.ChunkSize) != e.CiphertextLength {
			t.Errorf("%s: SHC1StoredSize = %d", e.Name, SHC1StoredSize(int64(len(plain)), e.ChunkSize))
		}
		streams[e.Name] = shc1Stream{key: key, header: h.Bytes(), plaintext: plain, ciphertext: ct}
	}
	return v, streams
}

// patternBytes returns length bytes where byte i is i mod 251.
func patternBytes(length int) []byte {
	b := make([]byte, length)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// encryptAll returns the whole ciphertext of plain.
func encryptAll(t *testing.T, key, header, plain []byte) []byte {
	t.Helper()
	c, err := NewSHC1Cipher(header, key)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.EncryptChunks(bytes.NewReader(plain), int64(len(plain)), 0, int64(len(plain)))
	if err != nil {
		t.Fatal(err)
	}
	ct, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return ct
}

// mutate applies a vector mutation to a copy of s and returns the key, the
// header and the ciphertext to decrypt.
func mutate(t *testing.T, s shc1Stream, mutation string) ([]byte, []byte, []byte) {
	t.Helper()
	key, header, ct := bytes.Clone(s.key), bytes.Clone(s.header), bytes.Clone(s.ciphertext)
	kind, arg, _ := strings.Cut(mutation, ":")
	atoi := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	switch kind {
	case "flip":
		ct[atoi(arg)] ^= 0x01
	case "truncate":
		ct = ct[:atoi(arg)]
	case "append":
		ct = append(ct, unhex(t, arg)...)
	case "swap":
		a, b, _ := strings.Cut(arg, ",")
		h, err := ParseSHC1Header(header)
		if err != nil {
			t.Fatal(err)
		}
		size := int(h.ChunkSize() + TagSize)
		i, j := atoi(a)*size, atoi(b)*size
		tmp := bytes.Clone(ct[i : i+size])
		copy(ct[i:i+size], ct[j:j+size])
		copy(ct[j:j+size], tmp)
	case "wrong_key":
		key[0] ^= 0x01
	case "header_set":
		off, val, _ := strings.Cut(arg, ":")
		header[atoi(off)] = unhex(t, val)[0]
	default:
		t.Fatalf("unknown mutation %s", mutation)
	}
	return key, header, ct
}

// streamKind returns the failure kind of err, or "" for none.
func streamKind(err error) string {
	var se StreamError
	if errors.As(err, &se) {
		return string(se)
	}
	if err != nil {
		return "other: " + err.Error()
	}
	return ""
}

func TestSHC1VectorsValid(t *testing.T) {
	v, streams := loadSHC1Vectors(t)
	if len(v.Valid) == 0 || len(v.Invalid) == 0 || len(v.Double) == 0 {
		t.Fatal("the vectors are empty")
	}
	lengths := map[int]bool{}
	for name, s := range streams {
		lengths[len(s.plaintext)] = true
		c, err := NewSHC1Cipher(s.header, s.key)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		n, err := c.DecryptStream(&out, bytes.NewReader(s.ciphertext), int64(len(s.ciphertext)))
		if err != nil || n != int64(len(s.plaintext)) || !bytes.Equal(out.Bytes(), s.plaintext) {
			t.Errorf("%s: DecryptStream = %d, %v", name, n, err)
		}
		r, err := NewSHC1Reader(c, bytes.NewReader(s.ciphertext), int64(len(s.ciphertext)), int64(len(s.plaintext)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, s.plaintext) {
			t.Errorf("%s: SHC1Reader read %d bytes, %v", name, len(got), err)
		}
	}
	for _, n := range []int{0, 1, 65535, 65536, 65537, 131072, 3*65536 + 5} {
		if !lengths[n] {
			t.Errorf("no vector has a plaintext of %d bytes", n)
		}
	}
}

func TestSHC1VectorsInvalid(t *testing.T) {
	v, streams := loadSHC1Vectors(t)
	for _, e := range v.Invalid {
		key, header, ct := mutate(t, streams[e.Base], e.Mutation)
		c, err := NewSHC1Cipher(header, key)
		if err == nil {
			_, err = c.DecryptStream(io.Discard, bytes.NewReader(ct), int64(len(ct)))
		}
		if got := streamKind(err); got != e.ExpectError {
			t.Errorf("%s (%s): %s, want %s", e.Name, e.Mutation, got, e.ExpectError)
		}
	}
}

// TestSHC1ReaderDetects checks the reader of a known plaintext size on the
// same mutations: a changed length is size_mismatch before anything is
// read, and the other changes fail as for the stream.
func TestSHC1ReaderDetects(t *testing.T) {
	v, streams := loadSHC1Vectors(t)
	for _, e := range v.Invalid {
		s := streams[e.Base]
		key, header, ct := mutate(t, s, e.Mutation)
		want := e.ExpectError
		if h, err := ParseSHC1Header(header); err == nil &&
			int64(len(ct)) != SHC1StoredSize(int64(len(s.plaintext)), h.ChunkSize()) {
			want = string(ErrSizeMismatch)
		}
		c, err := NewSHC1Cipher(header, key)
		if err == nil {
			var r *SHC1Reader
			r, err = NewSHC1Reader(c, bytes.NewReader(ct), int64(len(ct)), int64(len(s.plaintext)))
			if err == nil {
				var failed []int64
				r.OnFailure = func(chunk int64, _ error) { failed = append(failed, chunk) }
				_, err = io.Copy(io.Discard, r)
				if err != nil && len(failed) != 1 {
					t.Errorf("%s: OnFailure calls %v", e.Name, failed)
				}
			}
		}
		if got := streamKind(err); got != want {
			t.Errorf("%s (%s): reader %s, want %s", e.Name, e.Mutation, got, want)
		}
	}
}

func TestSHC1Double(t *testing.T) {
	v, streams := loadSHC1Vectors(t)
	for _, d := range v.Double {
		e2e, server := streams[d.E2E], streams[d.Server]
		eh, _ := ParseSHC1Header(e2e.header)
		sh, _ := ParseSHC1Header(server.header)
		if eh.Layer() != LayerE2E || eh.ChunkSize() != SHC1ChunkSize ||
			sh.Layer() != LayerServer || sh.ChunkSize() != SHC1DoubleChunkSize {
			t.Fatalf("%s: layers %d/%d chunk sizes %d/%d", d.Name, eh.Layer(), sh.Layer(), eh.ChunkSize(), sh.ChunkSize())
		}
		sc, err := NewSHC1Cipher(server.header, server.key)
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewSHC1Reader(sc, bytes.NewReader(server.ciphertext), int64(len(server.ciphertext)), int64(len(e2e.ciphertext)))
		if err != nil {
			t.Fatal(err)
		}
		inner, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(inner, e2e.ciphertext) {
			t.Fatalf("%s: server layer: %v", d.Name, err)
		}
		ec, err := NewSHC1Cipher(e2e.header, e2e.key)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := ec.DecryptStream(&out, bytes.NewReader(inner), int64(len(inner))); err != nil ||
			!bytes.Equal(out.Bytes(), e2e.plaintext) {
			t.Fatalf("%s: end-to-end layer: %v", d.Name, err)
		}
		// The end-to-end chunk j is exactly the server chunk j.
		for j := int64(0); j*SHC1DoubleChunkSize < int64(len(inner)); j++ {
			piece := make([]byte, min(SHC1DoubleChunkSize, int64(len(inner))-j*SHC1DoubleChunkSize))
			if _, err := r.ReadAt(piece, j*SHC1DoubleChunkSize); err != nil && !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			last := (j+1)*SHC1DoubleChunkSize >= int64(len(inner))
			if _, err := ec.OpenChunk(nil, piece, j, last); err != nil {
				t.Errorf("%s: server chunk %d is not the end-to-end chunk %d: %v", d.Name, j, j, err)
			}
		}
	}
}

// TestSHC1DoubleRoundTrip encrypts random content in both layers and reads
// it back.
func TestSHC1DoubleRoundTrip(t *testing.T) {
	for _, size := range []int{0, 1, 65535, 65536, 200000} {
		plain := randomBytes(t, size)
		ek, sk := randomBytes(t, KeySize), randomBytes(t, KeySize)
		eh, err := NewSHC1Header(ek, LayerE2E, SHC1ChunkSize)
		if err != nil {
			t.Fatal(err)
		}
		sh, err := NewSHC1Header(sk, LayerServer, SHC1DoubleChunkSize)
		if err != nil {
			t.Fatal(err)
		}
		inner := encryptAll(t, ek, eh.Bytes(), plain)
		outer := encryptAll(t, sk, sh.Bytes(), inner)
		if int64(len(outer)) != SHC1StoredSize(SHC1StoredSize(int64(size), SHC1ChunkSize), SHC1DoubleChunkSize) {
			t.Errorf("%d: stored %d bytes", size, len(outer))
		}
		sc, _ := NewSHC1Cipher(sh.Bytes(), sk)
		ec, _ := NewSHC1Cipher(eh.Bytes(), ek)
		var mid, out bytes.Buffer
		if _, err := sc.DecryptStream(&mid, bytes.NewReader(outer), int64(len(outer))); err != nil {
			t.Fatal(err)
		}
		if _, err := ec.DecryptStream(&out, &mid, int64(len(inner))); err != nil || !bytes.Equal(out.Bytes(), plain) {
			t.Errorf("%d: round trip: %v", size, err)
		}
	}
}

// randomBytes returns n random bytes.
func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// randomInt returns a random number in [0, n).
func randomInt(t *testing.T, n int64) int64 {
	t.Helper()
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		t.Fatal(err)
	}
	return v.Int64()
}

// TestSHC1RandomRanges reads random ranges through the reader and through
// a section of it, as the delivery does, and compares them with the
// plaintext.
func TestSHC1RandomRanges(t *testing.T) {
	key := randomBytes(t, KeySize)
	for _, size := range []int64{1, 65536, 3*65536 + 5, 1 << 20} {
		plain := randomBytes(t, int(size))
		h, err := NewSHC1Header(key, LayerServer, SHC1ChunkSize)
		if err != nil {
			t.Fatal(err)
		}
		ct := encryptAll(t, key, h.Bytes(), plain)
		c, _ := NewSHC1Cipher(h.Bytes(), key)
		r, err := NewSHC1Reader(c, bytes.NewReader(ct), int64(len(ct)), size)
		if err != nil {
			t.Fatal(err)
		}
		for range 200 {
			start := randomInt(t, size)
			end := start + randomInt(t, size-start)
			got, err := io.ReadAll(io.NewSectionReader(r, start, end-start+1))
			if err != nil || !bytes.Equal(got, plain[start:end+1]) {
				t.Fatalf("%d: range %d-%d: %v", size, start, end, err)
			}
			if err := r.Check(start); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.Seek(size-1, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if b, err := io.ReadAll(r); err != nil || !bytes.Equal(b, plain[size-1:]) {
			t.Errorf("%d: Seek and Read: %v", size, err)
		}
		if n, err := r.ReadAt(make([]byte, 1), size); n != 0 || err != io.EOF {
			t.Errorf("%d: ReadAt at the end = %d, %v", size, n, err)
		}
	}
}

// TestSHC1EncryptChunks checks that parts encrypted separately, as the
// chunks of an upload are, make the ciphertext of the whole, and that a
// part of the wrong length fails.
func TestSHC1EncryptChunks(t *testing.T) {
	key := randomBytes(t, KeySize)
	h, err := NewSHC1Header(key, LayerServer, SHC1ChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := NewSHC1Cipher(h.Bytes(), key)
	const part = 2 * SHC1ChunkSize
	for _, size := range []int64{0, 1, part, part + 1, 5*part - 3} {
		plain := randomBytes(t, int(size))
		whole := encryptAll(t, key, h.Bytes(), plain)
		var joined []byte
		for off := int64(0); off < size || (size == 0 && off == 0); off += part {
			n := min(part, size-off)
			r, err := c.EncryptChunks(bytes.NewReader(plain[off:off+n]), size, off/SHC1ChunkSize, n)
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			joined = append(joined, b...)
			if size == 0 {
				break
			}
		}
		if !bytes.Equal(joined, whole) {
			t.Errorf("%d: the parts differ from the whole", size)
		}
	}
	plain := randomBytes(t, part+10)
	for _, in := range [][]byte{plain[:part-1], plain[:part+1]} {
		r, err := c.EncryptChunks(bytes.NewReader(in), part+10, 0, part)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(r); !errors.Is(err, ErrInputLength) {
			t.Errorf("input of %d bytes: %v", len(in), err)
		}
	}
	if _, err := c.EncryptChunks(bytes.NewReader(plain), part+10, 0, part-1); err == nil {
		t.Error("a part that does not end at a chunk boundary was accepted")
	}
}

func TestSHC1HeaderChecks(t *testing.T) {
	key := randomBytes(t, KeySize)
	if _, err := NewSHC1Header(key, 2, SHC1ChunkSize); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("layer 2: %v", err)
	}
	if _, err := NewSHC1Header(key, LayerServer, 4096); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("chunk size 4096: %v", err)
	}
	h, err := NewSHC1Header(key, LayerServer, SHC1ChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := NewSHC1Header(key, LayerServer, SHC1ChunkSize)
	if bytes.Equal(h.Bytes()[12:32], other.Bytes()[12:32]) {
		t.Error("two headers share their salt and nonce prefix")
	}
	if _, err := ParseSHC1Header(h.Bytes()[:63]); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("63 bytes: %v", err)
	}
	if _, err := NewSHC1Cipher(h.Bytes(), randomBytes(t, KeySize)); !errors.Is(err, ErrWrongKey) {
		t.Errorf("another key: %v", err)
	}
}
