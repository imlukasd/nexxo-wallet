// nexxo-fp: c7bc749f
package moneyhttp_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// SEND-01: the page can tell a new recipient, a known one and a typing error
// apart before any money moves.
func TestRecipient(t *testing.T) {
	f := setup(t)
	month := time.Now().UTC().Format("2006-01")
	look := func(actor, handle string, code int, want string) {
		t.Helper()
		w := f.call(f.lookup(t, actor, handle))
		if w.Code != code || strings.TrimSpace(w.Body.String()) != want {
			t.Fatalf("%s: got %d %s", handle, w.Code, w.Body)
		}
	}
	known := func(handle string, paid bool) string {
		return fmt.Sprintf(`{"handle":%q,"since":%q,"paidBefore":%t}`, handle, month, paid)
	}
	look(alice, "binh", 200, known("binh", false))
	look(alice, "nobody", 404, `{"error":"recipient_not_found"}`)
	for _, handle := range []string{"Binh", "bi", "binh chi", ""} {
		look(alice, handle, 400, `{"error":"invalid_request"}`)
	}

	// A refused transfer is not a payment, and a payment counts for its sender only.
	status(t, f.call(f.request(t, alice, "transfers", key(1), `{"to":"binh","amount":"1000000","pin":"482915"}`)), 201)
	status(t, f.call(f.request(t, alice, "transfers", key(2), `{"to":"chi","amount":"10000","pin":"482915"}`)), 422)
	look(alice, "binh", 200, known("binh", true))
	look(alice, "chi", 200, known("chi", false))
	look(binh, "alice", 200, known("alice", false))

	twice := f.lookup(t, alice, "binh")
	twice.Header.Add("X-Recipient", "chi")
	status(t, f.call(twice), 400)
	stale := f.lookup(t, alice, "binh")
	stale.Header.Set("X-Actor-ID", binh)
	status(t, f.call(stale), 403)
	anonymous := f.lookup(t, alice, "binh")
	anonymous.Header.Del("Cookie")
	status(t, f.call(anonymous), 401)

	// Damage must not look like a typing error.
	f.exec(t, "DELETE FROM app.decisions WHERE kind='seed' AND credit=$1", chi)
	look(alice, "chi", 500, `{"error":"internal"}`)
}

func (f fixture) lookup(t *testing.T, actor, handle string) *http.Request {
	t.Helper()
	r := f.request(t, actor, "recipient", "", "")
	r.Header.Set("X-Recipient", handle)
	return r
}

// SEND-01: a lookup is a way to list handles, so it has its own limit. Using it
// up must not block a transfer.
func TestRecipientLimit(t *testing.T) {
	f := setup(t)
	for i := range 30 {
		if w := f.call(f.lookup(t, alice, fmt.Sprintf("guess_%d", i))); w.Code != 404 {
			t.Fatalf("lookup %d: got %d", i+1, w.Code)
		}
	}
	status(t, f.call(f.lookup(t, alice, "binh")), 429)
	status(t, f.call(f.request(t, alice, "transfers", key(1), `{"to":"binh","amount":"10000","pin":"482915"}`)), 201)
	status(t, f.call(f.lookup(t, binh, "alice")), 200)
}
