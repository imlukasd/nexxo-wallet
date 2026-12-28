// nexxo-fp: 811e2fc5
package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// An assistant looks for the person that the user means. Expected results were
// worked out from the approved brief: part of a name finds only people this user
// has paid, anybody else needs the whole name.

func recipients(ctx context.Context, c *pgx.Conn, digest []byte, query any) ([]string, error) {
	rows, err := c.Query(ctx, "SELECT handle||CASE WHEN paid_before THEN ' paid' ELSE ' new' END FROM app.agent_recipients($1,$2)", digest, query)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// people adds users whose ID ends in a number from 100 on.
func (f *fixture) people(handles ...string) map[string]string {
	f.t.Helper()
	ids := map[string]string{}
	for i, handle := range handles {
		ids[handle] = fmt.Sprintf("10000000-0000-4000-8000-%012d", 100+i)
		f.exec("INSERT INTO app.users(id,handle,password_phc) VALUES($1,$2,'unused')", ids[handle], handle)
	}
	return ids
}

// PREP-07: who is found, by which part of the name and for which user.
func TestPREP07Recipients(t *testing.T) {
	f := setup(t)
	ids := f.people("an_nguyen", "an_tran", "lan_anh", "an_stranger", "an_refused", "ke_gian", "ahoa", "a_b", "axb")
	const at = "2026-12-01T00:00:00Z"
	for _, paid := range []string{"an_nguyen", "an_nguyen", "an_tran", "lan_anh", "ahoa", "axb"} {
		f.pay(gia, ids[paid], paid, "1000", "posted", at)
	}
	f.pay(gia, hoa, "hoa", "1000", "posted", at)
	f.pay(gia, ids["an_refused"], "an_refused", "1000000", "insufficient_funds", at)
	// One VND must not buy a place among the suggestions.
	f.pay(ids["ke_gian"], gia, "gia", "1", "posted", at)
	f.pay(hoa, ids["an_stranger"], "an_stranger", "1000", "posted", at)

	mine, _ := f.connect(gia)
	other, _ := f.connect(hoa)
	agent := f.as("wallet_agent")
	for _, tc := range []struct {
		label  string
		digest []byte
		query  string
		want   []string
	}{
		{"part of a name, each person once", mine, "an_", []string{"an_nguyen paid", "an_tran paid"}},
		{"in the middle of a name", mine, "an", []string{"an_nguyen paid", "an_tran paid", "lan_anh paid"}},
		{"the whole name comes first", mine, "hoa", []string{"hoa paid", "ahoa paid"}},
		{"the whole name of a stranger", mine, "an_stranger", []string{"an_stranger new"}},
		{"part of the name of a stranger", mine, "an_strange", nil},
		{"a refused payment is no payment", mine, "an_ref", nil},
		{"somebody who only sent money", mine, "ke_", nil},
		{"and by the whole name", mine, "ke_gian", []string{"ke_gian new"}},
		{"an underscore is a letter, not a wildcard", mine, "a_b", []string{"a_b new"}},
		{"the user", mine, "gia", nil},
		{"nobody", mine, "nobody_yet", nil},
		{"another user has other people", other, "an_", []string{"an_stranger paid"}},
	} {
		got, err := recipients(t.Context(), agent, tc.digest, tc.query)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q: expected %v, got %v, %v", tc.label, tc.query, tc.want, got, err)
		}
	}
}

// PREP-07: a dead token finds nobody, and only letters of a handle are a query.
func TestPREP07Refusals(t *testing.T) {
	f := setup(t)
	digest, id := f.connect(gia)
	agent := f.as("wallet_agent")
	for label, query := range map[string]any{
		"nothing": nil, "empty": "", "a wildcard": "%", "upper case": "Hoa", "a space": "ho a", "21 letters": "aaaaaaaaaaaaaaaaaaaaa",
	} {
		_, err := recipients(t.Context(), agent, digest, query)
		refused(t, label, err, "22023")
	}
	_, err := recipients(t.Context(), agent, random(), "hoa")
	refused(t, "an unknown token", err, "AG001")
	f.exec("DELETE FROM app.agent_tokens WHERE id=$1", id)
	_, err = recipients(t.Context(), agent, digest, "hoa")
	refused(t, "an ended token", err, "AG001")
	_, err = recipients(t.Context(), f.as("wallet_app"), digest, "hoa")
	refused(t, "the login of the wallet", err, "42501")
}

// PREP-07: the answer has a limit, and the work follows the number of people
// that were paid, not the number of payments.
func TestPREP07Bounded(t *testing.T) {
	f := setup(t)
	names := make([]string, 15)
	for i := range names {
		names[i] = fmt.Sprintf("friend_%02d", i)
	}
	f.people(names...)
	f.exec("ALTER TABLE app.decisions DISABLE TRIGGER apply_posting")
	f.exec(`INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome,recorded_at)
        SELECT 'send',$1::uuid,u.id,gen_random_uuid(),u.handle,1,'posted','2026-02-01'::timestamptz+n*interval '5 minutes'
        FROM generate_series(1,60000) n JOIN app.users u ON u.handle='friend_'||lpad((n%15)::text,2,'0')`, gia)
	f.exec("ALTER TABLE app.decisions ENABLE TRIGGER apply_posting")
	f.exec("VACUUM ANALYZE app.decisions")
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	got, err := recipients(t.Context(), agent, digest, "friend")
	must(t, err)
	// One more than a tool shows, so it can say that there are others.
	if len(got) != 11 || got[0] != "friend_00 paid" || got[10] != "friend_10 paid" {
		t.Fatalf("expected the first 11 of 15 friends, got %v", got)
	}
	var plan []byte
	for range 2 {
		must(t, agent.QueryRow(t.Context(), "EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) SELECT * FROM app.agent_recipients($1,'friend')", digest).Scan(&plan))
	}
	var parsed []struct {
		Plan struct {
			Hit  int `json:"Shared Hit Blocks"`
			Read int `json:"Shared Read Blocks"`
		}
	}
	must(t, json.Unmarshal(plan, &parsed))
	used := parsed[0].Plan.Hit + parsed[0].Plan.Read
	t.Logf("15 people, 60000 payments: %d buffers", used)
	if used == 0 || used > 400 {
		t.Errorf("expected at most 400 buffers, got %d", used)
	}
}
