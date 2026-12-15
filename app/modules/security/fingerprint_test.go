package security

import "testing"

func TestKeyFingerprint(t *testing.T) {
	// The expected values are the SHA-256 digests computed by another
	// implementation.
	for _, c := range []struct {
		key  []byte
		want string
	}{
		{nil, "e3b0 c442 98fc 1c14 9afb"},
		{append([]byte{4}, make([]byte, 64)...), "59ef 1a5a 00f3 5b1a 722d"},
	} {
		if got := KeyFingerprint(c.key); got != c.want {
			t.Errorf("KeyFingerprint(%x) = %q, want %q", c.key, got, c.want)
		}
	}
}
