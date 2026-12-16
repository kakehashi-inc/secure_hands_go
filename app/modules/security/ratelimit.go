package security

import (
	"container/list"
	"net/netip"
	"sync"
	"time"
)

// The numbers of the rate limits. Every count is kept in memory only and is
// lost on restart. The login limit (failures per window) comes from the
// settings security.login_max_failures and security.login_window_minutes.
const (
	// RateLimitRecords caps the records of each kind of limit; a new record
	// replaces the least recently used one.
	RateLimitRecords = 20000

	// APIKeyFailureLimit failed API key authentications from one IP within
	// APIKeyFailureWindow block API key authentication from that IP for
	// APIKeyFailureBlock.
	APIKeyFailureLimit  = 20
	APIKeyFailureWindow = time.Minute
	APIKeyFailureBlock  = 10 * time.Minute

	// APIKeyRequestRate and APIKeyRequestBurst are the token bucket of each
	// valid API key: requests per second and the most at once.
	APIKeyRequestRate  = 50
	APIKeyRequestBurst = 200

	// LookupLimit calls per user within LookupWindow of the user and group
	// lookups (including the email addresses resolved for users other than
	// administrators).
	LookupLimit  = 30
	LookupWindow = time.Minute

	// PasswordResetIPLimit password reset requests from one IP and
	// PasswordResetRecipientLimit for one address (registered or not) are
	// accepted within PasswordResetWindow.
	PasswordResetIPLimit        = 10
	PasswordResetRecipientLimit = 3
	PasswordResetWindow         = time.Hour

	// EmailCodeInterval is the shortest interval between two mails of the
	// confirmation code of an email address change of one user, and
	// EmailCodeHourLimit the most of them within EmailCodeHourWindow.
	EmailCodeInterval   = time.Minute
	EmailCodeHourLimit  = 5
	EmailCodeHourWindow = time.Hour

	// TestMailLimit test mails per user are accepted within TestMailWindow.
	TestMailLimit  = 10
	TestMailWindow = time.Hour

	// RateLimitLogInterval is the shortest interval between two "rate
	// limited" lines for the same IP and kind.
	RateLimitLogInterval = 10 * time.Minute

	// pruneBatch is how many of the least recently used records an access
	// looks at to drop the expired ones.
	pruneBatch = 2
)

// IPKey returns the key of addr in the rate limits: the address itself for
// IPv4 (and IPv4-mapped IPv6) and its /64 network for IPv6.
func IPKey(addr netip.Addr) string {
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		p, err := addr.Prefix(64)
		if err == nil {
			return p.String()
		}
	}
	return addr.String()
}

// RetryAfterSeconds returns d in whole seconds rounded up, at least 1: the
// value of a Retry-After header.
func RetryAfterSeconds(d time.Duration) int {
	s := int((d + time.Second - 1) / time.Second)
	return max(s, 1)
}

// lru is a map whose entries are ordered by their last use; it holds at most
// capacity entries.
type lru[V any] struct {
	capacity int
	items    map[string]*list.Element
	order    list.List // the most recently used first
}

type lruEntry[V any] struct {
	key   string
	value V
}

func newLRU[V any](capacity int) *lru[V] {
	return &lru[V]{capacity: capacity, items: map[string]*list.Element{}}
}

// get returns the value of key and marks it as used.
func (c *lru[V]) get(key string) (V, bool) {
	e, ok := c.items[key]
	if !ok {
		var zero V
		return zero, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*lruEntry[V]).value, true
}

// put sets the value of key and marks it as used, dropping the least
// recently used entry when the map is full.
func (c *lru[V]) put(key string, value V) {
	if e, ok := c.items[key]; ok {
		e.Value.(*lruEntry[V]).value = value
		c.order.MoveToFront(e)
		return
	}
	if len(c.items) >= c.capacity {
		if back := c.order.Back(); back != nil {
			c.order.Remove(back)
			delete(c.items, back.Value.(*lruEntry[V]).key)
		}
	}
	c.items[key] = c.order.PushFront(&lruEntry[V]{key: key, value: value})
}

// remove deletes key and reports whether it was there.
func (c *lru[V]) remove(key string) bool {
	e, ok := c.items[key]
	if ok {
		c.order.Remove(e)
		delete(c.items, key)
	}
	return ok
}

// prune drops the expired entries among the pruneBatch least recently used.
func (c *lru[V]) prune(expired func(V) bool) {
	e := c.order.Back()
	for i := 0; i < pruneBatch && e != nil; i++ {
		prev := e.Prev()
		if entry := e.Value.(*lruEntry[V]); expired(entry.value) {
			c.order.Remove(e)
			delete(c.items, entry.key)
		}
		e = prev
	}
}

