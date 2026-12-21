// nexxo-fp: ebfeba73
package evals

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

func audit(want, got observation) string {
	if mismatch := compareReceipts(want.receipts, got.receipts); mismatch != nil {
		return mismatch.field
	}
	return ""
}
