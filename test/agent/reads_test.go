// nexxo-fp: 73ce5ff0
package agent_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"
)

func instant(t *testing.T, zone, day string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	must(t, err)
	at, err := time.ParseInLocation("2006-01-02", day, loc)
	must(t, err)
	return at
}

// AGENT-01: the worked example. gia opened with 1,000,000, sent 250,000 and
// 30,000 and received 50,000. The second payment is on 1 December in Viet Nam.
func TestAGENT01WorkedExample(t *testing.T) {
	f := setup(t)
	f.story()
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	var balance string
	var at time.Time
	must(t, agent.QueryRow(t.Context(), "SELECT balance,as_of FROM app.agent_balance($1)", digest).Scan(&balance, &at))
	if balance != "770000" || time.Since(at).Abs() > time.Minute {
		t.Fatalf("expected 770000 now, got %s at %s", balance, at)
	}
	for _, c := range []struct {
		label, zone, from, to, group string
		want                         []total
	}{
		{"December in Viet Nam", vn, "2026-12-01", "2027-01-01", "none", []total{{"", "30000", "50000", "0", 1, 1}}},
		{"December in UTC", "UTC", "2026-12-01", "2027-01-01", "none", []total{{"", "0", "50000", "0", 0, 1}}},
		{"November in Viet Nam", vn, "2026-11-01", "2026-12-01", "none", []total{{"", "250000", "0", "1000000", 1, 0}}},
		{"nothing", vn, "2026-12-10", "2026-12-20", "none", []total{{"", "0", "0", "0", 0, 0}}},
		{"by month", vn, "2026-11-01", "2027-01-01", "month", []total{
			{"2026-11", "250000", "0", "1000000", 1, 0}, {"2026-12", "30000", "50000", "0", 1, 1}}},
		// The opening credit came from nobody, so it is in no person's line.
		{"by person", vn, "2026-11-01", "2027-01-01", "person", []total{
			{"hoa", "250000", "50000", "0", 1, 1}, {"khoa", "30000", "0", "0", 1, 0}}},
	} {
		got, err := summary(t.Context(), agent, digest, instant(t, c.zone, c.from), instant(t, c.zone, c.to), c.zone, c.group)
		must(t, err)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: expected %v, got %v", c.label, c.want, got)
		}
	}

	read := func(direction, counterparty, from, to any) (found []string) {
		t.Helper()
		entries, err := list(t.Context(), agent, digest, direction, counterparty, from, to, nil)
		must(t, err)
		for _, e := range entries {
			name := "-"
			if e.counterparty != nil {
				name = *e.counterparty
			}
			found = append(found, e.direction+" "+name+" "+e.amount)
		}
		return found
	}
	december := instant(t, vn, "2026-12-01")
	for label, c := range map[string]struct{ got, want []string }{
		"everything": {read(nil, nil, nil, nil), []string{"received hoa 50000", "sent khoa 30000", "sent hoa 250000", "opening - 1000000"}},
		"sent":       {read("sent", nil, nil, nil), []string{"sent khoa 30000", "sent hoa 250000"}},
		"received":   {read("received", nil, nil, nil), []string{"received hoa 50000"}},
		"with hoa":   {read(nil, "hoa", nil, nil), []string{"received hoa 50000", "sent hoa 250000"}},
		"to hoa":     {read("sent", "hoa", nil, nil), []string{"sent hoa 250000"}},
		"December":   {read(nil, nil, december, nil), []string{"received hoa 50000", "sent khoa 30000"}},
		"before it":  {read(nil, nil, nil, december), []string{"sent hoa 250000", "opening - 1000000"}},
		"nobody":     {read(nil, "nobody_here", nil, nil), nil},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: expected %v, got %v", label, c.want, c.got)
		}
	}
}

// AGENT-01: an ID of somebody else is worth nothing, not even as a page cursor.
func TestAGENT01ForeignCursor(t *testing.T) {
	f := setup(t)
	foreign := f.story()
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	var own, denied string
	must(t, f.db.QueryRow(t.Context(), "SELECT id::text FROM app.decisions WHERE debit=$1 AND amount=250000", gia).Scan(&own))
	must(t, f.db.QueryRow(t.Context(), "SELECT id::text FROM app.decisions WHERE outcome='insufficient_funds'").Scan(&denied))
	page, err := list(t.Context(), agent, digest, nil, nil, nil, nil, own)
	must(t, err)
	if len(page) != 1 || page[0].direction != "opening" {
		t.Fatalf("control: expected only the opening credit after the first payment, got %v", page)
	}
	for label, cursor := range map[string]string{"foreign": foreign, "unknown": "30000000-0000-4000-8000-000000000001", "refused payment": denied} {
		_, err := list(t.Context(), agent, digest, nil, nil, nil, nil, cursor)
		refused(t, label, err, "AG003")
	}
}

