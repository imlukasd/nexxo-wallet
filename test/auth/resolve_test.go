// nexxo-fp: 64e31ecd
package auth_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"nexxo.local/wallet/internal/auth"
)

// Use a separate database in the disposable container so this case also runs
// alone. Only query cancellation is under test here, not roles or migrations.
func TestResolveCancellationDuringQuery(t *testing.T) {
	if os.Getenv("AUTH_ISOLATED_PG") != "1" {
		t.Skip("run sh test/auth/postgres.sh for isolated PostgreSQL")
	}
	ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	const socket = "host=/tmp user=postgres sslmode=disable "
	admin, err := pgxpool.New(ctx, socket+"dbname=postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, "CREATE DATABASE resolve_cancel"); err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, socket+"dbname=resolve_cancel pool_max_conns=2")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(ctx, `CREATE SCHEMA app;
		CREATE TABLE app.users(id uuid, handle text);
		CREATE TABLE app.sessions(token_digest bytea, user_id uuid, expires_at timestamptz)`)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	if _, err := blocker.Exec(ctx, "LOCK app.sessions IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}

	query, cancel := context.WithCancel(ctx)
	defer cancel()
	r := httptest.NewRequestWithContext(query, "GET", "/v1/me", nil)
	r.AddCookie(&http.Cookie{Name: "wallet_dev", Value: base64.RawURLEncoding.EncodeToString(make([]byte, 32))})
	result := make(chan error, 1)
	go func() {
		_, err := auth.New(db, false).Resolve(r)
		result <- err
	}()

	// A pre-canceled request or an arbitrary sleep would not prove that the
	// SELECT actually reached PostgreSQL. Observe the lock waiter first.
	wait := time.NewTicker(10 * time.Millisecond)
	defer wait.Stop()
	for {
		var blocked bool
		err := blocker.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM pg_locks WHERE relation = 'app.sessions'::regclass
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND mode = 'AccessShareLock' AND NOT granted
			AND pg_backend_pid() = ANY(pg_blocking_pids(pid)))`).Scan(&blocked)
		if err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case <-wait.C:
		case <-result:
			t.Fatal("Resolve finished before a blocked SELECT was observed")
		case <-ctx.Done():
			t.Fatal("no blocked SELECT observed")
		}
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation while lock was held, got %T", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Resolve did not return promptly after cancellation")
	}
	// The blocker still owns one of two slots. The query slot must be reusable.
	recovery, done := context.WithTimeout(ctx, time.Second)
	defer done()
	if err := db.Ping(recovery); err != nil {
		t.Fatal("query slot unavailable after cancellation")
	}
}
