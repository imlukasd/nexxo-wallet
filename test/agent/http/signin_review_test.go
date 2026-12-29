// nexxo-fp: ce669879
package agenthttp_test

import (
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// OAUTH-02, added after the independent review.

// Two servers share one database, as after a change of the address. What one of
// them gave out is unknown to the other, and asking there harms nothing.
func TestOAUTH02OtherServer(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	const elsewhere = "http://localhost:8083"
	cmd := exec.Command("./wallet")
	cmd.Env = []string{"PGHOST=127.0.0.1", "PGUSER=wallet_app", "PGSSLMODE=disable", "PGDATABASE=" + f.name,
		"WALLET_HTTP_PORT=8083", "WALLET_AGENT_PASSWORD=" + agentPassword}
	must(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		resp, err := client.Get(elsewhere + "/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the second server did not become ready")
		}
	}
	ask := func(secret string) *reply {
		return f.do("the other server", "POST", elsewhere+"/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), map[string]string{
			"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
			"Mcp-Protocol-Version": "2025-11-25", "Authorization": "Bearer " + secret}, nil)
	}
	trade := func(form url.Values) *reply {
		form.Set("resource", elsewhere+"/mcp")
		return f.do("the other server", "POST", elsewhere+"/token", []byte(form.Encode()),
			map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, nil)
	}
	g := f.signIn("gia", true)
	ask(f.connect("gia").Token).want(200) // control: a pasted token names no server
	ask(g.Access).refused(401, "unauthorized")
	trade(renewal(g.Refresh)).refused(400, "invalid_grant")
	a := start(claudeCode, loopback)
	code := back(t, f.approve("gia", a, true), loopback).Get("code")
	trade(a.exchange(code)).refused(400, "invalid_grant")

	f.tools(g.Access)
	f.token("the right server", renewal(g.Refresh)).grant(bothRights)
	f.token("the right server", a.exchange(code)).grant(bothRights)
}

// A sign-in that this server cannot serve goes back to the assistant, and the
// operator sees why.
func TestOAUTH02RefusalsLogged(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	a := start(claudeCode, loopback)
	for _, c := range []struct {
		wrong   attempt
		outcome string
	}{
		{a.with("resource", "https://other.example/mcp"), "approval_invalid_target"},
		{a.with("scope", "wallet:read admin"), "approval_invalid_scope"},
		{a.with("code_challenge_method", "plain"), "approval_invalid_request"},
		{a.with("response_type", "token"), "approval_unsupported_response_type"},
		{a.with("state", strings.Repeat("é", 1024)), "approval_invalid_request"},
	} {
		if c.outcome == "approval_invalid_request" && len(c.wrong.query.Get("state")) == 2048 {
			// Within the limit for the state, but too long to come back in the approval.
			c.wrong = c.wrong.with("more", strings.Repeat("x", 1000))
		}
		shown := f.review("gia", c.wrong.query.Encode())
		f.logged(map[string]any{"route": "/v1/agent-approval", "outcome": c.outcome, "status": 200, "request_id": shown.want(200).header.Get("X-Request-ID")})
		refused := f.approve("gia", c.wrong, true)
		refused.refused(400, "invalid_request")
		f.logged(map[string]any{"route": "/v1/agent-approval", "outcome": c.outcome, "status": 400, "request_id": refused.header.Get("X-Request-ID")})
	}
	r := f.do("GET", "GET", origin+"/token", nil, nil, nil)
	r.refused(405, "method_not_allowed")
	f.logged(map[string]any{"route": "/token", "outcome": "method_rejected", "status": 405, "request_id": r.header.Get("X-Request-ID")})
}

// Guessing the password here uses up the same tries as signing in.
func TestOAUTH02SharedGuesses(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	a := start(claudeCode, loopback)
	wrong := map[string]any{"request": a.query.Encode(), "password": "not the password at all", "prepare": false}
	for range 10 {
		f.wallet(f.users["gia"], "POST", "agent-approval", wrong).refused(422, "wrong_password")
	}
	f.wallet(f.users["gia"], "POST", "agent-approval", wrong).want(429)
	f.wallet(nil, "POST", "login", map[string]string{"handle": "gia", "password": password}).want(429)
	f.expect("no code", "SELECT count(*)=0 FROM app.agent_codes")
}

// The addresses come from the settings and never from the request.
func TestOAUTH02ForgedHost(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server", "/mcp"} {
		req, err := http.NewRequestWithContext(t.Context(), "GET", origin+path, nil)
		must(t, err)
		req.Host = "evil.example"
		req.Header.Set("X-Forwarded-Host", "evil.example")
		resp, err := client.Do(req)
		must(t, err)
		body := make([]byte, 4096)
		n, _ := resp.Body.Read(body)
		resp.Body.Close()
		if text := string(body[:n]) + resp.Header.Get("WWW-Authenticate"); strings.Contains(text, "evil") {
			t.Errorf("%s repeats the forged host: %s", path, text)
		}
	}
	f.do("on", "GET", origin+"/authorize", nil, nil, nil).want(200)
}

func TestOAUTH02NoPageWhenOff(t *testing.T) {
	setup(t, "").do("off", "GET", origin+"/authorize", nil, nil, nil).want(404)
}
