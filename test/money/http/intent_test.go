// nexxo-fp: a24482d0
package moneyhttp_test

import (
	"crypto/rand"
	"crypto/sha256"
	"net/http/httptest"
	"strings"
	"testing"
)

// prepare stores an intent as an assistant of alice would and returns its key.
func (f *fixture) prepare(t *testing.T, targets []string, amounts []int64) (key string) {
	t.Helper()
	digest := sha256.Sum256([]byte(rand.Text()))
	f.exec(t, "INSERT INTO app.agent_tokens(user_id,token_digest,name,auth_version) SELECT id,$2,'Claude',auth_version FROM app.users WHERE id=$1", alice, digest[:])
	if err := f.db.QueryRow(t.Context(), `SELECT i.k::text FROM app.agent_prepare($1,$2,$3) p JOIN app.intents i ON i.id=p.intent_id`,
		digest[:], targets, amounts).Scan(&key); err != nil {
		t.Fatal(err)
	}
	return key
}

// PREP-03: the connection breaks at the COMMIT of a confirmed intent. If the
// payment was stored, the answer is its receipt. If not, the claim is gone as
// well: the intent can be paid while it is open and never after its time.
func TestPREP03LostCommit(t *testing.T) {
	for _, route := range []struct {
		path, body, balances string
		targets              []string
		amounts              []int64
	}{
		{"transfers", `{"to":"binh","amount":"120000","pin":"` + pin + `"}`, "880000,1120000,1000000", []string{"binh"}, []int64{120000}},
		{"batches", batchBody, "830000,1120000,1050000", []string{"binh", "chi"}, []int64{120000, 50000}},
	} {
		for _, tc := range []struct {
			name           string
			after, expires bool
			first, second  int
			sends          int
		}{
			{"stored", true, true, 201, 201, len(route.targets)},
			{"not_stored", false, false, 503, 201, len(route.targets)},
			{"not_stored_then_expired", false, true, 503, 403, 0},
		} {
			t.Run(route.path+"_"+tc.name, func(t *testing.T) {
				loss := &commitLoss{after: tc.after}
				f := setup(t, loss.configure)
				key := f.prepare(t, route.targets, route.amounts)
				post := func() *httptest.ResponseRecorder { return f.call(f.request(t, alice, route.path, key, route.body)) }
				first := post()
				if !loss.cut.Load() || !loss.lookup.Load() {
					t.Fatalf("COMMIT fault or lookup not reached, got HTTP %d", first.Code)
				}
				status(t, first, tc.first)
				if tc.expires {
					f.exec(t, "UPDATE app.intents SET created_at=created_at-interval '1 hour', expires_at=expires_at-interval '1 hour'")
				}
				second := post()
				if second.Code != tc.second {
					t.Fatalf("expected HTTP %d, got %d %s", tc.second, second.Code, second.Body)
				}
				if tc.second == 403 && strings.TrimSpace(second.Body.String()) != `{"error":"intent_closed"}` {
					t.Fatalf("expected intent_closed, got %s", second.Body)
				}
				if tc.after && first.Body.String() != second.Body.String() {
					t.Fatalf("recovery returned another receipt: %s and %s", first.Body, second.Body)
				}
				f.count(t, tc.sends)
				want := route.balances
				if tc.sends == 0 {
					want = "1000000,1000000,1000000"
				}
				f.check(t, "balances", "SELECT string_agg(balance::text, ',' ORDER BY id)=$1 FROM app.wallets", want)
			})
		}
	}
}
