// nexxo-fp: 993a5d36
package moneyhttp_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Hold the first writer at a deferred constraint, after the application has
// finished its statements. The independent connection owns the blocking lock.
func TestCommitBoundary(t *testing.T) {
	for _, mode := range []string{"post", "deny", "abort"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			p := payment(1)
			if mode == "deny" {
				p.to = "alice"
			}
			failure := ""
			if mode == "abort" {
				failure = "RAISE EXCEPTION 'forced commit failure';"
			}
			f.exec(t, `CREATE FUNCTION app.pause_send() RETURNS trigger LANGUAGE plpgsql AS $$
                BEGIN
                  PERFORM pg_advisory_xact_lock(73210);
                  `+failure+`
                  RETURN NEW;
                END $$;
                CREATE CONSTRAINT TRIGGER pause_send AFTER INSERT ON app.decisions
                DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.pause_send();
                SELECT pg_advisory_lock(73210)`)
			defer f.exec(t, "SELECT pg_advisory_unlock_all()")
			r := p.post(t, f)
			w := &observedResponse{rec: httptest.NewRecorder()}
			done := make(chan struct{})
			go func() { defer close(done); f.handler.ServeHTTP(w, r) }()
			deadline := time.Now().Add(2 * time.Second)
			for {
				if w.wrote.Load() {
					t.Fatal("HTTP response before observed COMMIT wait")
				}
				var blocked bool
				err := f.db.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM pg_stat_activity
                    WHERE datname=current_database() AND usename='wallet_app'
                    AND lower(trim(query))='commit' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked)
				if err != nil {
					t.Fatal(err)
				}
				if blocked {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("COMMIT wait never observed")
				}
				time.Sleep(5 * time.Millisecond)
			}
			f.count(t, 0)
			status(t, f.call(p.get(t, f)), 404)
			if w.wrote.Load() {
				t.Fatal("HTTP response while COMMIT still blocked")
			}
			f.exec(t, "SELECT pg_advisory_unlock(73210)")
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("handler did not return after COMMIT release")
			}
			switch mode {
			case "post":
				f.receipt(t, w.rec, 201, p, "posted")
			case "deny":
				f.receipt(t, w.rec, 422, p, "self_transfer")
			case "abort":
				if w.rec.Code != 500 && w.rec.Code != 503 {
					t.Fatalf("expected failed commit, got HTTP %d", w.rec.Code)
				}
				status(t, w.rec, w.rec.Code)
				f.count(t, 0)
				status(t, f.call(p.get(t, f)), 404)
			}
		})
	}
}

// Avoid embedding ResponseRecorder: promoted WriteString would bypass Write.
type observedResponse struct {
	rec   *httptest.ResponseRecorder
	wrote atomic.Bool
}

func (w *observedResponse) Header() http.Header         { return w.rec.Header() }
func (w *observedResponse) WriteHeader(code int)        { w.wrote.Store(true); w.rec.WriteHeader(code) }
func (w *observedResponse) Write(b []byte) (int, error) { w.wrote.Store(true); return w.rec.Write(b) }
func (w *observedResponse) Flush()                      { w.wrote.Store(true); w.rec.Flush() }

func TestResponseObserver(t *testing.T) {
	for _, emit := range []func(*observedResponse){
		func(w *observedResponse) { w.WriteHeader(201) },
		func(w *observedResponse) { io.WriteString(w, "fixture") },
		func(w *observedResponse) { w.Flush() },
	} {
		w := &observedResponse{rec: httptest.NewRecorder()}
		emit(w)
		if !w.wrote.Load() {
			t.Fatal("missed early HTTP response")
		}
	}
}

// The socket is local and unencrypted. Match pgx's complete simple-query
// COMMIT frame only. Fail the test if a driver change bypasses this fault.
type commitLoss struct {
	after                bool
	claimed, cut, lookup atomic.Bool
	overtake             func() // runs once, just before the lookup
}

type faultSocket struct {
	net.Conn
	loss     *commitLoss
	suppress atomic.Bool
}

func (l *commitLoss) configure(c *pgxpool.Config) {
	dial := c.ConnConfig.DialFunc
	c.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &faultSocket{Conn: conn, loss: l}, nil
	}
	c.ConnConfig.Tracer = l
}

