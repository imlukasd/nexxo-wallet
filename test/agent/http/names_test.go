// nexxo-fp: ca3b8107
package agenthttp_test

import (
	"fmt"
	"testing"
)

// strangers are 20 names that nobody has. Each one tells the assistant something.
func strangers(t *testing.T, batch int) map[string]any {
	t.Helper()
	lines := make([]line, 20)
	for i := range lines {
		lines[i] = line{fmt.Sprintf("guess_%d_%d", batch, i), "10000"}
	}
	return asked(t, lines...)
}

// PREP-08: 60 names a minute and user, over both tools and every connection. A
// limit that counted calls would let 60 calls try 1,200 names.
func TestPREP08NameLimit(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa", "khoa")
	secret := f.connect("gia").Token
	for i := range 3 {
		f.denied("guessing", secret, "prepare_transfer", strangers(t, i), "recipient_not_found")
	}
	f.denied("one more name", secret, "find_recipient", map[string]any{"query": "hoa"}, "rate_limited", "seconds")
	f.denied("another connection", f.connect("gia").Token, "prepare_transfer", asked(t, lunch...), "rate_limited", "seconds")
	f.intents(0)
	// What reveals no name still works, and so does everybody else.
	f.answer(secret, "get_balance", nil)
	f.denied("a status", secret, "get_transfer_status", map[string]any{"intentId": "30000000-0000-4000-8000-000000000001"}, "not_found")
	f.wallet(f.users["gia"], "GET", "wallet", nil).want(200)

	// The other way round, up to the last name. A refused list costs nothing.
	secret = f.connect("hoa").Token
	f.answer(secret, "find_recipient", map[string]any{"query": "gia"})
	for i := range 2 {
		f.denied("guessing", secret, "prepare_transfer", strangers(t, i), "recipient_not_found")
	}
	f.denied("41 and 20 more", secret, "prepare_transfer", strangers(t, 2), "rate_limited", "seconds")
	for range 19 {
		f.answer(secret, "find_recipient", map[string]any{"query": "gia"})
	}
	f.denied("the 61st", secret, "find_recipient", map[string]any{"query": "gia"}, "rate_limited", "seconds")

	// An input that is refused before anybody is looked up tells nothing.
	secret = f.connect("khoa").Token
	for range 4 {
		args := strangers(t, 0)
		args["pin"] = pin
		f.denied("a PIN", secret, "prepare_transfer", args, "invalid_argument")
	}
	f.answer(secret, "prepare_transfer", asked(t, lunch...))
}

// PREP-08: the first answer was lost and the assistant asks again, as it was
// told. A refusal of the second call must not deny what the first one stored.
func TestPREP08RetryRefused(t *testing.T) {
	const open = "earlier call may still wait"
	f, _, secret := ready(t)
	f.answer(secret, "prepare_transfer", asked(t, dinner...))
	for i := range 2 {
		f.denied("guessing", secret, "prepare_transfer", strangers(t, i), "recipient_not_found")
	}
	f.denied("no names left", secret, "prepare_transfer", strangers(t, 2), "rate_limited", open)

	secret = f.connect("hoa").Token
	f.answer(secret, "prepare_transfer", asked(t, line{"gia", "10000"}))
	f.exec("SELECT app.stop_writes('integrity')")
	f.denied("writes are stopped", secret, "prepare_transfer", asked(t, line{"gia", "10000"}), "transfers_paused", open)
	f.intents(2)
}
