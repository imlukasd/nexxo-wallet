// nexxo-fp: 39fae04c
package evals

import (
	"encoding/json/v2"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Derive amounts, participants and sides from the external instructions only.
// The service allocates opaque IDs, which are pinned at first observation.
func (s *scenario) expected(instructions []receipt) observation {
	o := observation{receipts: instructions, wallets: map[string]history{}}
	for _, user := range s.users {
		o.wallets[user.id] = history{1000000, []movement{{user.seed, "seed", "", 1000000}}}
	}
	for _, p := range instructions {
		a, b := s.actor(p.actorID), s.users[p.to]
		credit := ""
		if b != nil && a != b {
			credit = b.id
		}
		o.raw = append(o.raw, decision{p, credit})
		if p.outcome != "posted" {
			continue
		}
		o.legs = append(o.legs, leg{p.id, a.id, "debit", p.amount}, leg{p.id, b.id, "credit", p.amount})
		for _, item := range []struct {
			who              *person
			direction, other string
			delta            int64
		}{{a, "out", b.name, -p.amount}, {b, "in", a.name, p.amount}} {
			h := o.wallets[item.who.id]
			h.balance += item.delta
			h.items = append([]movement{{p.id, item.direction, item.other, p.amount}}, h.items...)
			o.wallets[item.who.id] = h
		}
	}
	return o
}

// Observe all sends in one primary snapshot. Do not filter by expected IDs:
// doing so hides extra denials and credits to unrelated accounts.
func (s *scenario) persisted() observation {
	t := s.t
	t.Helper()
	ctx := t.Context()
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	check(t, err)
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT debit::text,k::text,target,amount,outcome,id::text,coalesce(credit::text,'')
		FROM app.decisions WHERE kind='send'`)
	check(t, err)
	var o observation
	for rows.Next() {
		var d decision
		d.currency = "VND"
		check(t, rows.Scan(&d.actorID, &d.key, &d.to, &d.amount, &d.outcome, &d.id, &d.credit))
		o.raw = append(o.raw, d)
	}
	check(t, rows.Err())
	rows, err = tx.Query(ctx, `SELECT entry_id::text,account_id::text,side,amount FROM app.postings p
		WHERE NOT EXISTS (SELECT 1 FROM app.decisions d WHERE d.kind='seed' AND d.id=p.entry_id)`)
	check(t, err)
	for rows.Next() {
		var l leg
		check(t, rows.Scan(&l.id, &l.account, &l.side, &l.amount))
		o.legs = append(o.legs, l)
	}
	check(t, rows.Err())
	var seeds int
	check(t, tx.QueryRow(ctx, "SELECT count(*) FROM app.decisions WHERE kind='seed'").Scan(&seeds))
	if seeds != len(s.users) {
		t.Fatal("unexpected opening credit count")
	}
	check(t, tx.Commit(ctx))
	return o
}

type walletPage struct {
	Balance  string `json:"balance"`
	Currency string `json:"currency"`
	Items    []struct {
		ID        string    `json:"id"`
		Direction string    `json:"direction"`
		Other     *string   `json:"counterparty"`
		Amount    string    `json:"amount"`
		Recorded  time.Time `json:"recordedAt"`
	} `json:"items"`
	Next *string `json:"next"`
}

func (s *scenario) page(p *person, before string) (history, string) {
	s.t.Helper()
	path := "/v1/wallet"
	if before != "" {
		path += "?before=" + url.QueryEscape(before)
	}
	data := s.call(s.request("GET", path, p, "", ""), 200)
	var fields map[string]any
	check(s.t, json.Unmarshal(data, &fields))
	var w walletPage
	check(s.t, json.Unmarshal(data, &w, json.RejectUnknownMembers(true)))
	if _, ok := fields["next"]; !ok || w.Items == nil || len(w.Items) > 20 || w.Currency != "VND" {
		s.t.Fatal("wallet page shape")
	}
	parse := func(v string) int64 {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 || strconv.FormatInt(n, 10) != v {
			s.t.Fatal("noncanonical VND")
		}
		return n
	}
	h := history{balance: parse(w.Balance)}
	for _, entry := range w.Items {
		other := ""
		if entry.Other != nil {
			other = *entry.Other
		}
		if entry.ID == "" || entry.Recorded.IsZero() || (entry.Direction == "seed") != (entry.Other == nil) {
			s.t.Fatal("invalid movement")
		}
		h.items = append(h.items, movement{entry.ID, entry.Direction, other, parse(entry.Amount)})
	}
	if w.Next == nil {
		return h, ""
	}
	if len(w.Items) != 20 || *w.Next != w.Items[19].ID {
		s.t.Fatal("cursor is not last visible ID")
	}
	return h, *w.Next
}

func (s *scenario) verify(instructions ...receipt) {
	s.t.Helper()
	want := s.expected(instructions)
	got := s.persisted()
	for _, p := range instructions {
		got.receipts = append(got.receipts, s.bind(p, s.call(s.lookup(p), 200)))
	}
	got.wallets = map[string]history{}
	for _, p := range s.users {
		var actual history
		before := ""
		for {
			h, next := s.page(p, before)
			remaining := len(want.wallets[p.id].items) - len(actual.items)
			if len(h.items) != min(20, remaining) || (next != "") != (remaining > 20) {
				s.t.Fatal("page size or final cursor disagrees with original movement count")
			}
			if before == "" {
				actual.balance = h.balance
			}
			if h.balance != actual.balance {
				s.t.Fatal("balance changed across stable pages")
			}
			actual.items = append(actual.items, h.items...)
			if next == "" {
				break
			}
			before = next
		}
		got.wallets[p.id] = actual
	}
	if field := audit(want, got); field != "" {
		s.t.Fatalf("independent mismatch: %s", field)
	}
}