// AGENT-01: against an independent sum over the postings, on random histories
// that crowd around month borders, with a busy wallet and a zone that changes
// its clock in the period.
func TestAGENT01IndependentTotals(t *testing.T) {
	f := setup(t)
	f.exec("SELECT app.mark_busy($1,4)", hoa)
	const seed = 20261228
	r := rand.New(rand.NewPCG(seed, 1))
	people := []struct{ id, handle string }{{gia, "gia"}, {hoa, "hoa"}, {khoa, "khoa"}}
	borders := []time.Time{instant(t, vn, "2026-12-01"), instant(t, "UTC", "2026-12-01"), instant(t, "America/New_York", "2026-11-01"), instant(t, "America/New_York", "2026-12-01")}
	for range 300 {
		i := r.IntN(3)
		from, to := people[i], people[(i+1+r.IntN(2))%3]
		at := borders[r.IntN(len(borders))].Add(time.Duration(r.IntN(7200)-3600) * time.Second)
		f.pay(from.id, to.id, to.handle, strconv.Itoa(1+r.IntN(2000)), "posted", at.Format(time.RFC3339))
	}
	agent := f.as("wallet_agent")
	for _, person := range people {
		digest, _ := f.connect(person.id)
		var balance string
		must(t, agent.QueryRow(t.Context(), "SELECT balance FROM app.agent_balance($1)", digest).Scan(&balance))
		f.expect("balance of "+person.handle, `SELECT sum(CASE side WHEN 'credit' THEN amount ELSE -amount END)::text=$2
            FROM app.postings WHERE account_id=$1`, person.id, balance)
		for _, zone := range []string{vn, "UTC", "America/New_York"} {
			from, to := instant(t, zone, "2026-10-01"), instant(t, zone, "2027-01-01")
			got, err := summary(t.Context(), agent, digest, from, to, zone, "month")
			must(t, err)
			// Here the month comes from Go's time zone data, one posting at a time.
			want := map[string]*total{}
			rows, err := f.db.Query(t.Context(), `SELECT d.kind,p.side,p.amount,d.recorded_at FROM app.postings p
                JOIN app.decisions d ON d.id=p.entry_id WHERE p.account_id=$1`, person.id)
			must(t, err)
			loc, err := time.LoadLocation(zone)
			must(t, err)
			sums := map[string][3]int{}
			for rows.Next() {
				var kind, side string
				var amount int
				var at time.Time
				must(t, rows.Scan(&kind, &side, &amount, &at))
				month := at.In(loc).Format("2006-01")
				if want[month] == nil {
					want[month] = &total{label: month}
				}
				s := sums[month]
				switch {
				case kind == "seed":
					s[2] += amount
				case side == "debit":
					s[0] += amount
					want[month].sentCount++
				default:
					s[1] += amount
					want[month].receivedCount++
				}
				sums[month] = s
			}
			must(t, rows.Err())
			if len(got) != len(want) || len(got) < 2 {
				t.Fatalf("seed %d, %s in %s: expected %d months, got %v", seed, person.handle, zone, len(want), got)
			}
			for _, line := range got {
				w := want[line.label]
				if w == nil {
					t.Fatalf("seed %d, %s in %s: unexpected month %s", seed, person.handle, zone, line.label)
				}
				s := sums[line.label]
				w.sent, w.received, w.opening = strconv.Itoa(s[0]), strconv.Itoa(s[1]), strconv.Itoa(s[2])
				if line != *w {
					t.Errorf("seed %d, %s in %s: expected %v, got %v", seed, person.handle, zone, *w, line)
				}
			}
		}
	}
}

// AGENT-01: pages neither repeat nor lose an entry, also when many share one instant.
func TestAGENT01Pages(t *testing.T) {
	f := setup(t)
	want := map[string]bool{}
	for i := range 45 {
		at := fmt.Sprintf("2026-12-0%dT00:00:00Z", 1+i/15)
		if i%2 == 0 {
			want[f.pay(gia, hoa, "hoa", "1000", "posted", at)] = true
		} else {
			want[f.pay(hoa, gia, "gia", "900", "posted", at)] = true
		}
	}
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	for _, filter := range []any{nil, "hoa"} {
		seen := map[string]bool{}
		var before any
		var sizes []int
		last := time.Now().AddDate(10, 0, 0)
		for {
			page, err := list(t.Context(), agent, digest, nil, filter, instant(t, "UTC", "2026-12-01"), nil, before)
			must(t, err)
			if len(page) == 0 {
				break
			}
			sizes = append(sizes, len(page))
			for _, e := range page {
				if seen[e.id] || !want[e.id] || e.at.After(last) {
					t.Fatalf("filter %v: entry %s is repeated, foreign or out of order", filter, e.id)
				}
				seen[e.id], last = true, e.at
			}
			before = page[len(page)-1].id
		}
		if len(seen) != 45 || !slices.Equal(sizes, []int{20, 20, 5}) {
			t.Fatalf("filter %v: expected 45 entries in pages of 20, 20 and 5, got %d in %v", filter, len(seen), sizes)
		}
	}
}

