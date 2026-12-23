// nexxo-fp: 8a75de59
package auth

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

const proxyPeer = "10.0.0.5:4000"

func behindProxy() *Service {
	s := New(nil, true)
	s.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	return s
}

func proxied(path, peer, forwarded, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.RemoteAddr = peer
	if forwarded != "" {
		r.Header.Set("X-Forwarded-For", forwarded)
	}
	r.Header.Set("Origin", testOrigin)
	r.Header.Set("X-Wallet-Request", "1")
	r.Header.Set("Content-Type", "application/json")
	return r
}

// knock sends an empty object, which stops at validation (400) once the
// address limit has admitted it.
func knock(h http.Handler, path, peer, forwarded string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, proxied(path, peer, forwarded, "{}"))
	return w
}

// PROXY-01: one client behind the proxy cannot use up another client's limits.
func TestProxiedClientsHaveOwnLimits(t *testing.T) {
	for _, tc := range []struct {
		path  string
		limit int
	}{{"/v1/login", 30}, {"/v1/signup", 10}} {
		t.Run(tc.path, func(t *testing.T) {
			h := guarded(behindProxy())
			for i := range tc.limit {
				if w := knock(h, tc.path, proxyPeer, "203.0.113.9"); w.Code != 400 {
					t.Fatalf("attempt %d: got %d, want 400", i+1, w.Code)
				}
			}
			if w := knock(h, tc.path, proxyPeer, "203.0.113.9"); w.Code != 429 {
				t.Fatalf("exhausted client: got %d, want 429", w.Code)
			}
			if w := knock(h, tc.path, proxyPeer, "203.0.113.10"); w.Code != 400 {
				t.Fatalf("another client: got %d, want 400", w.Code)
			}
		})
	}
	// Ten wrong guesses on one handle must not lock its owner out.
	t.Run("handle", func(t *testing.T) {
		s := behindProxy()
		// The pool is nil, so a request past every limiter panics.
		login := func(forwarded string) (code int, reached bool) {
			defer func() { reached = recover() != nil }()
			w := httptest.NewRecorder()
			s.login(w, proxied("/v1/login", proxyPeer, forwarded, `{"handle":"alice","password":"correct horse battery staple"}`))
			return w.Code, false
		}
		for i := range 10 {
			if code, reached := login("203.0.113.9"); !reached {
				t.Fatalf("guess %d was not admitted: status %d", i+1, code)
			}
		}
		if code, reached := login("203.0.113.9"); reached || code != 429 {
			t.Fatalf("guess 11: reached %v, status %d, want 429", reached, code)
		}
		if code, reached := login("203.0.113.10"); !reached {
			t.Fatalf("the owner was locked out by a stranger: status %d", code)
		}
	})
}

// PROXY-02: a client that rotates the addresses it claims stays one client.
func TestForgedAddressesShareOneLimit(t *testing.T) {
	h := guarded(behindProxy())
	for i := range 10 {
		if w := knock(h, "/v1/signup", proxyPeer, fmt.Sprintf("198.51.100.%d, 203.0.113.9", i+1)); w.Code != 400 {
			t.Fatalf("attempt %d: got %d, want 400", i+1, w.Code)
		}
	}
	if w := knock(h, "/v1/signup", proxyPeer, "198.51.100.99, 203.0.113.9"); w.Code != 429 {
		t.Fatalf("a new forged address: got %d, want 429", w.Code)
	}
	if w := knock(h, "/v1/signup", proxyPeer, "198.51.100.1, 203.0.113.10"); w.Code != 400 {
		t.Fatalf("another client: got %d, want 400", w.Code)
	}
}

// PROXY-05: an address that cannot be established stops the request before it
// counts, and the log names the cause without any address.
func TestUnresolvedClientFailsVisibly(t *testing.T) {
	for _, path := range []string{"/v1/login", "/v1/signup"} {
		for _, tc := range []struct{ name, peer, forwarded, outcome string }{
			{"untrusted peer", "192.0.2.44:4000", "203.0.113.9", "untrusted_peer"},
			{"missing header", proxyPeer, "", "client_address_unknown"},
			{"malformed hop", proxyPeer, "203.0.113.9, private-value", "client_address_unknown"},
			{"only proxies", proxyPeer, "10.0.0.7", "client_address_unknown"},
		} {
			t.Run(path+" "+tc.name, func(t *testing.T) {
				buf := captureLogs(t)
				s := behindProxy()
				w := knock(guarded(s), path, tc.peer, tc.forwarded)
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
				for _, secret := range []string{"192.0.2.44", "203.0.113.9", "10.0.0.", "private-value"} {
					if strings.Contains(buf.String(), secret) {
						t.Fatal("log output contains an address or header value")
					}
				}
			})
		}
	}
}
