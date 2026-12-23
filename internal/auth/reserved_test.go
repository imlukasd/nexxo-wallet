// nexxo-fp: 3c8447b8
package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Nobody may sign up as the service itself. The answer matches a taken handle
// and comes before hashing, so the test needs no database.
func TestReservedHandles(t *testing.T) {
	for handle, reserved := range map[string]bool{
		"admin": true, "support": true, "nexxo": true, "nexxo_support": true, "my_nexxo_1": true, "n_e_x_x_o": true,
		"the_admin": true, "support24": true, "__security__": true, "wallet_help": true,
		"customersupport": true, "supportteam": true, "adminteam": true, "24support": true, "the_helpcenter_1": true,
		"alice": false, "supportive": false, "badminton": false, "roots": false, "helper_ann": false, "wallet_fan": false,
		"payment_fan": false, "systematic": false, "bankim": false, "customer_ann": false, "team24": false,
	} {
		if got := reservedHandle(handle); got != reserved {
			t.Errorf("%s: reserved=%v, want %v", handle, got, reserved)
		}
	}
	mux := http.NewServeMux()
	New(nil, false).Register(mux)
	r := httptest.NewRequest("POST", "/v1/signup", strings.NewReader(`{"handle":"nexxo_support","password":"a long enough passphrase"}`))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 409 || strings.TrimSpace(w.Body.String()) != `{"error":"handle_taken"}` {
		t.Fatalf("got %d, want 409 handle_taken", w.Code)
	}
}
