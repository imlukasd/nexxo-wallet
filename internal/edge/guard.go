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

// NewGuard adds a single limiter for POST, shared by the protected money routes.
func NewGuard(resolve Resolve) Guard {
	authorize := Authorize(resolve)
	limits := actorLimits{perMinute: 20, actors: make(map[string]window)}
	return func(next Endpoint) http.HandlerFunc {
		return authorize(func(w http.ResponseWriter, r *http.Request, user User) {
			if r.Method == http.MethodPost && !limits.admit(w, r, user) {
				return
			}
			next(w, r, user)
		})
	}
}

// Authorize checks the session and the actor header, without any limit.
// The actor header detects stale clients. Only the session supplies authority.
func Authorize(resolve Resolve) Guard {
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
			next(w, r, user)
		}
	}
}

type window struct {
	until time.Time
	count int
}

// Limit adds a budget of its own to one endpoint. The guard counts only POST.
func Limit(perMinute int, next Endpoint) Endpoint {
	limits := actorLimits{perMinute: perMinute, actors: make(map[string]window)}
	return func(w http.ResponseWriter, r *http.Request, user User) {
		if limits.admit(w, r, user) {
			next(w, r, user)
		}
	}
}

type actorLimits struct {
	perMinute int

	mu     sync.Mutex
	actors map[string]window
	sweep  time.Time
}

func (l *actorLimits) admit(w http.ResponseWriter, r *http.Request, user User) bool {
	delay := l.retryAfter(user.ID)
	if delay > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(delay))
		Reject(w, r, 429, "rate_limited", "rate_limited")
	}
	return delay == 0
}

// Fixed one-minute windows are local to this process. At capacity, refuse
// new actors briefly instead of evicting an existing actor's active limit.
func (l *actorLimits) retryAfter(actor string) int {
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
	if w.count >= l.perMinute {
		return int((w.until.Sub(now) + time.Second - 1) / time.Second)
	}
	w.count++
	l.actors[actor] = w
	return 0
}
