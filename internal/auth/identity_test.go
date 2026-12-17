// nexxo-fp: 09787b43
package auth

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"

	"nexxo.local/wallet/internal/edge"
)

func TestIdentityExactFields(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	w := httptest.NewRecorder()
	identity(w, edge.User{ID: id, Handle: "alice"})
	want := map[string]any{"user": map[string]any{"id": id, "handle": "alice"}}
	var got any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("identity must contain exactly user.id and user.handle with their original values")
	}
}
