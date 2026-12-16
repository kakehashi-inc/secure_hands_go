package security

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// testArgon2 keeps the hashes of the tests cheap.
var testArgon2 = Argon2Params{Memory: 64, Time: 1, Threads: 1}

func TestNormalizePassword(t *testing.T) {
	for _, tc := range []struct {
		name, in, want, rule string
	}{
		{"ascii", "correct horse", "correct horse", ""},
		{"spaces kept", " pass word ", " pass word ", ""},
		{"full-width", "\uff30\uff41\uff53\uff53", "Pass", ""},
		{"ligature", "\ufb01le", "file", ""},
		{"composed", "e\u0301", "\u00e9", ""},
		{"tab", "pass\tword", "", PasswordInvalidFormat},
		{"newline", "password\n", "", PasswordInvalidFormat},
		{"delete", "pass\x7fword", "", PasswordInvalidFormat},
		{"C1", "pass\u0085word", "", PasswordInvalidFormat},
		{"invalid UTF-8", "pass\xffword", "", PasswordInvalidFormat},
		{"1024 bytes", strings.Repeat("a", MaxPasswordInputBytes), strings.Repeat("a", MaxPasswordInputBytes), ""},
		{"1025 bytes", strings.Repeat("a", MaxPasswordInputBytes+1), "", PasswordTooLong},
	} {
		got, err := NormalizePassword(tc.in)
		var rule *PasswordRuleError
		switch {
		case tc.rule == "" && (err != nil || got != tc.want):
			t.Errorf("%s: %q %v, want %q", tc.name, got, err, tc.want)
		case tc.rule != "" && (!errors.As(err, &rule) || rule.Rule != tc.rule):
			t.Errorf("%s: %v, want %s", tc.name, err, tc.rule)
		}
	}
	if _, err := NormalizePassword(strings.Repeat("a", MaxPasswordInputBytes+1)); err.(*PasswordRuleError).Limit != MaxPasswordLength {
		t.Errorf("too long limit: %v", err)
	}
}

func TestCheckPasswords(t *testing.T) {
	for _, tc := range []struct {
		name, pw string
		min      int
		email    string
		rule     string
		limit    int
	}{
		{"fine", "correct horse battery", 12, "alice@example.org", "", 0},
		{"short", "short", 12, "alice@example.org", PasswordTooShort, 12},
		{"minimum by code points", strings.Repeat("\u3042\u3044", 4), 8, "a@b.c", "", 0},
		{"too long", strings.Repeat("ab", 129), 8, "a@b.c", PasswordTooLong, 256},
		{"at most", strings.Repeat("ab", 128), 8, "a@b.c", "", 0},
		{"one character", strings.Repeat("x", 20), 12, "a@b.c", PasswordNotAllowed, 0},
		{"one multibyte character", strings.Repeat("\u3042", 20), 12, "a@b.c", PasswordNotAllowed, 0},
		{"local part", "my-Alice-password", 12, "alice@example.org", PasswordNotAllowed, 0},
		{"short local part", "my-bob-password!", 12, "bob@example.org", "", 0},
		{"local part with plus", "x.y+tag-secret-word", 12, "x.y+tag@example.org", PasswordNotAllowed, 0},
	} {
		err := CheckUserPassword(tc.pw, tc.min, tc.email)
		var rule *PasswordRuleError
		switch {
		case tc.rule == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.rule != "" && (!errors.As(err, &rule) || rule.Rule != tc.rule || rule.Limit != tc.limit):
			t.Errorf("%s: %v, want %s %d", tc.name, err, tc.rule, tc.limit)
		}
	}
	for _, tc := range []struct {
		pw   string
		rule string
	}{
		{"1234567", PasswordTooShort},
		{"12345678", ""},
		{"aaaaaaaa", ""},
		{strings.Repeat("a", 257), PasswordTooLong},
	} {
		err := CheckPublicPassword(tc.pw)
		var rule *PasswordRuleError
		if (tc.rule == "") != (err == nil) || (err != nil && (!errors.As(err, &rule) || rule.Rule != tc.rule)) {
			t.Errorf("CheckPublicPassword(%q): %v, want %q", tc.pw, err, tc.rule)
		}
	}
}

