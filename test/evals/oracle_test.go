// nexxo-fp: f6e7b5eb
package evals

import "testing"

// Handwritten observations keep the controls independent of the live collector.
func example() observation {
	a := receipt{alice, key1, "binh", 120000, "VND", "posted", id1}
	c := receipt{chi, key2, "dung", 120000, "VND", "posted", id2}
	return observation{
		receipts: []receipt{a, c},
		raw:      []decision{{a, "b"}, {c, "d"}},
		legs: []leg{{id1, alice, "debit", 120000}, {id1, "b", "credit", 120000},
			{id2, chi, "debit", 120000}, {id2, "d", "credit", 120000}},
		wallets: map[string]history{
			alice: {880000, []movement{{id1, "out", "binh", 120000}, {"sa", "seed", "", 1000000}}},
			"b":   {1120000, []movement{{id1, "in", "alice", 120000}, {"sb", "seed", "", 1000000}}},
			chi:   {880000, []movement{{id2, "out", "dung", 120000}, {"sc", "seed", "", 1000000}}},
			"d":   {1120000, []movement{{id2, "in", "chi", 120000}, {"sd", "seed", "", 1000000}}},
		},
	}
}

func TestIntentControls(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*observation)
	}{
		{"clean", "", func(o *observation) {
			o.raw[0], o.raw[1] = o.raw[1], o.raw[0]
			o.legs[0], o.legs[1] = o.legs[1], o.legs[0]
		}},
		{"wrong_targets", "to", func(o *observation) {
			o.receipts[0].to, o.receipts[1].to = "dung", "binh"
		}},
		{"wrong_credits_equal_balances", "postings", func(o *observation) {
			o.legs[1].account, o.legs[3].account = "d", "b"
		}},
		{"raw_sender_swap", "decisions", func(o *observation) {
			o.raw[0].actorID, o.raw[1].actorID = chi, alice
		}},
		{"raw_credit_swap", "decisions", func(o *observation) {
			o.raw[0].credit, o.raw[1].credit = "d", "b"
		}},
		{"missing_raw", "decisions", func(o *observation) { o.raw = o.raw[1:] }},
		{"duplicate_raw", "decisions", func(o *observation) { o.raw = append(o.raw, o.raw[0]) }},
		{"extra_denial", "decisions", func(o *observation) {
			o.raw = append(o.raw, decision{receipt{alice, key2, "alice", 10, "VND", "self_transfer", "denied"}, ""})
		}},
		{"changed_amount", "amount", func(o *observation) { o.receipts[0].amount++ }},
		{"missing_leg", "postings", func(o *observation) { o.legs = o.legs[1:] }},
		{"repeated_leg", "postings", func(o *observation) { o.legs[1] = o.legs[0] }},
		{"extra_round_trip", "postings", func(o *observation) {
			o.legs = append(o.legs, leg{"x", alice, "debit", 1}, leg{"x", "b", "credit", 1},
				leg{"y", "b", "debit", 1}, leg{"y", alice, "credit", 1})
		}},
		{"missing_history_side", "history", func(o *observation) { delete(o.wallets, "d") }},
		{"duplicate_history", "history", func(o *observation) {
			h := o.wallets[alice]
			h.items = append(h.items, h.items[0])
			o.wallets[alice] = h
		}},
		{"unrelated_viewer", "history", func(o *observation) { o.wallets["d"].items[0].id = id1 }},
		{"wrong_balance", "balance", func(o *observation) {
			h := o.wallets[alice]
			h.balance++
			o.wallets[alice] = h
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := example()
			tc.change(&got)
			if reason := audit(example(), got); reason != tc.reason {
				t.Fatalf("want mismatch %q, got %q", tc.reason, reason)
			}
		})
	}
}

func TestDistinctAmountsAndEqualInstructions(t *testing.T) {
	want, got := example(), example()
	want.receipts[1].amount = 50000
	got.receipts[0].amount = 50000
	if audit(want, got) != "amount" {
		t.Fatal("accepted swapped amounts")
	}
	first := example().receipts[0]
	second := first
	second.key, second.id = key2, id2
	want = observation{receipts: []receipt{first, second}, raw: []decision{{first, "b"}, {second, "b"}}}
	for _, echoed := range []bool{false, true} {
		wrong := first
		if echoed {
			wrong.key = key2
		}
		got = want
		got.receipts = []receipt{first, wrong}
		if audit(want, got) == "" {
			t.Fatal("accepted first ID for second intent")
		}
	}
	got = want
	got.raw = []decision{{first, "b"}, {first, "b"}}
	got.raw[1].key = key2
	if audit(want, got) != "decisions" {
		t.Fatal("failed to check persisted ID independently of echoed key")
	}
}

func TestRecoveryControls(t *testing.T) {
	// The eventual receipt can be identical in both branches. Observe the
	// settled database BEFORE retry, including a decision invisible over HTTP.
	if audit(observation{}, observation{raw: example().raw[:1]}) != "decisions" {
		t.Fatal("accepted a durable decision when COMMIT never reached PostgreSQL")
	}
	got := example()
	got.legs = append(got.legs, got.legs[:2]...)
	if audit(example(), got) != "postings" {
		t.Fatal("accepted duplicate effect after retry")
	}
}

func TestHistoryControls(t *testing.T) {
	got := example()
	got.wallets[alice].items[0], got.wallets[alice].items[1] = got.wallets[alice].items[1], got.wallets[alice].items[0]
	if audit(example(), got) != "history" {
		t.Fatal("accepted reordered history")
	}
	all := make([]movement, 41)
	for i := range all {
		all[i] = movement{key(i + 1), "in", "binh", 1}
	}
	all[40] = movement{"opening", "seed", "", 1000000}
	snapshot := func(items []movement) observation {
		return observation{wallets: map[string]history{alice: {1000040, items}}}
	}
	if audit(snapshot(nil), snapshot(nil)) != "" {
		t.Fatal("rejected empty synthetic history")
	}
	// Page one ends at item 20. A disjoint second page skips item 21.
	gap := append(append([]movement{}, all[:20]...), all[21:]...)
	if audit(snapshot(all), snapshot(gap)) != "history" {
		t.Fatal("accepted a page gap")
	}
}
