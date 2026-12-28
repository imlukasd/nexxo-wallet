// nexxo-fp: 7320caf4
package edge

import (
	"errors"
	"net/http"
)

// Refusal is the public code of a new transfer that was not approved.
type Refusal string

func (r Refusal) Error() string { return string(r) }

const (
	PINNotSet    Refusal = "pin_not_set"
	PINRequired  Refusal = "pin_required"
	PINIncorrect Refusal = "pin_incorrect"
	PINLocked    Refusal = "pin_locked"
	// The user dismissed what an assistant prepared, or its time is over.
	IntentClosed Refusal = "intent_closed"
)

// ErrBusy means that no hashing slot was free. Nothing was compared or counted.
var ErrBusy = errors.New("password hashing at capacity")

// Approve checks the PIN that came with a new transfer and returns the version
// it was checked against. Money calls it without knowing how auth does it. The
// writer supplies the request ID for log lines. The caller writes the response.
type Approve func(w http.ResponseWriter, r *http.Request, userID, pin string) (version int, err error)
