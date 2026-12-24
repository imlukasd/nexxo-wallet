// nexxo-fp: 9823d62e
package evals

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
	"nexxo.local/wallet/internal/money"
)

const origin = "http://localhost:8083"
const socket = "host=/tmp sslmode=disable user=postgres dbname="

type scenario struct {
	t       *testing.T
	db      *pgx.Conn
	pool    *pgxpool.Pool
	server  *httptest.Server
	handler http.Handler
	users   map[string]*person
}

type person struct {
	id, name, seed string
	cookie         *http.Cookie
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("operation failed (%T)", err)
	}
}

// Only the offline runner provisions this Unix-socket-only cluster and template.
func start(t *testing.T, configure func(*pgxpool.Config), names ...string) *scenario {
	t.Helper()
	if os.Getenv("EVAL_DISPOSABLE_PG") != "1" {
		t.Skip("run sh test/evals/postgres.sh")
	}
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, socket+"postgres")
	check(t, err)
	defer admin.Close(ctx)
	var isolated bool
	check(t, admin.QueryRow(ctx, `SELECT current_setting('listen_addresses')='' AND
		current_setting('cluster_name')='wallet_eval' AND NOT pg_is_in_recovery()`).Scan(&isolated))
	if !isolated {
		t.Fatal("requires isolated evaluator primary")
	}
	name := "eval_" + strings.ToLower(rand.Text())
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE eval_base")
	check(t, err)
	db, err := pgx.Connect(ctx, socket+name)
	check(t, err)
	t.Cleanup(func() { db.Close(context.Background()) })
	cfg, err := pgxpool.ParseConfig("host=/tmp sslmode=disable user=wallet_app pool_max_conns=4 dbname=" + name)
	check(t, err)
	if configure != nil {
		configure(cfg)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	var runtime bool
	check(t, pool.QueryRow(ctx, "SELECT session_user='wallet_app' AND current_user='wallet_app'").Scan(&runtime))
	if !runtime {
		t.Fatal("wrong application role")
	}
	mux := http.NewServeMux()
	authn := auth.New(pool, false)
	authn.Register(mux)
	money.Register(mux, pool, edge.NewGuard(authn.Resolve), authn.ApprovePIN)
	s := &scenario{t: t, db: db, pool: pool, handler: edge.Middleware(origin, mux), users: map[string]*person{}}
	s.server = httptest.NewServer(s.handler)
	t.Cleanup(s.server.Close)
	s.server.Client().Timeout = 8 * time.Second
	for _, name := range names {
		password := rand.Text()
		payload, err := json.Marshal(map[string]string{"handle": name, "password": password})
		check(t, err)
		r := s.request("POST", "/v1/signup", nil, "", string(payload))
		resp, err := s.server.Client().Do(r)
		check(t, err)
		body := readResponse(t, resp, 201)
		var identity struct {
			User struct {
				ID     string `json:"id"`
				Handle string `json:"handle"`
			} `json:"user"`
		}
		check(t, json.Unmarshal(body, &identity))
		if identity.User.ID == "" || identity.User.Handle != name || len(resp.Cookies()) != 1 {
			t.Fatal("signup identity or cookie")
		}
		p := &person{id: identity.User.ID, name: name, cookie: resp.Cookies()[0]}
		check(t, db.QueryRow(ctx, "SELECT id::text FROM app.decisions WHERE kind='seed' AND credit=$1 AND amount=1000000", p.id).Scan(&p.seed))
		s.users[name] = p
		s.call(s.request("POST", "/v1/pin", p, "", fmt.Sprintf(`{"password":%q,"pin":%q}`, password, pin)), 204)
	}
	return s
}

func (s *scenario) request(method, path string, p *person, key, body string) *http.Request {
	s.t.Helper()
	r, err := http.NewRequestWithContext(s.t.Context(), method, s.server.URL+path, strings.NewReader(body))
	check(s.t, err)
	if p != nil {
		r.AddCookie(p.cookie)
		r.Header.Set("X-Actor-ID", p.id)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	if method == "POST" {
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Wallet-Request", "1")
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

func readResponse(t *testing.T, resp *http.Response, code int) []byte {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	check(t, err)
	if len(body) > 65536 || resp.StatusCode != code || resp.Header.Get("X-Request-ID") == "" {
		t.Fatalf("expected HTTP %d, got %d (also require bounded body and request ID)", code, resp.StatusCode)
	}
	return body
}

func (s *scenario) call(r *http.Request, code int) []byte {
	s.t.Helper()
	resp, err := s.server.Client().Do(r)
	check(s.t, err)
	return readResponse(s.t, resp, code)
}

// Every new transfer needs a PIN.
const pin = "482915"

func key(n int) string { return fmt.Sprintf("20000000-0000-4000-8000-%012x", n) }

func (s *scenario) instruction(from, to string, n int, amount int64, outcome string) receipt {
	return receipt{s.users[from].id, key(n), to, amount, "VND", outcome, ""}
}

func (s *scenario) actor(id string) *person {
	for _, p := range s.users {
		if p.id == id {
			return p
		}
	}
	s.t.Fatal("unknown actor")
	return nil
}

func (s *scenario) post(p receipt) *http.Request {
	return s.request("POST", "/v1/transfers", s.actor(p.actorID), p.key,
		fmt.Sprintf(`{"to":%q,"amount":"%d","pin":%q}`, p.to, p.amount, pin))
}

func (s *scenario) lookup(p receipt) *http.Request {
	return s.request("GET", "/v1/receipt", s.actor(p.actorID), p.key, "")
}

func (s *scenario) bind(p receipt, body []byte) receipt {
	s.t.Helper()
	var wire struct {
		ID       string `json:"id"`
		Actor    string `json:"actorId"`
		Key      string `json:"key"`
		To       string `json:"to"`
		Amount   string `json:"amount"`
		Currency string `json:"currency"`
		Outcome  string `json:"outcome"`
	}
	check(s.t, json.Unmarshal(body, &wire, json.RejectUnknownMembers(true)))
	if p.id == "" {
		p.id = wire.ID
	}
	if wire.Amount != strconv.FormatInt(p.amount, 10) {
		s.t.Fatal("receipt amount")
	}
	got := receipt{wire.Actor, wire.Key, wire.To, p.amount, wire.Currency, wire.Outcome, wire.ID}
	if mismatch := compareReceipts([]receipt{p}, []receipt{got}); mismatch != nil {
		s.t.Fatal(mismatch)
	}
	return got
}

func (s *scenario) send(p receipt) receipt {
	s.t.Helper()
	status := 201
	if p.outcome != "posted" {
		status = 422
	}
	return s.bind(p, s.call(s.post(p), status))
}
