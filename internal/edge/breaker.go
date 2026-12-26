// nexxo-fp: dae44ce2
package edge

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"
)

// WritesStopped is the SQLSTATE that app.send and signup provisioning raise
// while a saved stop is open.
const WritesStopped = "WS001"

// saveInterval limits how often one process writes a stop to the database.
const saveInterval = 5 * time.Second

// Breaker stops signup, transfers and batches for every user once a ledger fault is
// seen. The flag lives in this process. Save also records the stop in the
// database, which then refuses writes from every process and after a restart.
// A write admitted before the fault was seen may still finish. With Hold an
// operator keeps writes off from the start, across restarts.
type Breaker struct {
	Hold bool // set before serving
	// Save records a detected fault outside this process. Set it before serving.
	Save func(context.Context) error
	// Saved reports whether a stop is open, including one set by another process.
	Saved   func(context.Context) (bool, error)
	tripped atomic.Bool
	unsaved atomic.Bool  // a fault was seen that no completed save covers
	next    atomic.Int64 // no attempt before this time, in Unix nanoseconds
}

type breakerKey struct{}

// Wrap guards the API mux by path, so a new route that writes to the ledger
// must be added here. Reads, login and logout stay available so users can
// still see their money and receipts. A detected fault also fails readiness.
// During a hold it does not: the operator already knows, and a read-only
// service must keep its traffic.
func (b *Breaker) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refuse := false
		switch r.URL.Path {
		case "/v1/signup", "/v1/transfers", "/v1/batches":
			refuse = b.Hold || b.tripped.Load()
		case "/readyz":
			refuse = !b.Hold && (b.tripped.Load() || b.saved(r))
		}
		if refuse {
			if b.unsaved.Load() {
				b.save(w, r)
			}
			Reject(w, r, http.StatusServiceUnavailable, "unavailable", "writes_stopped")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), breakerKey{}, b)))
	})
}

// saved leaves a failed lookup to the readiness check behind it, which names
// the database fault. The database still refuses writes on its own.
func (b *Breaker) saved(r *http.Request) bool {
	if b.Saved == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	stopped, err := b.Saved(ctx)
	return err == nil && stopped
}

// Alarm trips the breaker of the current request, if it has one, and logs once.
// Reject raises it for integrity_error. Call it directly when a ledger fault
// hides behind another public outcome.
func Alarm(w http.ResponseWriter, r *http.Request) {
	b, ok := r.Context().Value(breakerKey{}).(*Breaker)
	if !ok {
		return
	}
	if b.tripped.CompareAndSwap(false, true) {
		slog.Error("writes stopped", "request_id", w.Header().Get("X-Request-ID"), "route", knownRoute(r))
	}
	// Later faults count too: the owner may have reopened writes since.
	b.unsaved.Store(true)
	b.save(w, r)
}

// save runs after the failed transaction has ended, because a rollback would
// undo the stop, and it must not depend on a client that may have left.
func (b *Breaker) save(w http.ResponseWriter, r *http.Request) {
	if b.Save == nil {
		return
	}
	now := time.Now()
	next := b.next.Load()
	if now.UnixNano() < next || !b.next.CompareAndSwap(next, now.Add(saveInterval).UnixNano()) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	id := w.Header().Get("X-Request-ID")
	// Clear the mark first, so a fault seen during the save sets it again.
	b.unsaved.Store(false)
	if err := b.Save(ctx); err != nil {
		b.unsaved.Store(true)
		cause := "store_error"
		if errors.Is(err, context.DeadlineExceeded) {
			cause = "timeout"
		}
		// Only this process refuses writes now, and a restart would accept them.
		// The next refused request tries again.
		slog.Error("write stop not saved", "request_id", id, "cause", cause)
		return
	}
	slog.Warn("write stop saved", "request_id", id)
}
