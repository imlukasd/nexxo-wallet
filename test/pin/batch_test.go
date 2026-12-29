// nexxo-fp: fed98cac
package pin_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (f *fixture) batch(from string, n int, pin string, lines ...string) *http.Request {
	body := `{"lines":[` + strings.Join(lines, ",") + `]`
	if pin != "" {
		body += `,"pin":"` + pin + `"`
	}
	r := httptest.NewRequestWithContext(f.t.Context(), "POST", "/v1/batches", bytes.NewBufferString(body+"}"))
	r.Header = f.request("POST", "/v1/batches", f.users[from], key(n), nil).Header
	return r
}

const (
	toBinh = `{"to":"binh","amount":"120000"}`
	toChi  = `{"to":"chi","amount":"50000"}`
)

// One PIN approves the whole batch, and a refusal stores nothing.
func TestBATCH01PIN(t *testing.T) {
	f := setup(t, "alice", "binh", "chi")
	refused(t, f.call(f.batch("alice", 1, right, toBinh, toChi)), 403, "pin_not_set")
	f.setPIN("alice", right)
	refused(t, f.call(f.batch("alice", 1, "", toBinh, toChi)), 403, "pin_required")
	refused(t, f.call(f.batch("alice", 1, wrong, toBinh, toChi)), 403, "pin_incorrect")
	f.state("alice", "active", 4)
	f.ledger(0, 1000000, 1000000)
	id := receiptID(t, f.call(f.batch("alice", 1, right, toBinh, toChi)))
	f.state("alice", "active", 5)
	f.ledger(2, 830000, 1120000)

	// A decided key needs no PIN, also once the PIN is locked.
	for range 5 {
		refused(t, f.call(f.batch("alice", 2, wrong, toBinh, toChi)), 403, "pin_incorrect")
	}
	refused(t, f.call(f.batch("alice", 2, right, toBinh, toChi)), 403, "pin_locked")
	if receiptID(t, f.call(f.batch("alice", 1, "", toBinh, toChi))) != id {
		t.Fatal("a repeated key returned another batch")
	}
	f.ledger(2, 830000, 1120000)
}

// A key that was used the other way is refused before anybody asks for a PIN,
// also while the PIN is locked.
func TestBATCH01CrossedKeysNeedNoPIN(t *testing.T) {
	f := setup(t, "alice", "binh", "chi")
	f.setPIN("alice", right)
	receiptID(t, f.call(f.batch("alice", 1, right, toBinh, toChi)))
	receiptID(t, f.call(f.transfer("alice", 2, right)))
	crossed := func() {
		t.Helper()
		refused(t, f.call(f.transfer("alice", 1, "")), 409, "key_reused")
		refused(t, f.call(f.batch("alice", 2, "", toBinh, toChi)), 409, "key_reused")
	}
	crossed()
	for range 5 {
		refused(t, f.call(f.batch("alice", 3, wrong, toBinh, toChi)), 403, "pin_incorrect")
	}
	f.state("alice", "locked", 0)
	crossed()
}

// A PIN that is replaced between its check and the ledger approves nothing.
func TestBATCH01PINReplaced(t *testing.T) {
	f := setup(t, "alice", "binh", "chi")
	f.setPIN("alice", right)
	f.sql.set("app.clear_pin_tries", func() {
		f.sql.set("", nil)
		f.exec("UPDATE app.transfer_pins SET version=version+1 WHERE user_id=$1", f.users["alice"].id)
	})
	refused(t, f.call(f.batch("alice", 1, right, toBinh, toChi)), 403, "pin_required")
	f.ledger(0, 1000000, 1000000)
	receiptID(t, f.call(f.batch("alice", 1, right, toBinh, toChi)))
	f.ledger(2, 830000, 1120000)
}

// Only an approved batch learns which handles exist, so only that one counts
// against the line budget. Four wrong tries would already pass 60 lines.
func TestBATCH01PINBeforeBudget(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = fmt.Sprintf(`{"to":"guess%d","amount":"10000"}`, i)
	}
	for range 4 {
		refused(t, f.call(f.batch("alice", 1, wrong, lines...)), 403, "pin_incorrect")
	}
	status(t, f.call(f.batch("alice", 1, right, lines...)), 422)
	f.ledger(0, 1000000, 1000000)
}
