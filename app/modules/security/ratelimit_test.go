package security

import (
	"net/netip"
	"strconv"
	"testing"
	"time"
)

func TestIPKey(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"192.0.2.1", "192.0.2.1"},
		{"::ffff:192.0.2.1", "192.0.2.1"},
		{"2001:db8:1:2:3:4:5:6", "2001:db8:1:2::/64"},
		{"2001:db8:1:2::9", "2001:db8:1:2::/64"},
		{"fe80::1%eth0", "fe80::/64"},
		{"::1", "::/64"},
	} {
		if got := IPKey(netip.MustParseAddr(tc.in)); got != tc.want {
			t.Errorf("IPKey(%s) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	for d, want := range map[time.Duration]int{
		0: 1, time.Millisecond: 1, time.Second: 1, time.Second + time.Nanosecond: 2, 90 * time.Second: 90,
	} {
		if got := RetryAfterSeconds(d); got != want {
			t.Errorf("RetryAfterSeconds(%v) = %d, want %d", d, got, want)
		}
	}
}

func TestWindowLimiterUntilWindowEnd(t *testing.T) {
	l := NewWindowLimiter(100)
	rule := WindowRule{Max: 3, Window: 15 * time.Minute}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 3 {
		if d := l.Blocked("k", t0, rule); d != 0 {
			t.Fatalf("blocked before failure %d", i+1)
		}
		started := l.Add("k", t0.Add(time.Duration(i)*time.Minute), rule)
		if started != (i == 2) {
			t.Errorf("failure %d: started %v", i+1, started)
		}
	}
	// Blocked until the end of the window that started with the first
	// failure.
	if d := l.Blocked("k", t0.Add(5*time.Minute), rule); d != 10*time.Minute {
		t.Errorf("blocked for %v", d)
	}
	if d := l.Blocked("other", t0.Add(5*time.Minute), rule); d != 0 {
		t.Errorf("other key blocked for %v", d)
	}
	if d := l.Blocked("k", t0.Add(15*time.Minute), rule); d != 0 {
		t.Errorf("blocked after the window: %v", d)
	}
	// A new window starts after the old one.
	if l.Add("k", t0.Add(16*time.Minute), rule) {
		t.Error("a new window started blocked")
	}
	if !l.Clear("k") || l.Clear("k") {
		t.Error("Clear")
	}
	if d := l.Blocked("k", t0.Add(16*time.Minute), rule); d != 0 {
		t.Errorf("blocked after Clear: %v", d)
	}
}

func TestWindowLimiterBlock(t *testing.T) {
	l := NewWindowLimiter(100)
	rule := WindowRule{Max: APIKeyFailureLimit, Window: APIKeyFailureWindow, Block: APIKeyFailureBlock}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range APIKeyFailureLimit - 1 {
		l.Add("ip", t0.Add(time.Duration(i)*time.Second), rule)
	}
	if d := l.Blocked("ip", t0.Add(30*time.Second), rule); d != 0 {
		t.Fatalf("blocked after %d failures", APIKeyFailureLimit-1)
	}
	last := t0.Add(40 * time.Second)
	if !l.Add("ip", last, rule) {
		t.Fatal("the last failure did not block")
	}
	if d := l.Blocked("ip", last.Add(time.Minute), rule); d != 9*time.Minute {
		t.Errorf("blocked for %v", d)
	}
	if d := l.Blocked("ip", last.Add(APIKeyFailureBlock), rule); d != 0 {
		t.Errorf("blocked after the block: %v", d)
	}
	// Failures spread over windows do not block.
	for i := range 3 * APIKeyFailureLimit {
		if l.Add("slow", t0.Add(time.Duration(i)*4*time.Second), rule) {
			t.Fatalf("blocked at failure %d", i+1)
		}
	}
}

func TestWindowLimiterAllow(t *testing.T) {
	l := NewWindowLimiter(100)
	rule := WindowRule{Max: LookupLimit, Window: LookupWindow}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range LookupLimit {
		if d, _ := l.Allow("user", t0.Add(time.Duration(i)*time.Second), rule); d != 0 {
			t.Fatalf("call %d refused", i+1)
		}
	}
	if d, _ := l.Allow("user", t0.Add(40*time.Second), rule); d != 20*time.Second {
		t.Errorf("call %d: %v", LookupLimit+1, d)
	}
	if d, _ := l.Allow("user", t0.Add(time.Minute), rule); d != 0 {
		t.Errorf("after the window: %v", d)
	}
}

func TestWindowLimiterCapacity(t *testing.T) {
	l := NewWindowLimiter(3)
	rule := WindowRule{Max: 1, Window: time.Hour}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 3 {
		l.Add("k"+strconv.Itoa(i), t0, rule)
	}
	l.Blocked("k0", t0, rule) // k0 becomes the most recently used
	l.Add("k3", t0, rule)
	if l.Len() != 3 || l.Blocked("k1", t0, rule) != 0 || l.Blocked("k0", t0, rule) == 0 {
		t.Errorf("the least recently used record was not replaced: %d", l.Len())
	}

	// Expired records are dropped from the least recently used end when
	// the limiter is used.
	l2 := NewWindowLimiter(100)
	for i := range 10 {
		l2.Add("k"+strconv.Itoa(i), t0, rule)
	}
	later := t0.Add(2 * time.Hour)
	for range 5 {
		l2.Blocked("x", later, rule)
	}
	if l2.Len() != 0 {
		t.Errorf("%d expired records left", l2.Len())
	}
}

func TestTokenBuckets(t *testing.T) {
	b := NewTokenBuckets(10, APIKeyRequestRate, APIKeyRequestBurst)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range APIKeyRequestBurst {
		if !b.Take("key", t0) {
			t.Fatalf("request %d refused", i+1)
		}
	}
	if b.Take("key", t0) {
		t.Error("request beyond the burst allowed")
	}
	if !b.Take("other", t0) {
		t.Error("other key refused")
	}
	// 50 per second: 20 ms gives one token.
	if !b.Take("key", t0.Add(20*time.Millisecond)) || b.Take("key", t0.Add(20*time.Millisecond)) {
		t.Error("refill of one token")
	}
	later := t0.Add(20*time.Millisecond + time.Second)
	n := 0
	for b.Take("key", later) {
		n++
	}
	if n != APIKeyRequestRate {
		t.Errorf("%d tokens after one second, want %d", n, APIKeyRequestRate)
	}
	// Full buckets are dropped.
	for range 5 {
		b.Take("x", later.Add(time.Hour))
	}
	b.mu.Lock()
	size := len(b.records.items)
	b.mu.Unlock()
	if size != 1 {
		t.Errorf("%d buckets left", size)
	}
}
