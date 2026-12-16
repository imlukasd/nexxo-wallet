// nexxo-fp: 7870d9b4
package auth

import (
	"sync"
	"time"
)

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
	if !found && len(l.windows) >= 10000 {
		// Reject new keys until the next sweep to preserve active limits.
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

func retrySeconds(delay time.Duration) int {
	return int((delay + time.Second - 1) / time.Second)
}
