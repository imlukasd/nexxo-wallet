// nexxo-fp: 2f61d773
package signup_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
)

const origin = "http://localhost:8081"
const phrase = "signup fixture passphrase"

type fixture struct {
	observe *pgx.Conn
	app     *pgxpool.Pool
	handler http.Handler
}

func setup(t *testing.T, name string) fixture {
	t.Helper()
	if os.Getenv("SIGNUP_ISOLATED_PG") != "1" {
		t.Skip("run sh test/auth/signup.sh on disposable PostgreSQL")
	}
	ctx := t.Context()
	const socket = "host=/tmp sslmode=disable user=postgres dbname="
	admin, err := pgx.Connect(ctx, socket+"postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	var private bool
	if err := admin.QueryRow(ctx, "SELECT current_setting('listen_addresses')=''").Scan(&private); err != nil || !private {
		t.Fatal("expected socket-only test cluster")
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE signup_base"); err != nil {
		t.Fatal(err)
	}
	observer, err := pgx.Connect(ctx, socket+name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { observer.Close(context.Background()) })
	pool, err := pgxpool.New(ctx, "host=/tmp sslmode=disable user=wallet_app pool_max_conns=3 dbname="+name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var runtime bool
	if err := pool.QueryRow(ctx, "SELECT session_user='wallet_app' AND current_user='wallet_app'").Scan(&runtime); err != nil || !runtime {
		t.Fatal("expected runtime role")
	}
	mux := http.NewServeMux()
	auth.New(pool, false).Register(mux)
	f := fixture{observer, pool, edge.Middleware(origin, mux)}
	f.check(t, "ordered migrations", `SELECT array_agg(version_id ORDER BY id)=ARRAY[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16]::bigint[]
        FROM migration.goose_db_version WHERE version_id>0 AND is_applied`)
	f.counts(t, 0, 0)
	return f
}

func (f fixture) exec(t *testing.T, sql string) {
	t.Helper()
	if _, err := f.observe.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) check(t *testing.T, label, sql string, args ...any) {
	t.Helper()
	var ok bool
	if err := f.observe.QueryRow(t.Context(), sql, args...).Scan(&ok); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if !ok {
		t.Fatalf("%s: expected true", label)
	}
}

// Count raw rows, including any unintended extra ledger decisions. Exclude demo cash.
func (f fixture) counts(t *testing.T, users, sessions int) {
	t.Helper()
	var got [4]int
	err := f.observe.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM app.users),
        (SELECT count(*) FROM app.accounts WHERE owner_id IS NOT NULL),
        (SELECT count(*) FROM app.decisions), (SELECT count(*) FROM app.sessions)`).Scan(&got[0], &got[1], &got[2], &got[3])
	if err != nil {
		t.Fatal(err)
	}
	if want := [4]int{users, users, users, sessions}; got != want {
		t.Fatalf("users/wallets/decisions/sessions: got %v, want %v", got, want)
	}
}

func request(ctx context.Context, route, handle, password string, cookies ...*http.Cookie) *http.Request {
	method := http.MethodPost
	var body []byte
	if route == "me" {
		method = http.MethodGet
	} else {
		body, _ = json.Marshal(map[string]string{"handle": handle, "password": password})
	}
	r := httptest.NewRequestWithContext(ctx, method, "/v1/"+route, strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-Wallet-Request", "1")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	return r
}

func (f fixture) call(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	res := w.Result()
	if res.StatusCode != want {
		t.Fatalf("expected HTTP %d, got %d", want, res.StatusCode)
	}
	if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-Request-ID") == "" {
		t.Fatal("missing response protections")
	}
	if want >= 400 {
		if len(res.Header.Values("Set-Cookie")) != 0 {
			t.Fatal("cookie sent on error")
		}
		code := map[int]string{400: "invalid_request", 401: "unauthorized", 409: "handle_taken", 429: "rate_limited", 503: "unavailable"}[want]
		var got map[string]string
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 1 || got["error"] != code {
			t.Fatalf("expected error %q", code)
		}
	}
}

// A cancelled handler must release its checkout even while the blocker is held.
func (f fixture) waitFor(t *testing.T, label string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", label)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
