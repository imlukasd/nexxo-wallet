// nexxo-fp: 0f967aae
package auth

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"nexxo.local/wallet/internal/edge"
)

// PROXY-12: without the setting X-Real-IP is only a claim. A client that rotates
// it stays one client, and it does not rescue an unusable X-Forwarded-For.
func TestDefaultModeIgnoresRealIP(t *testing.T) {
	h := guarded(behindProxy())
	for i := range 10 {
		if w := knockReal(h, "/v1/signup", proxyPeer, fmt.Sprintf("198.51.100.%d", i+1), "203.0.113.9"); w.Code != 400 {
			t.Fatalf("attempt %d: got %d, want 400", i+1, w.Code)
		}
	}
	if w := knockReal(h, "/v1/signup", proxyPeer, "198.51.100.99", "203.0.113.9"); w.Code != 429 {
		t.Fatalf("a new X-Real-IP: got %d, want 429", w.Code)
	}
	if w := knockReal(h, "/v1/signup", proxyPeer, "198.51.100.99", ""); w.Code != 503 {
		t.Fatalf("no X-Forwarded-For: got %d, want 503", w.Code)
	}
}

// PROXY-13: the host opens connections from many addresses, so one client keeps
// one limit across them. The headers it passes through unchanged do not count.
func TestRealIPLimitIgnoresPeerAndOtherHeaders(t *testing.T) {
	h := guarded(behindRealIP())
	send := func(i int) int {
		r := proxied("/v1/signup", fmt.Sprintf("100.64.0.%d:4000", i+2), fmt.Sprintf("203.0.113.9, 192.0.2.%d", i+1), "{}")
		r.Header.Set("X-Real-IP", "203.0.113.9")
		for _, name := range []string{"Forwarded", "True-Client-IP", "CF-Connecting-IP"} {
			r.Header.Set(name, fmt.Sprintf("198.51.100.%d", i+1))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := range 10 {
		if code := send(i); code != 400 {
			t.Fatalf("attempt %d: got %d, want 400", i+1, code)
		}
	}
	if code := send(10); code != 429 {
		t.Fatalf("attempt 11 from a new peer: got %d, want 429", code)
	}
}

// PROXY-14: a password change spends the sign-in limit of the same client and
// stops, with a log, when that client is unknown.
func TestPasswordChangeFollowsRealIP(t *testing.T) {
	buf := captureLogs(t)
	s := behindRealIP()
	h := guarded(s)
	change := func(realIP string) *httptest.ResponseRecorder {
		r := proxied("/v1/password", hostPeer, "203.0.113.10, "+cdnHop, "{}")
		if realIP != "" {
			r.Header.Set("X-Real-IP", realIP)
		}
		w := httptest.NewRecorder()
		s.changePassword(w, r, edge.User{Handle: "alice"})
		return w
	}
	for i := range 30 {
		if w := knockReal(h, "/v1/login", hostPeer, "203.0.113.9", "203.0.113.9, "+cdnHop); w.Code != 400 {
			t.Fatalf("sign-in %d: got %d, want 400", i+1, w.Code)
		}
	}
	if w := change("203.0.113.9"); w.Code != 429 {
		t.Fatalf("same client: got %d, want 429", w.Code)
	}
	if w := change("203.0.113.10"); w.Code != 400 {
		t.Fatalf("another client: got %d, want 400", w.Code)
	}
	if w := change(""); w.Code != 503 {
		t.Fatalf("unknown client: got %d, want 503", w.Code)
	}
	for _, r := range records(t, buf) {
		if r.Outcome == "client_address_unknown" && r.Route == "/v1/password" && r.Status == 503 {
			return
		}
	}
	t.Fatal("missing client_address_unknown record for the password change")
}
