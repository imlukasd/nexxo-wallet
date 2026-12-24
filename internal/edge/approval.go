// nexxo-fp: 7320caf4
package edge

import "net/http"

// Approve checks the PIN that came with a new transfer and returns the version
// it was checked against. Money calls it without knowing how auth does it. The
// writer supplies the request ID for log lines. The caller writes the response.
type Approve func(w http.ResponseWriter, r *http.Request, userID, pin string) (version int, err error)
