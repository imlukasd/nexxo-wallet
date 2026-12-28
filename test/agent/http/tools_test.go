// nexxo-fp: b8025ce7
package agenthttp_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// same compares JSON values through their printed form, which sorts keys.
func same(t *testing.T, label string, got, want any) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s: expected %v, got %v", label, want, got)
	}
}

// AGENT-02: an assistant connects, learns what it can do and gets the numbers
// of the worked example.
func TestAGENT02Conversation(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa", "khoa")
	f.story()
	secret := f.connect("gia").Token

	var hello struct {
		ProtocolVersion string
		ServerInfo      struct{ Name string }
		Capabilities    map[string]any
	}
	f.result(f.mcp(secret, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}}), &hello)
	if hello.ProtocolVersion != "2025-11-25" || hello.ServerInfo.Name == "" || !slices.Equal(slices.Sorted(maps.Keys(hello.Capabilities)), []string{"extensions", "resources", "tools"}) {
		t.Fatalf("unexpected introduction %+v", hello)
	}
	// It advertises the card, as the official SDK for Python does.
	if extensions, _ := hello.Capabilities["extensions"].(map[string]any); extensions["io.modelcontextprotocol/ui"] == nil {
		t.Fatalf("expected the extension for cards, got %v", extensions)
	}
	f.mcp(secret, "notifications/initialized", nil).want(202)

	var offered struct {
		Tools []struct {
			Name, Description string
			InputSchema       struct {
				Properties           map[string]any
				AdditionalProperties any
			}
			Annotations struct {
				ReadOnlyHint bool
			}
		}
	}
	f.result(f.mcp(secret, "tools/list", map[string]any{}), &offered)
	inputs := map[string][]string{}
	for _, tool := range offered.Tools {
		// Only preparing stores something. The hint helps a host and protects nothing.
		if tool.Annotations.ReadOnlyHint == (tool.Name == "prepare_transfer") || tool.Description == "" || tool.InputSchema.AdditionalProperties != false {
			t.Errorf("%s: expected a described tool with the right hint and a closed input, got %+v", tool.Name, tool)
		}
		inputs[tool.Name] = slices.Sorted(maps.Keys(tool.InputSchema.Properties))
	}
	same(t, "tools and their inputs", inputs, map[string][]string{
		"find_recipient":         {"query"},
		"get_balance":            nil,
		"get_transfer_status":    {"intentId"},
		"list_transactions":      {"counterparty", "cursor", "direction", "from", "timezone", "to"},
		"prepare_transfer":       {"lines"},
		"summarize_transactions": {"from", "groupBy", "timezone", "to"},
	})

	balance := f.answer(secret, "get_balance", nil)
	at, err := time.Parse(time.RFC3339, fmt.Sprint(balance["asOf"]))
	if err != nil || time.Since(at).Abs() > time.Minute {
		t.Errorf("expected the balance to be read now, got %v", balance["asOf"])
	}
	delete(balance, "asOf")
	same(t, "balance", balance, map[string]any{"balance": "770000", "currency": "VND"})

	// Days are days in Viet Nam unless the question says otherwise. Both ends count.
	december := map[string]any{"from": "2026-12-01", "to": "2026-12-31"}
	page := f.answer(secret, "list_transactions", december)
	items, _ := page["items"].([]any)
	for _, item := range items {
		delete(item.(map[string]any), "id")
	}
	same(t, "December", page, map[string]any{
		"currency": "VND", "timezone": "Asia/Ho_Chi_Minh", "complete": true, "next": nil,
		"items": []any{
			map[string]any{"direction": "received", "counterparty": "hoa", "amount": "50000", "recordedAt": "2026-12-05T10:00:00+07:00"},
			map[string]any{"direction": "sent", "counterparty": "khoa", "amount": "30000", "recordedAt": "2026-12-01T00:30:00+07:00"},
		},
	})
	line := func(total string, count int) map[string]any { return map[string]any{"total": total, "count": count} }
	same(t, "December added up", f.answer(secret, "summarize_transactions", december), map[string]any{
		"from": "2026-12-01", "to": "2026-12-31", "timezone": "Asia/Ho_Chi_Minh", "currency": "VND",
		"sent": line("30000", 1), "received": line("50000", 1), "openingCredit": "0"})
	december["timezone"] = "UTC"
	same(t, "December in UTC", f.answer(secret, "summarize_transactions", december), map[string]any{
		"from": "2026-12-01", "to": "2026-12-31", "timezone": "UTC", "currency": "VND",
		"sent": line("0", 0), "received": line("50000", 1), "openingCredit": "0"})
	same(t, "one day", f.answer(secret, "summarize_transactions", map[string]any{"from": "2026-12-01", "to": "2026-12-01"})["sent"], line("30000", 1))
	same(t, "by person", f.answer(secret, "summarize_transactions", map[string]any{"from": "2026-11-01", "to": "2026-12-31", "groupBy": "person"}), map[string]any{
		"from": "2026-11-01", "to": "2026-12-31", "timezone": "Asia/Ho_Chi_Minh", "currency": "VND",
		"sent": line("280000", 2), "received": line("50000", 1), "openingCredit": "1000000", "groupsComplete": true,
		"groups": []any{
			map[string]any{"name": "hoa", "sent": line("250000", 1), "received": line("50000", 1)},
			map[string]any{"name": "khoa", "sent": line("30000", 1), "received": line("0", 0)},
		}})
}

