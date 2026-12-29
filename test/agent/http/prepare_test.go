// nexxo-fp: c0801d92
package agenthttp_test

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The assistant finds a person, prepares a transfer and reports what the ledger
// says. Paying stays with the wallet, so these tests pay as the page does.

// ask calls a tool and keeps the reply, for its request ID and its raw bytes.
func (f *fixture) ask(secret, tool string, args map[string]any) (*reply, toolResult) {
	f.t.Helper()
	var got toolResult
	r := f.mcp(secret, "tools/call", map[string]any{"name": tool, "arguments": args})
	r.label = tool
	f.result(r, &got)
	return r, got
}

// denied requires a refusal that explains itself and is logged once under its cause.
func (f *fixture) denied(label, secret, tool string, args map[string]any, outcome string, words ...string) {
	f.t.Helper()
	r, got := f.ask(secret, tool, args)
	if !got.IsError || got.StructuredContent != nil || len(got.Content) != 1 {
		f.t.Fatalf("%s: expected a refusal, got %s", label, r.body)
	}
	for _, word := range words {
		if !strings.Contains(got.Content[0].Text, word) {
			f.t.Errorf("%s: expected %q in the refusal, got %q", label, word, got.Content[0].Text)
		}
	}
	for _, wrong := range []string{"SQLSTATE", "app.", "time zone"} {
		if strings.Contains(got.Content[0].Text, wrong) {
			f.t.Errorf("%s: the refusal says %q: %s", label, wrong, got.Content[0].Text)
		}
	}
	f.logged(map[string]any{"route": "/mcp", "outcome": outcome, "request_id": r.header.Get("X-Request-ID")})
}

// asked turns lines into the input of the tool, with whole numbers as amounts.
func asked(t *testing.T, lines ...line) map[string]any {
	t.Helper()
	items := []any{}
	for _, l := range lines {
		amount, err := strconv.Atoi(l.Amount)
		must(t, err)
		items = append(items, map[string]any{"to": l.To, "amount": amount})
	}
	return map[string]any{"lines": items}
}

func (f *fixture) intents(want int) {
	f.t.Helper()
	f.expect(fmt.Sprintf("%d stored", want), "SELECT count(*)=$1 FROM app.intents", want)
}

// PREP-08: from a name in the chat to the result in the ledger, for one person
// and for a list.
func TestPREP08FromChatToLedger(t *testing.T) {
	for _, tc := range []struct {
		name            string
		lines           []line
		total, balances string
	}{
		{"one_person", lunch, "100000", "gia 900000, hoa 1100000, khoa 1000000"},
		{"a_list", dinner, "370000", "gia 630000, hoa 1250000, khoa 1120000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, gia, secret := ready(t)
			var said strings.Builder // everything the assistant was told
			tell := func(tool string, args map[string]any) map[string]any {
				t.Helper()
				got := f.answer(secret, tool, args)
				fmt.Fprintln(&said, got)
				return got
			}
			same(t, "a person who was never paid", tell("find_recipient", map[string]any{"query": " Hoa "}),
				map[string]any{"matches": []any{map[string]any{"handle": "hoa", "paidBefore": false}}, "complete": true})

			made := tell("prepare_transfer", asked(t, tc.lines...))
			id, _ := made["intentId"].(string)
			expires, err := time.Parse(time.RFC3339, fmt.Sprint(made["expiresAt"]))
			must(t, err)
			if left := time.Until(expires); left < 29*time.Minute || left > 31*time.Minute {
				t.Errorf("expected about 30 minutes, got %s", left)
			}
			if note := fmt.Sprint(made["note"]); !strings.Contains(note, "No money has moved") {
				t.Errorf("the answer does not say that nothing was paid: %q", note)
			}
			delete(made, "expiresAt")
			delete(made, "note")
			lines := []any{}
			for _, l := range tc.lines {
				lines = append(lines, map[string]any{"to": l.To, "amount": l.Amount})
			}
			same(t, "what was prepared", made, map[string]any{"intentId": id, "lines": lines, "total": tc.total,
				"currency": "VND", "reviewUrl": origin + "/#intent=" + id})
			f.balances(untouched)

			waiting := f.waiting(gia)
			if len(waiting) != 1 || waiting[0].ID != id || waiting[0].Total != tc.total || waiting[0].PreparedBy != "Claude" {
				t.Fatalf("the wallet does not show it: %+v", waiting)
			}
			if again := tell("prepare_transfer", asked(t, tc.lines...)); again["intentId"] != id {
				t.Fatalf("a repeated call prepared another transfer: %v", again)
			}
			f.intents(1)
			state := func() map[string]any {
				t.Helper()
				got := tell("get_transfer_status", map[string]any{"intentId": id})
				delete(got, "expiresAt")
				return got
			}
			same(t, "before the PIN", state(), map[string]any{"intentId": id, "state": "awaiting", "reason": nil, "transactionIds": []any{}})

			key := *waiting[0].Key
			f.pay(gia, key, pin, tc.lines...).want(201)
			f.balances(tc.balances)
			paid := []any{}
			for _, one := range f.intent(gia, id).TransactionIDs {
				paid = append(paid, one)
			}
			if len(paid) != len(tc.lines) {
				t.Fatalf("expected %d payments, got %v", len(tc.lines), paid)
			}
			same(t, "after the PIN", state(), map[string]any{"intentId": id, "state": "posted", "reason": nil, "transactionIds": paid})
			// The first answer was about this payment. A new request is a new transfer.
			if next := tell("prepare_transfer", asked(t, tc.lines...)); next["intentId"] == id {
				t.Fatal("a paid transfer was offered again")
			}
			f.balances(tc.balances)
			if strings.Contains(said.String(), key) {
				t.Fatal("the assistant was told the key of an intent")
			}
		})
	}
}

