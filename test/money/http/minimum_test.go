// nexxo-fp: 1effcdaf
package moneyhttp_test

import (
	"fmt"
	"testing"
)

func single(amount string) string {
	return fmt.Sprintf(`{"to":"binh","amount":"%s","pin":"482915"}`, amount)
}

func TestMIN01Transfer(t *testing.T) {
	f := setup(t)
	for i, amount := range []string{"1", "1000", "9999"} {
		status(t, f.call(f.request(t, alice, "transfers", key(i+1), single(amount))), 400)
	}
	f.count(t, 0)
	// The refused key was not used up.
	status(t, f.call(f.request(t, alice, "transfers", key(1), single("10000"))), 201)
	f.count(t, 1)
}

func TestMIN01Batch(t *testing.T) {
	f := setup(t)
	list := `{"lines":[{"to":"binh","amount":"%s"},{"to":"chi","amount":"%s"}],"pin":"482915"}`
	status(t, f.call(f.request(t, alice, "batches", key(1), fmt.Sprintf(list, "500000", "9999"))), 400)
	f.check(t, "nothing stored", "SELECT NOT EXISTS (SELECT FROM app.batches)")
	f.count(t, 0)
	status(t, f.call(f.request(t, alice, "batches", key(1), fmt.Sprintf(list, "10000", "10000"))), 201)
	f.count(t, 2)
}

// A payment from before the rule whose answer was lost. Refusing its key would
// leave the payer without a receipt for money that has moved.
func TestMIN01DecidedKey(t *testing.T) {
	f := setup(t)
	f.addMovement(t, 7) // 1 VND to binh
	status(t, f.call(f.request(t, alice, "transfers", key(7), `{"to":"binh","amount":"1"}`)), 201)
	status(t, f.call(f.request(t, alice, "transfers", key(7), `{"to":"binh","amount":"2"}`)), 409)
	status(t, f.call(f.request(t, alice, "receipt", key(7), "")), 200)
	f.count(t, 1)
}