// AGENT-02: a long answer says that it is not the whole one, and the cursor continues it.
func TestAGENT02LongAnswers(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	f.exec("INSERT INTO app.users(handle,password_phc) SELECT 'friend_'||n,'unused' FROM generate_series(10,31) n")
	f.exec(`INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome,recorded_at)
        SELECT 'send',$1,id,gen_random_uuid(),handle,1000,'posted','2026-12-01T05:00:00Z' FROM app.users WHERE handle LIKE 'friend%'`, f.users["gia"].id)
	secret := f.connect("gia").Token
	args := map[string]any{"from": "2026-12-01", "to": "2026-12-01"}
	first := f.answer(secret, "list_transactions", args)
	items := first["items"].([]any)
	if len(items) != 20 || first["complete"] != false || first["next"] != items[19].(map[string]any)["id"] {
		t.Fatalf("expected 20 entries and a cursor, got %d, complete %v, next %v", len(items), first["complete"], first["next"])
	}
	args["cursor"] = first["next"]
	rest := f.answer(secret, "list_transactions", args)
	if len(rest["items"].([]any)) != 2 || rest["complete"] != true || rest["next"] != nil {
		t.Fatalf("expected the last two entries, got %v", rest)
	}
	delete(args, "cursor")
	args["groupBy"] = "person"
	people := f.answer(secret, "summarize_transactions", args)
	if len(people["groups"].([]any)) != 20 || people["groupsComplete"] != false {
		t.Fatalf("expected 20 of 22 people and a note about it, got %v", people)
	}
	same(t, "the total covers everybody", people["sent"], map[string]any{"total": "22000", "count": 22})
}

// AGENT-02: a wrong argument is explained to the assistant. It is no server
// error, shows no database text and never becomes an answer.
func TestAGENT02Arguments(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	secret := f.connect("gia").Token
	for label, c := range map[string]struct {
		tool string
		args map[string]any
	}{
		"unknown field":    {"get_balance", map[string]any{"user": "hoa"}},
		"memo":             {"list_transactions", map[string]any{"memo": "x"}},
		"direction":        {"list_transactions", map[string]any{"direction": "out"}},
		"handle":           {"list_transactions", map[string]any{"counterparty": "Not A Handle"}},
		"cursor":           {"list_transactions", map[string]any{"cursor": "abc"}},
		"foreign cursor":   {"list_transactions", map[string]any{"cursor": "30000000-0000-4000-8000-000000000001"}},
		"no such day":      {"list_transactions", map[string]any{"from": "2026-02-30"}},
		"no dates":         {"summarize_transactions", map[string]any{}},
		"end before start": {"summarize_transactions", map[string]any{"from": "2026-12-02", "to": "2026-12-01"}},
		"367 days":         {"summarize_transactions", map[string]any{"from": "2025-01-01", "to": "2026-01-02"}},
		"unknown zone":     {"summarize_transactions", map[string]any{"from": "2026-12-01", "to": "2026-12-01", "timezone": "Nowhere/City"}},
		"server's zone":    {"summarize_transactions", map[string]any{"from": "2026-12-01", "to": "2026-12-01", "timezone": "Local"}},
		"group":            {"summarize_transactions", map[string]any{"from": "2026-12-01", "to": "2026-12-01", "groupBy": "day"}},
		"unknown tool":     {"send_money", map[string]any{"to": "hoa", "amount": "1"}},
	} {
		r := f.mcp(secret, "tools/call", map[string]any{"name": c.tool, "arguments": c.args})
		if r.status >= 500 {
			t.Errorf("%s: a server error, %d %s", label, r.status, r.body)
			continue
		}
		var got struct {
			Result *toolResult
			Error  *struct{ Message string }
		}
		r.decode(&got)
		if got.Error == nil && (got.Result == nil || !got.Result.IsError || got.Result.Content[0].Text == "") {
			t.Errorf("%s: expected a refusal with a reason, got %s", label, r.body)
		}
		if strings.Contains(string(r.body), "SQLSTATE") || strings.Contains(string(r.body), "app.") {
			t.Errorf("%s: database text in the answer: %s", label, r.body)
		}
	}
	// The longest allowed period is a whole leap year.
	f.answer(secret, "summarize_transactions", map[string]any{"from": "2024-01-01", "to": "2024-12-31"})
}