func TestArgon2Hashes(t *testing.T) {
	ctx := context.Background()
	pool := NewPasswordPool(testArgon2, 2, time.Second)
	h, err := pool.Hash(ctx, "secret password")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=64,t=1,p=1$") || len(strings.Split(h, "$")) != 6 || !validHash(h) {
		t.Fatalf("hash %q", h)
	}
	if ok, rehash, err := pool.Verify(ctx, "secret password", h); !ok || rehash || err != nil {
		t.Errorf("verify: %v %v %v", ok, rehash, err)
	}
	if ok, _, _ := pool.Verify(ctx, "secret Password", h); ok {
		t.Error("a wrong password matched")
	}

	// The parameters written in the hash are used; other parameters ask
	// for a new hash.
	other := NewPasswordPool(Argon2Params{Memory: 128, Time: 2, Threads: 2}, 1, time.Second)
	if ok, rehash, _ := other.Verify(ctx, "secret password", h); !ok || !rehash {
		t.Errorf("verify with other parameters: %v %v", ok, rehash)
	}

	// Hashes of the real parameters have the PHC form of the specification.
	enc := argon2Hash{params: UserArgon2, salt: make([]byte, 16), key: make([]byte, 32)}.encode()
	if enc != "$argon2id$v=19$m=65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" {
		t.Errorf("encode: %q", enc)
	}
	if PublicArgon2 != (Argon2Params{Memory: 19456, Time: 2, Threads: 1}) {
		t.Errorf("public parameters: %+v", PublicArgon2)
	}

	salt := "AAAAAAAAAAAAAAAAAAAAAA"
	key := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	for _, tc := range []struct {
		name, hash string
		ok         bool
	}{
		{"valid", "$argon2id$v=19$m=65536,t=3,p=4$" + salt + "$" + key, true},
		{"bounds", "$argon2id$v=19$m=1048576,t=10,p=16$" + salt + "$" + key, true},
		{"argon2i", "$argon2i$v=19$m=65536,t=3,p=4$" + salt + "$" + key, false},
		{"version 16", "$argon2id$v=16$m=65536,t=3,p=4$" + salt + "$" + key, false},
		{"no version", "$argon2id$m=65536,t=3,p=4$" + salt + "$" + key, false},
		{"memory too large", "$argon2id$v=19$m=1048577,t=3,p=4$" + salt + "$" + key, false},
		{"memory too small", "$argon2id$v=19$m=7,t=1,p=1$" + salt + "$" + key, false},
		{"memory below 8 per lane", "$argon2id$v=19$m=16,t=1,p=4$" + salt + "$" + key, false},
		{"time 0", "$argon2id$v=19$m=65536,t=0,p=4$" + salt + "$" + key, false},
		{"time 11", "$argon2id$v=19$m=65536,t=11,p=4$" + salt + "$" + key, false},
		{"threads 17", "$argon2id$v=19$m=65536,t=3,p=17$" + salt + "$" + key, false},
		{"leading zero", "$argon2id$v=19$m=065536,t=3,p=4$" + salt + "$" + key, false},
		{"order", "$argon2id$v=19$t=3,m=65536,p=4$" + salt + "$" + key, false},
		{"padding", "$argon2id$v=19$m=65536,t=3,p=4$" + salt + "==$" + key, false},
		{"line break", "$argon2id$v=19$m=65536,t=3,p=4$" + salt[:8] + "\n" + salt[8:] + "$" + key, false},
		{"short salt", "$argon2id$v=19$m=65536,t=3,p=4$AAAA$" + key, false},
		{"short hash", "$argon2id$v=19$m=65536,t=3,p=4$" + salt + "$AAAA", false},
		{"extra part", "$argon2id$v=19$m=65536,t=3,p=4$" + salt + "$" + key + "$", false},
		{"empty", "", false},
		{"legacy", "$sh-legacy-sha1-scrypt$v=1$ln=15,r=8,p=3$" + salt + "$" + key, false},
	} {
		if got := validHash(tc.hash); got != tc.ok {
			t.Errorf("%s: valid = %v", tc.name, got)
		}
	}
	if ok, _, _ := pool.Verify(ctx, "x", "$argon2id$v=19$m=65536,t=11,p=4$"+salt+"$"+key); ok {
		t.Error("an out-of-bounds hash matched")
	}
}

// validHash reports whether s is a valid Argon2id PHC string.
func validHash(s string) bool {
	_, err := parseArgon2Hash(s)
	return err == nil
}

func TestPasswordSlots(t *testing.T) {
	ctx := context.Background()
	pool := NewPasswordPool(testArgon2, 1, 50*time.Millisecond)

	// One slot taken: a waiter gives up after the wait.
	first, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := pool.Acquire(ctx); !errors.Is(err, ErrPasswordBusy) || time.Since(start) < 50*time.Millisecond {
		t.Errorf("busy: %v after %v", err, time.Since(start))
	}

	// Two waiters may wait; a third fails at once.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	slow := NewPasswordPool(testArgon2, 1, 5*time.Second)
	held, err := slow.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		wg.Go(func() {
			l, err := slow.Acquire(ctx)
			if err == nil {
				l.Release()
			}
			results <- err
		})
	}
	waitFor(t, func() bool {
		slow.mu.Lock()
		defer slow.mu.Unlock()
		return slow.waiting == 2
	})
	start = time.Now()
	if _, err := slow.Acquire(ctx); !errors.Is(err, ErrPasswordBusy) || time.Since(start) > time.Second {
		t.Errorf("third waiter: %v after %v", err, time.Since(start))
	}
	held.Release()
	held.Release() // a second release does nothing
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Errorf("waiter: %v", err)
		}
	}

	// A cancelled context stops the wait.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := pool.Acquire(cctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	first.Release()
	l, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	// The dummy verification never matches and runs under the lease.
	l.VerifyDummy("")
	l.VerifyDummy("password")
	if pool.dummy.params != testArgon2 || len(pool.dummy.salt) != 16 {
		t.Errorf("dummy: %+v", pool.dummy)
	}
	l.Release()
	if err := pool.VerifyDummy(ctx, "x"); err != nil {
		t.Error(err)
	}
	if UserPasswords.Params() != UserArgon2 || cap(UserPasswords.slots) != 2 || UserPasswords.maxWaiting != 4 ||
		cap(PublicPasswords.slots) != 4 || PublicPasswords.wait != 3*time.Second {
		t.Error("the pools of the process do not have the specified sizes")
	}
}

// waitFor polls cond for up to five seconds.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(time.Millisecond)
	}
}
