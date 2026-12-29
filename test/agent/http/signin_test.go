// nexxo-fp: 8367cc53
package agenthttp_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OAUTH-02: the assistant signs in instead of getting a pasted token. The
// requests are those that Claude Code 2.1.358 sent to a throwaway server on
// 2026-12-29. The values of both clients come from the metadata documents that
// Anthropic publishes.

const (
	claudeCode   = "https://claude.ai/oauth/claude-code-client-metadata"
	claude       = "https://claude.ai/oauth/mcp-oauth-client-metadata"
	loopback     = "http://localhost:48549/callback"
	hosted       = "https://claude.ai/api/mcp/auth_callback"
	resource     = origin + "/mcp"
	bothRights   = "wallet:read transfers:prepare"
	readingRight = "wallet:read"
	metadata     = origin + "/.well-known/oauth-protected-resource/mcp"
)

// attempt is one sign-in, seen from the assistant.
type attempt struct {
	query    url.Values
	verifier string
}

func start(client, redirect string) attempt {
	verifier := rand.Text() + rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	return attempt{url.Values{
		"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirect}, "state": {"state of the assistant"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"scope": {bothRights}, "resource": {resource},
	}, verifier}
}

func (a attempt) with(name, value string) attempt {
	a.query = maps.Clone(a.query)
	if value == "" {
		a.query.Del(name)
	} else {
		a.query.Set(name, value)
	}
	return a
}

// review is what the page asks before it shows anything.
type review struct {
	Client, Host, RefuseURL string
	Local, Prepare, Valid   bool
}

func (f *fixture) review(name, query string) *reply {
	f.t.Helper()
	return f.wallet(f.users[name], "GET", "agent-approval?"+query, nil)
}

func (f *fixture) approve(name string, a attempt, prepare bool) *reply {
	f.t.Helper()
	return f.wallet(f.users[name], "POST", "agent-approval", map[string]any{"request": a.query.Encode(), "password": password, "prepare": prepare})
}

// back returns the parameters that the browser would carry to this address.
func back(t *testing.T, r *reply, address string) url.Values {
	t.Helper()
	var body struct{ RedirectURL string }
	r.want(200).decode(&body)
	return carried(t, body.RedirectURL, address)
}

func carried(t *testing.T, link, address string) url.Values {
	t.Helper()
	u, err := url.Parse(link)
	must(t, err)
	query := u.Query()
	u.RawQuery = ""
	if u.String() != address {
		t.Fatalf("expected to go back to %s, got %s", address, u)
	}
	if query.Get("iss") != origin {
		t.Fatalf("expected the issuer %s, got %q", origin, query.Get("iss"))
	}
	return query
}

func (f *fixture) token(label string, form url.Values, extra ...string) *reply {
	f.t.Helper()
	header := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	for i := 0; i < len(extra); i += 2 {
		header[extra[i]] = extra[i+1]
	}
	return f.do(label, "POST", origin+"/token", []byte(form.Encode()), header, nil)
}

func (a attempt) exchange(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {a.verifier},
		"redirect_uri": {a.query.Get("redirect_uri")}, "client_id": {a.query.Get("client_id")}, "resource": {resource}}
}

func renewal(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {claudeCode}, "resource": {resource}}
}

type grant struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Type    string `json:"token_type"`
	Scope   string `json:"scope"`
	Expires int    `json:"expires_in"`
}

func (r *reply) grant(scope string) (g grant) {
	r.t.Helper()
	r.want(200).decode(&g)
	if !regexp.MustCompile(`^nxw_[A-Za-z0-9_-]{43}$`).MatchString(g.Access) || !regexp.MustCompile(`^nxr_[A-Za-z0-9_-]{86}$`).MatchString(g.Refresh) ||
		g.Type != "Bearer" || g.Expires != 900 || g.Scope != scope {
		r.t.Fatalf("%s: unexpected answer of type %q for %d seconds with %q", r.label, g.Type, g.Expires, g.Scope)
	}
	if r.header.Get("Cache-Control") != "no-store" || r.header.Get("Access-Control-Allow-Origin") != "" || len(r.cookies) != 0 {
		r.t.Fatalf("%s: unexpected headers %v", r.label, r.header)
	}
	return g
}

