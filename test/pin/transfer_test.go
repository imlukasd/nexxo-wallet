// nexxo-fp: 39db6951
package pin_test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func receiptID(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	status(t, w, 201)
	var body struct {
		ID string `json:"id"`
	}
	must(t, json.Unmarshal(w.Body.Bytes(), &body))
	if body.ID == "" {
		t.Fatal("receipt without an ID")
	}
	return body.ID
}

// PIN-01: without a PIN nothing new can be sent, but reading and receiving work.
func TestPIN01NotSet(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.state("alice", "none", 5)
	refused(t, f.call(f.transfer("alice", 1, "")), 403, "pin_not_set")
	refused(t, f.call(f.transfer("alice", 1, right)), 403, "pin_not_set")
	f.ledger(0, 1000000, 1000000)
	status(t, f.call(f.request("GET", "/v1/wallet", f.users["alice"], "", nil)), 200)
	// Binh has none either and still receives.
	f.setPIN("alice", right)
	status(t, f.call(f.transfer("alice", 1, right)), 201)
	f.ledger(1, 880000, 1120000)
}

// PIN-01: a refusal moves nothing and stores no decision, so the same key can
// still be approved.
func TestPIN01Approval(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	f.state("alice", "active", 5)
	refused(t, f.call(f.transfer("alice", 1, "")), 403, "pin_required")
	f.state("alice", "active", 5)
	refused(t, f.call(f.transfer("alice", 1, wrong)), 403, "pin_incorrect")
	f.state("alice", "active", 4)
	f.ledger(0, 1000000, 1000000)
	for _, malformed := range []string{"48291", "4829155", "48291a", " 482915", "４８２９１５"} {
		status(t, f.call(f.transfer("alice", 1, malformed)), 400)
	}
	f.state("alice", "active", 4)
	id := receiptID(t, f.call(f.transfer("alice", 1, right)))
	f.state("alice", "active", 5)
	f.ledger(1, 880000, 1120000)

	// Another PIN does not make it another payment.
	if receiptID(t, f.call(f.transfer("alice", 1, wrong))) != id {
		t.Fatal("a repeated key returned another decision")
	}
	f.state("alice", "active", 5)
	f.ledger(1, 880000, 1120000)
}

// PIN-01: a decided key needs no PIN, whatever happened to the PIN since.
func TestPIN01Replay(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	id := receiptID(t, f.call(f.transfer("alice", 1, right)))
	changed := f.request("POST", "/v1/transfers", f.users["alice"], key(1), map[string]string{"to": "binh", "amount": "120001"})
	replay := func() {
		t.Helper()
		if receiptID(t, f.call(f.transfer("alice", 1, ""))) != id {
			t.Fatal("replay returned another decision")
		}
	}
	replay()
	refused(t, f.call(changed), 409, "key_reused")
	for range 5 {
		refused(t, f.call(f.transfer("alice", 2, wrong)), 403, "pin_incorrect")
	}
	replay()
	refused(t, f.call(f.transfer("alice", 2, right)), 403, "pin_locked")
	f.ledger(1, 880000, 1120000)
}

// PIN-01: while the first attempt is still running, a retry without a PIN is
// refused. That refusal must not settle or repeat the first one.
func TestPIN01RetryDuringFirstAttempt(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	ctx := t.Context()
	lock, err := f.db.Begin(ctx)
	must(t, err)
	defer lock.Rollback(ctx)
	_, err = lock.Exec(ctx, "SELECT FROM app.accounts WHERE id=$1 FOR UPDATE", f.users["alice"].id)
	must(t, err)
	first := make(chan *httptest.ResponseRecorder, 1)
	r := f.transfer("alice", 1, right)
	go func() { first <- f.call(r) }()
	waitForBlocked(t, lock)
	refused(t, f.call(f.transfer("alice", 1, "")), 403, "pin_required")
	must(t, lock.Rollback(ctx))
	id := receiptID(t, <-first)
	if receiptID(t, f.call(f.transfer("alice", 1, ""))) != id {
		t.Fatal("retry returned another decision")
	}
	f.ledger(1, 880000, 1120000)
}

// PIN-01: a PIN that is replaced after its check approves nothing.
func TestPIN01ReplacedDuringTransfer(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	logs := capture(t)
	f.sql.set("app.clear_pin_tries", func() {
		f.exec("UPDATE app.transfer_pins SET version=version+1")
	})
	w := f.call(f.transfer("alice", 1, right))
	if f.sql.count() != 1 {
		t.Fatal("the PIN was never checked before the transfer")
	}
	refused(t, w, 403, "pin_required")
	f.sql.set("", nil)
	f.ledger(0, 1000000, 1000000)
	if got := causes(t, logs); len(got) != 1 || got[0] != "pin_changed" {
		t.Fatalf("expected one pin_changed record, got %v", got)
	}
	status(t, f.call(f.transfer("alice", 1, right)), 201)
}
