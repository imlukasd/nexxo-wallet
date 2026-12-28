// nexxo-fp: 3daad3f8
// Package agenthttp_test runs the real wallet and talks to it as a browser and
// as an AI assistant. The assistant is written by hand from the MCP
// specification, so a fault in the server's library cannot hide itself.
package agenthttp_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	origin        = "http://localhost:8082"
	password      = "agent fixture passphrase"
	agentPassword = "agent fixture password"
	socket        = "host=/tmp sslmode=disable user=postgres dbname="
)

type user struct {
	id, name string
	cookie   *http.Cookie
}

type fixture struct {
	t     *testing.T
	name  string
	db    *pgx.Conn // superuser, an observer outside the application
	users map[string]*user
	log   *output
}

// output is written by the wallet process and read by the test.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// setup starts a wallet on a new database. Without a secret the assistant is off.
func setup(t *testing.T, secret string, names ...string) *fixture {
	t.Helper()
	if os.Getenv("AGENT_HTTP_DISPOSABLE_PG") != "1" {
		t.Skip("run sh test/agent/http.sh on disposable PostgreSQL")
	}
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, socket+"postgres")
	must(t, err)
	defer admin.Close(ctx)
	var cluster string
	must(t, admin.QueryRow(ctx, "SHOW cluster_name").Scan(&cluster))
	if cluster != "wallet_agent_http" {
		t.Fatal("expected the disposable agent cluster")
	}
	f := &fixture{t: t, name: "agent_" + strings.ToLower(rand.Text()), users: map[string]*user{}, log: &output{}}
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{f.name}.Sanitize()+" TEMPLATE agent_base")
	must(t, err)
	f.db, err = pgx.Connect(ctx, socket+f.name)
	must(t, err)
	t.Cleanup(func() { f.db.Close(context.Background()) })

	cmd := exec.Command("./wallet")
	cmd.Env = []string{"PGHOST=127.0.0.1", "PGUSER=wallet_app", "PGSSLMODE=disable", "PGDATABASE=" + f.name, "WALLET_HTTP_PORT=8082"}
	if secret != "" {
		cmd.Env = append(cmd.Env, "WALLET_AGENT_PASSWORD="+secret)
	}
	cmd.Stdout, cmd.Stderr = f.log, f.log
	must(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		if err := cmd.Wait(); err != nil {
			t.Errorf("wallet exit: %v", err)
		}
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		resp, err := client.Get(origin + "/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the wallet did not become ready: %s", f.log)
		}
	}
	for _, name := range names {
		r := f.wallet(nil, "POST", "signup", map[string]string{"handle": name, "password": password})
		r.want(201)
		var body struct {
			User struct{ ID string }
		}
		r.decode(&body)
		f.users[name] = &user{body.User.ID, name, r.cookies[0]}
	}
	return f
}

var client = &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}

type reply struct {
	t       *testing.T
	label   string
	status  int
	header  http.Header
	cookies []*http.Cookie
	body    []byte
}

