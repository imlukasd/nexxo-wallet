// nexxo-fp: 7db329f4
package evals

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
)

func TestCompetingAdmissionErrors(t *testing.T) {
	s := start(t, nil, "alice", "binh")
	p := s.instruction("alice", "binh", 1, 10000, "posted")
	// Expire the session inside this disposable database only.
	expire := func(sql string) {
		t.Helper()
		tag, err := s.db.Exec(t.Context(), sql, s.users["binh"].id)
		check(t, err)
		if tag.RowsAffected() != 1 {
			t.Fatal("expected one fixture session")
		}
	}
	expire("UPDATE app.sessions SET expires_at=now()-interval '1 hour' WHERE user_id=$1")
	r := s.request("POST", "/v1/transfers", s.users["binh"], key1, validBody)
	r.Header.Del("X-Actor-ID")
	s.call(r, 401)
	expire("UPDATE app.sessions SET expires_at=now()+interval '1 hour' WHERE user_id=$1")
	s.verify()

	p = s.send(p)
	for i := 1; i < 20; i++ {
		s.send(p)
	}
	s.call(s.post(p), 429)
	r = s.post(p)
	r.Header.Del("X-Actor-ID")
	s.call(r, 400)
	r = s.post(p)
	r.Header.Set("X-Actor-ID", s.users["binh"].id)
	s.call(r, 403)
	s.verify(p)

	// Fail the real session read. Neither a missing actor nor throttling wins.
	s.pool.Close()
	r = s.post(p)
	r.Header.Del("X-Actor-ID")
	s.call(r, 503)
	want, got := s.expected([]receipt{p}), s.persisted()
	if !sameRows(want.raw, got.raw) || !sameRows(want.legs, got.legs) {
		t.Fatal("session outage changed decisions or postings")
	}
}

// Exercise a real local forwarding hop. A deployed ingress has its own byte
// policy and must be verified again when the release environment exists.
func TestLocalIngress(t *testing.T) {
	s := start(t, nil, "alice", "binh")
	target, err := url.Parse(s.server.URL)
	check(t, err)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(resp *http.Response) error {
		resp.Header.Set("X-Eval-Upstream-Status", resp.Status)
		return nil
	}
	ingress := httptest.NewServer(proxy)
	defer ingress.Close()
	forward, err := url.Parse(ingress.URL)
	check(t, err)
	p := s.instruction("alice", "binh", 1, 10000, "posted")
	for _, stream := range []bool{false, true} {
		for _, n := range []int{8193, 8192} {
			body := validBody + strings.Repeat(" ", n-len(validBody))
			r := s.request("POST", "/v1/transfers", s.users["alice"], p.key, body)
			r.URL.Host = forward.Host
			r.Host = forward.Host
			if stream {
				r.ContentLength = -1
				r.GetBody = nil
			}
			resp, err := s.server.Client().Do(r)
			check(t, err)
			if resp.Header.Get("X-Eval-Upstream-Status") != resp.Status {
				resp.Body.Close()
				t.Fatal("proxy rejected request before service observation")
			}
			if n == 8193 {
				readResponse(t, resp, 413)
			} else {
				p = s.bind(p, readResponse(t, resp, 201))
			}
			if p.id == "" {
				s.verify()
			} else {
				s.verify(p)
			}
		}
	}
}
