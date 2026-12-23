// nexxo-fp: dae44ce2
package edge

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
)

// Breaker stops signup and transfers for every user once a ledger fault is
// seen. It lives in this process: a restart clears it until the next detection.
// A write admitted before the fault was seen may still finish. With Hold an
// operator keeps writes off from the start, across restarts.
type Breaker struct {
	Hold bool // set before serving
	// Save records a detected fault outside this process. Set it before serving.
	Save    func(context.Context) error
	tripped atomic.Bool
}

type breakerKey struct{}

// Wrap guards the API mux. Reads, login and logout stay available so users can
// still see their money and receipts. A detected fault also fails readiness.
// During a hold it does not: the operator already knows, and a read-only
// service must keep its traffic.
func (b *Breaker) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refuse := false
		switch r.URL.Path {
		case "/v1/signup", "/v1/transfers":
			refuse = b.Hold || b.tripped.Load()
		case "/readyz":
			refuse = !b.Hold && b.tripped.Load()
		}
		if refuse {
			Reject(w, r, http.StatusServiceUnavailable, "unavailable", "writes_stopped")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), breakerKey{}, b)))
	})
}

// Alarm trips the breaker of the current request, if it has one, and logs once.
// Reject raises it for integrity_error. Call it directly when a ledger fault
// hides behind another public outcome.
func Alarm(w http.ResponseWriter, r *http.Request) {
	b, ok := r.Context().Value(breakerKey{}).(*Breaker)
	if ok && b.tripped.CompareAndSwap(false, true) {
		slog.Error("writes stopped", "request_id", w.Header().Get("X-Request-ID"), "route", knownRoute(r))
	}
}
