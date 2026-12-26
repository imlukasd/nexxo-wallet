// nexxo-fp: 24694754
package edge

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The breaker works by path, so a new way to move money is open until it is
// listed. The database does not know about a hold and cannot help.
func TestBATCH02Breaker(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/batches", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusCreated) })
	mux.HandleFunc("GET /v1/batch-receipt", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	tripped := &Breaker{}
	tripped.tripped.Store(true)
	for name, tc := range map[string]struct {
		breaker *Breaker
		send    int
	}{"open": {&Breaker{}, 201}, "hold": {&Breaker{Hold: true}, 503}, "fault": {tripped, 503}} {
		h := tc.breaker.Wrap(mux)
		for _, r := range []struct {
			method, path string
			want         int
		}{{"POST", "/v1/batches", tc.send}, {"GET", "/v1/batch-receipt", 200}} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(r.method, r.path, nil))
			if w.Code != r.want {
				t.Errorf("%s, %s: expected HTTP %d, got %d", name, r.path, r.want, w.Code)
			}
		}
	}
	for _, path := range []string{"/v1/batches", "/v1/batch-receipt"} {
		if got := knownRoute(httptest.NewRequest("GET", path, nil)); got != path {
			t.Errorf("%s is logged as %q", path, got)
		}
	}
}
