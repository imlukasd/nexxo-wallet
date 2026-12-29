// nexxo-fp: cd24d693
package hot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func ask(t *testing.T, h http.Handler, method, path, from, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	for name, value := range map[string]string{"Origin": origin, "X-Wallet-Request": "1",
		"Content-Type": "application/json", "X-Actor-ID": from, "Idempotency-Key": key} {
		r.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func batchBody(pin string, lines ...line) string {
	type item struct {
		To     string `json:"to"`
		Amount string `json:"amount"`
	}
	body := map[string]any{}
	if pin != "" {
		body["pin"] = pin
	}
	items := []item{}
	for _, l := range lines {
		items = append(items, item{l.to, fmt.Sprint(l.amount)})
	}
	body["lines"] = items
	data, _ := json.Marshal(body)
	return string(data)
}

func postBatch(t *testing.T, h http.Handler, from, key string, lines ...line) *httptest.ResponseRecorder {
	t.Helper()
	return ask(t, h, "POST", "/v1/batches", from, key, batchBody("482915", lines...))
}

// answers requires this status and exactly this JSON document.
func answers(t *testing.T, w *httptest.ResponseRecorder, code int, want string) {
	t.Helper()
	var got, expected any
	must(t, json.Unmarshal([]byte(want), &expected))
	if w.Code != code || json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, expected) {
		t.Fatalf("expected HTTP %d %s, got %d %s", code, want, w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Request-ID") == "" {
		t.Fatal("unexpected response headers")
	}
}

func refuses(t *testing.T, w *httptest.ResponseRecorder, code int, reason string) {
	t.Helper()
	answers(t, w, code, `{"error":"`+reason+`"}`)
}

func (f *fixture) text(sql string, args ...any) (s string) {
	f.t.Helper()
	must(f.t, f.db.QueryRow(f.t.Context(), sql, args...).Scan(&s))
	return s
}

func TestBATCH01Receipts(t *testing.T) {
	f := setup(t)
	h := f.serve()
	key := newKey()
	refuses(t, ask(t, h, "GET", "/v1/batch-receipt", alice, key, ""), 404, "unresolved")
	w := postBatch(t, h, alice, key, dinner...)
	id := f.text("SELECT id::text FROM app.batches")
	line := func(to string) string {
		return f.text("SELECT id::text FROM app.decisions WHERE kind='send' AND target=$1", to)
	}
	posted := fmt.Sprintf(`{"id":%q,"actorId":%q,"key":%q,"outcome":"posted","total":"400000","currency":"VND","lines":[
        {"id":%q,"to":"binh","amount":"250000"},{"id":%q,"to":"chi","amount":"120000"},{"id":%q,"to":"kiosk","amount":"30000"}]}`,
		id, alice, key, line("binh"), line("chi"), line("kiosk"))
	answers(t, w, 201, posted)
	answers(t, postBatch(t, h, alice, key, dinner...), 201, posted)
	answers(t, ask(t, h, "POST", "/v1/batches", alice, key, batchBody("", dinner...)), 201, posted)
	answers(t, ask(t, h, "GET", "/v1/batch-receipt", alice, key, ""), 200, posted)
	// Nobody else can ask about it, not even somebody who was paid.
	refuses(t, ask(t, h, "GET", "/v1/batch-receipt", binh, key, ""), 404, "unresolved")
	refuses(t, ask(t, h, "GET", "/v1/receipt", alice, key, ""), 404, "unresolved")

	// In the history each line is an ordinary payment.
	page, ids := read(t, h, binh, "")
	if page.Balance != "1250000" || len(ids) != 2 || ids[0] != line("binh") {
		t.Fatalf("binh sees balance %s and entries %v", page.Balance, ids)
	}
	if page, ids = read(t, h, alice, ""); page.Balance != "600000" || len(ids) != 4 {
		t.Fatalf("alice sees balance %s and entries %v", page.Balance, ids)
	}
	f.ledger(3)
	f.batches(1, 0)
}

func TestBATCH01Denials(t *testing.T) {
	f := setup(t)
	h := f.serve()
	latest := func() string { return f.text("SELECT id::text FROM app.batches ORDER BY recorded_at DESC LIMIT 1") }
	short, bad := newKey(), newKey()
	status(t, transfer(t, h, alice, "shop", "900000", newKey()), 201)
	w := postBatch(t, h, alice, short, line{"binh", 60000}, line{"chi", 60000})
	answers(t, w, 422, fmt.Sprintf(`{"id":%q,"actorId":%q,"key":%q,"outcome":"insufficient_funds","total":"120000","currency":"VND","lines":[
        {"to":"binh","amount":"60000","problem":null},{"to":"chi","amount":"60000","problem":null}]}`, latest(), alice, short))
	w = postBatch(t, h, alice, bad, line{"nobody", 10000}, line{"chi", 20000}, line{"alice", 30000})
	denied := fmt.Sprintf(`{"id":%q,"actorId":%q,"key":%q,"outcome":"line_refused","total":"60000","currency":"VND","lines":[
        {"to":"nobody","amount":"10000","problem":"recipient_not_found"},{"to":"chi","amount":"20000","problem":null},
        {"to":"alice","amount":"30000","problem":"self_transfer"}]}`, latest(), alice, bad)
	answers(t, w, 422, denied)
	answers(t, ask(t, h, "GET", "/v1/batch-receipt", alice, bad, ""), 200, denied)
	f.ledger(1)
	f.batches(0, 2)
}

// The PIN suite has the same case without a PIN.
func TestBATCH01CrossedKeys(t *testing.T) {
	f := setup(t)
	h := f.serve()
	batch, single := newKey(), newKey()
	status(t, postBatch(t, h, alice, batch, dinner...), 201)
	status(t, transfer(t, h, alice, "binh", "10000", single), 201)
	refuses(t, transfer(t, h, alice, "binh", "250000", batch), 409, "key_reused")
	refuses(t, ask(t, h, "POST", "/v1/transfers", alice, batch, `{"to":"binh","amount":"250000"}`), 409, "key_reused")
	refuses(t, postBatch(t, h, alice, single, line{"binh", 10000}, line{"chi", 10000}), 409, "key_reused")
	refuses(t, ask(t, h, "POST", "/v1/batches", alice, single, batchBody("", line{"binh", 10000}, line{"chi", 20000})), 409, "key_reused")
	refuses(t, postBatch(t, h, alice, batch, dinner[0], dinner[1]), 409, "key_reused")
	f.ledger(4)
	f.batches(1, 0)
}

func TestBATCH01Body(t *testing.T) {
	f := setup(t)
	h := f.serve()
	many := make([]line, 21)
	for i := range many {
		many[i] = line{fmt.Sprintf("user%d", i), 10000}
	}
	const two = `{"to":"binh","amount":"10000"},{"to":"chi","amount":"10000"}`
	for name, body := range map[string]string{
		"one line":          batchBody("482915", dinner[0]),
		"no lines":          `{"lines":[],"pin":"482915"}`,
		"too many":          batchBody("482915", many...),
		"repeated":          batchBody("482915", dinner[0], dinner[1], dinner[0]),
		"over the limit":    batchBody("482915", line{"binh", 600000}, line{"chi", 400001}),
		"missing lines":     `{"pin":"482915"}`,
		"null lines":        `{"lines":null,"pin":"482915"}`,
		"lines as object":   `{"lines":{"to":"binh","amount":"10000"},"pin":"482915"}`,
		"null line":         `{"lines":[` + two + `,null],"pin":"482915"}`,
		"number":            `{"lines":[{"to":"binh","amount":10000},{"to":"chi","amount":"10000"}],"pin":"482915"}`,
		"null amount":       `{"lines":[{"to":"binh","amount":null},{"to":"chi","amount":"10000"}],"pin":"482915"}`,
		"leading zero":      `{"lines":[{"to":"binh","amount":"010000"},{"to":"chi","amount":"10000"}],"pin":"482915"}`,
		"missing amount":    `{"lines":[{"to":"binh"},{"to":"chi","amount":"10000"}],"pin":"482915"}`,
		"capital handle":    `{"lines":[{"to":"Binh","amount":"10000"},{"to":"chi","amount":"10000"}],"pin":"482915"}`,
		"unknown in line":   `{"lines":[{"to":"binh","amount":"10000","from":"chi"},{"to":"chi","amount":"10000"}],"pin":"482915"}`,
		"unknown outside":   `{"lines":[` + two + `],"pin":"482915","actor":"chi"}`,
		"duplicate in line": `{"lines":[{"to":"binh","to":"shop","amount":"10000"},{"to":"chi","amount":"10000"}],"pin":"482915"}`,
		"duplicate lines":   `{"lines":[` + two + `],"lines":[` + two + `],"pin":"482915"}`,
		"other spelling":    `{"Lines":[` + two + `],"pin":"482915"}`,
		"null pin":          `{"lines":[` + two + `],"pin":null}`,
		"short pin":         `{"lines":[` + two + `],"pin":"48291"}`,
		"trailing value":    `{"lines":[` + two + `],"pin":"482915"}{}`,
		"list":              `[` + two + `]`,
	} {
		// Another payer each time, so the limit of 20 sends a minute stays out of it.
		h := f.serve()
		if w := ask(t, h, "POST", "/v1/batches", alice, newKey(), body); w.Code != 400 {
			t.Errorf("%s: expected HTTP 400, got %d %s", name, w.Code, w.Body)
		}
	}
	big := `{"lines":[` + two + `],"pin":"482915"}` + strings.Repeat(" ", 8192)
	refuses(t, ask(t, h, "POST", "/v1/batches", alice, newKey(), big), 413, "too_large")
	refuses(t, ask(t, h, "POST", "/v1/batches", alice, "not-a-key", batchBody("482915", dinner...)), 400, "invalid_request")
	f.ledger(0)
	f.batches(0, 0)
	status(t, ask(t, h, "POST", "/v1/batches", alice, newKey(), `{"lines":[`+two+`],"pin":"482915"}`), 201)
}

// Each line tells whether a handle exists, so lines have a budget of their own.
func TestBATCH01LineBudget(t *testing.T) {
	f := setup(t)
	h := f.serve()
	guess := func(n int) []line {
		lines := make([]line, 20)
		for i := range lines {
			lines[i] = line{fmt.Sprintf("guess%d_%d", n, i), 10000}
		}
		return lines
	}
	first := newKey()
	status(t, postBatch(t, h, alice, first, guess(0)...), 422)
	status(t, postBatch(t, h, alice, newKey(), guess(1)...), 422)
	status(t, postBatch(t, h, alice, newKey(), guess(2)...), 422)
	w := postBatch(t, h, alice, newKey(), guess(3)...)
	refuses(t, w, 429, "rate_limited")
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	f.batches(0, 3)
	// Repeating a decided key tells nothing new. Other payers have their own budget.
	status(t, postBatch(t, h, alice, first, guess(0)...), 422)
	status(t, postBatch(t, h, binh, newKey(), line{"chi", 10000}, line{"shop", 10000}), 201)
}

// Batches and transfers share the limit of 20 sends a minute.
func TestBATCH01SharedLimit(t *testing.T) {
	f := setup(t)
	h := f.serve()
	for range 10 {
		status(t, transfer(t, h, alice, "binh", "10000", newKey()), 201)
		status(t, postBatch(t, h, alice, newKey(), line{"binh", 10000}, line{"chi", 10000}), 201)
	}
	refuses(t, postBatch(t, h, alice, newKey(), line{"binh", 10000}, line{"chi", 10000}), 429, "rate_limited")
	refuses(t, transfer(t, h, alice, "binh", "10000", newKey()), 429, "rate_limited")
	f.ledger(30)
	f.batches(10, 0)
}

func batchLogged(t *testing.T, buf *bytes.Buffer, w *httptest.ResponseRecorder, outcome string) {
	t.Helper()
	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("expected exactly one log record with outcome %s, got %q", outcome, buf)
	}
	id := w.Header().Get("X-Request-ID")
	if record["outcome"] != outcome || id == "" || record["request_id"] != id || record["route"] != "/v1/batches" {
		t.Fatalf("expected outcome %s with route and request ID, got %v", outcome, record)
	}
	for _, private := range []string{"binh", "chi", "250000", "400000"} {
		if strings.Contains(buf.String(), private) {
			t.Fatal("the log names a recipient or an amount")
		}
	}
}

func TestBATCH02Timeout(t *testing.T) {
	f := setup(t)
	f.mark(shop, 1)
	h := f.serve()
	release := f.holdShards(shop)
	buf := capture(t)
	key, lines := newKey(), []line{{"binh", 250000}, {"shop", 150000}}
	w := postBatch(t, h, alice, key, lines...)
	refuses(t, w, 503, "unavailable")
	batchLogged(t, buf, w, "store_error")
	f.ledger(0)
	f.batches(0, 0)
	release()
	status(t, postBatch(t, h, alice, key, lines...), 201)
	f.balances(map[string]int64{alice: 600000, binh: 1250000, shop: 1150000})
	f.ledger(2)
	f.batches(1, 0)
}

// The whole batch is repeated after a deadlock, once, and the log says so.
// A payer who closes the page while the batch waits must not keep the wallets
// of the other recipients locked.
func TestBATCH02ClientLeaves(t *testing.T) {
	f := setup(t)
	h := f.serve()
	release := f.holdRow(kiosk)
	key := newKey()
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	r := httptest.NewRequestWithContext(ctx, "POST", "/v1/batches", strings.NewReader(batchBody("482915", dinner...)))
	for name, value := range map[string]string{"Origin": origin, "X-Wallet-Request": "1",
		"Content-Type": "application/json", "X-Actor-ID": alice, "Idempotency-Key": key} {
		r.Header.Set(name, value)
	}
	w, done := httptest.NewRecorder(), make(chan struct{})
	go func() { defer close(done); h.ServeHTTP(w, r) }()
	const waiting = `SELECT count(*) FROM pg_stat_activity
        WHERE datname=current_database() AND usename='wallet_app' AND cardinality(pg_blocking_pids(pid))>0`
	for deadline := time.Now().Add(time.Second); f.number(waiting) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the batch never waited")
		}
	}
	leave()
	<-done
	// The kiosk is still locked. Alice and binh, locked by the batch, are free.
	settle(t, f.hurried(), alice, "binh", 1000, newKey(), "posted")
	f.ledger(1)
	f.batches(0, 0)
	release()
	status(t, postBatch(t, h, alice, key, dinner...), 201)
	f.ledger(4)
	f.batches(1, 0)
}

func TestBATCH02DeadlockRetryIsLogged(t *testing.T) {
	f := setup(t)
	h := f.serve()
	other := f.connect("postgres")
	run(t, other, "SET deadlock_timeout='10s'")
	run(t, other, "BEGIN")
	run(t, other, "SELECT FROM app.accounts WHERE id=$1 FOR UPDATE", chi)
	buf := capture(t)
	var w *httptest.ResponseRecorder
	done := make(chan struct{})
	go func() {
		defer close(done)
		w = postBatch(t, h, alice, newKey(), dinner...)
	}()
	t.Cleanup(func() { <-done })
	for f.number(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database()
        AND $1=ANY(pg_blocking_pids(pid))`, int32(other.PgConn().PID())) == 0 {
		select {
		case <-done:
			t.Fatalf("the batch did not wait, got %d", w.Code)
		default:
		}
	}
	run(t, other, "SELECT FROM app.accounts WHERE id=$1 FOR UPDATE", alice)
	run(t, other, "ROLLBACK")
	<-done
	status(t, w, 201)
	batchLogged(t, buf, w, "deadlock_retried")
	f.ledger(3)
	f.batches(1, 0)
}
