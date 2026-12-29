// nexxo-fp: 07ec5710
package moneyhttp_test

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type entry struct {
	ID, Direction, Amount string
	Counterparty          *string
	RecordedAt            time.Time
}

func read[T any](t *testing.T, f *fixture, actor, path string) (out T) {
	t.Helper()
	w := f.call(f.request(t, actor, path, "", ""))
	status(t, w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &out, json.MatchCaseInsensitiveNames(true), json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	return out
}

type page struct {
	Items []entry
	Next  *string
}
type balances struct {
	Currency, Opening string
	Periods           []struct {
		From, To                               time.Time
		Sent, Received, OpeningCredit, Balance string
		Count                                  int64
	}
}

// timeline gives Alice one day per step: the credit, then sends and receipts.
// Binh also pays Chi, which must never reach Alice.
func timeline(t *testing.T, f *fixture) (start time.Time) {
	t.Helper()
	start = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	f.exec(t, "UPDATE app.decisions SET recorded_at=$1", start)
	for i, m := range []struct {
		from, to string
		amount   int
		after    time.Duration
	}{
		{alice, "binh", 100000, 24 * time.Hour},                  // exactly on the edge of day 2
		{binh, "alice", 30000, 48*time.Hour - time.Microsecond},  // the last moment of day 2
		{alice, "chi", 50000, 48 * time.Hour},                    // the first of day 3
		{binh, "chi", 70000, 50 * time.Hour},                     // not hers
		{alice, "binh", 20000, 5 * 24 * time.Hour},               // day 6, after two quiet days
		{alice, "binh", 900000, 5*24*time.Hour + 30*time.Minute}, // refused, moved nothing
	} {
		if _, err := f.pool.Exec(t.Context(), "SELECT app.send($1,$2,$3,$4,1)", m.from, key(900+i), m.to, m.amount); err != nil {
			t.Fatal(err)
		}
		f.exec(t, "UPDATE app.decisions SET recorded_at=$1 WHERE k=$2", start.Add(m.after), key(900+i))
	}
	return start
}

func edges(start time.Time, step time.Duration, n int) string {
	parts := make([]string, n+1)
	for i := range parts {
		parts[i] = strconv.FormatInt(start.Add(time.Duration(i)*step).Unix(), 10)
	}
	return "balances?edges=" + strings.Join(parts, ",")
}

func TestHIST01Balances(t *testing.T) {
	f := setup(t)
	start := timeline(t, f)
	const day = 24 * time.Hour
	got := read[balances](t, f, alice, edges(start.Add(-day), day, 8))
	want := []string{ // sent received credit count balance
		"0 0 0 0 0",
		"0 0 1000000 1 1000000",
		"100000 30000 0 2 930000",
		"50000 0 0 1 880000",
		"0 0 0 0 880000",
		"0 0 0 0 880000",
		"20000 0 0 1 860000",
		"0 0 0 0 860000",
	}
	if got.Currency != "VND" || got.Opening != "0" || len(got.Periods) != len(want) {
		t.Fatalf("unexpected head: %+v", got)
	}
	for i, p := range got.Periods {
		if s := fmt.Sprint(p.Sent, " ", p.Received, " ", p.OpeningCredit, " ", p.Count, " ", p.Balance); s != want[i] {
			t.Errorf("day %d: got %s, want %s", i, s, want[i])
		}
		if !p.From.Equal(start.Add(time.Duration(i-1)*day)) || !p.To.Equal(start.Add(time.Duration(i)*day)) {
			t.Errorf("day %d: wrong range", i)
		}
	}
	// A range in the middle must undo what came later.
	middle := read[balances](t, f, alice, edges(start.Add(2*day), day, 1))
	if middle.Opening != "930000" || middle.Periods[0].Balance != "880000" {
		t.Fatalf("a past range starts from the wrong balance: %+v", middle)
	}
	// The hours of one day add up to the day.
	hours := read[balances](t, f, alice, edges(start.Add(day), time.Hour, 24))
	if hours.Opening != "1000000" || hours.Periods[0].Balance != "900000" || hours.Periods[23].Balance != "930000" {
		t.Fatalf("hours differ from their day: %+v", hours)
	}
	if other := read[balances](t, f, chi, edges(start, day, 7)); other.Periods[6].Balance != "1120000" {
		t.Fatalf("another wallet got figures that are not its own: %+v", other)
	}
}

func TestHIST01Activity(t *testing.T) {
	f := setup(t)
	start := timeline(t, f)
	at := func(days int) int64 { return start.Add(time.Duration(days) * 24 * time.Hour).Unix() }
	for _, tc := range []struct{ query, want string }{
		{"", "out20000 out50000 in30000 out100000 seed1000000"},
		{fmt.Sprintf("?from=%d&to=%d", at(1), at(2)), "in30000 out100000"},
		{fmt.Sprintf("?from=%d", at(2)), "out20000 out50000"},
		{fmt.Sprintf("?to=%d", at(1)), "seed1000000"},
		{fmt.Sprintf("?from=%d&to=%d", at(3), at(5)), ""},
		{"?direction=out", "out20000 out50000 out100000"},
		{"?direction=in", "in30000"},
		{fmt.Sprintf("?direction=out&from=%d&to=%d", at(1), at(2)), "out100000"},
	} {
		var got []string
		for _, e := range read[page](t, f, alice, "activity"+tc.query).Items {
			got = append(got, e.Direction+e.Amount)
		}
		if s := strings.Join(got, " "); s != tc.want {
			t.Errorf("%q: got %q, want %q", tc.query, s, tc.want)
		}
	}
}

// Many entries at one moment: a cursor on the time alone would lose or repeat some.
func TestHIST01Pages(t *testing.T) {
	f := setup(t)
	for i := 1; i <= 45; i++ {
		f.addMovement(t, i)
	}
	f.exec(t, "UPDATE app.decisions SET recorded_at='2026-03-01T10:00:00Z' WHERE kind='send'")
	for _, query := range []string{"activity?direction=out", "activity?from=1772323200&to=1772409600"} {
		var ids []string
		before := ""
		for {
			p := read[page](t, f, alice, query+before)
			for _, e := range p.Items {
				ids = append(ids, e.ID)
			}
			if p.Next == nil {
				break
			}
			if len(p.Items) != 20 || *p.Next != p.Items[19].ID {
				t.Fatal("expected the last visible ID as cursor")
			}
			before = "&before=" + *p.Next
		}
		var want []string
		for _, x := range f.journal(t, alice) {
			if x.direction == "out" {
				want = append(want, x.id)
			}
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("%s: %d entries in %d places differ from the ledger", query, len(want), len(ids))
		}
	}
}

func TestHIST01Refusals(t *testing.T) {
	f := setup(t)
	foreign := f.journal(t, chi)[0].id
	many := edges(time.Unix(1772323200, 0), time.Hour, 33)
	for _, path := range []string{
		"activity?from=1.5", "activity?from=-1", "activity?from=2026-03-01", "activity?from=5&to=5", "activity?from=9&to=5",
		"activity?from=1&from=2", "activity?direction=seed", "activity?direction=", "activity?before=bad", "activity?before=" + foreign,
		"activity?unknown=1", "balances", "balances?edges=", "balances?edges=5", "balances?edges=5,5", "balances?edges=6,5",
		"balances?edges=1,x", "balances?edges=1,2&edges=1,2", "balances?edges=1,2&from=1", "balances?edges=0,34560001", many,
	} {
		status(t, f.call(f.request(t, alice, path, "", "")), 400)
	}
	r := f.request(t, alice, "balances?edges=1,2", "", "")
	r.Header.Set("X-Actor-ID", chi)
	status(t, f.call(r), 403)
}

// What a period costs must follow its own entries and not the whole history.
func TestHIST01Cost(t *testing.T) {
	f := setup(t)
	f.exec(t, "SET session_replication_role=replica")
	f.exec(t, `INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome,recorded_at)
        SELECT 'send',CASE g%2 WHEN 0 THEN $1::uuid ELSE $2::uuid END,CASE g%2 WHEN 0 THEN $2::uuid ELSE $1::uuid END,
            gen_random_uuid(),CASE g%2 WHEN 0 THEN 'binh' ELSE 'alice' END,10000,'posted',timestamptz '2025-01-01Z'+g*interval '1 minute'
        FROM generate_series(1,20000) g`, alice, binh)
	f.exec(t, "RESET session_replication_role")
	f.exec(t, "VACUUM (ANALYZE) app.decisions")
	for name, query := range map[string]string{
		"balances": `SELECT width_bucket(recorded_at,ARRAY[timestamptz '2026-01-01Z',now()]),sum(amount) FROM app.journal WHERE debit=$1 AND recorded_at>='2026-01-01Z' GROUP BY 1`,
		"activity": `SELECT id FROM app.journal WHERE debit=$1 AND recorded_at>='2025-01-05Z' AND recorded_at<'2025-01-06Z' AND (recorded_at,seq)<('2025-01-06Z',0) ORDER BY recorded_at DESC,seq DESC LIMIT 21`,
	} {
		var plan string
		rows, err := f.db.Query(t.Context(), "EXPLAIN (ANALYZE,BUFFERS,COSTS OFF,TIMING OFF) "+query, alice)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			plan += line + "\n"
		}
		if !strings.Contains(plan, "decisions_sent") || strings.Contains(plan, "Seq Scan") {
			t.Errorf("%s does not walk the index by time:\n%s", name, plan)
		}
	}
}
