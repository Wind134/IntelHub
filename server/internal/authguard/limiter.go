package authguard

import (
	"net/netip"
	"strings"
	"sync"
	"time"
)

const rateLimitMaxBuckets = 1024

type rateBucket struct {
	fails       int
	lockedUntil time.Time
	windowStart time.Time
}

// LoginLimiter enforces sliding 15-minute IP/account brute-force lockouts across listeners.
type LoginLimiter struct {
	mu      sync.Mutex
	buckets map[string]*rateBucket
}

func NewLoginLimiter() *LoginLimiter {
	return &LoginLimiter{buckets: make(map[string]*rateBucket)}
}

// NormalizeKey canonicalizes raw IP strings (coalescing IPv6 addresses to /64 prefixes) while keeping prefixed keys intact.
func NormalizeKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "acct:") {
		return s
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		addr = addr.Unmap()
		if addr.Is6() {
			return netip.PrefixFrom(addr, 64).Masked().String()
		}
		return addr.String()
	}
	return s
}

func AccountKey(ident string) string {
	s := strings.ToLower(strings.TrimSpace(ident))
	if s == "" {
		return ""
	}
	return "acct:" + s
}

func (l *LoginLimiter) Allow(rawKey string) (bool, time.Duration) {
	key := NormalizeKey(rawKey)
	if key == "" {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweepLocked(now)
	b, ok := l.buckets[key]
	if !ok {
		return true, 0
	}
	if now.Before(b.lockedUntil) {
		return false, time.Until(b.lockedUntil)
	}
	if now.Sub(b.windowStart) > 15*time.Minute {
		delete(l.buckets, key)
	}
	return true, 0
}

func (l *LoginLimiter) AllowKeys(keys ...string) (bool, time.Duration) {
	var maxWait time.Duration
	for _, k := range keys {
		if k == "" {
			continue
		}
		if ok, wait := l.Allow(k); !ok && wait > maxWait {
			maxWait = wait
		}
	}
	if maxWait > 0 {
		return false, maxWait
	}
	return true, 0
}

func (l *LoginLimiter) sweepLocked(now time.Time) {
	if len(l.buckets) <= rateLimitMaxBuckets {
		return
	}
	for k, b := range l.buckets {
		if !now.Before(b.lockedUntil) && (b.windowStart.IsZero() || now.Sub(b.windowStart) > 15*time.Minute) {
			delete(l.buckets, k)
		}
	}
	for len(l.buckets) > rateLimitMaxBuckets {
		var oldestKey string
		var oldest time.Time
		for k, b := range l.buckets {
			// Never evict an active lockout bucket (prevents memory-flood lockout bypass).
			if now.Before(b.lockedUntil) {
				continue
			}
			if oldestKey == "" || b.windowStart.Before(oldest) {
				oldestKey = k
				oldest = b.windowStart
			}
		}
		if oldestKey == "" {
			break
		}
		delete(l.buckets, oldestKey)
	}
}

func (l *LoginLimiter) RecordFail(rawKey string) {
	key := NormalizeKey(rawKey)
	if key == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweepLocked(now)
	b, ok := l.buckets[key]
	if !ok || now.Sub(b.windowStart) > 15*time.Minute {
		b = &rateBucket{windowStart: now}
		l.buckets[key] = b
	}
	b.fails++
	if b.fails >= 5 {
		b.lockedUntil = now.Add(15 * time.Minute)
	}
}

func (l *LoginLimiter) RecordFailKeys(keys ...string) {
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		nk := NormalizeKey(k)
		if nk == "" {
			continue
		}
		if _, dup := seen[nk]; dup {
			continue
		}
		seen[nk] = struct{}{}
		l.RecordFail(nk)
	}
}

func (l *LoginLimiter) Reset(rawKey string) {
	key := NormalizeKey(rawKey)
	if key == "" {
		return
	}
	l.mu.Lock()
	delete(l.buckets, key)
	l.mu.Unlock()
}

func (l *LoginLimiter) ResetKeys(keys ...string) {
	for _, k := range keys {
		if k != "" {
			l.Reset(k)
		}
	}
}