// signIn is the whole way of an honest user with Claude Code.
func (f *fixture) signIn(name string, prepare bool) grant {
	f.t.Helper()
	a, scope := start(claudeCode, loopback), readingRight
	if prepare {
		scope = bothRights
	}
	return f.token("code", a.exchange(back(f.t, f.approve(name, a, prepare), loopback).Get("code"))).grant(scope)
}

func (f *fixture) tools(secret string) (names []string) {
	f.t.Helper()
	var offered struct{ Tools []struct{ Name string } }
	f.result(f.mcp(secret, "tools/list", map[string]any{}), &offered)
	for _, tool := range offered.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// ended requires that a refused token gets the challenge that starts a sign-in.
func (f *fixture) ended(label, secret string) {
	f.t.Helper()
	r := f.mcp(secret, "tools/list", map[string]any{})
	r.label = label
	r.refused(401, "unauthorized")
}

// An assistant that knows only the address of /mcp finds everything else.
func TestOAUTH02Discovery(t *testing.T) {
	f := setup(t, agentPassword)
	r := f.mcp("", "tools/list", map[string]any{}).want(401)
	challenge := r.header.Get("WWW-Authenticate")
	for _, part := range []string{"Bearer ", `resource_metadata="` + metadata + `"`, `scope="` + bothRights + `"`} {
		if !strings.Contains(challenge, part) {
			t.Errorf("expected %s in the challenge, got %s", part, challenge)
		}
	}
	document := func(address string) (got map[string]any) {
		t.Helper()
		r := f.do(address, "GET", address, nil, nil, nil).want(200)
		if !strings.HasPrefix(r.header.Get("Content-Type"), "application/json") {
			t.Errorf("%s: unexpected type %s", address, r.header.Get("Content-Type"))
		}
		r.decode(&got)
		return got
	}
	door := map[string]any{"resource": resource, "authorization_servers": []any{origin},
		"scopes_supported": []any{"wallet:read", "transfers:prepare"}, "bearer_methods_supported": []any{"header"}}
	same(t, "the door", document(metadata), door)
	same(t, "the door, without its path", document(origin+"/.well-known/oauth-protected-resource"), door)
	// No registration endpoint: only the two known clients can sign in.
	same(t, "the sign-in", document(origin+"/.well-known/oauth-authorization-server"), map[string]any{
		"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token",
		"scopes_supported": []any{"wallet:read", "transfers:prepare"}, "response_types_supported": []any{"code"},
		"grant_types_supported": []any{"authorization_code", "refresh_token"}, "token_endpoint_auth_methods_supported": []any{"none"},
		"code_challenge_methods_supported": []any{"S256"}, "client_id_metadata_document_supported": true,
		"authorization_response_iss_parameter_supported": true,
	})
	page := f.do("the consent page", "GET", origin+"/authorize?"+start(claudeCode, loopback).query.Encode(), nil, nil, nil).want(200)
	if policy := page.header.Get("Content-Security-Policy"); !strings.Contains(policy, "frame-ancestors 'none'") {
		t.Errorf("the consent page can be framed: %s", policy)
	}
}

// Without the login of the assistant there is nothing to sign in to.
func TestOAUTH02Off(t *testing.T) {
	f := setup(t, "", "gia")
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server"} {
		f.do(path, "GET", origin+path, nil, nil, nil).want(404)
	}
	f.token("off", renewal("nxr_"+strings.Repeat("A", 86))).want(404)
	f.approve("gia", start(claudeCode, loopback), true).refused(503, "unavailable")
	f.expect("no code", "SELECT count(*)=0 FROM app.agent_codes")
}

