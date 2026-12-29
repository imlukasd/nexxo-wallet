// nexxo-fp: ef7f00fa
package moneyhttp_test

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
)

type intent struct {
	actor, key, to, amount string
}

func payment(n int) intent { return intent{alice, key(n), "binh", "120000"} }

func (p intent) post(t *testing.T, f *fixture) *http.Request {
	return f.request(t, p.actor, "transfers", p.key, fmt.Sprintf(`{"to":%q,"amount":%q,"pin":%q}`, p.to, p.amount, pin))
}

func (p intent) get(t *testing.T, f *fixture) *http.Request {
	return f.request(t, p.actor, "receipt", p.key, "")
}

// Match the independently specified intent to raw rows before comparing the wire receipt.
func (f *fixture) stored(t *testing.T, p intent, outcome string) string {
	t.Helper()
	var id string
	err := f.db.QueryRow(t.Context(), `SELECT d.id::text FROM app.decisions d
        LEFT JOIN app.users u ON u.id=d.credit
        WHERE d.kind='send' AND d.debit=$1 AND d.k=$2 AND d.target=$3
        AND d.amount::text=$4 AND d.outcome=$5 AND
        CASE WHEN d.outcome IN ('posted','insufficient_funds') THEN u.handle=d.target
             ELSE d.credit IS NULL END`, p.actor, p.key, p.to, p.amount, outcome).Scan(&id)
	if err != nil {
		t.Fatalf("missing or incorrect stored %s decision: %v", outcome, err)
	}
	if outcome == "posted" {
		f.check(t, "one matching debit and credit", `SELECT count(*)=2
            AND count(*) FILTER (WHERE side='debit' AND account_id=$2)=1
            AND count(*) FILTER (WHERE side='credit' AND account_id=(SELECT id FROM app.users WHERE handle=$3))=1
            AND bool_and(amount::text=$4) FROM app.postings WHERE entry_id=$1`, id, p.actor, p.to, p.amount)
	} else {
		f.check(t, "denial has no postings", "SELECT NOT EXISTS(SELECT FROM app.postings WHERE entry_id=$1)", id)
	}
	return id
}

func matches(data []byte, p intent, id, outcome string) bool {
	var got map[string]string
	return json.Unmarshal(data, &got) == nil && maps.Equal(got, map[string]string{
		"id": id, "key": p.key, "actorId": p.actor, "to": p.to, "amount": p.amount, "currency": "VND", "outcome": outcome,
	})
}

func (f *fixture) receipt(t *testing.T, w *httptest.ResponseRecorder, code int, p intent, outcome string) string {
	t.Helper()
	status(t, w, code)
	id := f.stored(t, p, outcome)
	if !matches(w.Body.Bytes(), p, id, outcome) {
		t.Fatal("receipt differs from the intent or stored ID")
	}
	return id
}

func TestTransfer(t *testing.T) {
	f := setup(t)
	p := payment(1)
	first := f.call(p.post(t, f))
	id := f.receipt(t, first, 201, p, "posted")
	replay := f.call(p.post(t, f))
	if f.receipt(t, replay, 201, p, "posted") != id || first.Header().Get("X-Request-ID") == replay.Header().Get("X-Request-ID") {
		t.Fatal("replay needs a stable decision ID and a fresh request ID")
	}
	for _, change := range []intent{{alice, p.key, "chi", p.amount}, {alice, p.key, p.to, "120001"}} {
		status(t, f.call(change.post(t, f)), 409)
	}
	status(t, f.call(f.request(t, alice, "transfers", p.key, `{"to":"binh","amount":"01"}`)), 400)
	if f.receipt(t, f.call(p.get(t, f)), 200, p, "posted") != id {
		t.Fatal("original decision changed")
	}
	for _, user := range []string{binh, chi} {
		status(t, f.call(f.request(t, user, "receipt", p.key, "")), 404)
	}
	f.count(t, 1)
	f.history(t, alice, "880000")
	f.history(t, binh, "1120000")
	f.history(t, chi, "1000000")
}

