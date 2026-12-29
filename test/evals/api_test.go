// nexxo-fp: e307a23f
package evals

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

const validBody = `{"to":"binh","amount":"10000","pin":"482915"}`

func TestAdmission(t *testing.T) {
	t.Run("order", func(t *testing.T) {
		s := start(t, nil, "alice", "binh", "chi")
		a := s.users["alice"]
		expired := s.users["chi"]
		_, err := s.db.Exec(t.Context(), "UPDATE app.sessions SET expires_at=now()-interval '1 hour' WHERE user_id=$1", expired.id)
		check(t, err)
		send := func(p *person) *http.Request { return s.request("POST", "/v1/transfers", p, key1, "{") }
		r := send(expired)
		r.Header.Set("Origin", "null")
		r.Header.Set("Content-Type", "text/plain")
		s.call(r, 403)
		r = send(expired)
		r.Header.Set("Content-Type", "text/plain")
		s.call(r, 415)
		s.call(send(expired), 401)
		r = send(a)
		r.Header.Del("X-Actor-ID")
		s.call(r, 400)
		r = send(a)
		r.Header.Set("X-Actor-ID", s.users["binh"].id)
		s.call(r, 403)
		r = send(a)
		r.AddCookie(a.cookie)
		s.call(r, 401)
		for _, tc := range []struct {
			header string
			status int
		}{
			{"Origin", 403}, {"X-Wallet-Request", 403}, {"Content-Type", 415}, {"X-Actor-ID", 400}, {"Idempotency-Key", 400},
		} {
			r := s.request("POST", "/v1/transfers", a, key1, validBody)
			r.Header.Add(tc.header, r.Header.Get(tc.header))
			s.call(r, tc.status)
		}
		r = s.request("POST", "/v1/transfers", a, key1, validBody)
		r.Header.Set("Content-Encoding", "gzip")
		s.call(r, 415)
		s.call(s.request("POST", "/v1/transfers", a, "", validBody), 400)
		s.call(s.request("POST", "/v1/transfers", a, strings.ToUpper(key(11)), validBody), 400)
		// Undo the fixture clock change before reading every wallet.
		_, err = s.db.Exec(t.Context(), "UPDATE app.sessions SET expires_at=now()+interval '1 hour' WHERE user_id=$1", expired.id)
		check(t, err)
		s.verify()
	})
	t.Run("amounts", func(t *testing.T) {
		s := start(t, nil, "alice", "binh")
		for _, v := range []string{"1", "0", `"0"`, `"1"`, `"9999"`, `"01"`, `"1.2"`, `"-1"`, `" 1"`, `"1 "`, `"1e2"`, "1e2", `"1000001"`, "null", `"` + strings.Repeat("1", 8000) + `"`} {
			s.call(s.request("POST", "/v1/transfers", s.users["alice"], key1, `{"to":"binh","amount":`+v+"}"), 400)
		}
		s.verify()
	})
	t.Run("json", func(t *testing.T) {
		s := start(t, nil, "alice", "binh")
		for _, v := range []string{
			`{"to":"binh","Amount":"10000"}`, `{"to":"binh","amount":"10000","amount":"10000"}`,
			`{"to":"binh","amount":"10000","\u0061mount":"10000"}`, `{"to":null,"amount":"10000"}`,
			`{"to":"\uD800","amount":"10000"}`, `{"to":"` + "\xff" + `","amount":"10000"}`,
			`{"to":"binh","amount":"10000","sender":"alice"}`, validBody + "!", validBody + "{}", "null",
		} {
			s.call(s.request("POST", "/v1/transfers", s.users["alice"], key1, v), 400)
		}
		s.verify()
	})
	t.Run("replay_and_throttle", func(t *testing.T) {
		s := start(t, nil, "alice", "binh")
		p := s.send(s.instruction("alice", "binh", 1, 10000, "posted"))
		s.call(s.request("POST", "/v1/transfers", s.users["alice"], p.key, `{"to":"binh","amount":"01"}`), 400)
		changed := p
		changed.amount++
		s.call(s.post(changed), 409)
		for i := 3; i < 20; i++ {
			s.send(p)
		}
		s.verify(p)
		for _, r := range []*http.Request{s.post(p), s.post(s.instruction("alice", "binh", 2, 10000, "posted")), s.request("POST", "/v1/transfers", s.users["alice"], "", "{")} {
			resp, err := s.server.Client().Do(r)
			check(t, err)
			body := readResponse(t, resp, 429)
			if resp.Header.Get("Retry-After") == "" || strings.Contains(string(body), p.id) {
				t.Fatal("invalid throttled response")
			}
		}
		s.verify(p)
	})
	for _, amount := range []int64{10000, 1000000} {
		t.Run(fmt.Sprint(amount), func(t *testing.T) {
			s := start(t, nil, "alice", "binh")
			s.verify(s.send(s.instruction("alice", "binh", 1, amount, "posted")))
		})
	}
}