// From the consent to an answer, a renewal and the end, with a client that is
// written by hand.
func TestOAUTH02Story(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa", "khoa")
	f.story()
	a := start(claudeCode, loopback)
	var seen review
	f.review("gia", a.query.Encode()).want(200).decode(&seen)
	if seen.Client != "Claude Code" || seen.Host != "localhost:48549" || !seen.Local || !seen.Prepare || !seen.Valid {
		t.Fatalf("unexpected review %+v", seen)
	}
	if no := carried(t, seen.RefuseURL, loopback); no.Get("error") != "access_denied" || no.Get("state") != "state of the assistant" || no.Has("code") {
		t.Fatalf("unexpected refusal %v", no)
	}
	f.expect("looking creates nothing", "SELECT count(*)=0 FROM app.agent_codes")

	yes := back(t, f.approve("gia", a, true), loopback)
	if yes.Get("state") != "state of the assistant" || yes.Has("error") || len(yes) != 3 {
		t.Fatalf("unexpected answer to the assistant with %v", slices.Sorted(maps.Keys(yes)))
	}
	f.expect("the code is stored only as a digest", "SELECT count(*)=1 AND bool_and(position($1 IN c::text)=0) FROM app.agent_codes c", yes.Get("code"))
	first := f.token("code", a.exchange(yes.Get("code"))).grant(bothRights)
	f.expect("no token is stored", "SELECT count(*)=1 AND bool_and(position($1 IN g::text)=0 AND position($2 IN g::text)=0) FROM app.agent_grants g", first.Access, first.Refresh)
	same(t, "balance", f.answer(first.Access, "get_balance", nil)["balance"], "770000")
	if got := f.tools(first.Access); len(got) != 6 {
		t.Fatalf("expected six tools, got %v", got)
	}
	f.answer(first.Access, "prepare_transfer", asked(t, lunch...))
	f.expect("prepared by the name of the client", "SELECT count(*)=1 AND bool_and(prepared_by='Claude Code') FROM app.intents")
	f.balances("gia 770000, hoa 1130000, khoa 1100000")

	second := f.token("renewal", renewal(first.Refresh)).grant(bothRights)
	if second.Access == first.Access || second.Refresh == first.Refresh {
		t.Fatal("a renewal must change both tokens")
	}
	same(t, "balance", f.answer(second.Access, "get_balance", nil)["balance"], "770000")
	r := f.token("the old token", renewal(first.Refresh))
	r.refused(400, "invalid_grant")
	f.logged(map[string]any{"route": "/token", "outcome": "refresh_reused", "status": 400, "request_id": r.header.Get("X-Request-ID")})
	f.ended("after a reuse", second.Access)
	f.token("the newest token", renewal(second.Refresh)).refused(400, "invalid_grant")
	f.balances("gia 770000, hoa 1130000, khoa 1100000")
}

// The hosted apps of Claude use one fixed address, which is no local program.
func TestOAUTH02HostedClaude(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	a := start(claude, hosted)
	var seen review
	f.review("gia", a.query.Encode()).want(200).decode(&seen)
	if seen.Client != "Claude" || seen.Host != "claude.ai" || seen.Local || !seen.Valid {
		t.Fatalf("unexpected review %+v", seen)
	}
	got := f.token("code", a.exchange(back(t, f.approve("gia", a, false), hosted).Get("code"))).grant(readingRight)
	f.answer(got.Access, "get_balance", nil)
}

// The client of the official SDK finds its way with nothing but the address.
func TestOAUTH02SDKClient(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		ClientIDMetadataDocumentConfig: &auth.ClientIDMetadataDocumentConfig{URL: claudeCode}, RedirectURL: loopback, Client: client,
		AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			address, query, _ := strings.Cut(args.URL, "?")
			if address != origin+"/authorize" {
				return nil, errors.New("unexpected address of the consent page")
			}
			values, err := url.ParseQuery(query)
			if err != nil {
				return nil, err
			}
			got := back(t, f.approve("gia", attempt{query: values}, true), loopback)
			return &auth.AuthorizationResult{Code: got.Get("code"), State: got.Get("state"), Iss: got.Get("iss")}, nil
		},
	})
	must(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(),
		&mcp.StreamableClientTransport{Endpoint: resource, HTTPClient: client, OAuthHandler: handler, DisableStandaloneSSE: true}, nil)
	must(t, err)
	defer session.Close()
	got, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_balance"})
	must(t, err)
	if text, ok := got.Content[0].(*mcp.TextContent); !ok || got.IsError || !strings.Contains(text.Text, `"balance":"1000000"`) {
		t.Fatalf("unexpected answer %+v", got)
	}
}