// Change only the read view in a private clone. Echoing the input with the
// returned ID would hide both faults and leave a committed transfer.
func TestReceiptIntegrity(t *testing.T) {
	for _, mode := range []string{"absent", "wrong_amount"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			view := `CREATE OR REPLACE VIEW app.receipts AS
                SELECT debit,k,id,target,amount,outcome FROM app.decisions WHERE false`
			if mode == "wrong_amount" {
				view = `CREATE OR REPLACE VIEW app.receipts AS
                    SELECT debit,k,id,target,amount+1 AS amount,outcome FROM app.decisions WHERE kind='send'`
			}
			f.exec(t, view)
			w := f.call(payment(1).post(t, f))
			if w.Code != 500 && w.Code != 503 {
				t.Fatalf("expected receipt integrity error, got HTTP %d", w.Code)
			}
			status(t, w, w.Code)
			f.count(t, 0)
			f.history(t, alice, "1000000")
			f.history(t, binh, "1000000")
		})
	}
}

func TestIntentIdentity(t *testing.T) {
	f := setup(t)
	a, b := payment(1), payment(2)
	c := intent{chi, a.key, "binh", a.amount}
	ids := map[string]bool{}
	for _, p := range []intent{a, b, c} {
		id := f.receipt(t, f.call(p.post(t, f)), 201, p, "posted")
		if ids[id] {
			t.Fatal("distinct intents shared a decision ID")
		}
		ids[id] = true
	}
	for _, p := range []intent{b, a, c} {
		f.receipt(t, f.call(p.get(t, f)), 200, p, "posted")
	}
	f.count(t, 3)
	f.history(t, alice, "760000")
	f.history(t, binh, "1360000")
	f.history(t, chi, "880000")
}

func TestDenials(t *testing.T) {
	f := setup(t)
	spend := intent{alice, key(1), "binh", "1000000"}
	f.receipt(t, f.call(spend.post(t, f)), 201, spend, "posted")
	f.history(t, alice, "0")
	denied := intent{alice, key(2), "binh", "10000"}
	missing := intent{alice, key(3), "dung", "10000"}
	self := intent{alice, key(4), "alice", "10000"}
	cases := []struct {
		p      intent
		reason string
	}{{denied, "insufficient_funds"}, {missing, "recipient_not_found"}, {self, "self_transfer"}}
	ids := make([]string, len(cases))
	for i, c := range cases {
		ids[i] = f.receipt(t, f.call(c.p.post(t, f)), 422, c.p, c.reason)
	}
	f.history(t, alice, "0")
	f.history(t, binh, "2000000")
	f.exec(t, "INSERT INTO app.users(handle,password_phc) VALUES('dung','unused')")
	credit := intent{binh, key(5), "alice", "10000"}
	f.receipt(t, f.call(credit.post(t, f)), 201, credit, "posted")
	for i, c := range cases {
		if f.receipt(t, f.call(c.p.post(t, f)), 422, c.p, c.reason) != ids[i] ||
			f.receipt(t, f.call(c.p.get(t, f)), 200, c.p, c.reason) != ids[i] {
			t.Fatal("stored denial changed")
		}
	}
	status(t, f.call(f.request(t, alice, "wallet?before="+ids[0], "", "")), 400)
	denied.key = key(6)
	f.receipt(t, f.call(denied.post(t, f)), 201, denied, "posted")
	f.count(t, 6)
	f.history(t, alice, "0")
}

// Prove the comparison can detect a real ID substituted under an echoed key.
func TestReceiptControl(t *testing.T) {
	f := setup(t)
	a, b := payment(1), payment(2)
	for _, p := range []intent{a, b} {
		if _, err := f.pool.Exec(t.Context(), "SELECT * FROM app.send($1,$2,$3,$4,1)", p.actor, p.key, p.to, int64(120000)); err != nil {
			t.Fatal(err)
		}
	}
	id1, id2 := f.stored(t, a, "posted"), f.stored(t, b, "posted")
	sample := func(id, k string) []byte {
		return fmt.Appendf(nil, `{"id":%q,"key":%q,"actorId":%q,"to":"binh","amount":"120000","currency":"VND","outcome":"posted"}`, id, k, alice)
	}
	if !matches(sample(id2, b.key), b, id2, "posted") || matches(sample(id1, a.key), b, id2, "posted") || matches(sample(id1, b.key), b, id2, "posted") {
		t.Fatal("receipt comparison missed substitution or rejected valid control")
	}
}
