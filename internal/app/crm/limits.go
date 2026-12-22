package crm

import (
	"sync"
	"time"
)

// bucket is a token bucket: capacity tokens, refilled at rate per second.
type bucket struct {
	mu       sync.Mutex
	capacity float64
	rate     float64
	tokens   float64
	last     time.Time
	now      func() time.Time
}

func newBucket(capacity, ratePerSecond float64) *bucket {
	return &bucket{capacity: capacity, rate: ratePerSecond, tokens: capacity, now: time.Now}
}

func (b *bucket) refill() {
	now := b.now()
	if !b.last.IsZero() {
		b.tokens = min(b.capacity, b.tokens+now.Sub(b.last).Seconds()*b.rate)
	}
	b.last = now
}

// allow takes a token when one is left.
func (b *bucket) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refill()
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// ipLimiter counts authentication failures per client address: after
// burst failures within per, the address is refused until it refills.
type ipLimiter struct {
	mu      sync.Mutex
	burst   float64
	rate    float64
	buckets map[string]*bucket
	now     func() time.Time
}

// maxTrackedAddresses bounds the limiter's memory.
const maxTrackedAddresses = 10000

func newIPLimiter(burst int, per time.Duration) *ipLimiter {
	return &ipLimiter{burst: float64(burst), rate: float64(burst) / per.Seconds(), buckets: map[string]*bucket{}, now: time.Now}
}

// blocked reports whether the address has used up its failures.
func (l *ipLimiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[ip]
	if !ok {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refill()
	return b.tokens < 1
}

// fail records one failure.
func (l *ipLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= maxTrackedAddresses {
			l.prune()
		}
		b = &bucket{capacity: l.burst, rate: l.rate, tokens: l.burst, now: l.now}
		l.buckets[ip] = b
	}
	b.mu.Lock()
	b.refill()
	b.tokens = max(0, b.tokens-1)
	b.mu.Unlock()
}

// prune forgets addresses whose bucket is full again, or all of them when
// none is.
func (l *ipLimiter) prune() {
	for ip, b := range l.buckets {
		b.mu.Lock()
		b.refill()
		full := b.tokens >= b.capacity
		b.mu.Unlock()
		if full {
			delete(l.buckets, ip)
		}
	}
	if len(l.buckets) >= maxTrackedAddresses {
		clear(l.buckets)
	}
}
