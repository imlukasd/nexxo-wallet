// nexxo-fp: 766dd24b
package pin_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
	"nexxo.local/wallet/internal/money"
)

const (
	origin   = "http://localhost:8084"
	socket   = "host=/tmp sslmode=disable user=postgres dbname="
	password = "pin fixture passphrase"
	right    = "482915"
	wrong    = "730164"
)

func key(n int) string { return fmt.Sprintf("20000000-0000-4000-8000-%012x", n) }

type user struct {
	id, name string
	cookie   *http.Cookie
}

// after runs a hook once PostgreSQL has answered a statement that contains the
// given text, for example between the PIN check and the transfer.
type after struct {
	mu   sync.Mutex
	text string
	hook func()
	hits int
}

type tracedSQL struct{}

func (a *after) set(text string, hook func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.text, a.hook, a.hits = text, hook, 0
}

func (a *after) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hits
}

func (a *after) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedSQL{}, q.SQL)
}

func (a *after) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	sql, _ := ctx.Value(tracedSQL{}).(string)
	a.mu.Lock()
	hook := a.hook
	matched := a.text != "" && strings.Contains(sql, a.text)
	if matched {
		a.hits++
	}
	a.mu.Unlock()
	if matched && hook != nil {
		hook()
	}
}

type fixture struct {
	t       *testing.T
	db      *pgx.Conn // superuser, an observer outside the application
	name    string
	sql     *after
	handler http.Handler
	users   map[string]*user
}

func setup(t *testing.T, names ...string) *fixture {
	t.Helper()
	if os.Getenv("PIN_DISPOSABLE_PG") != "1" {
		t.Skip("run sh test/pin/postgres.sh on disposable PostgreSQL")
	}
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, socket+"postgres")
	must(t, err)
	defer admin.Close(ctx)
	var isolated bool
	must(t, admin.QueryRow(ctx, `SELECT current_setting('listen_addresses')='' AND
        current_setting('cluster_name')='wallet_pin'`).Scan(&isolated))
	if !isolated {
		t.Fatal("expected the disposable PIN cluster")
	}
	f := &fixture{t: t, name: "pin_" + strings.ToLower(rand.Text()), users: map[string]*user{}}
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{f.name}.Sanitize()+" TEMPLATE pin_base")
	must(t, err)
	f.db, err = pgx.Connect(ctx, socket+f.name)
	must(t, err)
	t.Cleanup(func() { f.db.Close(context.Background()) })
	f.restart()
	for _, name := range names {
		w := f.call(f.request("POST", "/v1/signup", nil, "", map[string]string{"handle": name, "password": password}))
		status(t, w, 201)
		var body struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		must(t, json.Unmarshal(w.Body.Bytes(), &body))
		f.users[name] = &user{body.User.ID, name, w.Result().Cookies()[0]}
	}
	return f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// restart replaces the application and everything it held in memory. Only the
// database survives.
func (f *fixture) restart() {
	f.t.Helper()
	cfg, err := pgxpool.ParseConfig("host=/tmp sslmode=disable user=wallet_app pool_max_conns=6 dbname=" + f.name)
	must(f.t, err)
	f.sql = &after{}
	cfg.ConnConfig.Tracer = f.sql
	pool, err := pgxpool.NewWithConfig(f.t.Context(), cfg)
	must(f.t, err)
	f.t.Cleanup(pool.Close)
	identity := auth.New(pool, false)
	mux := http.NewServeMux()
	identity.Register(mux)
	money.Register(mux, pool, edge.NewGuard(identity.Resolve), identity.ApprovePIN)
	breaker := &edge.Breaker{Save: func(ctx context.Context) error {
		_, err := pool.Exec(ctx, "SELECT app.stop_writes('integrity')")
		return err
	}}
	f.handler = edge.Middleware(origin, breaker.Wrap(mux))
}

func (f *fixture) request(method, path string, as *user, k string, body map[string]string) *http.Request {
	f.t.Helper()
	data, err := json.Marshal(body)
	must(f.t, err)
	r := httptest.NewRequestWithContext(f.t.Context(), method, path, bytes.NewReader(data))
	if method == "POST" {
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Wallet-Request", "1")
		r.Header.Set("Content-Type", "application/json")
	}
	if as != nil {
		r.AddCookie(as.cookie)
		r.Header.Set("X-Actor-ID", as.id)
	}
	if k != "" {
		r.Header.Set("Idempotency-Key", k)
	}
	return r
}

func (f *fixture) call(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("expected HTTP %d, got %d %s", want, w.Code, w.Body)
	}
}

func refused(t *testing.T, w *httptest.ResponseRecorder, want int, code string) {
	t.Helper()
	if got := strings.TrimSpace(w.Body.String()); w.Code != want || got != `{"error":"`+code+`"}` {
		t.Fatalf("expected HTTP %d %s, got %d %s", want, code, w.Code, got)
	}
}

// transfer sends 120,000 VND to binh. An empty PIN leaves the field out.
func (f *fixture) transfer(from string, n int, pin string) *http.Request {
	body := map[string]string{"to": "binh", "amount": "120000"}
	if pin != "" {
		body["pin"] = pin
	}
	return f.request("POST", "/v1/transfers", f.users[from], key(n), body)
}

func (f *fixture) change(who, secret, pin string) *http.Request {
	return f.request("POST", "/v1/pin", f.users[who], "", map[string]string{"password": secret, "pin": pin})
}

func (f *fixture) setPIN(who, pin string) {
	f.t.Helper()
	status(f.t, f.call(f.change(who, password, pin)), 204)
}

func (f *fixture) state(who, want string, tries int) {
	f.t.Helper()
	w := f.call(f.request("GET", "/v1/pin", f.users[who], "", nil))
	if got := strings.TrimSpace(w.Body.String()); w.Code != 200 || got != fmt.Sprintf(`{"state":%q,"triesLeft":%d}`, want, tries) {
		f.t.Fatalf("expected PIN state %s with %d tries, got %d %s", want, tries, w.Code, got)
	}
}

// ledger checks raw rows: the number of stored sends, both balances and that
// no refusal was mistaken for a ledger fault.
func (f *fixture) ledger(sends, alice, binh int) {
	f.t.Helper()
	var n, a, b, stops int
	must(f.t, f.db.QueryRow(f.t.Context(), `SELECT
        (SELECT count(*) FROM app.decisions WHERE kind='send'),
        (SELECT balance FROM app.accounts WHERE id=$1), (SELECT balance FROM app.accounts WHERE id=$2),
        (SELECT count(*) FROM app.write_stops)`, f.users["alice"].id, f.users["binh"].id).Scan(&n, &a, &b, &stops))
	if n != sends || a != alice || b != binh || stops != 0 {
		f.t.Fatalf("expected %d sends and %d / %d without a stop, got %d sends, %d / %d, %d stops", sends, alice, binh, n, a, b, stops)
	}
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	_, err := f.db.Exec(f.t.Context(), sql, args...)
	must(f.t, err)
}

// capture returns everything that is logged until the test ends.
func capture(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// waitForBlocked returns once a request of the application waits for a lock
// that this transaction holds.
func waitForBlocked(t *testing.T, tx pgx.Tx) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		_, err := tx.Exec(t.Context(), "SELECT pg_stat_clear_snapshot()")
		must(t, err)
		var blocked bool
		must(t, tx.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
            AND usename='wallet_app' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked))
		if blocked {
			return
		}
	}
	t.Fatal("no request waited for the lock")
}
