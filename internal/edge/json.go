// nexxo-fp: 56a2e8da
package edge

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
)

// StrictJSON accepts a single flat object with exactly spelled string fields.
// Callers supply a tagged struct and validate required fields and domain values.
// On false the response is complete.
func StrictJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if len(data) > maxBody {
		Fail(w, 413, "too_large")
		return false
	}
	if err != nil || !stringObject(data) || json.Unmarshal(data, dst, json.RejectUnknownMembers(true)) != nil {
		Fail(w, 400, "invalid_request")
		return false
	}
	return true
}

// JSON v2 rejects duplicate decoded names and invalid Unicode. Check token
// kinds separately because null can otherwise silently zero a string field.
func stringObject(data []byte) bool {
	var fields map[string]jsontext.Value
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return false
	}
	for _, value := range fields {
		if value.Kind() != '"' {
			return false
		}
	}
	return true
}
