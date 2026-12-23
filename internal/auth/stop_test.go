// nexxo-fp: 20c6275e
package auth

import (
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// A signup refused by the saved stop must not look like a storage fault.
func TestSignupStopIsNamed(t *testing.T) {
	buf := captureLogs(t)
	w := httptest.NewRecorder()
	w.Header().Set("X-Request-ID", "attempt")
	fail(w, httptest.NewRequest("POST", "/v1/signup", nil), &pgconn.PgError{Code: "WS001"})
	if w.Code != 503 {
		t.Fatalf("got %d, want 503", w.Code)
	}
	if findRecord(records(t, buf), "attempt", "writes_stopped") == nil {
		t.Fatal("missing writes_stopped record")
	}
}
