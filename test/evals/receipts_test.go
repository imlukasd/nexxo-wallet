// nexxo-fp: 0ae8742e
package evals

import (
	"maps"
	"testing"
)

// Synthetic first decisions. IDs are known before evaluating any later receipt.
// Display names stand for the two actor UUIDs only in the balance example.
const (
	alice = "10000000-0000-4000-8000-000000000001"
	chi   = "10000000-0000-4000-8000-000000000003"
	key1  = "20000000-0000-4000-8000-000000000001"
	key2  = "20000000-0000-4000-8000-000000000002"
	id1   = "30000000-0000-4000-8000-000000000001"
	id2   = "30000000-0000-4000-8000-000000000002"
)

// Amount is integer VND after decoding the decimal string on the wire.
type receipt struct {
	actorID, key, to      string
	amount                int64
	currency, outcome, id string
}

func TestRecipientBinding(t *testing.T) {
	first := receipt{alice, key1, "binh", 120_000, "VND", "posted", id1}
	second := receipt{chi, key2, "dung", 120_000, "VND", "posted", id2}
	want := []receipt{first, second}
	if err := compareReceipts(want, []receipt{second, first}); err != nil {
		t.Fatalf("valid decisions in reverse order: %v", err)
	}

	first.to, second.to = second.to, first.to
	swapped := []receipt{first, second}
	final := map[string]int64{"alice": 880_000, "binh": 1_120_000, "chi": 880_000, "dung": 1_120_000}
	for _, rows := range [][]receipt{want, swapped} {
		balances := map[string]int64{"alice": 1_000_000, "binh": 1_000_000, "chi": 1_000_000, "dung": 1_000_000}
		senders := map[string]string{alice: "alice", chi: "chi"}
		for _, row := range rows {
			balances[senders[row.actorID]] -= row.amount
			balances[row.to] += row.amount
		}
		if !maps.Equal(balances, final) {
			t.Fatal("invalid control: both cases must have the same four final balances")
		}
	}
	if err := compareReceipts(want, swapped); err == nil || err.field != "to" {
		t.Fatalf("swapped recipients: want recipient mismatch, got %v", err)
	}
}

func TestReceiptBinding(t *testing.T) {
	// Same actor, recipient and amount. The second response can echo the
	// requested key while actually returning the first decision's ID.
	a := receipt{alice, key1, "binh", 120_000, "VND", "posted", id1}
	b := receipt{alice, key2, "binh", 120_000, "VND", "posted", id2}
	want := []receipt{a, b}
	if err := compareReceipts(want, []receipt{a, b}); err != nil {
		t.Fatalf("two distinct payments: %v", err)
	}
	wrongID, swappedID := b, a
	wrongID.id, swappedID.id = id1, id2
	wrongAmount := b
	wrongAmount.amount++
	wrongActor := b
	wrongActor.actorID = chi
	wrongCurrency := b
	wrongCurrency.currency = "USD"
	denied := b
	denied.outcome = "denied"
	for _, tc := range []struct {
		name  string
		rows  []receipt
		field string
	}{
		{"false key on first ID", []receipt{a, wrongID}, "id"},
		{"swapped IDs without duplicates", []receipt{swappedID, wrongID}, "id"},
		{"wrong amount", []receipt{a, wrongAmount}, "amount"},
		{"wrong actor", []receipt{a, wrongActor}, ""},
		{"wrong currency", []receipt{a, wrongCurrency}, "currency"},
		{"wrong outcome", []receipt{a, denied}, "outcome"},
		{"missing", []receipt{a}, ""},
		{"duplicate replacing second", []receipt{a, a}, ""},
		{"extra copy", []receipt{b, a, b}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := compareReceipts(want, tc.rows)
			if err == nil {
				t.Fatal("accepted inconsistent receipts")
			}
			if tc.field != "" && err.field != tc.field {
				t.Fatalf("want mismatch on %s, got %v", tc.field, err)
			}
		})
	}
}
