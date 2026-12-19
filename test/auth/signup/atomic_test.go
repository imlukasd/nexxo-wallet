// nexxo-fp: 6a39b8d1
package signup_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A sequence survives rollback. Only a session INSERT that can already
// see its matching opening entry can trip the marker.
func TestSessionInsertFailure(t *testing.T) {
	for _, withOld := range []bool{false, true} {
		name := "signup_empty"
		if withOld {
			name = "signup_with_session"
		}
		t.Run(name, func(t *testing.T) {
			f := setup(t, name)
			ctx := t.Context()
			var cookies []*http.Cookie
			if withOld {
				cookies = append(cookies, f.issued(t, f.call(request(ctx, "signup", "alice", phrase)), 201, "alice"))
			}
			f.exec(t, `CREATE SEQUENCE app.insert_attempt;
                GRANT USAGE ON SEQUENCE app.insert_attempt TO wallet_app;
                CREATE FUNCTION app.fail_session() RETURNS trigger LANGUAGE plpgsql AS $$
                BEGIN
                    IF EXISTS (SELECT FROM app.journal WHERE credit=NEW.user_id AND kind='seed' AND amount=1000000) THEN
                        PERFORM nextval('app.insert_attempt');
                    END IF;
                    RAISE EXCEPTION 'fixture session failure';
                END $$;
                CREATE TRIGGER fail_session AFTER INSERT ON app.sessions
                FOR EACH ROW EXECUTE FUNCTION app.fail_session()`)
			status(t, f.call(request(ctx, "signup", "bob", phrase, cookies...)), 503)
			f.check(t, "session insert reached after provisioning", "SELECT is_called FROM app.insert_attempt")
			f.counts(t, len(cookies), len(cookies))
			if withOld {
				f.identity(t, f.call(request(ctx, "me", "", "", cookies[0])), 200, "alice")
				f.check(t, "only original opening entry remains", `SELECT count(*)=1 FROM app.decisions d JOIN app.users u ON u.id=d.credit
                    WHERE d.kind='seed' AND u.handle='alice' AND d.amount=1000000`)
			}
		})
	}
}

func TestUnrelatedUniqueViolation(t *testing.T) {
	f := setup(t, "signup_unique")
	f.exec(t, `CREATE FUNCTION app.reject_id() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN RAISE unique_violation USING CONSTRAINT='users_pkey'; END $$;
        CREATE TRIGGER reject_id BEFORE INSERT ON app.users FOR EACH ROW EXECUTE FUNCTION app.reject_id()`)
	status(t, f.call(request(t.Context(), "signup", "alice", phrase)), 503)
	f.counts(t, 0, 0)
}

// Signal actual HTTP writes without reading a ResponseRecorder concurrently.
type watchedResponse struct {
	recorder *httptest.ResponseRecorder
	sent     chan struct{}
}

func (w *watchedResponse) Header() http.Header { return w.recorder.Header() }

func (w *watchedResponse) signal() {
	select {
	case w.sent <- struct{}{}:
	default:
	}
}

func (w *watchedResponse) Flush() {
	w.signal()
	w.recorder.Flush()
}

func (w *watchedResponse) WriteHeader(code int) {
	w.signal()
	w.recorder.WriteHeader(code)
}

func (w *watchedResponse) Write(p []byte) (int, error) {
	w.signal()
	return w.recorder.Write(p)
}

func TestResponseObserver(t *testing.T) {
	for _, emit := range []func(*watchedResponse){
		func(w *watchedResponse) { w.Flush() },
		func(w *watchedResponse) { io.WriteString(w, "fixture") },
		func(w *watchedResponse) { w.WriteHeader(201) },
	} {
		w := &watchedResponse{httptest.NewRecorder(), make(chan struct{}, 1)}
		http.SetCookie(w, &http.Cookie{Name: "wallet_dev", Value: "fixture"})
		emit(w)
		select {
		case <-w.sent:
		default:
			t.Fatal("observer missed an HTTP write")
		}
	}
}

type pending struct {
	sent <-chan struct{}
	done <-chan *httptest.ResponseRecorder
}

func (f fixture) start(ctx context.Context) pending {
	w := &watchedResponse{httptest.NewRecorder(), make(chan struct{}, 1)}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		f.handler.ServeHTTP(w, request(ctx, "signup", "alice", phrase))
		done <- w.recorder
	}()
	return pending{w.sent, done}
}