func (f *fixture) do(label, method, url string, body []byte, header map[string]string, cookie *http.Cookie) *reply {
	f.t.Helper()
	req, err := http.NewRequestWithContext(f.t.Context(), method, url, bytes.NewReader(body))
	must(f.t, err)
	for name, value := range header {
		req.Header.Set(name, value)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := client.Do(req)
	must(f.t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	must(f.t, err)
	return &reply{f.t, label, resp.StatusCode, resp.Header, resp.Cookies(), data}
}

func (r *reply) want(status int) *reply {
	r.t.Helper()
	if r.status != status {
		r.t.Fatalf("%s: expected HTTP %d, got %d %s", r.label, status, r.status, r.body)
	}
	return r
}

func (r *reply) refused(status int, code string) {
	r.t.Helper()
	r.want(status)
	if got := strings.TrimSpace(string(r.body)); got != `{"error":"`+code+`"}` {
		r.t.Fatalf("%s: expected error %s, got %s", r.label, code, got)
	}
}

func (r *reply) decode(into any) {
	r.t.Helper()
	if err := json.Unmarshal(r.body, into); err != nil {
		r.t.Fatalf("%s: %v in %s", r.label, err, r.body)
	}
}

// wallet sends what the page would send.
func (f *fixture) wallet(as *user, method, path string, body any) *reply {
	f.t.Helper()
	header := map[string]string{}
	var data []byte
	if method == "POST" {
		var err error
		data, err = json.Marshal(body)
		must(f.t, err)
		header["Origin"], header["X-Wallet-Request"], header["Content-Type"] = origin, "1", "application/json"
	}
	var cookie *http.Cookie
	if as != nil {
		header["X-Actor-ID"], cookie = as.id, as.cookie
	}
	return f.do(method+" "+path, method, origin+"/v1/"+path, data, header, cookie)
}

type token struct{ ID, Name, Token, CreatedAt, ExpiresAt string }

// connect creates a token as the user would.
func (f *fixture) connect(name string) token {
	f.t.Helper()
	r := f.wallet(f.users[name], "POST", "agent-tokens", map[string]string{"password": password, "name": "Claude"})
	r.want(201)
	var made token
	r.decode(&made)
	return made
}

// mcp sends one JSON-RPC message. Extra headers come as pairs.
func (f *fixture) mcp(secret, method string, params any, extra ...string) *reply {
	f.t.Helper()
	message := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		message["params"] = params
	}
	if !strings.HasPrefix(method, "notifications/") {
		message["id"] = 7
	}
	data, err := json.Marshal(message)
	must(f.t, err)
	header := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
	if method != "initialize" {
		header["Mcp-Protocol-Version"] = "2025-11-25"
	}
	if secret != "" {
		header["Authorization"] = "Bearer " + secret
	}
	for i := 0; i < len(extra); i += 2 {
		header[extra[i]] = extra[i+1]
	}
	return f.do("mcp "+method, "POST", origin+"/mcp", data, header, nil)
}

func (f *fixture) result(r *reply, into any) {
	f.t.Helper()
	r.want(200)
	var message struct {
		JSONRPC string
		ID      int
		Result  json.RawMessage
		Error   json.RawMessage
	}
	r.decode(&message)
	if message.JSONRPC != "2.0" || message.ID != 7 || message.Error != nil {
		f.t.Fatalf("%s: unexpected message %s", r.label, r.body)
	}
	must(f.t, json.Unmarshal(message.Result, into))
}

type toolResult struct {
	Content           []struct{ Type, Text string }
	StructuredContent json.RawMessage
	IsError           bool
}

func (f *fixture) call(secret, tool string, args map[string]any) toolResult {
	f.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	var got toolResult
	f.result(f.mcp(secret, "tools/call", map[string]any{"name": tool, "arguments": args}), &got)
	return got
}

// answer reads a result as Claude does: from the text. Structured content must say the same.
func (f *fixture) answer(secret, tool string, args map[string]any) map[string]any {
	f.t.Helper()
	got := f.call(secret, tool, args)
	if got.IsError || len(got.Content) != 1 || got.Content[0].Type != "text" {
		f.t.Fatalf("%s: expected one text, got %+v", tool, got)
	}
	var text, structured map[string]any
	must(f.t, json.Unmarshal([]byte(got.Content[0].Text), &text))
	must(f.t, json.Unmarshal(got.StructuredContent, &structured))
	if fmt.Sprint(text) != fmt.Sprint(structured) {
		f.t.Fatalf("%s: the text says %v, the structure %v", tool, text, structured)
	}
	return text
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	_, err := f.db.Exec(f.t.Context(), sql, args...)
	must(f.t, err)
}

func (f *fixture) expect(label, sql string, args ...any) {
	f.t.Helper()
	var ok bool
	must(f.t, f.db.QueryRow(f.t.Context(), sql, args...).Scan(&ok))
	if !ok {
		f.t.Fatalf("failed database observation: %s", label)
	}
}

// story is the worked example of the brief, see test/agent/reads_test.go.
func (f *fixture) story() {
	f.t.Helper()
	f.exec("UPDATE app.decisions SET recorded_at='2026-11-01T00:00:00Z' WHERE kind='seed'")
	for _, p := range [][4]string{
		{"gia", "hoa", "250000", "2026-11-30T16:30:00Z"}, {"gia", "khoa", "30000", "2026-11-30T17:30:00Z"},
		{"hoa", "gia", "50000", "2026-12-05T03:00:00Z"}, {"hoa", "khoa", "70000", "2026-12-06T03:00:00Z"},
	} {
		f.exec(`INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome,recorded_at)
            VALUES('send',$1,$2,gen_random_uuid(),$3,$4::text::bigint,'posted',$5::text::timestamptz)`,
			f.users[p[0]].id, f.users[p[1]].id, p[1], p[2], p[3])
	}
}

// logged requires one line with all of these fields. The wallet writes it before
// it answers, but the line can reach this process a moment later.
func (f *fixture) logged(fields map[string]any) {
	f.t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !f.hasLine(fields); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("no log line with %v in\n%s", fields, f.log)
		}
	}
}

func (f *fixture) hasLine(fields map[string]any) bool {
	for line := range strings.Lines(f.log.String()) {
		var got map[string]any
		if json.Unmarshal([]byte(line), &got) != nil {
			continue
		}
		matches := true
		for name, value := range fields {
			matches = matches && fmt.Sprint(got[name]) == fmt.Sprint(value)
		}
		if matches {
			return true
		}
	}
	return false
}
