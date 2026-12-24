// nexxo-fp: 77a015ea
package auth

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

// The addresses follow the shape measured on Railway on 2026-12-24: a private
// peer, and a CDN hop to the right of the client in X-Forwarded-For.
const (
	hostPeer = "100.64.0.2:4000"
	cdnHop   = "192.0.2.98"
)

func behindRealIP() *Service {
	s := New(nil, true)
	s.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10")}
	s.RealIP = true
	return s
}

func knockReal(h http.Handler, path, peer, realIP, forwarded string) *httptest.ResponseRecorder {
	r := proxied(path, peer, forwarded, "{}")
	if realIP != "" {
		r.Header.Set("X-Real-IP", realIP)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// PROXY-08: clients that arrive through the same CDN hop keep their own limits,
// and rotating a forged X-Forwarded-For does not give one client a new limit.
func TestRealIPClientsHaveOwnLimits(t *testing.T) {
	for _, tc := range []struct {
		path  string
		limit int
	}{{"/v1/login", 30}, {"/v1/signup", 10}} {
		t.Run(tc.path, func(t *testing.T) {
			h := guarded(behindRealIP())
			for i := range tc.limit {
				if w := knockReal(h, tc.path, hostPeer, "203.0.113.9", "203.0.113.9, "+cdnHop); w.Code != 400 {
					t.Fatalf("attempt %d: got %d, want 400", i+1, w.Code)
				}
			}
			if w := knockReal(h, tc.path, hostPeer, "203.0.113.10", "203.0.113.10, "+cdnHop); w.Code != 400 {
				t.Fatalf("another client through the same hop: got %d, want 400", w.Code)
			}
			if w := knockReal(h, tc.path, hostPeer, "203.0.113.9", "198.51.100.77"); w.Code != 429 {
				t.Fatalf("exhausted client with a forged X-Forwarded-For: got %d, want 429", w.Code)
			}
		})
	}
}

// PROXY-09: without a usable X-Real-IP the request stops before it counts. It
// never falls back to X-Forwarded-For, and the log names the cause only.
func TestUnresolvedRealIPFailsVisibly(t *testing.T) {
	const valid = "203.0.113.9"
	for _, path := range []string{"/v1/login", "/v1/signup"} {
		for _, tc := range []struct{ name, peer, realIP, outcome string }{
			{"untrusted peer", "192.0.2.44:4000", valid, "untrusted_peer"},
			{"missing header", hostPeer, "", "client_address_unknown"},
			{"malformed header", hostPeer, "private-value", "client_address_unknown"},
			{"address of a proxy", hostPeer, "100.64.0.7", "client_address_unknown"},
		} {
			t.Run(path+" "+tc.name, func(t *testing.T) {
				buf := captureLogs(t)
				s := behindRealIP()
				w := knockReal(guarded(s), path, tc.peer, tc.realIP, valid)
				if w.Code != 503 || strings.TrimSpace(w.Body.String()) != `{"error":"unavailable"}` {
					t.Fatalf("got %d, want 503 unavailable", w.Code)
				}
				if len(s.loginAddresses.windows)+len(s.signupAddresses.windows) != 0 {
					t.Fatal("an unresolved request was counted")
				}
				r := findRecord(records(t, buf), w.Header().Get("X-Request-ID"), tc.outcome)
				if r == nil || r.Route != path || r.Status != 503 {
					t.Fatalf("missing %s record with the response request ID", tc.outcome)
				}
				for _, secret := range []string{"192.0.2.", valid, "100.64.0.", "private-value"} {
					if strings.Contains(buf.String(), secret) {
						t.Fatal("log output contains an address or header value")
					}
				}
			})
		}
	}
}