// AGENT-02: a summary that takes too long gives no partial total. Other tools still answer.
func TestAGENT02SlowSummary(t *testing.T) {
	f := setup(t, agentPassword, "gia")
	secret := f.connect("gia").Token
	tx, err := f.db.Begin(t.Context())
	must(t, err)
	defer tx.Rollback(t.Context())
	_, err = tx.Exec(t.Context(), "LOCK TABLE app.decisions IN ACCESS EXCLUSIVE MODE")
	must(t, err)
	started := time.Now()
	r := f.mcp(secret, "tools/call", map[string]any{"name": "summarize_transactions", "arguments": map[string]any{"from": "2026-12-01", "to": "2026-12-31"}})
	var got toolResult
	f.result(r, &got)
	if !got.IsError || got.StructuredContent != nil || !strings.Contains(got.Content[0].Text, "shorter period") {
		t.Fatalf("expected advice to ask for a shorter period and no numbers, got %s", r.body)
	}
	if waited := time.Since(started); waited > 5*time.Second {
		t.Fatalf("the assistant waited %s", waited)
	}
	f.logged(map[string]any{"route": "/mcp", "outcome": "timeout", "request_id": r.header.Get("X-Request-ID")})
	same(t, "balance during the lock", f.answer(secret, "get_balance", nil)["balance"], "1000000")
}

// AGENT-02: names, amounts and secrets stay out of the log, also on failures.
func TestAGENT02Logs(t *testing.T) {
	f := setup(t, agentPassword, "gia", "hoa", "khoa")
	f.story()
	made := f.wallet(f.users["gia"], "POST", "agent-tokens", map[string]string{"password": password, "name": "Laptop of Gia"}).want(201)
	var secret token
	made.decode(&secret)
	f.answer(secret.Token, "list_transactions", map[string]any{"counterparty": "khoa"})
	f.mcp(secret.Token, "tools/call", map[string]any{"name": "list_transactions", "arguments": map[string]any{"counterparty": "no_such_person"}})
	f.mcp("nxw_"+strings.Repeat("A", 43), "tools/list", map[string]any{}).want(401)
	f.exec("ALTER FUNCTION app.agent_balance(bytea) RENAME TO moved")
	r := f.mcp(secret.Token, "tools/call", map[string]any{"name": "get_balance", "arguments": map[string]any{}})
	if strings.Contains(string(r.body), "does not exist") {
		t.Errorf("database text in the answer: %s", r.body)
	}
	f.logged(map[string]any{"route": "/mcp", "request_id": r.header.Get("X-Request-ID")})
	// Random IDs and times can contain any short number.
	log := regexp.MustCompile(`"(time|request_id)":"[^"]*"`).ReplaceAllString(f.log.String(), "")
	for _, private := range []string{secret.Token, secret.Token[8:24], password, agentPassword, "Laptop", "no_such_person", "250000", "30000", f.users["gia"].id} {
		if strings.Contains(log, private) {
			t.Errorf("the log contains %q", private)
		}
	}
	for line := range strings.Lines(f.log.String()) {
		if !json.Valid([]byte(line)) {
			t.Errorf("not a JSON log line: %s", line)
		}
	}
}
