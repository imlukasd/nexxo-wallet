// nexxo-fp: fbc0eb93
package moneyhttp_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
)

// Keep the original ID and request ID outside the application across attempts.
type decision struct {
	intent
	code                   int
	outcome, id, requestID string
}

func (f *fixture) decide(t *testing.T, p intent, code int, outcome string) decision {
	t.Helper()
	w := f.call(p.post(t, f))
	id := f.receipt(t, w, code, p, outcome)
	return decision{p, code, outcome, id, w.Header().Get("X-Request-ID")}
}

func (d decision) replay(t *testing.T, f *fixture) {
	t.Helper()
	again := f.decide(t, d.intent, d.code, d.outcome)
	if again.id != d.id || again.requestID == d.requestID {
		t.Fatal("expected the original decision and a new request ID")
	}
	if f.receipt(t, f.call(d.get(t, f)), 200, d.intent, d.outcome) != d.id {
		t.Fatal("receipt lookup changed the decision ID")
	}
}

func TestID02IntentScope(t *testing.T) {
	f := setup(t)
	p := payment(1)
	first := f.decide(t, p, 201, "posted")
	first.replay(t, f)
	checkOriginal := func(t *testing.T) {
		t.Helper()
		f.count(t, 1)
		if f.stored(t, p, "posted") != first.id {
			t.Fatal("original decision replaced")
		}
		f.history(t, alice, "880000")
		f.history(t, binh, "1120000")
		f.history(t, chi, "1000000")
	}
	checkOriginal(t)
	t.Run("changed_amount", func(t *testing.T) {
		edited := p
		edited.amount = "120001"
		status(t, f.call(edited.post(t, f)), 409)
		checkOriginal(t)
	})
	t.Run("changed_target", func(t *testing.T) {
		edited := p
		edited.to = "chi"
		status(t, f.call(edited.post(t, f)), 409)
		checkOriginal(t)
	})

	status(t, f.call(f.request(t, binh, "receipt", p.key, "")), 404)
	other := f.decide(t, intent{binh, p.key, "chi", p.amount}, 201, "posted")
	next := f.decide(t, payment(2), 201, "posted")
	if first.id == other.id || first.id == next.id || other.id == next.id {
		t.Fatal("independent intents must have distinct decisions")
	}
	for _, d := range []decision{first, other, next} {
		if f.receipt(t, f.call(d.get(t, f)), 200, d.intent, "posted") != d.id {
			t.Fatal("receipt belongs to another intent")
		}
	}
	f.count(t, 3)
	f.history(t, alice, "760000")
	f.history(t, binh, "1120000")
	f.history(t, chi, "1120000")
}

func TestID04LaterFunding(t *testing.T) {
	f := setup(t)
	spend := intent{alice, key(1), "binh", "600000"}
	f.decide(t, spend, 201, "posted")
	spend.key = key(2)
	denied := f.decide(t, spend, 422, "insufficient_funds")
	f.count(t, 2)
	f.history(t, alice, "400000")
	f.history(t, binh, "1600000")

	f.decide(t, intent{binh, key(3), "alice", "300000"}, 201, "posted")
	f.history(t, alice, "700000")
	denied.replay(t, f)
	f.count(t, 3)
	f.history(t, alice, "700000")
	f.history(t, binh, "1300000")

	spend.key = key(4)
	f.decide(t, spend, 201, "posted")
	f.count(t, 4)
	f.history(t, alice, "100000")
	f.history(t, binh, "1900000")
}

func TestID04OverlappingSignup(t *testing.T) {
	f := setup(t)
	// Pause the real signup at COMMIT, after provisioning and session creation.
	// Only this fixture's observer can release the transaction.
	f.exec(t, `CREATE FUNCTION app.pause_signup() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN
          PERFORM pg_advisory_xact_lock(73211);
          RETURN NEW;
        END $$;
        CREATE CONSTRAINT TRIGGER pause_signup AFTER INSERT ON app.sessions
        DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.pause_signup();
        SELECT pg_advisory_lock(73211)`)
	mux := http.NewServeMux()
	auth.New(f.pool, false).Register(mux)
	body := fmt.Sprintf(`{"handle":"dung","password":%q}`, rand.Text())
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	req := httptest.NewRequestWithContext(ctx, "POST", "/v1/signup", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	req.Header.Set("X-Wallet-Request", "1")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		edge.Middleware(origin, mux).ServeHTTP(w, req)
	}()
	defer func() {
		cancel()
		<-done
	}()
	defer f.exec(t, "SELECT pg_advisory_unlock_all()")

	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("signup COMMIT wait not observed")
		case <-done:
			t.Fatalf("signup returned HTTP %d before the controlled release", w.Code)
		case <-tick.C:
		}
		var blocked bool
		err := f.db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity
            WHERE datname=current_database() AND usename='wallet_app'
            AND lower(trim(query))='commit' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked)
		if err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
	}
	f.check(t, "recipient not visible", "SELECT NOT EXISTS(SELECT FROM app.users WHERE handle='dung')")
	t.Log("signup blocked at COMMIT, recipient invisible to observer")
	p := intent{alice, key(1), "dung", "120000"}
	denied := f.decide(t, p, 422, "recipient_not_found")
	t.Log("missing-recipient refusal persisted before signup release")
	f.check(t, "release signup", "SELECT pg_advisory_unlock(73211)")
	select {
	case <-ctx.Done():
		t.Fatal("signup did not complete")
	case <-done:
	}
	cookies := w.Result().Cookies()
	if w.Code != 201 || len(cookies) != 1 || cookies[0].Name != "wallet_dev" {
		t.Fatalf("expected committed signup with a session, got HTTP %d", w.Code)
	}
	var dung string
	if err := f.db.QueryRow(t.Context(), "SELECT id::text FROM app.users WHERE handle='dung'").Scan(&dung); err != nil {
		t.Fatal(err)
	}
	f.cookies[dung] = cookies[0]
	f.history(t, dung, "1000000")
	t.Log("signup committed, recipient and opening credit visible")
	denied.replay(t, f)
	f.count(t, 1)
	f.history(t, alice, "1000000")
	f.history(t, dung, "1000000")
	p.key = key(2)
	f.decide(t, p, 201, "posted")
	f.count(t, 2)
	f.history(t, alice, "880000")
	f.history(t, dung, "1120000")
	t.Log("old key retained refusal, new key posted exactly once")
}
