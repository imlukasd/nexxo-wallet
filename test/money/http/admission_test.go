// nexxo-fp: fd4deedc
package moneyhttp_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestAdmission(t *testing.T) {
	f := setup(t)
	p := payment(1)
	for _, tc := range []struct {
		name string
		code int
		edit func(*http.Request)
	}{
		{"origin_before_session", 403, func(r *http.Request) { r.Header.Del("Cookie"); r.Header.Del("Origin") }},
		{"write_header", 403, func(r *http.Request) { r.Header.Add("X-Wallet-Request", "1") }},
		{"media", 415, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }},
		{"compression", 415, func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }},
		{"no_session", 401, func(r *http.Request) { r.Header.Del("Cookie") }},
		{"two_cookies", 401, func(r *http.Request) { r.AddCookie(f.cookies[binh]) }},
		{"no_actor", 400, func(r *http.Request) { r.Header.Del("X-Actor-ID") }},
		{"two_actors", 400, func(r *http.Request) { r.Header.Add("X-Actor-ID", alice) }},
		{"changed_cookie", 403, func(r *http.Request) { r.Header.Del("Cookie"); r.AddCookie(f.cookies[binh]) }},
		{"no_key", 400, func(r *http.Request) { r.Header.Del("Idempotency-Key") }},
		{"two_keys", 400, func(r *http.Request) { r.Header.Add("Idempotency-Key", p.key) }},
		{"key_version", 400, func(r *http.Request) { r.Header.Set("Idempotency-Key", strings.Replace(p.key, "-4", "-1", 1)) }},
		{"uppercase_key", 400, func(r *http.Request) { r.Header.Set("Idempotency-Key", strings.ToUpper(key(10))) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := p.post(t, f)
			tc.edit(r)
			status(t, f.call(r), tc.code)
		})
	}
	for _, path := range []string{"wallet?before=bad", "receipt", "transfers"} {
		t.Run(path, func(t *testing.T) {
			r := f.request(t, alice, path, "bad", "{")
			r.Header.Set("X-Actor-ID", binh)
			status(t, f.call(r.Clone(t.Context())), 403)
			r.Header.Del("Cookie")
			status(t, f.call(r), 401)
		})
	}
	f.count(t, 0)
}

func TestTransferMethod(t *testing.T) {
	f := setup(t)
	p := payment(1)
	for _, method := range []string{"GET", "HEAD"} {
		r := p.post(t, f)
		r.Method = method
		r.Header.Del("Origin")
		r.Header.Del("X-Wallet-Request")
		w := f.call(r)
		if w.Code < 400 || w.Code >= 500 {
			t.Fatalf("%s admitted on transfer route: %d", method, w.Code)
		}
		f.count(t, 0)
	}
	f.receipt(t, f.call(p.post(t, f)), 201, p, "posted")
}

func TestReceiptKey(t *testing.T) {
	f := setup(t)
	for _, k := range []string{"", "bad", strings.Replace(key(1), "-4", "-1", 1), strings.ToUpper(key(10)), key(1)} {
		r := f.request(t, alice, "receipt", k, "")
		if k == key(1) {
			r.Header.Add("Idempotency-Key", k)
		}
		status(t, f.call(r), 400)
	}
	f.count(t, 0)
}

func TestAmounts(t *testing.T) {
	f := setup(t)
	for i, amount := range []string{`"0"`, `"01"`, `"-1"`, `"1.2"`, `"1e3"`, `"1,000"`, `" 1"`, `"1 "`, `"1000001"`, `"9999999999999999999999"`, "1", "null"} {
		r := f.request(t, alice, "transfers", key(1), `{"to":"binh","pin":"482915","amount":`+amount+"}")
		w := f.call(r)
		if w.Code != 400 {
			t.Fatalf("invalid amount case %d: expected HTTP 400, got %d", i, w.Code)
		}
		status(t, w, 400)
	}
	f.count(t, 0)
	p := intent{alice, key(1), "binh", "10000"}
	f.receipt(t, f.call(p.post(t, f)), 201, p, "posted")
	f.history(t, alice, "990000")
}

func TestStrictBody(t *testing.T) {
	f := setup(t)
	for _, body := range []string{
		`{"to":"binh","to":"chi","amount":"10000"}`,
		`{"to":"binh","\u0074o":"chi","amount":"10000"}`,
		`{"to":"binh","Amount":"1"}`,
		`{"to":"binh","amount":"10000","sender":"chi"}`,
		`{"to":"binh","amount":"10000"}{}`,
		`{"to":"binh"}`, `{"to":"ABC","amount":"10000"}`,
		`{"to":"\ud800","amount":"10000"}`,
		"{\"to\":\"\xff\",\"amount\":\"10000\"}",
	} {
		status(t, f.call(f.request(t, alice, "transfers", key(1), body)), 400)
	}
	f.count(t, 0)
	body := `{"to":"binh","amount":"120000","pin":"482915"}`
	body += strings.Repeat(" ", 8192-len(body))
	r := f.request(t, alice, "transfers", key(1), body+" ")
	r.ContentLength = -1
	r.Header.Del("Origin")
	status(t, f.call(r), 413)
	f.count(t, 0)
	f.receipt(t, f.call(f.request(t, alice, "transfers", key(1), body)), 201, payment(1), "posted")
}

func TestThrottleReplay(t *testing.T) {
	f := setup(t)
	p := payment(1)
	for range 20 {
		f.receipt(t, f.call(p.post(t, f)), 201, p, "posted")
	}
	status(t, f.call(p.post(t, f)), 429)
	status(t, f.call(f.request(t, alice, "transfers", "", "{")), 429)
	f.receipt(t, f.call(p.get(t, f)), 200, p, "posted")
	f.count(t, 1)
}
