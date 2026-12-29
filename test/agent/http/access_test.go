// nexxo-fp: 17a885aa
package agenthttp_test

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// AGENT-02: creating a connection needs the password. The token is shown once
// and stored only as a digest.
func TestAGENT02Tokens(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa")
	gia := f.users["gia"]
	list := func() (items []map[string]any, endpoint any) {
		t.Helper()
		r := f.wallet(gia, "GET", "agent-tokens", nil).want(200)
		var body struct {
			Endpoint any
			Items    []map[string]any
		}
		r.decode(&body)
		if strings.Contains(string(r.body), "nxw_") || strings.Contains(string(r.body), "digest") {
			t.Fatalf("the list gives a token away: %s", r.body)
		}
		return body.Items, body.Endpoint
	}
	if items, endpoint := list(); len(items) != 0 || endpoint != origin+"/mcp" {
		t.Fatalf("expected no connection and the address %s/mcp, got %v and %v", origin, items, endpoint)
	}
	post := func(body map[string]string) *reply { return f.wallet(gia, "POST", "agent-tokens", body) }
	post(map[string]string{"password": "not the passphrase", "name": "Claude"}).refused(422, "wrong_password")
	for _, body := range []map[string]string{
		{"name": "Claude"}, {"password": password}, {"password": password, "name": ""}, {"password": password, "name": "  "},
		{"password": password, "name": strings.Repeat("x", 41)}, {"password": password, "name": "a\nb"},
		{"password": password, "name": "Claude", "days": "3650"},
	} {
		post(body).refused(400, "invalid_request")
	}
	f.expect("nothing stored by a refusal", "SELECT count(*)=0 FROM app.agent_tokens")

	made := f.connect("gia")
	if !regexp.MustCompile(`^nxw_[A-Za-z0-9_-]{43}$`).MatchString(made.Token) {
		t.Fatalf("unexpected form of a token, %d characters", len(made.Token))
	}
	expires, err := time.Parse(time.RFC3339, made.ExpiresAt)
	must(t, err)
	if days := time.Until(expires).Hours() / 24; days < 29.9 || days > 30.1 {
		t.Fatalf("expected 30 days, got %.1f", days)
	}
	f.expect("the token itself is stored nowhere", `SELECT count(*)=1 AND bool_and(position($1 IN t::text)=0 AND octet_length(token_digest)=32)
        FROM app.agent_tokens t`, made.Token)
	f.answer(made.Token, "get_balance", nil)
	items, _ := list()
	if len(items) != 1 || items[0]["id"] != made.ID || items[0]["name"] != "Claude" || items[0]["lastUsedAt"] == nil || items[0]["canPrepare"] != true || len(items[0]) != 6 {
		t.Fatalf("expected one used connection with six fields, got %v", items)
	}

	for range 4 {
		f.connect("gia")
	}
	post(map[string]string{"password": password, "name": "Claude"}).refused(409, "too_many_tokens")

	// hoa cannot end it, gia can, and at once.
	revoke := func(name, id string) *reply {
		return f.wallet(f.users[name], "POST", "agent-tokens/revoke", map[string]string{"id": id})
	}
	revoke("hoa", made.ID).want(204)
	f.answer(made.Token, "get_balance", nil)
	revoke("gia", "abc").refused(400, "invalid_request")
	revoke("gia", made.ID).want(204)
	f.mcp(made.Token, "tools/list", map[string]any{}).refused(401, "unauthorized")
	revoke("gia", made.ID).want(204)
	if items, _ := list(); len(items) != 4 {
		t.Fatalf("expected four connections, got %d", len(items))
	}
}

