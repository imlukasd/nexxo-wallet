// nexxo-fp: dad3298c
package moneyhttp_test

import (
	"encoding/json/v2"
	"maps"
	"strconv"
	"testing"
	"time"
)

type item struct {
	id, amount, direction string
	counterparty          *string
	at                    time.Time
}

// Observe all posted IDs independently of the HTTP cursor and response order.
func (f *fixture) journal(t *testing.T, actor string) []item {
	t.Helper()
	rows, err := f.db.Query(t.Context(), `SELECT d.id::text,d.amount::text,d.recorded_at,
        CASE WHEN d.kind='seed' THEN 'seed' WHEN d.debit=$1 THEN 'out' ELSE 'in' END,
        u.handle FROM app.decisions d LEFT JOIN app.users u ON
        u.id=CASE WHEN d.debit=$1 THEN d.credit ELSE d.debit END
        WHERE d.outcome='posted' AND $1 IN (d.debit,d.credit) ORDER BY d.seq DESC`, actor)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []item
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.id, &x.amount, &x.at, &x.direction, &x.counterparty); err != nil {
			t.Fatal(err)
		}
		result = append(result, x)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func (f *fixture) page(t *testing.T, actor, balance, before string, want []item) string {
	t.Helper()
	path := "wallet"
	if before != "" {
		path += "?before=" + before
	}
	w := f.call(f.request(t, actor, path, "", ""))
	status(t, w, 200)
	var body map[string]any
	if json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body) != 4 || body["balance"] != balance || body["currency"] != "VND" {
		t.Fatal("invalid wallet shape, balance or currency")
	}
	items, ok := body["items"].([]any)
	if !ok || len(items) != min(20, len(want)) {
		t.Fatalf("expected %d visible items, got %d", min(20, len(want)), len(items))
	}
	for i, v := range items {
		x := want[i]
		got, _ := v.(map[string]any)
		stamp, _ := got["recordedAt"].(string)
		at, err := time.Parse(time.RFC3339Nano, stamp)
		_, offset := at.Zone()
		var other any
		if x.counterparty != nil {
			other = *x.counterparty
		}
		if err != nil || offset != 0 || !at.Equal(x.at) || !maps.Equal(got, map[string]any{
			"id": x.id, "direction": x.direction, "counterparty": other, "amount": x.amount, "recordedAt": stamp,
		}) {
			t.Fatalf("incorrect history item %d or exposed private field", i)
		}
	}
	var next any
	if len(want) > 20 {
		next = want[19].id
	}
	if cursor, present := body["next"]; !present || cursor != next {
		t.Fatal("expected last visible ID only when more items exist")
	}
	value, _ := next.(string)
	return value
}

func (f *fixture) history(t *testing.T, actor, balance string) {
	t.Helper()
	all := f.journal(t, actor)
	before := ""
	for {
		before = f.page(t, actor, balance, before, all)
		if before == "" {
			return
		}
		all = all[20:]
	}
}

func (f *fixture) addMovement(t *testing.T, n int) {
	t.Helper()
	var result string
	err := f.pool.QueryRow(t.Context(), "SELECT outcome FROM app.send($1,$2,'binh',1,1)", alice, key(n)).Scan(&result)
	if err != nil || result != "posted" {
		t.Fatalf("history setup: expected posted: %v", err)
	}
}

func TestPagination(t *testing.T) {
	f := setup(t)
	for i := 1; i <= 41; i++ {
		if i > 1 {
			f.addMovement(t, i)
		}
		switch i {
		case 1, 19, 20, 21, 40, 41:
			f.history(t, alice, strconv.Itoa(1000001-i))
		}
	}
}

func TestPageDuringInsert(t *testing.T) {
	f := setup(t)
	for i := 1; i <= 21; i++ {
		f.addMovement(t, i)
	}
	original := f.journal(t, alice)
	if len(original) != 22 {
		t.Fatal("expected 22 original items")
	}
	before := f.page(t, alice, "999979", "", original)
	f.addMovement(t, 22)
	f.page(t, alice, "999978", before, original[20:])
	f.history(t, alice, "999978")
	f.page(t, alice, "999978", original[21].id, nil)
	// Make display time run in the opposite direction to ledger order.
	f.exec(t, "UPDATE app.decisions SET recorded_at=timestamptz '2026-01-01 00:00:00Z' - seq * interval '1 second'")
	f.history(t, binh, "1000022")
	status(t, f.call(f.request(t, chi, "wallet?before="+before, "", "")), 400)
}

func TestInvalidCursor(t *testing.T) {
	f := setup(t)
	own := f.journal(t, alice)[0].id
	foreign := f.journal(t, chi)[0].id
	for _, q := range []string{"", "bad", key(1), foreign, own + "&before=" + own} {
		status(t, f.call(f.request(t, alice, "wallet?before="+q, "", "")), 400)
	}
}

func TestMissingSeed(t *testing.T) {
	f := setup(t)
	f.addMovement(t, 1)
	f.exec(t, "DELETE FROM app.decisions WHERE kind='seed' AND credit=$1", binh)
	f.check(t, "incoming funds but no opening", "SELECT count(*)=1 AND bool_and(kind='send') FROM app.decisions WHERE credit=$1", binh)
	w := f.call(f.request(t, binh, "wallet", "", ""))
	if w.Code != 500 && w.Code != 503 {
		t.Fatalf("expected integrity error, got HTTP %d", w.Code)
	}
	status(t, w, w.Code)
}