func TestByteLimits(t *testing.T) {
	for _, layer := range []string{"handler", "local_http"} {
		t.Run(layer, func(t *testing.T) {
			s := start(t, nil, "alice", "binh")
			p := s.instruction("alice", "binh", 1, 10000, "posted")
			for _, stream := range []bool{false, true} {
				for i, n := range []int{8193, 8193, 8192} {
					r := s.request("POST", "/v1/transfers", s.users["alice"], p.key, validBody+strings.Repeat(" ", n-len(validBody)))
					if stream {
						r.ContentLength = -1
						r.GetBody = nil
					}
					status := 201
					if n > 8192 {
						status = 413
					}
					if i == 0 {
						r.Header.Set("Origin", "null")
					}
					var data []byte
					if layer == "handler" {
						rec := httptest.NewRecorder()
						s.handler.ServeHTTP(rec, r)
						data = readResponse(t, rec.Result(), status)
					} else {
						data = s.call(r, status)
					}
					if status == 201 {
						p = s.bind(p, data)
					}
					if p.id == "" {
						s.verify()
					} else {
						s.verify(p)
					}
				}
			}
		})
	}
}

func TestCompleteHistory(t *testing.T) {
	s := start(t, nil, "alice", "binh", "chi")
	ctx := t.Context()
	a := s.users["alice"]
	denied := s.send(s.instruction("alice", "alice", 900, 10000, "self_transfer"))
	var cache int
	check(t, s.db.QueryRow(ctx, `SELECT cache_size FROM pg_sequences WHERE schemaname='app' AND sequencename='decision_seq'`).Scan(&cache))
	if cache != 1 {
		t.Fatal("sequence may be preallocated")
	}
	var sessions [2]*pgxpool.Conn
	for i := range sessions {
		c, err := s.pool.Acquire(ctx)
		check(t, err)
		defer c.Release()
		sessions[i] = c
	}
	if sessions[0].Conn().PgConn().PID() == sessions[1].Conn().PgConn().PID() {
		t.Fatal("need two sessions")
	}
	// Insert in known serial order via the runtime function, alternating sessions.
	all := []receipt{denied}
	var previous int64
	add := func() {
		n := len(all)
		p := s.instruction("alice", "binh", n, int64(n), "posted")
		var outcome string
		check(t, sessions[n%2].QueryRow(ctx, "SELECT outcome,decision_id::text FROM app.send($1,$2,$3,$4,1)", p.actorID, p.key, p.to, p.amount).Scan(&outcome, &p.id))
		if outcome != "posted" {
			t.Fatal("history fixture denied")
		}
		var seq int64
		check(t, s.db.QueryRow(ctx, "SELECT seq FROM app.decisions WHERE id=$1", p.id).Scan(&seq))
		if seq <= previous {
			t.Fatal("per-wallet sequence order reversed")
		}
		previous = seq
		all = append(all, p)
	}
	for _, n := range []int{1, 19, 20, 21, 22, 23, 40, 41} {
		for len(all) < n {
			add()
		}
		s.verify(all...)
		first, next := s.page(a, "")
		if len(first.items) != min(n, 20) || (next != "") != (n > 20) {
			t.Fatalf("page boundary at %d", n)
		}
	}
	original := s.expected(all).wallets[a.id].items
	page, next := s.page(a, "")
	collected := page.items
	add()
	for next != "" {
		page, next = s.page(a, next)
		collected = append(collected, page.items...)
		if len(collected) > len(original) {
			t.Fatal("duplicate item across pages")
		}
	}
	if !slices.Equal(collected, original) {
		t.Fatal("intervening send changed original order or membership")
	}
	s.verify(all...)
	for _, bad := range []string{s.users["chi"].seed, denied.id, "bad", key(999), a.seed + "&before=" + a.seed} {
		s.call(s.request("GET", "/v1/wallet?before="+bad, a, "", ""), 400)
	}
}