// Nobody is sent to an address that is not known. A code for such an address
// would be a present to whoever wrote the link.
func TestOAUTH02UnknownAddresses(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	good := start(claudeCode, loopback)
	bad := map[string]string{
		"unknown client":    good.with("client_id", "https://evil.example/client").query.Encode(),
		"no client":         good.with("client_id", "").query.Encode(),
		"no address":        good.with("redirect_uri", "").query.Encode(),
		"the other client":  good.with("redirect_uri", hosted).query.Encode(),
		"hosted, but local": start(claude, loopback).query.Encode(),
		"two clients":       good.query.Encode() + "&client_id=" + url.QueryEscape(claude),
		"two addresses":     good.query.Encode() + "&redirect_uri=" + url.QueryEscape(loopback),
		"not a query":       "client_id=%zz",
		"nothing":           "",
	}
	for _, address := range []string{
		"http://localhost.evil.example:48549/callback", "http://localhost@evil.example/callback", "http://evil.example/callback",
		"https://localhost:48549/callback", "http://localhost:48549/callback/", "http://localhost:48549/other", "http://localhost:48549/callback?x=1",
		"http://localhost:48549/callback#x", "http://user@localhost:48549/callback", "http://localhost:48549/a/../callback", "http://localhost:/callback",
		"http://localhost:0/callback", "http://localhost:70000/callback", "http://LOCALHOST:48549/callback", "http://127.0.0.2:48549/callback",
		"http://localhost:48549/callback\n", "javascript:alert(1)", "//localhost:48549/callback",
	} {
		bad[address] = good.with("redirect_uri", address).query.Encode()
	}
	for _, address := range []string{"https://claude.ai/api/mcp/auth_callback/", "https://claude.ai:443/api/mcp/auth_callback",
		"http://claude.ai/api/mcp/auth_callback", "https://claude.ai.evil.example/api/mcp/auth_callback", "https://claude.ai/api/mcp/auth_callback?x=1"} {
		bad[address] = start(claude, address).query.Encode()
	}
	for label, query := range bad {
		for _, r := range []*reply{
			f.review("gia", query),
			f.wallet(f.users["gia"], "POST", "agent-approval", map[string]any{"request": query, "password": password, "prepare": false}),
		} {
			r.label = label
			r.refused(400, "unknown_client")
			f.logged(map[string]any{"route": "/v1/agent-approval", "outcome": "client_unknown", "request_id": r.header.Get("X-Request-ID")})
		}
	}
	f.expect("no code", "SELECT count(*)=0 FROM app.agent_codes")
	// Both names of this computer work, on any port.
	for _, address := range []string{"http://localhost:1/callback", "http://127.0.0.1:65535/callback", "http://localhost/callback"} {
		a := start(claudeCode, address)
		f.token(address, a.exchange(back(t, f.approve("gia", a, false), address).Get("code"))).grant(readingRight)
	}
}

// A known client with a request we do not accept hears why, and no code exists.
func TestOAUTH02BadRequests(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	good := start(claudeCode, loopback)
	for label, try := range map[string]struct {
		attempt
		want string
	}{
		"no challenge":       {good.with("code_challenge", ""), "invalid_request"},
		"plain":              {good.with("code_challenge_method", "plain"), "invalid_request"},
		"no method":          {good.with("code_challenge_method", ""), "invalid_request"},
		"short challenge":    {good.with("code_challenge", "abc"), "invalid_request"},
		"implicit":           {good.with("response_type", "token"), "unsupported_response_type"},
		"no resource":        {good.with("resource", ""), "invalid_target"},
		"another server":     {good.with("resource", "https://other.example/mcp"), "invalid_target"},
		"only the origin":    {good.with("resource", origin), "invalid_target"},
		"an unknown right":   {good.with("scope", bothRights+" transfers:send"), "invalid_scope"},
		"preparing alone":    {good.with("scope", "transfers:prepare"), "invalid_scope"},
		"a very long state":  {good.with("state", strings.Repeat("x", 3000)), "invalid_request"},
		"a second challenge": {attempt{query: url.Values{}}, "invalid_request"},
	} {
		query := try.query.Encode()
		if label == "a second challenge" {
			query = good.query.Encode() + "&code_challenge=" + strings.Repeat("A", 43)
		}
		var seen review
		f.review("gia", query).want(200).decode(&seen)
		if got := carried(t, seen.RefuseURL, loopback).Get("error"); seen.Valid || got != try.want {
			t.Errorf("%s: expected %s, got %q, valid %v", label, try.want, got, seen.Valid)
		}
		r := f.wallet(f.users["gia"], "POST", "agent-approval", map[string]any{"request": query, "password": password, "prepare": false})
		r.label = label
		r.refused(400, "invalid_request")
	}
	f.expect("no code", "SELECT count(*)=0 FROM app.agent_codes")
}