// AGENT-01: a page of a long history costs as much as a page of a short one.
func TestAGENT01BoundedPages(t *testing.T) {
	f := setup(t)
	f.pay(khoa, gia, "gia", "7", "posted", "2026-01-01T00:00:00Z")
	// Written as the ledger would have, but in one statement and without moving balances.
	f.exec("ALTER TABLE app.decisions DISABLE TRIGGER apply_posting")
	f.exec(`INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome,recorded_at)
        SELECT 'send',CASE n%2 WHEN 0 THEN $1::uuid ELSE $2::uuid END,CASE n%2 WHEN 0 THEN $2::uuid ELSE $1::uuid END,
            gen_random_uuid(),CASE n%2 WHEN 0 THEN 'hoa' ELSE 'gia' END,1,'posted','2026-02-01'::timestamptz+n*interval '5 minutes'
        FROM generate_series(1,60000) n`, gia, hoa)
	f.exec("ALTER TABLE app.decisions ENABLE TRIGGER apply_posting")
	f.exec("VACUUM ANALYZE app.decisions")
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	pages := func(label, sql string, args ...any) {
		t.Helper()
		// The first call plans the statements inside the function.
		var plan []byte
		for range 2 {
			must(t, agent.QueryRow(t.Context(), "EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) "+sql, append([]any{digest}, args...)...).Scan(&plan))
		}
		var parsed []struct {
			Plan struct {
				Hit  int     `json:"Shared Hit Blocks"`
				Read int     `json:"Shared Read Blocks"`
				Rows float64 `json:"Actual Rows"`
			}
		}
		must(t, json.Unmarshal(plan, &parsed))
		used := parsed[0].Plan.Hit + parsed[0].Plan.Read
		t.Logf("%s: %d buffers, %.0f rows", label, used, parsed[0].Plan.Rows)
		if used == 0 || used > 400 || parsed[0].Plan.Rows == 0 {
			t.Errorf("%s: expected some rows from at most 400 buffers, got %.0f rows from %d", label, parsed[0].Plan.Rows, used)
		}
	}
	const from = "SELECT * FROM app.agent_transactions($1,"
	pages("newest page", from+"NULL,NULL,NULL,NULL,NULL,20)")
	pages("an old day", from+"NULL,NULL,'2026-02-02','2026-02-03',NULL,20)")
	pages("one entry of a rare person", from+"NULL,'khoa',NULL,NULL,NULL,20)")
	pages("a frequent person", from+"NULL,'hoa',NULL,'2026-02-03',NULL,20)")
	pages("one direction", from+"'sent',NULL,NULL,'2026-02-03',NULL,20)")
	pages("a day added up", "SELECT * FROM app.agent_summary($1,'2026-02-02','2026-02-03','UTC','none')")
}

// AGENT-01: the function refuses what the tools should never pass on.
func TestAGENT01Arguments(t *testing.T) {
	f := setup(t)
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	for label, sql := range map[string]string{
		"direction":        "SELECT * FROM app.agent_transactions($1,'out',NULL,NULL,NULL,NULL,20)",
		"page size":        "SELECT * FROM app.agent_transactions($1,NULL,NULL,NULL,NULL,NULL,1000)",
		"group":            "SELECT * FROM app.agent_summary($1,'2026-12-01','2026-12-02','UTC','day')",
		"no start":         "SELECT * FROM app.agent_summary($1,NULL,'2026-12-02','UTC','none')",
		"over 366 days":    "SELECT * FROM app.agent_summary($1,'2025-01-01','2026-12-02','UTC','none')",
		"end before start": "SELECT * FROM app.agent_summary($1,'2026-12-02','2026-12-01','UTC','none')",
		"unknown zone":     "SELECT * FROM app.agent_summary($1,'2026-12-01','2026-12-02','Nowhere/City','month')",
	} {
		_, err := agent.Exec(t.Context(), sql, digest)
		refused(t, label, err, "22023")
	}
}
