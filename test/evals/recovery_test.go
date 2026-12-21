// nexxo-fp: 78b26dbc
package evals

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Only arm after both signup transactions have completed. Match a complete
// pgx simple-query COMMIT on the disposable socket. Fail closed on protocol drift.
type commitProbe struct {
	after        bool
	armed, fired atomic.Bool
}

type testSocket struct {
	net.Conn
	probe   *commitProbe
	waiting atomic.Bool
}

func (p *commitProbe) install(cfg *pgxpool.Config) {
	dial := cfg.ConnConfig.DialFunc
	cfg.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &testSocket{Conn: c, probe: p}, nil
	}
}

func (c *testSocket) Write(b []byte) (int, error) {
	if bytes.EqualFold(b, []byte("Q\x00\x00\x00\x0bcommit\x00")) && c.probe.armed.CompareAndSwap(true, false) {
		if !c.probe.after {
			c.Close()
			c.probe.fired.Store(true)
			return len(b), nil
		}
		c.waiting.Store(true)
	}
	return c.Conn.Write(b)
}

func (c *testSocket) Read(b []byte) (int, error) {
	if !c.waiting.Swap(false) {
		return c.Conn.Read(b)
	}
	// Discard a verified CommandComplete before pgx receives it.
	want := []byte("C\x00\x00\x00\x0bCOMMIT\x00")
	frame := make([]byte, len(want))
	_, err := io.ReadFull(c.Conn, frame)
	c.probe.fired.Store(err == nil && bytes.Equal(frame, want))
	c.Close()
	return 0, io.ErrUnexpectedEOF
}

func (s *scenario) waitFor(sql string, limit time.Duration) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), limit)
	defer cancel()
	for {
		// The blocker holds a transaction. Refresh its cached activity snapshot
		// on every poll so we can also observe the writer leaving.
		if _, err := s.db.Exec(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
			s.t.Fatal("could not refresh activity snapshot")
		}
		var ok bool
		if err := s.db.QueryRow(ctx, sql).Scan(&ok); err != nil {
			s.t.Fatal("database precondition not observed before deadline")
		}
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCommitRecovery(t *testing.T) {
	for _, mode := range []string{"prevent_commit", "lose_acknowledgement"} {
		t.Run(mode, func(t *testing.T) {
			probe := &commitProbe{after: mode == "lose_acknowledgement"}
			s := start(t, probe.install, "alice", "binh")
			p := s.instruction("alice", "binh", 1, 120000, "posted")
			probe.armed.Store(true)
			resp, err := s.server.Client().Do(s.post(p))
			check(t, err)
			defer resp.Body.Close()
			if !probe.fired.Load() {
				t.Fatal("COMMIT boundary not proven")
			}
			s.waitFor(`SELECT NOT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
				AND usename='wallet_app' AND xact_start IS NOT NULL)`, 2*time.Second)
			if probe.after {
				// A verified fresh lookup can resolve uncertainty immediately.
				if resp.StatusCode == 201 {
					p = s.bind(p, readResponse(t, resp, 201))
				} else {
					readResponse(t, resp, 503)
					p = s.bind(p, s.call(s.lookup(p), 200))
				}
				s.verify(p)
			} else {
				readResponse(t, resp, 503)
				s.call(s.lookup(p), 404)
				s.verify()
			}
			p = s.send(p)
			s.send(p)
			s.verify(p)
		})
	}
}

func TestBlockedCancellation(t *testing.T) {
	s := start(t, nil, "alice", "binh")
	p := s.instruction("alice", "binh", 1, 120000, "posted")
	ctx := t.Context()
	lock, err := s.db.Begin(ctx)
	check(t, err)
	defer lock.Rollback(ctx)
	// Block on the second account so the writer already holds the first.
	var id string
	check(t, lock.QueryRow(ctx, `SELECT id::text FROM app.accounts WHERE owner_id IS NOT NULL
		ORDER BY id DESC LIMIT 1 FOR UPDATE`).Scan(&id))
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req := s.post(p).WithContext(cancelCtx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handler.ServeHTTP(httptest.NewRecorder(), req)
	}()
	s.waitFor(`SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
		AND usename='wallet_app' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`, time.Second)
	s.call(s.lookup(p), 404)
	select {
	case <-done:
		t.Fatal("writer completed before cancellation")
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked handler did not stop")
	}
	s.waitFor(`SELECT NOT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
		AND usename='wallet_app' AND xact_start IS NOT NULL)`, time.Second)
	_, err = lock.Exec(ctx, "SELECT id FROM app.accounts WHERE owner_id IS NOT NULL FOR UPDATE NOWAIT")
	check(t, err)
	check(t, lock.Rollback(ctx))
	func() {
		limit, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		for i := int32(0); i < s.pool.Config().MaxConns; i++ {
			conn, err := s.pool.Acquire(limit)
			check(t, err)
			defer conn.Release()
			check(t, conn.Ping(limit))
		}
	}()
	s.verify()
	s.verify(s.send(p))
}
