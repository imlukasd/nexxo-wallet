// nexxo-fp: 9dd9dab2
package moneyhttp_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"
	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
)

const (
	origin = "http://localhost:8082"
	alice  = "10000000-0000-4000-8000-000000000001"
	binh   = "10000000-0000-4000-8000-000000000002"
	chi    = "10000000-0000-4000-8000-000000000003"
)

func key(n int) string { return fmt.Sprintf("20000000-0000-4000-8000-%012x", n) }

// The integration runner links the real entry point once the package exists.
var register func(*http.ServeMux, *pgxpool.Pool, edge.Guard, edge.Approve)

// Every new transfer needs a PIN. This suite is about money, so its approver
// accepts any PIN. The restart suite runs the real one with this hash.
const pin = "482915"

var pinPHC = sync.OnceValue(func() string {
	salt := []byte("fixture salt 016")
	hash := argon2.IDKey([]byte(pin), salt, 2, 19456, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=19456,t=2,p=1$%s$%s",
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash))
})

func approve(http.ResponseWriter, *http.Request, string, string) (int, error) { return 1, nil }

type fixture struct {
	db      *pgx.Conn
	pool    *pgxpool.Pool
	handler http.Handler
	cookies map[string]*http.Cookie
}

func setup(t *testing.T, options ...func(*pgxpool.Config)) *fixture {
	t.Helper()
	return setupCluster(t, false, options...)
}

func setupCluster(t *testing.T, loopback bool, options ...func(*pgxpool.Config)) *fixture {
	t.Helper()
	if os.Getenv("MONEY_HTTP_ISOLATED_PG") != "1" {
		t.Skip("run sh test/money/http.sh on disposable PostgreSQL")
	}
	ctx := t.Context()
	const socket = "host=/tmp sslmode=disable user=postgres dbname="
	admin, err := pgx.Connect(ctx, socket+"postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	// Only the executable restart suite needs TCP inside the isolated container.
	want := ""
	if loopback {
		want = "127.0.0.1"
	}
	var listen string
	if err := admin.QueryRow(ctx, "SHOW listen_addresses").Scan(&listen); err != nil || listen != want {
		t.Fatal("unexpected network configuration for disposable PostgreSQL")
	}
	name := "money_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE money_base"); err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, socket+name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	cfg, err := pgxpool.ParseConfig("host=/tmp sslmode=disable user=wallet_app pool_max_conns=4 dbname=" + name)
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range options {
		opt(cfg)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var runtime bool
	if err := pool.QueryRow(ctx, "SELECT session_user='wallet_app' AND current_user='wallet_app'").Scan(&runtime); err != nil || !runtime {
		t.Fatal("expected wallet_app runtime role")
	}
	f := &fixture{db: db, pool: pool, cookies: make(map[string]*http.Cookie)}
	f.check(t, "ordered migrations", `SELECT array_agg(version_id ORDER BY id)=ARRAY[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16]::bigint[]
        FROM migration.goose_db_version WHERE version_id>0 AND is_applied`)
	for id, handle := range map[string]string{alice: "alice", binh: "binh", chi: "chi"} {
		if _, err := pool.Exec(ctx, "INSERT INTO app.users(id,handle,password_phc) VALUES($1,$2,'unused')", id, handle); err != nil {
			t.Fatal(err)
		}
		f.exec(t, "INSERT INTO app.transfer_pins(user_id,pin_phc,version,tries) VALUES($1,$2,1,0)", id, pinPHC())
		var raw [32]byte
		rand.Read(raw[:])
		digest := sha256.Sum256(raw[:])
		if _, err := pool.Exec(ctx, "INSERT INTO app.sessions(token_digest,user_id) VALUES($1,$2)", digest[:], id); err != nil {
			t.Fatal(err)
		}
		f.cookies[id] = &http.Cookie{Name: "wallet_dev", Value: base64.RawURLEncoding.EncodeToString(raw[:])}
	}
	authService := auth.New(pool, false)
	mux := http.NewServeMux()
	if register != nil {
		register(mux, pool, edge.NewGuard(authService.Resolve), approve)
	}
	f.handler = edge.Middleware(origin, mux)
	f.check(t, "opening credits", `SELECT count(*)=3 AND bool_and(kind='seed' AND amount=1000000) FROM app.decisions`)
	return f
}

func (f *fixture) check(t *testing.T, label, sql string, args ...any) {
	t.Helper()
	var ok bool
	if err := f.db.QueryRow(t.Context(), sql, args...).Scan(&ok); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if !ok {
		t.Fatalf("failed database observation: %s", label)
	}
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.db.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) count(t *testing.T, n int) {
	t.Helper()
	f.check(t, "send decision count", "SELECT count(*)=$1 FROM app.decisions WHERE kind='send'", n)
}

func (f *fixture) request(t *testing.T, actor, path, k, body string) *http.Request {
	method := http.MethodGet
	if path == "transfers" || path == "batches" {
		method = http.MethodPost
	}
	r := httptest.NewRequestWithContext(t.Context(), method, "/v1/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-Wallet-Request", "1")
	r.Header.Set("X-Actor-ID", actor)
	if k != "" {
		r.Header.Set("Idempotency-Key", k)
	}
	r.AddCookie(f.cookies[actor])
	return r
}

func (f *fixture) call(r *http.Request) *httptest.ResponseRecorder {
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
	h := res.Header
	if h.Get("Cache-Control") != "no-store" || h.Get("X-Request-ID") == "" || len(h.Values("Set-Cookie")) != 0 || !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		t.Fatal("unexpected response headers")
	}
	if want == 429 && h.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	if want >= 400 && want != 422 {
		code := map[int]string{400: "invalid_request", 401: "unauthorized", 403: "forbidden", 404: "unresolved", 409: "key_reused", 413: "too_large", 415: "unsupported_media", 429: "rate_limited", 500: "internal", 503: "unavailable"}[want]
		var got map[string]string
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 1 || got["error"] != code {
			t.Fatalf("expected error %q", code)
		}
	}
}
