// nexxo-fp: 5a80ac85
package edge

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// A detected fault is saved once, even when the client has already left. If it
// cannot be saved, writes stay off in this process and the log says so.
func TestBreakerSavesStop(t *testing.T) {
	for name, tc := range map[string]struct {
		err error
		log string
	}{
		"saved":     {nil, "write stop saved"},
		"not saved": {errors.New("secret_dsn"), "write stop not saved"},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			defer slog.SetDefault(previous)

			var saves atomic.Int32
			b := &Breaker{Save: func(ctx context.Context) error {
				saves.Add(1)
				if _, bounded := ctx.Deadline(); !bounded || ctx.Err() != nil {
					t.Error("saving needs its own live, bounded context")
				}
				return tc.err
			}}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /v1/wallet", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-ID", "attempt")
				Reject(w, r, http.StatusInternalServerError, "internal", "integrity_error")
			})
			h := b.Wrap(mux)
			gone, leave := context.WithCancel(t.Context())
			leave()
			var detections sync.WaitGroup
			for range 20 {
				detections.Go(func() {
					h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(gone, "GET", "/v1/wallet", nil))
				})
			}
			detections.Wait()
			if n := saves.Load(); n != 1 {
				t.Errorf("saves = %d, want 1", n)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/transfers", nil))
			if w.Code != 503 {
				t.Errorf("transfer = %d, want 503", w.Code)
			}
			if !strings.Contains(logs.String(), `"msg":"`+tc.log+`","request_id":"attempt"`) {
				t.Errorf("missing log %q with the request ID", tc.log)
			}
			if strings.Contains(logs.String(), "secret_dsn") {
				t.Error("the log contains raw error text")
			}
		})
	}
}
