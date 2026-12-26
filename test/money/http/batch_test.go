// nexxo-fp: a8ee6c92
package moneyhttp_test

import (
	"context"
	"encoding/json/v2"
	"net/http/httptest"
	"strings"
	"testing"

	"nexxo.local/wallet/internal/edge"
)

const batchBody = `{"lines":[{"to":"binh","amount":"120000"},{"to":"chi","amount":"50000"}],"pin":"` + pin + `"}`

// The connection breaks at COMMIT, before or after PostgreSQL has stored the
// batch. The answer must tell a decided batch from an unknown one, and a
// repeated key must decide once in every case.
func TestBATCH02LostCommit(t *testing.T) {
	for _, mode := range []string{"before", "after", "after_denial"} {
		t.Run(mode, func(t *testing.T) {
			loss := &commitLoss{after: mode != "before"}
			f := setup(t, loss.configure)
			body, code, sends := batchBody, 201, 2
			balances := "830000,1120000,1050000"
			if mode == "after_denial" {
				body, code, sends = strings.Replace(batchBody, "chi", "nobody", 1), 422, 0
				balances = "1000000,1000000,1000000"
			}
			post := func() *httptest.ResponseRecorder { return f.call(f.request(t, alice, "batches", key(1), body)) }
			id := func(w *httptest.ResponseRecorder) string {
				t.Helper()
				status(t, w, code)
				var body struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.ID == "" {
					t.Fatal("receipt without an ID")
				}
				return body.ID
			}
			w := post()
			if !loss.cut.Load() {
				t.Fatalf("COMMIT fault not reached, got HTTP %d", w.Code)
			}
			if !loss.lookup.Load() {
				t.Fatal("missing receipt lookup after connection loss")
			}
			var first string
			if loss.after {
				first = id(w)
				f.count(t, sends)
			} else {
				status(t, w, 503)
				f.count(t, 0)
				status(t, f.call(f.request(t, alice, "batch-receipt", key(1), "")), 404)
			}
			if again := id(post()); loss.after && again != first {
				t.Fatal("recovery returned another batch")
			}
			f.count(t, sends)
			f.check(t, "balances", `SELECT string_agg(balance::text, ',' ORDER BY id)=$1 FROM app.wallets`, balances)
			f.check(t, "one batch", "SELECT count(*)=1 FROM app.batches")
		})
	}
}

// The commit never arrived, and a repeat of the same key was decided before the
// first request looked it up. It finds a decision with another ID. That is no
// fault of the ledger, so it must not stop writes for everybody.
func TestBATCH02RepeatOvertakesLostCommit(t *testing.T) {
	for _, tc := range []struct {
		path, body, repeat string
		sends              int
	}{
		{"batches", batchBody, "SELECT app.send_batch($1,$2,ARRAY['binh','chi'],ARRAY[120000,50000]::bigint[],1)", 2},
		{"transfers", `{"to":"binh","amount":"120000","pin":"` + pin + `"}`, "SELECT app.send($1,$2,'binh',120000,1)", 1},
	} {
		t.Run(tc.path, func(t *testing.T) {
			loss := &commitLoss{}
			f := setup(t, loss.configure)
			loss.overtake = func() { f.exec(t, tc.repeat, alice, key(1)) }
			alarms := 0
			breaker := edge.Breaker{Save: func(context.Context) error { alarms++; return nil }}
			f.handler = breaker.Wrap(f.handler)
			w := f.call(f.request(t, alice, tc.path, key(1), tc.body))
			if !loss.cut.Load() || !loss.lookup.Load() {
				t.Fatalf("fault not reached, got HTTP %d", w.Code)
			}
			if alarms != 0 {
				t.Fatal("a healthy ledger stopped all writes")
			}
			status(t, w, 503)
			f.count(t, tc.sends)
			status(t, f.call(f.request(t, alice, tc.path, key(1), tc.body)), 201)
			f.count(t, tc.sends)
		})
	}
}
