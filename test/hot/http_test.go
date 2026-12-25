// nexxo-fp: 754c5274
package hot_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"nexxo.local/wallet/internal/edge"
	"nexxo.local/wallet/internal/money"
)

const origin = "http://localhost:8085"

// serve runs the real money routes. Sessions and PINs have their own suites,
// so the actor header is trusted here and any PIN counts as version 1.
func (f *fixture) serve() http.Handler {
	f.t.Helper()
	pool, err := pgxpool.New(f.t.Context(), "host=/tmp sslmode=disable user=wallet_app pool_max_conns=4 dbname="+f.name)
	must(f.t, err)
	f.t.Cleanup(pool.Close)
	resolve := func(r *http.Request) (edge.User, error) { return edge.User{ID: r.Header.Get("X-Actor-ID")}, nil }
	approve := func(http.ResponseWriter, *http.Request, string, string) (int, error) { return 1, nil }
	mux := http.NewServeMux()
	money.Register(mux, pool, edge.NewGuard(resolve), approve)
	return edge.Middleware(origin, mux)
}

func transfer(t *testing.T, h http.Handler, from, to, amount, key string) *httptest.ResponseRecorder {
	t.Helper()
	body := strings.NewReader(`{"to":"` + to + `","amount":"` + amount + `","pin":"482915"}`)
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/transfers", body)
	for name, value := range map[string]string{"Origin": origin, "X-Wallet-Request": "1",
		"Content-Type": "application/json", "X-Actor-ID": from, "Idempotency-Key": key} {
		r.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("expected HTTP %d, got %d %s", want, w.Code, w.Body)
	}
}

func capture(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// logged requires exactly one record, with this outcome, the ID of the request
// and no field that could carry a name, a key or an amount.
func logged(t *testing.T, buf *bytes.Buffer, w *httptest.ResponseRecorder, outcome string) {
	t.Helper()
	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("expected exactly one log record with outcome %s, got %q", outcome, buf)
	}
	id := w.Header().Get("X-Request-ID")
	if record["outcome"] != outcome || id == "" || record["request_id"] != id || record["route"] != "/v1/transfers" {
		t.Fatalf("expected outcome %s with the request ID, got %v", outcome, record)
	}
	for field := range record {
		if !slices.Contains([]string{"time", "level", "msg", "request_id", "route", "outcome", "status"}, field) {
			t.Fatalf("unexpected log field %s", field)
		}
	}
}

type wallet struct {
	Balance string `json:"balance"`
	Items   []struct {
		ID string `json:"id"`
	} `json:"items"`
	Next *string `json:"next"`
}

func read(t *testing.T, h http.Handler, who, before string) (page wallet, ids []string) {
	t.Helper()
	path := "/v1/wallet"
	if before != "" {
		path += "?before=" + before
	}
	r := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
	r.Header.Set("X-Actor-ID", who)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	status(t, w, 200)
	must(t, json.Unmarshal(w.Body.Bytes(), &page))
	for _, item := range page.Items {
		ids = append(ids, item.ID)
	}
	return page, ids
}

// One credit takes its seq first and commits last, between two page reads.
func TestHOT02PagingWithLateCredit(t *testing.T) {
	f := setup(t)
	f.mark(shop, 64)
	h := f.serve()
	c := f.hurried()
	var original []string
	// A credit that meets the shard of the open one gets another key and shard.
	credit := func() {
		t.Helper()
		for range 6 {
			d, err := pay(t.Context(), c, alice, "shop", 1000, newKey())
			if err == nil && d.outcome == "posted" {
				original = append(original, d.id)
				return
			}
			if state(err) != "55P03" {
				t.Fatalf("got %q, %v", d.outcome, err)
			}
		}
		t.Fatal("six credits met the same shard")
	}
	for range 5 {
		credit()
	}
	late := f.app()
	run(t, late, "BEGIN")
	open := settle(t, late, binh, "shop", 50000, newKey(), "posted")
	for range 25 {
		credit()
	}

	first, seen := read(t, h, shop, "")
	if first.Balance != "1030000" || len(seen) != 20 || first.Next == nil {
		t.Fatalf("first page: got balance %s with %d entries", first.Balance, len(seen))
	}
	run(t, late, "COMMIT")
	older, rest := read(t, h, shop, *first.Next)
	if older.Next != nil {
		t.Fatal("expected two pages")
	}
	seen = append(seen, rest...)
	for _, id := range original {
		if n := len(slices.DeleteFunc(slices.Clone(seen), func(s string) bool { return s != id })); n != 1 {
			t.Fatalf("an entry of the first snapshot appears %d times", n)
		}
	}
	// 30 credits, the opening one and the late one, which has its own place.
	if len(seen) != 32 || slices.Index(rest, open.id) != 5 {
		t.Fatalf("expected 32 entries with the late one in seq order, got %d with it at %d", len(seen), slices.Index(rest, open.id))
	}
	if fresh, _ := read(t, h, shop, ""); fresh.Balance != "1080000" {
		t.Fatalf("after a refresh: expected 1080000, got %s", fresh.Balance)
	}
	f.ledger(31)
}

func TestHOT02ShardTimeout(t *testing.T) {
	f := setup(t)
	f.mark(shop, 1)
	h := f.serve()
	release := f.holdShards(shop)
	buf := capture(t)
	key := newKey()
	w := transfer(t, h, alice, "shop", "50000", key)
	status(t, w, 503)
	logged(t, buf, w, "store_error")
	f.ledger(0)
	release()
	status(t, transfer(t, h, alice, "shop", "50000", key), 201)
	f.same("balance", 1050000, f.balance(shop))
	f.ledger(1)
}

// The application repeats a payment after a deadlock. That must be visible, or
// a fault in the lock order would only show as a slow payment.
func TestHOT02DeadlockRetryIsLogged(t *testing.T) {
	f := setup(t)
	h := f.serve()
	// This session never gives up, so PostgreSQL cancels the payment instead.
	other := f.connect("postgres")
	run(t, other, "SET deadlock_timeout='10s'")
	run(t, other, "BEGIN")
	run(t, other, "SELECT FROM app.accounts WHERE id=$1 FOR UPDATE", binh)
	buf := capture(t)
	var w *httptest.ResponseRecorder
	done := make(chan struct{})
	go func() {
		defer close(done)
		w = transfer(t, h, alice, "binh", "50000", newKey())
	}()
	t.Cleanup(func() { <-done })
	for f.number(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database()
        AND $1=ANY(pg_blocking_pids(pid))`, int32(other.PgConn().PID())) == 0 {
		select {
		case <-done:
			t.Fatal("the payment did not wait")
		default:
		}
	}
	run(t, other, "SELECT FROM app.accounts WHERE id=$1 FOR UPDATE", alice)
	run(t, other, "ROLLBACK")
	<-done
	status(t, w, 201)
	f.same("stored sends", 1, f.number("SELECT count(*) FROM app.decisions WHERE kind='send'"))
	f.same("recipient", 1050000, f.balance(binh))
	logged(t, buf, w, "deadlock_retried")
}