// WindowRule is a limit over a fixed window: the window starts at the first
// event of a key, and when its count reaches Max the key is blocked, for
// Block from that event, or until the end of the window when Block is 0.
type WindowRule struct {
	Max    int
	Window time.Duration
	Block  time.Duration
}

// windowRecord is the count of one key.
type windowRecord struct {
	start        time.Time
	count        int
	blockedUntil time.Time
}

// over reports whether the record has ended at now under rule: its window
// has passed and it blocks nothing.
func (r *windowRecord) over(now time.Time, rule WindowRule) bool {
	return !now.Before(r.start.Add(rule.Window)) && !now.Before(r.blockedUntil)
}

// WindowLimiter counts events per key in fixed windows. It runs no timer:
// expired records are dropped when the limiter is used.
type WindowLimiter struct {
	mu      sync.Mutex
	records *lru[*windowRecord]
}

// NewWindowLimiter returns a limiter that keeps at most capacity keys.
func NewWindowLimiter(capacity int) *WindowLimiter {
	return &WindowLimiter{records: newLRU[*windowRecord](capacity)}
}

// Blocked returns how long key stays blocked at now, or 0 when it is not
// blocked. It does not count an event.
func (l *WindowLimiter) Blocked(key string, now time.Time, rule WindowRule) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now, rule)
	r, ok := l.records.get(key)
	if !ok || !now.Before(r.blockedUntil) {
		return 0
	}
	return r.blockedUntil.Sub(now)
}

// Add counts one event of key at now; started reports that this event
// blocked the key.
func (l *WindowLimiter) Add(key string, now time.Time, rule WindowRule) (started bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now, rule)
	return l.add(key, now, rule)
}

// add counts one event of key; l.mu is held.
func (l *WindowLimiter) add(key string, now time.Time, rule WindowRule) bool {
	r, ok := l.records.get(key)
	if !ok || r.over(now, rule) {
		r = &windowRecord{start: now}
		l.records.put(key, r)
	}
	r.count++
	if r.count < rule.Max || now.Before(r.blockedUntil) {
		return false
	}
	if rule.Block > 0 {
		r.blockedUntil = now.Add(rule.Block)
	} else {
		r.blockedUntil = r.start.Add(rule.Window)
	}
	return true
}

// Allow counts one event of key at now unless key is blocked. It returns
// how long key stays blocked (0 when the event was allowed and counted) and
// whether the counted event blocked the key.
func (l *WindowLimiter) Allow(key string, now time.Time, rule WindowRule) (retryAfter time.Duration, started bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now, rule)
	if r, ok := l.records.get(key); ok && now.Before(r.blockedUntil) {
		return r.blockedUntil.Sub(now), false
	}
	return 0, l.add(key, now, rule)
}

// Clear drops the record of key and reports whether there was one.
func (l *WindowLimiter) Clear(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.records.remove(key)
}

// Len returns how many keys have a record.
func (l *WindowLimiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.records.items)
}

// prune drops ended records among the least recently used; l.mu is held.
func (l *WindowLimiter) prune(now time.Time, rule WindowRule) {
	l.records.prune(func(r *windowRecord) bool { return r.over(now, rule) })
}

// bucket is the token bucket of one key.
type bucket struct {
	tokens float64
	at     time.Time
}

// TokenBuckets limits the rate of events per key with token buckets that
// refill at rate tokens per second up to burst. It runs no timer: full
// buckets are dropped when the limiter is used.
type TokenBuckets struct {
	mu      sync.Mutex
	records *lru[*bucket]
	rate    float64
	burst   float64
}

// NewTokenBuckets returns token buckets of rate per second and burst that
// keep at most capacity keys.
func NewTokenBuckets(capacity, rate, burst int) *TokenBuckets {
	return &TokenBuckets{records: newLRU[*bucket](capacity), rate: float64(rate), burst: float64(burst)}
}

// Take takes one token of key at now and reports whether there was one.
func (b *TokenBuckets) Take(key string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.records.prune(func(k *bucket) bool { return b.level(k, now) >= b.burst })
	k, ok := b.records.get(key)
	if !ok {
		k = &bucket{tokens: b.burst, at: now}
		b.records.put(key, k)
	}
	k.tokens, k.at = b.level(k, now), now
	if k.tokens < 1 {
		return false
	}
	k.tokens--
	return true
}

// level returns the tokens of k at now.
func (b *TokenBuckets) level(k *bucket, now time.Time) float64 {
	elapsed := now.Sub(k.at).Seconds()
	if elapsed <= 0 {
		return k.tokens
	}
	return min(b.burst, k.tokens+elapsed*b.rate)
}
