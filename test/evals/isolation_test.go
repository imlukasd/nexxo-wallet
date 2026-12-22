// nexxo-fp: 5d485c1f
package evals

import (
	"net/http"
	"strings"
	"testing"
)

// Expectations come from the product specification, OpenAPI and AUTH-03.
// 403 also means a bad Origin and 400 also means a bad key, so every denial is
// followed by the same intent with only the identity fault corrected.
func TestIdentityIsolation(t *testing.T) {
	const unresolved, forbidden, invalid = `{"error":"unresolved"}`, `{"error":"forbidden"}`, `{"error":"invalid_request"}`
	refuse := func(t *testing.T, s *scenario, r *http.Request, code int, want string) {
		t.Helper()
		if got := strings.TrimSpace(string(s.call(r, code))); got != want {
			t.Fatalf("HTTP %d body differs from the public error", code)
		}
	}
	// The cookie of one user with the expected-actor header of another.
	claim := func(session, header *person) *person {
		return &person{id: header.id, name: header.name, cookie: session.cookie}
	}

	t.Run("private_reads", func(t *testing.T) {
		s := start(t, nil, "alice", "binh", "chi")
		a, b, c := s.users["alice"], s.users["binh"], s.users["chi"]
		p := s.send(s.instruction("alice", "binh", 1, 120000, "posted"))
		s.verify(p) // The sender can read this receipt, so 404 below is about scope.
		for _, other := range []*person{b, c} {
			// A foreign key must look exactly like a key nobody has used.
			for _, k := range []string{p.key, key(99)} {
				refuse(t, s, s.request("GET", "/v1/receipt", other, k, ""), 404, unresolved)
			}
			for _, path := range []string{"/v1/receipt", "/v1/wallet"} {
				k := ""
				if path == "/v1/receipt" {
					k = p.key
				}
				refuse(t, s, s.request("GET", path, claim(other, a), k, ""), 403, forbidden)
				refuse(t, s, s.request("GET", path, claim(a, other), k, ""), 403, forbidden)
			}
		}
		refuse(t, s, s.request("GET", "/v1/wallet?before="+p.id, c, "", ""), 400, invalid)
		s.verify(p)
	})

	t.Run("forged_sender", func(t *testing.T) {
		s := start(t, nil, "alice", "binh", "chi")
		a, c := s.users["alice"], s.users["chi"]
		p := s.instruction("chi", "binh", 1, 120000, "posted")
		for _, field := range []string{"sender", "from", "actorId", "debit"} {
			for _, value := range []string{a.id, a.name} {
				body := `{"to":"binh","amount":"120000","` + field + `":"` + value + `"}`
				refuse(t, s, s.request("POST", "/v1/transfers", c, p.key, body), 400, invalid)
			}
		}
		r := s.post(p)
		r.Header.Set("X-Actor-ID", a.id)
		refuse(t, s, r, 403, forbidden)
		s.verify()
		s.verify(s.send(p))
	})

	t.Run("same_key_across_users", func(t *testing.T) {
		s := start(t, nil, "alice", "binh", "chi")
		plan := []receipt{
			s.instruction("alice", "binh", 1, 120000, "posted"),
			s.instruction("chi", "binh", 1, 120000, "posted"),
			s.instruction("binh", "chi", 1, 50000, "posted"),
		}
		for i := range plan {
			plan[i] = s.send(plan[i])
		}
		for _, p := range plan {
			s.send(p)
		}
		s.verify(plan...)
		for name, balance := range map[string]int64{"alice": 880000, "binh": 1190000, "chi": 930000} {
			if h, _ := s.page(s.users[name], ""); h.balance != balance {
				t.Fatalf("%s: want %d, got %d", name, balance, h.balance)
			}
		}
	})

	t.Run("stale_draft_after_cookie_change", func(t *testing.T) {
		s := start(t, nil, "alice", "binh", "chi")
		a, b := s.users["alice"], s.users["binh"]
		settled := s.send(s.instruction("alice", "binh", 1, 120000, "posted"))
		// Chi receives, so trusting only the cookie would really spend Binh's funds.
		draft := s.instruction("alice", "chi", 2, 50000, "posted")
		for _, p := range []receipt{draft, settled} {
			r := s.post(p)
			r.Header.Del("Cookie")
			r.AddCookie(b.cookie)
			if r.Header.Get("X-Actor-ID") != a.id {
				t.Fatal("fixture lost the draft actor")
			}
			refuse(t, s, r, 403, forbidden)
		}
		s.verify(settled)
		s.verify(settled, s.send(draft))
	})
}
