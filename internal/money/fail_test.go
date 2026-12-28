// nexxo-fp: c3d24450
package money

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"nexxo.local/wallet/internal/edge"
)

// Error text can carry identifiers or connection details. Only its class is logged.
func TestFailClassification(t *testing.T) {
	secret := errors.New("secret_dsn")
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		code    string
		outcome string
	}{
		{"uncertain", errors.Join(errUncertain, secret), 503, "unavailable", "commit_uncertain"},
		{"uncertain beats integrity", errors.Join(errUncertain, errIntegrity), 503, "unavailable", "commit_uncertain"},
		{"uncertain beats cancellation", errors.Join(errUncertain, context.Canceled), 503, "unavailable", "commit_uncertain"},
		{"integrity", fmt.Errorf("secret_row: %w", errIntegrity), 500, "internal", "integrity_error"},
		{"database integrity", &pgconn.PgError{Code: "XX001", Message: "secret_row"}, 500, "internal", "integrity_error"},
		{"writes stopped", &pgconn.PgError{Code: "WS001", Message: "secret_row"}, 503, "unavailable", "writes_stopped"},
		{"wrong PIN", edge.PINIncorrect, 403, "pin_incorrect", "pin_incorrect"},
		{"PIN replaced", &pgconn.PgError{Code: "PN001", Message: "secret_row"}, 403, "pin_required", "pin_changed"},
		{"no claim", &pgconn.PgError{Code: "IT003", Message: "secret_row"}, 503, "unavailable", "intent_not_claimed"},
		{"busy", edge.ErrBusy, 429, "rate_limited", "busy"},
		{"client left", fmt.Errorf("secret_dsn: %w", context.Canceled), 503, "unavailable", "canceled"},
		{"deadline", context.DeadlineExceeded, 503, "unavailable", "store_error"},
		{"lock timeout", &pgconn.PgError{Code: "55P03", Message: "secret_row"}, 503, "unavailable", "store_error"},
		{"other", secret, 503, "unavailable", "store_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			w := httptest.NewRecorder()
			w.Header().Set("X-Request-ID", "attempt")
			fail(w, httptest.NewRequest("GET", "/v1/wallet?before=secret_query", nil), tc.err)
			if w.Code != tc.status || strings.TrimSpace(w.Body.String()) != `{"error":"`+tc.code+`"}` {
				t.Fatalf("want public HTTP %d %s, got %d", tc.status, tc.code, w.Code)
			}
			var got map[string]any
			if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
				t.Fatal("expected exactly one JSON log record")
			}
			delete(got, "time")
			want := map[string]any{"level": "WARN", "msg": "edge", "request_id": "attempt", "route": "/v1/wallet", "outcome": tc.outcome, "status": float64(tc.status)}
			if !maps.Equal(got, want) {
				t.Fatalf("log fields differ from the allowlist, want outcome %s", tc.outcome)
			}
		})
	}
}