// The consent needs the session, the origin and the password, like a pasted
// token. Otherwise a stolen session could open a door that outlives it.
func TestOAUTH02Consent(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa")
	a := start(claudeCode, loopback)
	gia, query := f.users["gia"], a.query.Encode()
	f.wallet(nil, "GET", "agent-approval?"+query, nil).refused(401, "unauthorized")
	f.wallet(nil, "POST", "agent-approval", map[string]any{"request": query, "password": password, "prepare": true}).refused(401, "unauthorized")
	f.wallet(&user{f.users["hoa"].id, "hoa", gia.cookie}, "POST", "agent-approval",
		map[string]any{"request": query, "password": password, "prepare": true}).refused(403, "forbidden")
	data, err := json.Marshal(map[string]any{"request": query, "password": password, "prepare": true})
	must(t, err)
	for _, from := range []string{"https://evil.example", "null", "https://claude.ai"} {
		f.do("from "+from, "POST", origin+"/v1/agent-approval", data, map[string]string{"Origin": from, "X-Wallet-Request": "1",
			"Content-Type": "application/json", "X-Actor-ID": gia.id}, gia.cookie).refused(403, "forbidden")
	}
	post := func(body map[string]any) *reply { return f.wallet(gia, "POST", "agent-approval", body) }
	post(map[string]any{"request": query, "password": "not the passphrase", "prepare": true}).refused(422, "wrong_password")
	for _, body := range []map[string]any{
		{"request": query, "prepare": true}, {"request": query, "password": password}, {"password": password, "prepare": true},
		{"request": query, "password": password, "prepare": "yes"}, {"request": query, "password": password, "prepare": true, "days": 3650},
	} {
		post(body).refused(400, "invalid_request")
	}
	// Preparing was not asked for, so it cannot be given.
	post(map[string]any{"request": a.with("scope", readingRight).query.Encode(), "password": password, "prepare": true}).refused(400, "invalid_request")
	f.expect("no code", "SELECT count(*)=0 FROM app.agent_codes")
	for range 5 {
		f.connect("gia")
	}
	f.approve("gia", a, true).refused(409, "too_many_tokens")
	f.expect("still no code", "SELECT count(*)=0 FROM app.agent_codes")
}