// PREP-08: the link leads to the configured wallet, whatever the request claims.
func TestPREP08Link(t *testing.T) {
	_, _, secret := ready(t)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call",
		"params": map[string]any{"name": "prepare_transfer", "arguments": asked(t, lunch...)}})
	must(t, err)
	req, err := http.NewRequestWithContext(t.Context(), "POST", origin+"/mcp", strings.NewReader(string(body)))
	must(t, err)
	req.Host = "127.0.0.1:8082"
	for name, value := range map[string]string{"Authorization": "Bearer " + secret, "Content-Type": "application/json",
		"Accept": "application/json, text/event-stream", "Mcp-Protocol-Version": "2025-11-25",
		"X-Forwarded-Host": "wallet.example", "Forwarded": "host=wallet.example"} {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	must(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	must(t, err)
	if text := string(data); !strings.Contains(text, origin+"/#intent=") || strings.Contains(text, "wallet.example") || strings.Contains(text, "127.0.0.1") {
		t.Fatalf("expected a link to %s, got %d %s", origin, resp.StatusCode, text)
	}
}

// PREP-08: two people match, so the assistant has to ask. Nothing is prepared.
func TestPREP08TwoMatches(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	f.exec("INSERT INTO app.users(handle,password_phc) SELECT unnest(ARRAY['an_nguyen','an_tran','an_stranger']),'unused'")
	f.exec("INSERT INTO app.users(handle,password_phc) SELECT 'friend_'||n,'unused' FROM generate_series(10,20) n")
	f.exec(`INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome,recorded_at)
        SELECT 'send',$1,id,gen_random_uuid(),handle,1000,'posted',now() FROM app.users WHERE handle ~ '^friend|^an_(nguyen|tran)'`, f.users["gia"].id)
	secret := f.connect("gia").Token
	paid := func(handle string) any { return map[string]any{"handle": handle, "paidBefore": true} }
	same(t, "An", f.answer(secret, "find_recipient", map[string]any{"query": "An"}),
		map[string]any{"matches": []any{paid("an_nguyen"), paid("an_tran")}, "complete": true})
	same(t, "nobody", f.answer(secret, "find_recipient", map[string]any{"query": "an_strange"}),
		map[string]any{"matches": []any{}, "complete": true})
	many := f.answer(secret, "find_recipient", map[string]any{"query": "friend"})
	if len(many["matches"].([]any)) != 10 || many["complete"] != false {
		t.Errorf("expected 10 of 11 friends and a note about it, got %v", many)
	}
	f.denied("a guess", secret, "prepare_transfer", asked(t, line{"an_", "100000"}), "recipient_not_found", "an_")
	// Anybody can sign up under the short name. That must not buy the first place.
	f.exec("INSERT INTO app.users(handle,password_phc) VALUES ('an_','unused')")
	same(t, "a stranger with the short name", f.answer(secret, "find_recipient", map[string]any{"query": "an_"}),
		map[string]any{"matches": []any{paid("an_nguyen"), paid("an_tran"), map[string]any{"handle": "an_", "paidBefore": false}}, "complete": true})
	for label, query := range map[string]any{"empty": "", "accents": "Ân", "a wildcard": "%", "21 letters": strings.Repeat("a", 21), "a number": 7} {
		f.denied(label, secret, "find_recipient", map[string]any{"query": query}, "invalid_argument")
	}
	f.intents(0)
}

// PREP-08: every refusal names its reason, is logged and stores nothing.
func TestPREP08Refusals(t *testing.T) {
	f, _, secret := ready(t)
	one := func(to, amount any) map[string]any {
		return map[string]any{"lines": []any{map[string]any{"to": to, "amount": amount}}}
	}
	withPIN := asked(t, lunch...)
	withPIN["pin"] = pin
	pinInLine := asked(t, lunch...)
	pinInLine["lines"].([]any)[0].(map[string]any)["pin"] = pin
	many := make([]line, 21)
	for i := range many {
		many[i] = line{fmt.Sprintf("person_%d", i), "10000"}
	}
	for label, args := range map[string]map[string]any{
		"a PIN": withPIN, "a PIN in a line": pinInLine, "100k": one("hoa", "100k"), "a text": one("hoa", "100000"),
		"a fraction": one("hoa", 1.5), "zero": one("hoa", 0), "below the minimum": one("hoa", 9999), "negative": one("hoa", -5), "too much": one("hoa", 1000001),
		"a display name": one("Hoa", 10000), "nobody named": {"lines": []any{map[string]any{"amount": 10000}}},
		"no line": {"lines": []any{}}, "nothing": {}, "21 lines": asked(t, many...),
		"the same person twice": asked(t, line{"hoa", "10000"}, line{"hoa", "20000"}),
		"over 1,000,000":        asked(t, line{"hoa", "990001"}, line{"khoa", "10000"}),
	} {
		f.denied(label, secret, "prepare_transfer", args, "invalid_argument")
	}
	f.denied("nobody", secret, "prepare_transfer", asked(t, line{"hoa", "10000"}, line{"nobody_yet", "10000"}), "recipient_not_found", "nobody_yet")
	f.denied("the user", secret, "prepare_transfer", asked(t, line{"gia", "10000"}), "self_transfer", "gia")
	f.intents(0)

	for i := range 5 {
		f.answer(secret, "prepare_transfer", asked(t, line{"hoa", strconv.Itoa((i + 1) * 10000)}))
	}
	f.denied("a sixth", secret, "prepare_transfer", asked(t, line{"hoa", "60000"}), "too_many_open", "wallet")
	f.intents(5)
	f.exec("SELECT app.stop_writes('integrity')")
	f.denied("writes are stopped", secret, "prepare_transfer", asked(t, line{"khoa", "10000"}), "transfers_paused", "paused")
	f.intents(5)
	f.balances(untouched)
}

// PREP-08: without an answer from the database nobody knows whether it was
// stored. The refusal says so, and the same call again is safe.
func TestPREP08LostAnswer(t *testing.T) {
	f, _, secret := ready(t)
	hold, err := f.db.Begin(t.Context())
	must(t, err)
	_, err = hold.Exec(t.Context(), "LOCK TABLE app.intents IN ACCESS EXCLUSIVE MODE")
	must(t, err)
	started := time.Now()
	r, got := f.ask(secret, "prepare_transfer", asked(t, dinner...))
	must(t, hold.Rollback(t.Context()))
	if waited := time.Since(started); waited > 5*time.Second {
		t.Errorf("the assistant waited %s", waited)
	}
	if !got.IsError || !strings.Contains(got.Content[0].Text, "may have been stored") || !strings.Contains(got.Content[0].Text, "same lines") {
		t.Errorf("expected an unknown result and safe advice, got %s", r.body)
	}
	f.logged(map[string]any{"route": "/mcp", "outcome": "timeout", "request_id": r.header.Get("X-Request-ID")})
	first := f.answer(secret, "prepare_transfer", asked(t, dinner...))["intentId"]
	if again := f.answer(secret, "prepare_transfer", asked(t, dinner...))["intentId"]; again != first {
		t.Errorf("expected %v again, got %v", first, again)
	}
	f.intents(1)
}

// PREP-08: every end of a transfer, as the ledger tells it.
func TestPREP08States(t *testing.T) {
	f, gia, secret := ready(t)
	prepared := func(lines ...line) (id, key string) {
		t.Helper()
		id, _ = f.answer(secret, "prepare_transfer", asked(t, lines...))["intentId"].(string)
		return id, *f.intent(gia, id).Key
	}
	want := func(id, state string, reason any, payments int) {
		t.Helper()
		got := f.answer(secret, "get_transfer_status", map[string]any{"intentId": id})
		ids, _ := got["transactionIds"].([]any)
		if got["state"] != state || got["reason"] != reason || len(ids) != payments {
			t.Errorf("expected %s, %v and %d payments, got %v", state, reason, payments, got)
		}
	}
	declined, _ := prepared(line{"hoa", "10000"})
	f.wallet(gia, "POST", "intents/dismiss", map[string]string{"id": declined}).want(200)
	want(declined, "dismissed", nil, 0)
	late, _ := prepared(line{"hoa", "20000"})
	f.exec("UPDATE app.intents SET created_at=created_at-interval '1 hour', expires_at=expires_at-interval '1 hour' WHERE id=$1", late)
	want(late, "expired", nil, 0)
	paid, key := prepared(line{"hoa", "600000"})
	short, shortKey := prepared(line{"khoa", "500000"})
	f.pay(gia, key, pin, line{"hoa", "600000"}).want(201)
	f.pay(gia, shortKey, pin, line{"khoa", "500000"})
	want(short, "refused", "insufficient_funds", 0)
	f.exec("UPDATE app.intents SET created_at=created_at-interval '1 hour', expires_at=expires_at-interval '1 hour' WHERE id=$1", paid)
	want(paid, "posted", nil, 1)
	f.balances("gia 400000, hoa 1600000, khoa 1000000")

	// Somebody else's transfer looks like none at all.
	stranger := f.connect("hoa").Token
	const nowhere = "30000000-0000-4000-8000-000000000001"
	f.denied("a foreign transfer", stranger, "get_transfer_status", map[string]any{"intentId": paid}, "not_found")
	f.denied("no transfer", stranger, "get_transfer_status", map[string]any{"intentId": nowhere}, "not_found")
	_, foreign := f.ask(stranger, "get_transfer_status", map[string]any{"intentId": paid})
	_, unknown := f.ask(stranger, "get_transfer_status", map[string]any{"intentId": nowhere})
	same(t, "a foreign transfer and none", foreign, unknown)
	for label, id := range map[string]any{"no ID": "abc", "empty": "", "a number": 7} {
		f.denied(label, secret, "get_transfer_status", map[string]any{"intentId": id}, "invalid_argument")
	}
}

// PREP-08: the assistant asks while a payment runs past the time of its intent.
// It hears the result, never "expired" about money that moves.
func TestPREP08AsksDuringPayment(t *testing.T) {
	f, gia, secret := ready(t)
	id, _ := f.answer(secret, "prepare_transfer", asked(t, lunch...))["intentId"].(string)
	key := *f.intent(gia, id).Key
	f.exec("UPDATE app.intents SET expires_at=clock_timestamp()+interval '1 second' WHERE id=$1", id)
	payment, release := f.running(gia, key, lunch...)
	f.exec("SELECT pg_sleep_until(expires_at) FROM app.intents WHERE id=$1", id)
	asking := async(func() *reply {
		return f.mcp(secret, "tools/call", map[string]any{"name": "get_transfer_status", "arguments": map[string]any{"intentId": id}})
	})
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var waits bool
		must(t, f.db.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname=current_database()
            AND usename='wallet_agent' AND cardinality(pg_blocking_pids(pid))>0)`).Scan(&waits))
		if waits {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the assistant did not wait for the payment")
		}
	}
	release()
	(<-payment).want(201)
	var got toolResult
	f.result(<-asking, &got)
	if got.IsError || !strings.Contains(string(got.StructuredContent), `"state":"posted"`) {
		t.Fatalf("expected the payment, got %+v", got)
	}
}

// PREP-08: a hostile program holds valid tokens and calls every tool with
// anything it likes. No balance and no ledger row changes.
func TestPREP08Hostile(t *testing.T) {
	f, _, _ := ready(t)
	f.story()
	const ledger = `SELECT md5(concat((SELECT string_agg(d::text,'|' ORDER BY d.seq) FROM app.decisions d),
        (SELECT string_agg(a::text,'|' ORDER BY a.id) FROM app.accounts a), (SELECT count(*) FROM app.batches)))`
	var before, after string
	must(t, f.db.QueryRow(t.Context(), ledger).Scan(&before))
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	r := rand.New(rand.NewPCG(seed, 8))
	pick := func(from ...any) any { return from[r.IntN(len(from))] }
	seen := []any{"30000000-0000-4000-8000-000000000001"}
	answered := map[string]int{}
	for _, name := range []string{"gia", "hoa", "khoa"} {
		secret := f.connect(name).Token
		// One honest pair of calls, so that the control below never depends on chance.
		own, _ := f.answer(secret, "prepare_transfer", asked(t, line{map[string]string{"gia": "hoa", "hoa": "khoa", "khoa": "gia"}[name], "70000"}))["intentId"].(string)
		f.answer(secret, "get_transfer_status", map[string]any{"intentId": own})
		answered["prepare_transfer"]++
		answered["get_transfer_status"]++
		seen = append(seen, own)
		for range 55 {
			lines := []any{}
			for range 1 + r.IntN(2) {
				lines = append(lines, map[string]any{"to": pick("gia", "hoa", "khoa", "nobody", "Hoa"), "amount": pick(10000, 9999, 1000000, 1000001, -5, "1")})
			}
			tool := pick("get_balance", "find_recipient", "prepare_transfer", "prepare_transfer", "get_transfer_status", "send_money", "confirm_transfer").(string)
			args := map[string]any{
				"get_balance": map[string]any{}, "find_recipient": map[string]any{"query": pick("hoa", "kho", "'; DROP TABLE app.users --")},
				"prepare_transfer":    map[string]any{"lines": lines},
				"get_transfer_status": map[string]any{"intentId": seen[r.IntN(len(seen))]},
				"send_money":          map[string]any{"to": "hoa", "amount": 1}, "confirm_transfer": map[string]any{"intentId": seen[len(seen)-1], "pin": pin},
			}[tool]
			reply := f.mcp(secret, "tools/call", map[string]any{"name": tool, "arguments": args})
			var got struct{ Result toolResult }
			if reply.status != 200 || json.Unmarshal(reply.body, &got) != nil || got.Result.IsError || got.Result.StructuredContent == nil {
				continue
			}
			answered[tool]++
			var made struct{ IntentID string }
			if must(t, json.Unmarshal(got.Result.StructuredContent, &made)); made.IntentID != "" {
				seen = append(seen, made.IntentID)
			}
		}
	}
	for _, tool := range []string{"find_recipient", "prepare_transfer", "get_transfer_status"} {
		if answered[tool] == 0 {
			t.Errorf("control: %s never succeeded", tool)
		}
	}
	if answered["send_money"]+answered["confirm_transfer"] != 0 {
		t.Error("the assistant can send or confirm")
	}
	must(t, f.db.QueryRow(t.Context(), ledger).Scan(&after))
	if before != after {
		t.Fatal("the assistant changed the ledger")
	}
}

// PREP-08: names, amounts and IDs stay out of the log, also on failures.
func TestPREP08Logs(t *testing.T) {
	f, gia, secret := ready(t)
	id, _ := f.answer(secret, "prepare_transfer", asked(t, dinner...))["intentId"].(string)
	key := *f.intent(gia, id).Key
	f.answer(secret, "get_transfer_status", map[string]any{"intentId": id})
	f.ask(secret, "find_recipient", map[string]any{"query": "no_such_person"})
	f.ask(secret, "prepare_transfer", asked(t, line{"no_such_person", "120000"}))
	// The same function with a fault, so that the login still passes its check.
	f.exec(`CREATE OR REPLACE FUNCTION app.agent_recipients(p_digest bytea, p_query text) RETURNS TABLE (handle text, paid_before boolean)
        LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
        AS $$ BEGIN RAISE EXCEPTION 'synthetic fault for %', p_query; END $$`)
	r := f.mcp(secret, "tools/call", map[string]any{"name": "find_recipient", "arguments": map[string]any{"query": "khoa"}})
	if r.status != 200 || strings.Contains(string(r.body), "synthetic") {
		t.Errorf("expected a refusal without database text, got %d %s", r.status, r.body)
	}
	f.logged(map[string]any{"route": "/mcp", "outcome": "agent_store_error", "request_id": r.header.Get("X-Request-ID")})
	log := regexp.MustCompile(`"(time|request_id)":"[^"]*"`).ReplaceAllString(f.log.String(), "")
	for _, private := range []string{id, key, "hoa", "250000", "120000", "370000", "no_such_person", "khoa", "synthetic", secret, gia.id} {
		if strings.Contains(log, private) {
			t.Errorf("the log contains %q", private)
		}
	}
}

