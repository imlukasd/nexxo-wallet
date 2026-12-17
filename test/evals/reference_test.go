// nexxo-fp: 5778a42a
package evals

import "testing"

func TestIntentKeyIsScopedToActor(t *testing.T) {
	a := receipt{alice, key1, "binh", 120_000, "VND", "posted", id1}
	b := receipt{chi, key1, "binh", 120_000, "VND", "posted", id2}
	want := []receipt{a, b}
	if err := compareReceipts(want, []receipt{b, a}); err != nil {
		t.Fatalf("different actors can use the same key: %v", err)
	}

	wrongKey := b
	wrongKey.key = key2
	if compareReceipts(want, []receipt{a, wrongKey}) == nil {
		t.Fatal("accepted a different key for the second actor")
	}

	a.id, b.id = b.id, a.id
	if err := compareReceipts(want, []receipt{b, a}); err == nil || err.field != "id" {
		t.Fatalf("swapped IDs across actors: want ID mismatch, got %v", err)
	}
}

func TestRejectAmbiguousReferenceDecisions(t *testing.T) {
	first := receipt{alice, key1, "binh", 120_000, "VND", "posted", id1}
	for _, tc := range []struct {
		name   string
		second receipt
	}{
		{"repeated actor and key", receipt{alice, key1, "binh", 120_000, "VND", "posted", id2}},
		{"repeated decision ID", receipt{alice, key2, "binh", 120_000, "VND", "posted", id1}},
		{"missing decision ID", receipt{alice, key2, "binh", 120_000, "VND", "posted", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Even a matching observation cannot make an ambiguous reference valid.
			want := []receipt{first, tc.second}
			got := []receipt{tc.second, first}
			if err := compareReceipts(want, got); err == nil || err.field != "ambiguous reference decisions" {
				t.Fatalf("want a reference error before matching observations, got %v", err)
			}
		})
	}
}