// Every refusal at /token says what the standard asks for, is logged under its
// cause and gives nothing.
func TestOAUTH02TokenRefusals(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	change := func(form url.Values, name string, values ...string) url.Values {
		form = maps.Clone(form)
		if delete(form, name); len(values) > 0 {
			form[name] = values
		}
		return form
	}
	code := func() (attempt, string) {
		a := start(claudeCode, loopback)
		return a, back(t, f.approve("gia", a, false), loopback).Get("code")
	}
	refused := func(label string, r *reply, answer, outcome string) {
		t.Helper()
		r.label = label
		r.refused(400, answer)
		f.logged(map[string]any{"route": "/token", "outcome": outcome, "status": 400, "request_id": r.header.Get("X-Request-ID")})
	}
	a, value := code()
	form := a.exchange(value)
	// None of these reaches the code.
	for label, try := range map[string]struct {
		form            url.Values
		answer, outcome string
	}{
		"no grant type":      {change(form, "grant_type"), "invalid_request", "form_rejected"},
		"another grant type": {change(form, "grant_type", "password"), "unsupported_grant_type", "form_rejected"},
		"two codes":          {change(form, "code", value, value), "invalid_request", "form_rejected"},
		"no verifier":        {change(form, "code_verifier"), "invalid_request", "form_rejected"},
		"a short verifier":   {change(form, "code_verifier", "short"), "invalid_request", "form_rejected"},
		"unknown client":     {change(form, "client_id", "https://evil.example/client"), "invalid_client", "client_unknown"},
		"no client":          {change(form, "client_id"), "invalid_client", "client_unknown"},
		"no resource":        {change(form, "resource"), "invalid_target", "target_rejected"},
		"another server":     {change(form, "resource", "https://other.example/mcp"), "invalid_target", "target_rejected"},
		"a guess":            {change(form, "code", strings.Repeat("A", 43)), "invalid_grant", "code_unknown"},
		"not a code":         {change(form, "code", "x"), "invalid_grant", "code_unknown"},
	} {
		refused(label, f.token(label, try.form), try.answer, try.outcome)
	}
	f.do("JSON", "POST", origin+"/token", []byte(`{"grant_type":"authorization_code"}`), map[string]string{"Content-Type": "application/json"}, nil).refused(400, "invalid_request")
	f.do("GET", "GET", origin+"/token", nil, nil, nil).want(405)
	f.do("20 KB", "POST", origin+"/token", []byte(form.Encode()+"&x="+strings.Repeat("x", 20000)), map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, nil).want(413)
	for _, from := range []string{origin, "https://evil.example"} {
		f.token("from a web page", form, "Origin", from).refused(403, "forbidden")
	}
	kept := f.token("the same code after all of that", form).grant(readingRight)

	// These spend the code. The right request afterwards comes too late.
	for label, name := range map[string]string{"another verifier": "code_verifier", "another port": "redirect_uri", "the other client": "client_id"} {
		a, value := code()
		wrong := map[string]string{"code_verifier": rand.Text() + rand.Text(), "redirect_uri": "http://localhost:48550/callback", "client_id": claude}[name]
		refused(label, f.token(label, change(a.exchange(value), name, wrong)), "invalid_grant", "code_mismatch")
		refused(label+", then the right one", f.token(label, a.exchange(value)), "invalid_grant", "code_reused")
	}
	a, value = code()
	f.exec("UPDATE app.agent_codes SET expires_at=clock_timestamp()")
	refused("late", f.token("late", a.exchange(value)), "invalid_grant", "code_expired")

	a, value = code()
	twice := f.token("once", a.exchange(value)).grant(readingRight)
	refused("twice", f.token("twice", a.exchange(value)), "invalid_grant", "code_reused")
	f.ended("after the code came twice", twice.Access)

	refused("a guessed token", f.token("a guess", renewal("nxr_"+strings.Repeat("A", 86))), "invalid_grant", "refresh_unknown")
	refused("an access token", f.token("an access token", renewal(kept.Access)), "invalid_grant", "refresh_unknown")
	refused("a renewal by the other client", f.token("", change(renewal(kept.Refresh), "client_id", claude)), "invalid_grant", "refresh_unknown")
	f.answer(kept.Access, "get_balance", nil)
	f.ended("a refresh token at the door", kept.Refresh)
	f.do("an access token on the wallet", "GET", origin+"/v1/wallet", nil, map[string]string{"Authorization": "Bearer " + kept.Access, "X-Actor-ID": f.users["gia"].id}, nil).refused(401, "unauthorized")
}

// The user gave only the right to read.
func TestOAUTH02ReadOnly(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa")
	got := f.signIn("gia", false)
	if tools := f.tools(got.Access); !slices.Equal(tools, []string{"get_balance", "list_transactions", "summarize_transactions"}) {
		t.Fatalf("expected the reading tools, got %v", tools)
	}
	for tool, args := range map[string]map[string]any{
		"prepare_transfer": asked(t, lunch...), "find_recipient": {"query": "hoa"}, "get_transfer_status": {"intentId": "30000000-0000-4000-8000-000000000001"},
	} {
		if r := f.mcp(got.Access, "tools/call", map[string]any{"name": tool, "arguments": args}); strings.Contains(string(r.body), `"hoa"`) || !strings.Contains(strings.ToLower(string(r.body)), "error") {
			t.Errorf("%s: expected a refusal, got %d %s", tool, r.status, r.body)
		}
	}
	f.intents(0)
	if tools := f.tools(f.connect("gia").Token); len(tools) != 6 {
		t.Fatalf("a pasted token keeps its six tools, got %v", tools)
	}
}