func (p pending) result(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case w := <-p.done:
		return w
	case <-time.After(2 * time.Second):
		t.Fatal("signup did not return")
	}
	return nil
}

// Pause the first transaction at COMMIT, or during the INSERT for cancellation.
// The second transaction must wait on the actual unique index conflict.
func (f fixture) block(t *testing.T, deferred, abort bool) {
	t.Helper()
	timing := ""
	if deferred {
		timing = "DEFERRABLE INITIALLY DEFERRED"
	}
	failure := ""
	if abort {
		failure = "RAISE EXCEPTION 'fixture commit failure';"
	}
	f.exec(t, `CREATE SEQUENCE app.arrivals;
        GRANT USAGE ON SEQUENCE app.arrivals TO wallet_app;
        CREATE FUNCTION app.pause_session() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN
            IF nextval('app.arrivals')=1 THEN
                PERFORM pg_advisory_xact_lock(81234);
                `+failure+`
            END IF;
            RETURN NEW;
        END $$;
        CREATE CONSTRAINT TRIGGER pause_session AFTER INSERT ON app.sessions `+timing+`
        FOR EACH ROW EXECUTE FUNCTION app.pause_session();
        SELECT pg_advisory_lock(81234)`)
}

func (f fixture) waiting(t *testing.T, p pending, blocker int32) int32 {
	t.Helper()
	var pid int32
	f.waitFor(t, "blocked wallet_app transaction", func() bool {
		select {
		case <-p.sent:
			t.Fatal("response written before the expected database wait")
		default:
		}
		err := f.observe.QueryRow(t.Context(), `SELECT coalesce(max(pid),0) FROM pg_stat_activity
            WHERE datname=current_database() AND usename='wallet_app'
            AND $1=ANY(pg_blocking_pids(pid))`, blocker).Scan(&pid)
		if err != nil {
			t.Fatal(err)
		}
		return pid != 0
	})
	return pid
}

func TestDuplicateRace(t *testing.T) {
	for _, tc := range []struct {
		name  string
		abort bool
	}{{"winner_commits", false}, {"winner_rolls_back", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t, tc.name)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f.block(t, true, tc.abort)
			defer f.exec(t, "SELECT pg_advisory_unlock_all()")
			first := f.start(ctx)
			pid := f.waiting(t, first, int32(f.observe.PgConn().PID()))
			second := f.start(ctx)
			f.waiting(t, second, pid)
			f.counts(t, 0, 0)
			select {
			case <-first.sent:
				t.Fatal("HTTP response sent while COMMIT was blocked")
			case <-second.sent:
				t.Fatal("HTTP response sent while the duplicate insert was blocked")
			default:
			}
			f.exec(t, "SELECT pg_advisory_unlock(81234)")
			a, b := first.result(t), second.result(t)
			if tc.abort {
				status(t, a, 503)
				f.issued(t, b, 201, "alice")
			} else {
				f.issued(t, a, 201, "alice")
				status(t, b, 409)
			}
			f.counts(t, 1, 1)
		})
	}
}

func TestCancelSignup(t *testing.T) {
	f := setup(t, "signup_cancel")
	f.block(t, false, false)
	defer f.exec(t, "SELECT pg_advisory_unlock_all()")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := f.start(ctx)
	pid := f.waiting(t, p, int32(f.observe.PgConn().PID()))
	cancel()
	w := p.result(t)
	if w.Code == 201 || len(w.Result().Header.Values("Set-Cookie")) != 0 {
		t.Fatal("cancelled signup issued success or cookie")
	}
	f.waitFor(t, "released connection and transaction", func() bool {
		var idle bool
		err := f.observe.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT FROM pg_stat_activity WHERE pid=$1 AND xact_start IS NOT NULL)`, pid).Scan(&idle)
		if err != nil {
			t.Fatal(err)
		}
		return idle && f.app.Stat().AcquiredConns() == 0
	})
	f.exec(t, "SELECT pg_advisory_unlock(81234)")
	f.counts(t, 0, 0)
	f.issued(t, f.call(request(t.Context(), "signup", "alice", phrase)), 201, "alice")
	f.counts(t, 1, 1)
}
