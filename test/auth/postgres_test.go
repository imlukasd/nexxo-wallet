// nexxo-fp: d68dcac3
package auth_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"
	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
)

const userID = "11111111-1111-4111-8111-111111111111"
const otherID = "22222222-2222-4222-8222-222222222222"

// Run only against the private Unix socket created by test/auth/postgres.sh.
// This fixture models the 001 identity columns. It does not implement 001 or 002.
func TestIsolatedSessions(t *testing.T) {
	if os.Getenv("AUTH_ISOLATED_PG") != "1" {
		t.Skip("run sh test/auth/postgres.sh for isolated PostgreSQL")
	}
	ctx := t.Context()
	connect := func(role string) *pgxpool.Pool {
		config, err := pgxpool.ParseConfig("host=/tmp user=" + role + " dbname=postgres sslmode=disable pool_max_conns=3")
		if err != nil {
			t.Fatal("invalid local pool config")
		}
		pool, err := pgxpool.NewWithConfig(ctx, config)
		if err != nil {
			t.Fatal("invalid local pool config")
		}
		t.Cleanup(pool.Close)
		return pool
	}
	admin := connect("postgres")
	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture SQL failed (%T)", err)
		}
	}
	exec(t, `CREATE ROLE wallet_app LOGIN;
        CREATE ROLE fixture_owner NOLOGIN;
        CREATE SCHEMA app AUTHORIZATION fixture_owner;
        SET ROLE fixture_owner;
        CREATE TABLE app.users(id uuid PRIMARY KEY,handle text UNIQUE NOT NULL,password_phc text NOT NULL);
        GRANT USAGE ON SCHEMA app TO wallet_app;
        GRANT SELECT, INSERT ON app.users TO wallet_app;
        RESET ROLE;`)
	migration, err := os.ReadFile("db/003_auth.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, ok := strings.Cut(string(migration), "-- +goose Down")
	if !ok || !strings.Contains(up, "-- +goose Up") {
		t.Fatal("missing Goose markers")
	}
	exec(t, "BEGIN; SET LOCAL ROLE fixture_owner;\n"+up+"\nCOMMIT;")
	// Seed a canonical PHC without calling the production encoder.
	raw := strings.Repeat("\u00e9", 15)
	salt := make([]byte, 16)
	key := argon2.IDKey([]byte(raw), salt, 2, 19*1024, 1, 32)
	phc := "$argon2id$v=19$m=19456,t=2,p=1$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key)
	exec(t, "INSERT INTO app.users VALUES ($1,'alice',$2),($3,'bob',$2)", userID, phc, otherID)
	app := connect("wallet_app")
	makeHandler := func() http.Handler {
		s := auth.New(app, false)
		mux := http.NewServeMux()
		s.Register(mux)
		mux.HandleFunc("GET /v1/wallet", edge.NewGuard(s.Resolve)(func(w http.ResponseWriter, r *http.Request, u edge.User) { edge.JSON(w, 200, u) }))
		return edge.Middleware("http://localhost:8081", mux)
	}
	h := makeHandler()
	request := func(path, body string, c *http.Cookie, actor string) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/v1/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Wallet-Request", "1")
		r.Header.Set("Origin", "http://localhost:8081")
		if c != nil {
			r.AddCookie(c)
		}
		if actor != "" {
			r.Header.Set("X-Actor-ID", actor)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	expect := func(t *testing.T, w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Request-ID") == "" {
			t.Fatalf("expected %d and common headers, got %d", status, w.Code)
		}
		if status >= 400 && w.Header().Get("Set-Cookie") != "" {
			t.Fatal("changed cookie on error")
		}
	}
	credentials := func(handle, password string) string {
		body, _ := json.Marshal(map[string]string{"handle": handle, "password": password})
		return string(body)
	}
	login := credentials("alice", strings.Repeat("e\u0301", 15))
	issue := func(t *testing.T, body string, old *http.Cookie, id string) *http.Cookie {
		t.Helper()
		w := request("login", body, old, "")
		expect(t, w, 200)
		var identity struct{ User edge.User }
		if json.Unmarshal(w.Body.Bytes(), &identity) != nil || identity.User.ID != id || strings.Contains(w.Body.String(), "password") {
			t.Fatal("invalid identity response")
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].MaxAge != 43200 || !cookies[0].HttpOnly {
			t.Fatal("invalid session cookie")
		}
		return cookies[0]
	}
	count := func(t *testing.T, want int) {
		t.Helper()
		var n int
		if err := admin.QueryRow(ctx, "SELECT count(*) FROM app.sessions").Scan(&n); err != nil || n != want {
			t.Fatalf("expected %d sessions, got %d", want, n)
		}
	}

	t.Run("generic_rejections", func(t *testing.T) {
		for _, body := range []string{credentials("alice", raw+"x"), credentials("missing", raw)} {
			w := request("login", body, nil, "")
			expect(t, w, 401)
			if strings.TrimSpace(w.Body.String()) != `{"error":"unauthorized"}` {
				t.Fatal("credential details disclosed")
			}
		}
		count(t, 0)
	})

	first := issue(t, login, nil, userID)
	t.Run("storage_and_identity", func(t *testing.T) {
		var stored []byte
		var seconds float64
		if err := admin.QueryRow(ctx, "SELECT token_digest,extract(epoch FROM expires_at-clock_timestamp())::float8 FROM app.sessions").Scan(&stored, &seconds); err != nil {
			t.Fatal("session lookup failed")
		}
		token, err := base64.RawURLEncoding.DecodeString(first.Value)
		want := sha256.Sum256(token)
		if err != nil || len(token) != 32 || !bytes.Equal(stored, want[:]) || seconds < 43190 || seconds > 43200 {
			t.Fatal("invalid persisted digest or absolute expiry")
		}
		me := request("me", "", first, otherID)
		expect(t, me, 200)
		if !strings.Contains(me.Body.String(), userID) || strings.Contains(me.Body.String(), otherID) {
			t.Fatal("client chose identity")
		}
		expect(t, request("wallet", "", first, otherID), 403)
		expect(t, request("wallet", "", first, userID), 200)
		checkSQL := func(code, sql string, args ...any) {
			t.Helper()
			_, err := app.Exec(ctx, sql, args...)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != code {
				t.Fatalf("expected SQLSTATE %s", code)
			}
		}
		checkSQL("42501", "UPDATE app.sessions SET expires_at=clock_timestamp()")
		const insert = "INSERT INTO app.sessions(token_digest,user_id) VALUES ($1,$2)"
		checkSQL("23514", insert, []byte{1}, userID)
		checkSQL("23503", insert, make([]byte, 32), "33333333-3333-4333-8333-333333333333")
		count(t, 1)
	})

	t.Run("rollback_and_replay", func(t *testing.T) {
		exec(t, "ALTER TABLE app.sessions ADD CONSTRAINT fail_insert CHECK(false) NOT VALID")
		expect(t, request("login", login, first, ""), 503)
		exec(t, "ALTER TABLE app.sessions DROP CONSTRAINT fail_insert")
		expect(t, request("me", "", first, ""), 200)
		count(t, 1)
		next := issue(t, credentials("bob", raw), first, otherID)
		if first.Value == next.Value {
			t.Fatal("cookie reused")
		}
		expect(t, request("me", "", first, ""), 401)
		expect(t, request("me", "", next, ""), 200)
		count(t, 1)
		exec(t, "REVOKE DELETE ON app.sessions FROM wallet_app")
		expect(t, request("logout", "{}", next, ""), 503)
		exec(t, "GRANT DELETE ON app.sessions TO wallet_app")
		expect(t, request("me", "", next, ""), 200)
		w := request("logout", "{}", next, "")
		expect(t, w, 204)
		if len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge >= 0 {
			t.Fatal("logout left a cookie")
		}
		expect(t, request("me", "", next, ""), 401)
		expect(t, request("logout", "{}", next, ""), 204)
		count(t, 0)
	})

	t.Run("absolute_expiry_and_store_failure", func(t *testing.T) {
		c := issue(t, login, nil, userID)
		exec(t, "REVOKE SELECT ON app.sessions FROM wallet_app")
		expect(t, request("me", "", c, ""), 503)
		exec(t, "GRANT SELECT ON app.sessions TO wallet_app")
		exec(t, "UPDATE app.sessions SET expires_at=clock_timestamp()")
		expect(t, request("me", "", c, ""), 401)
		expect(t, request("logout", "{}", c, ""), 204)
		count(t, 0)
	})

	t.Run("concurrent_revocation", func(t *testing.T) {
		c := issue(t, login, nil, userID)
		results := make(chan *httptest.ResponseRecorder, 2)
		for range 2 {
			go func() { results <- request("logout", "{}", c, "") }()
		}
		for range 2 {
			expect(t, <-results, 204)
		}
		expect(t, request("me", "", c, ""), 401)
		count(t, 0)
	})

	t.Run("throttle", func(t *testing.T) {
		h = makeHandler()
		for range 10 {
			expect(t, request("login", credentials("unknown", raw), nil, ""), 401)
		}
		w := request("login", credentials("unknown", raw), nil, "")
		expect(t, w, 429)
		if w.Header().Get("Retry-After") == "" {
			t.Fatal("missing retry delay")
		}
		count(t, 0)
	})
	t.Run("address_limit", func(t *testing.T) {
		h = makeHandler()
		for i := range 30 {
			body := credentials("missing"+string(rune('a'+i/10)), raw)
			expect(t, request("login", body, nil, ""), 401)
		}
		expect(t, request("login", login, nil, ""), 429)
		count(t, 0)
	})
	// from sends a login from a chosen client address. request() uses the
	// httptest default peer 192.0.2.1, which acts as the victim's network.
	from := func(addr, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1/login", strings.NewReader(body))
		r.RemoteAddr = addr
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Wallet-Request", "1")
		r.Header.Set("Origin", "http://localhost:8081")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	wrong := credentials("alice", raw+"x")
	t.Run("victim_not_locked", func(t *testing.T) {
		// AUTH-02a: ten failures from network X leave network Y able to sign in.
		h = makeHandler()
		for range 10 {
			expect(t, from("198.51.100.7:1000", wrong), 401)
		}
		c := issue(t, login, nil, userID)
		count(t, 1)
		expect(t, request("logout", "{}", c, ""), 204)
		count(t, 0)
	})
	t.Run("pair_bound", func(t *testing.T) {
		// AUTH-02b: the exhausted network stays limited, even with the right password.
		h = makeHandler()
		for range 10 {
			expect(t, from("198.51.100.7:1000", wrong), 401)
		}
		w := from("198.51.100.7:1000", login)
		expect(t, w, 429)
		if w.Header().Get("Retry-After") == "" {
			t.Fatal("missing retry delay")
		}
		count(t, 0)
	})
	t.Run("handle_bound", func(t *testing.T) {
		// AUTH-02c: distributed guessing is bounded at 100 attempts per handle.
		h = makeHandler()
		bob := credentials("bob", raw+"x")
		for i := range 100 {
			if w := from(fmt.Sprintf("10.1.%d.%d:1000", i/250, i%250+1), bob); w.Code != 401 {
				t.Fatalf("attempt %d from a new network: got %d, want 401", i+1, w.Code)
			}
		}
		w := from("10.2.0.1:1000", credentials("bob", raw))
		expect(t, w, 429)
		if w.Header().Get("Retry-After") == "" {
			t.Fatal("missing retry delay")
		}
		count(t, 0)
	})
	t.Run("log_redaction", func(t *testing.T) {
		// AUTH-02d: a failed login logs its request ID and cause only.
		h = makeHandler()
		var buf bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
		w := from("198.51.100.8:1000", wrong)
		slog.SetDefault(previous)
		expect(t, w, 401)
		found := false
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			var record struct {
				RequestID string `json:"request_id"`
				Route     string `json:"route"`
				Outcome   string `json:"outcome"`
				Status    int    `json:"status"`
			}
			if json.Unmarshal([]byte(line), &record) == nil && record.RequestID == w.Header().Get("X-Request-ID") &&
				record.Route == "/v1/login" && record.Outcome == "unauthorized" && record.Status == 401 {
				found = true
			}
		}
		if !found {
			t.Fatal("missing unauthorized record with the response request ID")
		}
		for _, secret := range []string{"alice", raw, "198.51.100.8", userID} {
			if strings.Contains(buf.String(), secret) {
				t.Fatal("log output contains a handle, password, address or user ID")
			}
		}
		count(t, 0)
	})
	t.Run("cancellation", func(t *testing.T) {
		h = makeHandler()
		c := issue(t, login, nil, userID)
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		r := httptest.NewRequestWithContext(canceled, "GET", "/v1/me", nil)
		r.AddCookie(c)
		if _, err := auth.New(app, false).Resolve(r); err == nil {
			t.Fatal("canceled read succeeded")
		}
		wait, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		if app.Ping(wait) != nil {
			t.Fatal("pool did not recover")
		}
		expect(t, request("logout", "{}", c, ""), 204)
		count(t, 0)
	})
}