// AGENT-02: what ends a connection, and what does not.
func TestAGENT02SignOut(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa")
	secret := f.connect("gia").Token
	f.wallet(f.users["gia"], "POST", "logout", map[string]string{}).want(204)
	f.answer(secret, "get_balance", nil)
	signIn := f.wallet(nil, "POST", "login", map[string]string{"handle": "gia", "password": password}).want(200)
	f.users["gia"].cookie = signIn.cookies[0]
	f.wallet(f.users["gia"], "POST", "password", map[string]string{"current": password, "password": "another fixture passphrase"}).want(204)
	f.mcp(secret, "tools/list", map[string]any{}).refused(401, "unauthorized")

	other := f.connect("hoa").Token
	f.answer(other, "get_balance", nil)
	f.wallet(f.users["hoa"], "POST", "logout-all", map[string]string{}).want(204)
	f.mcp(other, "tools/list", map[string]any{}).refused(401, "unauthorized")
}

// AGENT-02: only the token opens /mcp, and it opens nothing else.
func TestAGENT02Doors(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	gia := f.users["gia"]
	secret := f.connect("gia").Token
	ok := f.mcp(secret, "tools/list", map[string]any{}).want(200)
	if ok.header.Get("Cache-Control") != "no-store" || ok.header.Get("X-Content-Type-Options") != "nosniff" || len(ok.header.Get("X-Request-ID")) != 32 ||
		len(ok.cookies) != 0 || ok.header.Get("Access-Control-Allow-Origin") != "" || ok.header.Get("Mcp-Session-Id") != "" {
		t.Errorf("unexpected headers %v", ok.header)
	}

	list := []byte(`{"jsonrpc":"2.0","id":7,"method":"tools/list","params":{}}`)
	plain := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
	f.do("cookie instead of a token", "POST", origin+"/mcp", list, plain, gia.cookie).refused(401, "unauthorized")
	for label, value := range map[string]string{
		"no token": "", "another scheme": "Basic " + secret, "no scheme": secret, "cut": "Bearer " + secret[:40],
		"longer": "Bearer " + secret + "A", "unknown": "Bearer nxw_" + strings.Repeat("A", 43), "session": "Bearer " + gia.cookie.Value,
	} {
		header := map[string]string{"Content-Type": plain["Content-Type"], "Accept": plain["Accept"]}
		if value != "" {
			header["Authorization"] = value
		}
		r := f.do(label, "POST", origin+"/mcp", list, header, nil)
		r.refused(401, "unauthorized")
		if !strings.HasPrefix(r.header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: missing WWW-Authenticate", label)
		}
		f.logged(map[string]any{"route": "/mcp", "outcome": "token_rejected", "status": 401, "request_id": r.header.Get("X-Request-ID")})
	}
	// A web page never calls this address, so no origin is right, not even ours.
	for _, from := range []string{origin, "https://evil.example", "null"} {
		r := f.mcp(secret, "tools/list", map[string]any{}, "Origin", from)
		r.refused(403, "forbidden")
		f.logged(map[string]any{"route": "/mcp", "outcome": "origin_rejected", "request_id": r.header.Get("X-Request-ID")})
	}
	f.do("GET", "GET", origin+"/mcp", nil, map[string]string{"Authorization": "Bearer " + secret, "Accept": "text/event-stream"}, nil).want(405)
	big := []byte(`{"jsonrpc":"2.0","id":7,"method":"tools/list","params":{"x":"` + strings.Repeat("x", 70000) + `"}}`)
	plain["Authorization"] = "Bearer " + secret
	f.do("70 KB", "POST", origin+"/mcp", big, plain, nil).want(413)

	// The token is worth nothing at the doors of the page.
	for _, path := range []string{"wallet", "me", "pin", "agent-tokens"} {
		f.do("token on "+path, "GET", origin+"/v1/"+path, nil, map[string]string{"Authorization": "Bearer " + secret, "X-Actor-ID": gia.id}, nil).refused(401, "unauthorized")
	}
	f.do("payment with the token", "POST", origin+"/v1/transfers", []byte(`{"to":"hoa","amount":"1","pin":"482915"}`), map[string]string{
		"Authorization": "Bearer " + secret, "X-Actor-ID": gia.id, "Origin": origin, "X-Wallet-Request": "1", "Content-Type": "application/json",
		"Idempotency-Key": "20000000-0000-4000-8000-000000000001"}, nil).refused(401, "unauthorized")
	f.expect("no payment", "SELECT count(*)=0 FROM app.decisions WHERE kind='send'")
}