// The page lists and ends both kinds. What ends one works on the next request.
func TestOAUTH02Endings(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa")
	gia := f.users["gia"]
	f.connect("gia")
	got := f.signIn("gia", false)
	f.answer(got.Access, "get_balance", nil)
	var list struct{ Items []map[string]any }
	f.wallet(gia, "GET", "agent-tokens", nil).want(200).decode(&list)
	if len(list.Items) != 2 || list.Items[0]["canPrepare"] != true || list.Items[1]["canPrepare"] != false ||
		list.Items[1]["name"] != "Claude Code" || list.Items[1]["lastUsedAt"] == nil || len(list.Items[1]) != 6 {
		t.Fatalf("unexpected list %v", list.Items)
	}
	id := map[string]any{"id": list.Items[1]["id"]}
	f.wallet(f.users["hoa"], "POST", "agent-tokens/revoke", id).want(204)
	f.answer(got.Access, "get_balance", nil)
	f.wallet(gia, "POST", "agent-tokens/revoke", id).want(204)
	f.ended("disconnected", got.Access)
	f.token("disconnected", renewal(got.Refresh)).refused(400, "invalid_grant")

	got = f.signIn("gia", true)
	a := start(claudeCode, loopback)
	waiting := back(t, f.approve("gia", a, true), loopback).Get("code")
	r := f.wallet(gia, "POST", "password", map[string]string{"current": password, "password": "another fixture passphrase"}).want(204)
	gia.cookie = r.cookies[0]
	f.ended("password changed", got.Access)
	f.token("password changed", renewal(got.Refresh)).refused(400, "invalid_grant")
	f.token("a consent from before", a.exchange(waiting)).refused(400, "invalid_grant")

	got = f.signIn("hoa", true)
	f.wallet(f.users["hoa"], "POST", "logout-all", map[string]string{}).want(204)
	f.ended("signed out everywhere", got.Access)
	f.token("signed out everywhere", renewal(got.Refresh)).refused(400, "invalid_grant")
	f.wallet(gia, "GET", "agent-tokens", nil).want(200).decode(&list)
	if len(list.Items) != 0 {
		t.Fatalf("expected an empty list, got %v", list.Items)
	}
}

// A database that does not answer is no reason to end a connection, and a rush
// at this door takes no connection from the wallet.
func TestOAUTH02Busy(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	got := f.signIn("gia", false)
	tx, err := f.db.Begin(t.Context())
	must(t, err)
	_, err = tx.Exec(t.Context(), "LOCK TABLE app.agent_grants IN ACCESS EXCLUSIVE MODE")
	must(t, err)
	var rush []<-chan *reply
	for range 40 {
		rush = append(rush, async(func() *reply { return f.token("a rush", renewal(got.Refresh)) }))
	}
	time.Sleep(300 * time.Millisecond)
	for range 5 {
		began := time.Now()
		f.wallet(f.users["gia"], "GET", "wallet", nil).want(200)
		if took := time.Since(began); took > time.Second {
			t.Errorf("the wallet waited %s behind the assistant", took)
		}
	}
	for _, answer := range rush {
		r := <-answer
		if r == nil {
			t.Fatal("a request got no answer")
		}
		if r.status != http.StatusTooManyRequests && r.status != http.StatusServiceUnavailable {
			t.Fatalf("expected 429 or 503, got %d %s", r.status, r.body)
		}
		if r.status == http.StatusTooManyRequests && r.header.Get("Retry-After") == "" {
			t.Fatal("429 without Retry-After")
		}
	}
	must(t, tx.Rollback(t.Context()))
	f.token("afterwards", renewal(got.Refresh)).grant(readingRight)
}

// What opens a wallet stays out of the log, whatever happens to it.
func TestOAUTH02Logs(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	a := start(claudeCode, loopback)
	code := back(t, f.approve("gia", a, true), loopback).Get("code")
	first := f.token("code", a.exchange(code)).grant(bothRights)
	second := f.token("renewal", renewal(first.Refresh)).grant(bothRights)
	f.answer(second.Access, "get_balance", nil)
	f.token("reuse", renewal(first.Refresh)).refused(400, "invalid_grant")
	f.ended("ended", second.Access)
	unknown := start(claudeCode, "https://evil.example/private-address")
	f.review("gia", unknown.query.Encode()).refused(400, "unknown_client")
	f.exec("ALTER TABLE app.agent_grants RENAME TO agent_grants_away")
	r := f.token("a fault", renewal(second.Refresh))
	r.refused(503, "unavailable")
	f.logged(map[string]any{"route": "/token", "outcome": "store_error", "status": 503, "request_id": r.header.Get("X-Request-ID")})
	log := f.log.String()
	for label, secret := range map[string]string{
		"code": code, "verifier": a.verifier, "state": "state of the assistant", "password": password, "address": "private-address", "table": "agent_grants",
		"access token": strings.TrimPrefix(second.Access, "nxw_"), "refresh token": strings.TrimPrefix(first.Refresh, "nxr_"), "challenge": a.query.Get("code_challenge"),
	} {
		if strings.Contains(log, secret) || strings.Contains(log, url.QueryEscape(secret)) {
			t.Errorf("the log contains the %s", label)
		}
	}
}
