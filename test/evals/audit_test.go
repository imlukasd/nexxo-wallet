// nexxo-fp: ebfeba73
package evals

import "slices"

// A snapshot covers the entire disposable scenario, including all participants.
// Movement order matters per wallet. Neither SQL row order nor HTTP result order
// implies a global order across users.
type decision struct {
	receipt
	credit string
}

type leg struct {
	id, account, side string
	amount            int64
}

type movement struct {
	id, direction, other string
	amount               int64
}

type history struct {
	balance int64
	items   []movement
}

type observation struct {
	receipts []receipt
	raw      []decision
	legs     []leg
	wallets  map[string]history
}

// Count whole rows, including the decision ID. A set would silently collapse
// duplicates. A join on only expected IDs would miss extra decisions.
func sameRows[T comparable](want, got []T) bool {
	if len(want) != len(got) {
		return false
	}
	remaining := make(map[T]int, len(want))
	for _, row := range want {
		remaining[row]++
	}
	for _, row := range got {
		if remaining[row] == 0 {
			return false
		}
		remaining[row]--
	}
	return true
}

func audit(want, got observation) string {
	if mismatch := compareReceipts(want.receipts, got.receipts); mismatch != nil {
		return mismatch.field
	}
	if !sameRows(want.raw, got.raw) {
		return "decisions"
	}
	if !sameRows(want.legs, got.legs) {
		return "postings"
	}
	if len(want.wallets) != len(got.wallets) {
		return "history"
	}
	for id, expected := range want.wallets {
		actual, found := got.wallets[id]
		if !found || !slices.Equal(expected.items, actual.items) {
			return "history"
		}
		if expected.balance != actual.balance {
			return "balance"
		}
	}
	return ""
}