// AGENT-02: 60 requests a minute and user, whatever number of tokens. The page has its own budget.
func TestAGENT02Limit(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa")
	tokens := []string{f.connect("gia").Token, f.connect("gia").Token}
	for i := range 60 {
		f.mcp(tokens[i%2], "tools/list", map[string]any{}).want(200)
	}
	r := f.mcp(tokens[0], "tools/list", map[string]any{})
	r.refused(429, "rate_limited")
	if r.header.Get("Retry-After") == "" {
		t.Error("missing Retry-After")
	}
	f.logged(map[string]any{"route": "/mcp", "outcome": "rate_limited", "request_id": r.header.Get("X-Request-ID")})
	f.answer(f.connect("hoa").Token, "get_balance", nil)
	f.wallet(f.users["gia"], "GET", "wallet", nil).want(200)
}

// AGENT-02: a right that the role should not have closes /mcp and nothing else.
func TestAGENT02UnsafeRole(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	secret := f.connect("gia").Token
	for label, change := range map[string][2]string{
		"reads a table":      {"GRANT SELECT ON app.users TO wallet_agent", "REVOKE SELECT ON app.users FROM wallet_agent"},
		"reads one column":   {"GRANT SELECT (balance) ON app.wallets TO wallet_agent", "REVOKE SELECT (balance) ON app.wallets FROM wallet_agent"},
		"moves money":        {"GRANT EXECUTE ON FUNCTION app.send(uuid,uuid,text,bigint,integer) TO wallet_agent", "REVOKE EXECUTE ON FUNCTION app.send(uuid,uuid,text,bigint,integer) FROM wallet_agent"},
		"can become another": {"GRANT wallet_app TO wallet_agent WITH INHERIT FALSE, SET TRUE", "REVOKE wallet_app FROM wallet_agent"},
	} {
		f.answer(secret, "get_balance", nil)
		f.exec(change[0])
		r := f.mcp(secret, "tools/list", map[string]any{})
		page := f.wallet(f.users["gia"], "GET", "wallet", nil)
		ready := f.do("readiness", "GET", origin+"/readyz", nil, nil, nil)
		f.exec(change[1])
		r.label = label
		r.refused(503, "unavailable")
		f.logged(map[string]any{"route": "/mcp", "outcome": "agent_role_unsafe", "request_id": r.header.Get("X-Request-ID")})
		page.want(200)
		ready.want(200)
	}
	f.answer(secret, "get_balance", nil)
}

// AGENT-02: without its own login the assistant is off and the wallet works. A
// wrong login closes /mcp only.
func TestAGENT02Off(t *testing.T) {
	t.Run("not_configured", func(t *testing.T) {
		f := setup(t, "", "gia")
		f.mcp("nxw_"+strings.Repeat("A", 43), "tools/list", map[string]any{}).want(404)
		r := f.wallet(f.users["gia"], "GET", "agent-tokens", nil).want(200)
		if got := strings.TrimSpace(string(r.body)); got != `{"endpoint":null,"items":[]}` {
			t.Fatalf("expected no address and no connections, got %s", got)
		}
		f.wallet(f.users["gia"], "POST", "agent-tokens", map[string]string{"password": password, "name": "Claude"}).refused(503, "unavailable")
		f.expect("no token", "SELECT count(*)=0 FROM app.agent_tokens")
		f.wallet(f.users["gia"], "GET", "wallet", nil).want(200)
	})
	t.Run("wrong_login", func(t *testing.T) {
		f := setup(t, "wrong", "gia")
		r := f.mcp(f.connect("gia").Token, "tools/list", map[string]any{})
		r.refused(503, "unavailable")
		f.logged(map[string]any{"route": "/mcp", "outcome": "agent_store_error", "request_id": r.header.Get("X-Request-ID")})
		f.wallet(f.users["gia"], "GET", "wallet", nil).want(200)
	})
}
