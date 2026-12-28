// nexxo-fp: 17894e51
package agenthttp_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// The cases in this file come from the independent review.

// One request is one call. A list of calls would pass the limit per minute.
func TestAGENT02Batch(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	secret := f.connect("gia").Token
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_balance","arguments":{}}}`
	for _, version := range []string{"", "2025-03-26", "2025-11-25"} {
		for _, body := range []string{"[" + call + "," + call + "]", " \r\n\t[" + call + "]"} {
			header := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream", "Authorization": "Bearer " + secret}
			if version != "" {
				header["Mcp-Protocol-Version"] = version
			}
			r := f.do("batch "+version, "POST", origin+"/mcp", []byte(body), header, nil)
			r.refused(400, "invalid_request")
			f.logged(map[string]any{"route": "/mcp", "outcome": "batch_rejected", "status": 400, "request_id": r.header.Get("X-Request-ID")})
		}
	}
	f.answer(secret, "get_balance", nil)
}

// White space in front must neither hide a list nor stretch the limit of 64 KB.
func TestAGENT02PaddedBatch(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	secret := f.connect("gia").Token
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_balance","arguments":{}}}`
	for _, value := range []string{call, "[" + call + "," + call + "]"} {
		for _, spaces := range []int{65535, 65536, 70000} {
			for _, chunked := range []bool{false, true} {
				var body io.Reader = strings.NewReader(strings.Repeat(" ", spaces) + value)
				if chunked {
					// Without a known type the client declares no length.
					body = io.MultiReader(body)
				}
				req, err := http.NewRequestWithContext(t.Context(), "POST", origin+"/mcp", body)
				must(t, err)
				req.Header.Set("Authorization", "Bearer "+secret)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				resp, err := client.Do(req)
				must(t, err)
				data, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				must(t, err)
				if resp.StatusCode != 400 && resp.StatusCode != 413 || strings.Contains(string(data), "balance") {
					t.Errorf("%d spaces, list %t, chunked %t: expected a refusal, got %d %s", spaces, value[0] == '[', chunked, resp.StatusCode, data)
				}
			}
		}
	}
}

// PostgreSQL reads CET as a fixed offset and Go as a zone with summer time, so
// the two would put one payment into different months.
func TestAGENT02ZoneNames(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	secret := f.connect("gia").Token
	for _, name := range []string{"CET", "EET", "MET", "WET", "EST5EDT", "UTC+7", "Local", "Nowhere/City"} {
		got := f.call(secret, "summarize_transactions", map[string]any{"from": "2026-07-01", "to": "2026-07-31", "timezone": name, "groupBy": "month"})
		if !got.IsError || !strings.Contains(got.Content[0].Text, "timezone") {
			t.Errorf("%s: expected a refusal that names timezone, got %+v", name, got)
		}
	}
	for _, name := range []string{"UTC", "Europe/Paris", "Asia/Kathmandu", "America/Argentina/Buenos_Aires"} {
		if got := f.answer(secret, "summarize_transactions", map[string]any{"from": "2026-07-01", "to": "2026-07-31", "timezone": name}); got["timezone"] != name {
			t.Errorf("%s: answered for %v", name, got["timezone"])
		}
	}
}

// A database error inside a tool, which the check of the role does not see.
func TestAGENT02InnerErrors(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	secret := f.connect("gia").Token
	at := 30
	swap := "A"
	if secret[at] == 'A' {
		swap = "B"
	}
	wrong := secret[:at] + swap + secret[at+1:]
	f.mcp(wrong, "tools/list", map[string]any{}).want(401)

	f.exec("REVOKE SELECT ON app.wallets FROM wallet_owner")
	got := f.call(secret, "get_balance", nil)
	if !got.IsError || got.Content[0].Text != "The wallet is not available right now. Try again later." {
		t.Errorf("expected a plain refusal, got %+v", got)
	}
	f.logged(map[string]any{"route": "/mcp", "outcome": "agent_store_error"})
	for _, private := range []string{secret[8:24], wrong, "permission denied"} {
		if strings.Contains(f.log.String(), private) {
			t.Errorf("the log contains %q", private)
		}
	}
}

// A user without a wallet is damage, never a balance of 0.
func TestAGENT02MissingWallet(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	secret := f.connect("gia").Token
	f.exec("DELETE FROM app.decisions WHERE kind='seed' AND credit=$1", f.users["gia"].id)
	f.exec("DELETE FROM app.accounts WHERE owner_id=$1", f.users["gia"].id)
	if got := f.call(secret, "get_balance", nil); !got.IsError {
		t.Errorf("answered from a damaged wallet: %+v", got)
	}
	f.logged(map[string]any{"route": "/mcp", "outcome": "integrity_error"})
	f.expect("a question never stops writes", "SELECT count(*)=0 FROM app.write_stops")
}

// The page loads the list by itself, which is no sign of a person.
func TestAGENT02ListKeepsIdleLimit(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	f.exec("UPDATE app.sessions SET last_seen_at = now() - interval '5 minutes'")
	f.wallet(f.users["gia"], "GET", "agent-tokens", nil).want(200)
	f.expect("listing is not use", "SELECT bool_and(last_seen_at < now() - interval '4 minutes') FROM app.sessions")
}

// Two assistants take turns on one server, and each sees its own wallet.
func TestAGENT02TwoUsers(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa", "khoa")
	f.story()
	gia, hoa := f.connect("gia").Token, f.connect("hoa").Token
	for range 5 {
		if got := f.answer(gia, "get_balance", nil)["balance"]; got != "770000" {
			t.Fatalf("gia sees %v", got)
		}
		if got := f.answer(hoa, "get_balance", nil)["balance"]; got != "1130000" {
			t.Fatalf("hoa sees %v", got)
		}
		// hoa paid khoa 70000. That is not gia's business, and gia's 30000 is not hoa's.
		if got := f.call(gia, "list_transactions", nil).Content[0].Text; strings.Contains(got, "70000") {
			t.Fatalf("gia sees a payment between others: %s", got)
		}
		if got := f.call(hoa, "list_transactions", nil).Content[0].Text; strings.Contains(got, "30000") {
			t.Fatalf("hoa sees a payment between others: %s", got)
		}
	}
}
