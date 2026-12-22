// nexxo-fp: 47958852
package edge

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"
)

type User struct {
	ID     string `json:"id"`
	Handle string `json:"handle"`
}

type Resolve func(*http.Request) (User, error)
type Endpoint func(http.ResponseWriter, *http.Request, User)
type Guard func(Endpoint) http.HandlerFunc

var ErrUnauthorized = errors.New("invalid or missing session")
var actorID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// NewGuard creates a single shared limiter for the protected money routes.
// The actor header detects stale clients. Only the session supplies authority.
func NewGuard(resolve Resolve) Guard {
	limits := sendLimits{actors: make(map[string]window)}
	return func(next Endpoint) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			user, err := resolve(r)
			switch {
			case errors.Is(err, ErrUnauthorized):
				Fail(w, 401, "unauthorized")
				return
			case err != nil || !actorID.MatchString(user.ID):
				outcome := "session_store_error"
				if errors.Is(err, context.Canceled) {
					outcome = "canceled"
				}
				Reject(w, r, 503, "unavailable", outcome)
				return
			}
			expected := single(r, "X-Actor-ID")
			if !actorID.MatchString(expected) {
				Fail(w, 400, "invalid_request")
				return
			}
			if expected != user.ID {
				Reject(w, r, 403, "forbidden", "actor_mismatch")
				return
			}
			if r.Method == http.MethodPost {
				if delay := limits.retryAfter(user.ID); delay > 0 {
					w.Header().Set("Retry-After", strconv.Itoa(delay))
					Reject(w, r, 429, "rate_limited", "rate_limited")
					return
				}
			}
			next(w, r, user)
		}
	}
}

type window struct {
	until time.Time
	count int
}

type sendLimits struct {
	mu     sync.Mutex
	actors map[string]window
	sweep  time.Time
}

// Fixed one-minute windows are local to this process. At capacity, refuse
// new actors briefly instead of evicting an existing actor's active limit.
func (l *sendLimits) retryAfter(actor string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if !now.Before(l.sweep) {
		for id, w := range l.actors {
			if !now.Before(w.until) {
				delete(l.actors, id)
			}
		}
		l.sweep = now.Add(time.Minute)
	}
	w, exists := l.actors[actor]
	if !exists && len(l.actors) >= 10000 {
		return int(l.sweep.Sub(now)/time.Second) + 1
	}
	if !now.Before(w.until) {
		w = window{until: now.Add(time.Minute)}
	}
	if w.count >= 20 {
		return int((w.until.Sub(now) + time.Second - 1) / time.Second)
	}
	w.count++
	l.actors[actor] = w
	return 0
}
