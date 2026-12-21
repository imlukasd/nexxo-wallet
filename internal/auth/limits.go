// nexxo-fp: 7870d9b4
package auth

import (
	"net/netip"
	"sync"
	"time"
)

// limiterCapacity bounds each limiter. 100,000 of the longest pair keys
// measured about 11.5 MiB of heap per limiter; Go maps keep their peak size.
// A full limiter fails closed for new keys. That is a known denial path: one
// IPv6 host holding two /48s (131,072 /64 networks) can fill the per-network
// login or signup limiter with empty requests and lock out every network not
// already tracked; about 3,334 /64s can fill the handle limiters the same way.
// While the attacker keeps refreshing keys, Retry-After points at a sweep
// that frees nothing. Client network aggregation is revisited with trusted
// ingress (OPS-001).
const limiterCapacity = 100000

type attemptWindow struct {
	until time.Time
	count int
}

// Each limiter tracks one kind of key for one service instance.
type attemptLimiter struct {
	mu      sync.Mutex
	windows map[string]attemptWindow
	sweep   time.Time
}

// retryAfter reserves one attempt for key, or returns the seconds to wait.
func (l *attemptLimiter) retryAfter(key string, limit int, now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.windows == nil {
		l.windows = make(map[string]attemptWindow)
	}
	if !now.Before(l.sweep) {
		for k, w := range l.windows {
			if !now.Before(w.until) {
				delete(l.windows, k)
			}
		}
		l.sweep = now.Add(time.Minute)
	}
	w, found := l.windows[key]
	if !found && len(l.windows) >= limiterCapacity {
		// Fail closed for new keys until the next sweep. Never evict a live
		// window: that would let an attacker reset its own count by spraying.
		return retrySeconds(l.sweep.Sub(now))
	}
	if !now.Before(w.until) {
		w = attemptWindow{until: now.Add(time.Minute)}
	}
	if w.count >= limit {
		return retrySeconds(w.until.Sub(now))
	}
	w.count++
	l.windows[key] = w
	return 0
}

// refund returns one reserved attempt that never reached a verdict or
// succeeded. A missing or expired window needs no refund.
func (l *attemptLimiter) refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w, found := l.windows[key]; found && w.count > 0 {
		w.count--
		l.windows[key] = w
	}
}

// release forgets key after a successful sign-in from it.
func (l *attemptLimiter) release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.windows, key)
}

func retrySeconds(delay time.Duration) int {
	return int((delay + time.Second - 1) / time.Second)
}

// clientNetwork keys address limits by IPv4 address or IPv6 /64, the smallest
// block a single IPv6 subscriber is normally assigned.
func clientNetwork(addr netip.Addr) string {
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	prefix, err := addr.Prefix(64)
	if err != nil {
		return addr.String()
	}
	return prefix.String()
}
