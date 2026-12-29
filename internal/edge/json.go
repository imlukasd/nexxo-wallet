// nexxo-fp: 56a2e8da
package edge

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
)

// StrictJSON accepts a single object with exactly spelled fields. Every value
// is a string, or a boolean, object or list of strings where dst has one.
// Callers supply a tagged struct and validate required fields and domain values.
// On false the response is complete.
func StrictJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if len(data) > maxBody {
		Fail(w, 413, "too_large")
		return false
	}
	if err != nil || !plainValues(data) || json.Unmarshal(data, dst, json.RejectUnknownMembers(true)) != nil {
		Fail(w, 400, "invalid_request")
		return false
	}
	return true
}

// JSON v2 rejects duplicate decoded names and invalid Unicode. Check token
// kinds separately because null can otherwise silently zero a string field.
// A boolean never fits a string field, so only a boolean field takes it.
func plainValues(data []byte) bool {
	tokens := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		token, err := tokens.ReadToken()
		if err != nil {
			return err == io.EOF
		}
		switch token.Kind() {
		case '"', '{', '}', '[', ']', 't', 'f':
		default:
			return false
		}
	}
}