func (l *commitLoss) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	sql := strings.ToLower(q.SQL)
	if l.cut.Load() && (strings.Contains(sql, "app.receipts") || strings.Contains(sql, "app.batch_receipts")) {
		if !l.lookup.Swap(true) && l.overtake != nil {
			l.overtake()
		}
	}
	return ctx
}
func (*commitLoss) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (s *faultSocket) Write(b []byte) (int, error) {
	if bytes.EqualFold(b, []byte("Q\x00\x00\x00\x0bcommit\x00")) && s.loss.claimed.CompareAndSwap(false, true) {
		if !s.loss.after {
			s.loss.cut.Store(true)
			s.Conn.Close()
			return len(b), nil
		}
		s.suppress.Store(true)
	}
	return s.Conn.Write(b)
}

func (s *faultSocket) Read(b []byte) (int, error) {
	if !s.suppress.Swap(false) {
		return s.Conn.Read(b)
	}
	// Withhold PostgreSQL's CommandComplete only after proving it says COMMIT.
	want := []byte("C\x00\x00\x00\x0bCOMMIT\x00")
	frame := make([]byte, len(want))
	if _, err := io.ReadFull(s.Conn, frame); err == nil && bytes.Equal(frame, want) {
		s.loss.cut.Store(true)
	}
	s.Conn.Close()
	return 0, io.ErrUnexpectedEOF
}

func TestLostCommit(t *testing.T) {
	for _, mode := range []string{"before", "after", "after_denial"} {
		t.Run(mode, func(t *testing.T) {
			loss := &commitLoss{after: mode != "before"}
			f := setup(t, loss.configure)
			p := payment(1)
			code, outcome := 201, "posted"
			if mode == "after_denial" {
				p.to, code, outcome = "alice", 422, "self_transfer"
			}
			other := intent{chi, p.key, "binh", p.amount}
			// A single autocommit statement leaves the explicit COMMIT fault armed.
			if _, err := f.pool.Exec(t.Context(), "SELECT * FROM app.send($1,$2,'binh',120000,1)", chi, other.key); err != nil {
				t.Fatal(err)
			}
			otherID := f.stored(t, other, "posted")
			if loss.claimed.Load() {
				t.Fatal("setup consumed COMMIT fault")
			}
			w := f.call(p.post(t, f))
			if !loss.cut.Load() {
				t.Fatal("COMMIT fault not reached")
			}
			if !loss.lookup.Load() {
				t.Fatal("missing receipt lookup after connection loss")
			}
			var id string
			if loss.after {
				id = f.receipt(t, w, code, p, outcome)
				f.count(t, 2)
			} else {
				status(t, w, 503)
				f.count(t, 1)
				f.check(t, "no ambiguous send committed", "SELECT NOT EXISTS(SELECT FROM app.decisions WHERE debit=$1)", alice)
				status(t, f.call(p.get(t, f)), 404)
			}
			replay := f.receipt(t, f.call(p.post(t, f)), code, p, outcome)
			if (loss.after && replay != id) || f.stored(t, other, "posted") != otherID {
				t.Fatal("recovery changed a decision ID")
			}
			f.count(t, 2)
			if code == 201 {
				f.history(t, alice, "880000")
				f.history(t, binh, "1240000")
			} else {
				f.history(t, alice, "1000000")
				f.history(t, binh, "1120000")
			}
		})
	}
}

func TestCommitFaultControl(t *testing.T) {
	for _, mode := range []string{"before", "after"} {
		t.Run(mode, func(t *testing.T) {
			loss := &commitLoss{after: mode == "after"}
			f := setup(t, loss.configure)
			ctx := t.Context()
			tx, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, "SELECT * FROM app.send($1,$2,'binh',120000,1)", alice, key(1)); err != nil {
				t.Fatal(err)
			}
			if tx.Commit(ctx) == nil || !loss.cut.Load() {
				t.Fatal("expected loss at controlled COMMIT boundary")
			}
			var visible bool
			err = f.pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM app.receipts WHERE debit=$1 AND k=$2)", alice, key(1)).Scan(&visible)
			if err != nil || !loss.lookup.Load() || visible != loss.after {
				t.Fatal("unexpected result on fresh connection")
			}
			if loss.after {
				f.count(t, 1)
				f.stored(t, payment(1), "posted")
			} else {
				f.count(t, 0)
			}
		})
	}
}
