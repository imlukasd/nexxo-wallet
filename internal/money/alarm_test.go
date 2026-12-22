// nexxo-fp: c9dd59fa
package money

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"nexxo.local/wallet/internal/edge"
)

// The client must hear "unknown", yet a mismatched receipt is still a ledger
// fault: it has to stop later writes. An ordinary lost COMMIT must not.
func TestUncertainIntegrityStopsWrites(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		next int
	}{
		"mismatched receipt": {errors.Join(errUncertain, errIntegrity), 503},
		"lost commit":        {errors.Join(errUncertain, errors.New("connection reset")), 201},
	} {
		t.Run(name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /v1/transfers", func(w http.ResponseWriter, r *http.Request) { fail(w, r, c.err) })
			mux.HandleFunc("POST /v1/signup", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201) })
			h := new(edge.Breaker).Wrap(mux)
			for path, want := range map[string]int{"/v1/transfers": 503, "/v1/signup": c.next} {
				if path == "/v1/signup" {
					h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/transfers", nil))
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
				if w.Code != want {
					t.Errorf("%s = %d, want %d", path, w.Code, want)
				}
			}
		})
	}
}
