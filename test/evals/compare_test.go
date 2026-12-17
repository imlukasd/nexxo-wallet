// nexxo-fp: 135dad81
package evals

// Do not put raw intent keys or receipt contents in failure output.
type receiptMismatch struct{ field string }

func (m *receiptMismatch) Error() string { return "receipt mismatch: " + m.field }

// compareReceipts matches a complete observation to frozen first decisions.
// A retry reuses an actor's key. Another actor may independently use that key.
func compareReceipts(want, got []receipt) *receiptMismatch {
	type intent struct{ actorID, key string }
	remaining := make(map[intent]receipt, len(want))
	ids := make(map[string]bool, len(want))
	for _, expected := range want {
		k := intent{expected.actorID, expected.key}
		if _, exists := remaining[k]; exists || expected.id == "" || ids[expected.id] {
			return &receiptMismatch{"ambiguous reference decisions"}
		}
		remaining[k] = expected
		ids[expected.id] = true
	}

	for _, observed := range got {
		k := intent{observed.actorID, observed.key}
		expected, ok := remaining[k]
		switch {
		case !ok:
			return &receiptMismatch{"unexpected or repeated intent"}
		case observed.id != expected.id:
			return &receiptMismatch{"id"}
		case observed.to != expected.to:
			return &receiptMismatch{"to"}
		case observed.amount != expected.amount:
			return &receiptMismatch{"amount"}
		case observed.currency != expected.currency:
			return &receiptMismatch{"currency"}
		case observed.outcome != expected.outcome:
			return &receiptMismatch{"outcome"}
		}
		delete(remaining, k)
	}
	if len(remaining) != 0 {
		return &receiptMismatch{"missing intent"}
	}
	return nil
}