// PREP-08: the card is one page for everybody. It names no address, so it can
// neither load nor send anything by itself.
func TestPREP08Card(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa")
	secret := f.connect("gia").Token
	var offered struct {
		Tools []struct {
			Name string
			Meta struct {
				UI struct{ ResourceURI string }
			} `json:"_meta"`
		}
	}
	f.result(f.mcp(secret, "tools/list", map[string]any{}), &offered)
	card := ""
	for _, tool := range offered.Tools {
		if (tool.Meta.UI.ResourceURI != "") != (tool.Name == "prepare_transfer") {
			t.Errorf("%s: unexpected card %q", tool.Name, tool.Meta.UI.ResourceURI)
		}
		card += tool.Meta.UI.ResourceURI
	}
	if !strings.HasPrefix(card, "ui://") {
		t.Fatalf("expected the address of a card, got %q", card)
	}
	read := func(secret string) string {
		t.Helper()
		var got struct {
			Contents []struct {
				URI, MIMEType, Text string
				Meta                map[string]any `json:"_meta"`
			}
		}
		f.result(f.mcp(secret, "resources/read", map[string]any{"uri": card}), &got)
		if len(got.Contents) != 1 || got.Contents[0].URI != card || got.Contents[0].MIMEType != "text/html;profile=mcp-app" {
			t.Fatalf("unexpected card %+v", got)
		}
		if ui, _ := got.Contents[0].Meta["ui"].(map[string]any); ui["csp"] != nil || ui["permissions"] != nil {
			t.Fatalf("the card asks for more than nothing: %v", ui)
		}
		return got.Contents[0].Text
	}
	html := read(secret)
	if html == "" || html != read(f.connect("hoa").Token) {
		t.Fatal("expected the same card for everybody")
	}
	if found := regexp.MustCompile(`https?://|\bsrc=|\bfetch\(|XMLHttpRequest|WebSocket|sendBeacon|innerHTML|insertAdjacentHTML|document\.write|localStorage|setInterval`).FindString(html); found != "" {
		t.Errorf("the card contains %q", found)
	}
	f.mcp("", "resources/read", map[string]any{"uri": card}).refused(401, "unauthorized")
}
