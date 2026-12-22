// nexxo-fp: 9c2179c2
package moneyhttp_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Both failures return the same public 503. Only commit_uncertain means that
// money may have moved, so an operator must be able to find it in the log.
func TestFailureLogs(t *testing.T) {
	observe := func(t *testing.T, f *fixture, r *http.Request, outcome string) {
		t.Helper()
		var buf bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
		var w *httptest.ResponseRecorder
		func() {
			defer slog.SetDefault(previous)
			w = f.call(r)
		}()
		status(t, w, 503)
		var got map[string]any
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatal("expected exactly one JSON log record")
		}
		delete(got, "time")
		want := map[string]any{"level": "WARN", "msg": "edge", "request_id": w.Header().Get("X-Request-ID"),
			"route": r.URL.Path, "outcome": outcome, "status": float64(503)}
		if !maps.Equal(got, want) {
			t.Fatalf("log fields differ from the allowlist, want outcome %s on %s", outcome, r.URL.Path)
		}
	}
	t.Run("uncertain_commit", func(t *testing.T) {
		loss := &commitLoss{}
		f := setup(t, func(c *pgxpool.Config) { loss.configure(c) })
		observe(t, f, payment(1).post(t, f), "commit_uncertain")
		if !loss.cut.Load() {
			t.Fatal("COMMIT fault not reached")
		}
	})
	t.Run("store_failure", func(t *testing.T) {
		f := setup(t)
		f.exec(t, "REVOKE SELECT ON app.receipts FROM wallet_app")
		observe(t, f, payment(1).get(t, f), "store_error")
		observe(t, f, payment(1).post(t, f), "store_error")
		f.count(t, 0)
	})
}
