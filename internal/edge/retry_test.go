// nexxo-fp: d8d7f04a
package edge

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

// One short database fault must not leave the stop unsaved for good, and damage
// found after the owner reopened writes must be saved again. Neither may turn
// every refused request into a database write.
func TestBreakerRetriesSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var saves int
		failure := errors.New("database unavailable")
		b := &Breaker{Save: func(context.Context) error { saves++; return failure }}
		mux := http.NewServeMux()
		mux.HandleFunc("GET /v1/wallet", func(w http.ResponseWriter, r *http.Request) {
			Reject(w, r, http.StatusInternalServerError, "internal", "integrity_error")
		})
		h := b.Wrap(mux)
		expect := func(step, method, path string, want int) {
			t.Helper()
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
			if saves != want {
				t.Fatalf("%s: %d saves, want %d", step, saves, want)
			}
		}
		expect("healthy", "POST", "/v1/transfers", 0)
		expect("fault", "GET", "/v1/wallet", 1)
		expect("retry too soon", "POST", "/v1/transfers", 1)
		time.Sleep(saveInterval)
		failure = nil
		expect("retry by a refused request", "GET", "/readyz", 2)
		time.Sleep(saveInterval)
		expect("already saved", "POST", "/v1/transfers", 2)
		expect("new fault", "GET", "/v1/wallet", 3)
		expect("fault too soon", "GET", "/v1/wallet", 3)
		time.Sleep(saveInterval)
		expect("skipped fault is saved later", "POST", "/v1/transfers", 4)
		time.Sleep(saveInterval)
		expect("nothing left to save", "POST", "/v1/transfers", 4)
	})
}
