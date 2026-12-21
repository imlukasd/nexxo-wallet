// nexxo-fp: c013b5f8
package auth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nexxo.local/wallet/internal/edge"
)

const testOrigin = "http://localhost:8081"

// post sends a guarded auth POST from addr through the real edge middleware.
func post(h http.Handler, path, addr, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.RemoteAddr = addr
	r.Header.Set("Origin", testOrigin)
	r.Header.Set("X-Wallet-Request", "1")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func guarded(s *Service) http.Handler {
	mux := http.NewServeMux()
	s.Register(mux)
	return edge.Middleware(testOrigin, mux)
}

// attempt calls login directly. The pool is nil, so a request that is admitted
// past every limiter panics on the first database access; that marks it reached.
func attempt(s *Service, addr, handle string) (code int, reached bool) {
	defer func() {
		if recover() != nil {
			reached = true
		}
	}()
	body := fmt.Sprintf(`{"handle":%q,"password":"correct horse battery staple"}`, handle)
	r := httptest.NewRequest(http.MethodPost, "/v1/login", strings.NewReader(body))
	r.RemoteAddr = addr
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.login(w, r)
	return w.Code, false
}

// AUTH-02a (unit): attempts from one network must not lock the handle for another.
func TestLoginPairIsolation(t *testing.T) {
	s := New(nil, false)
	for i := range 10 {
		if _, reached := attempt(s, "198.51.100.7:1000", "victim"); !reached {
			t.Fatalf("attempt %d from the attacker network was not admitted", i+1)
		}
	}
	if code, reached := attempt(s, "203.0.113.9:1000", "victim"); !reached {
		t.Fatalf("victim network was throttled by another network's attempts: status %d", code)
	}
}

// AUTH-02b guard (M5): the limit is reserved before authentication, so an
// attempt that never returns a verdict (panic, store error, busy) still counts.
func TestLoginReservesBeforeAuthentication(t *testing.T) {
	s := New(nil, false)
	reached := 0
	for range 11 {
		if _, ok := attempt(s, "198.51.100.7:1000", "victim"); ok {
			reached++
		}
	}
	if reached != 10 {
		t.Fatalf("want 10 admitted attempts per handle and network, got %d", reached)
	}
	if code, ok := attempt(s, "198.51.100.7:1000", "victim"); ok || code != http.StatusTooManyRequests {
		t.Fatalf("exhausted pair was admitted: status %d", code)
	}
}

// AUTH-02e: an IPv6 client network is its /64 prefix, for login and signup.
func TestAddressPrefix(t *testing.T) {
	for _, tc := range []struct {
		path  string
		limit int
	}{{"/v1/login", 30}, {"/v1/signup", 10}} {
		h := guarded(New(nil, false))
		for i := range tc.limit {
			// An empty body stops at validation, after the address limiter.
			if w := post(h, tc.path, fmt.Sprintf("[2001:db8:1:2::%x]:1234", i+1), "{}"); w.Code != 400 {
				t.Fatalf("%s attempt %d: got %d, want 400", tc.path, i+1, w.Code)
			}
		}
		if w := post(h, tc.path, "[2001:db8:1:2:ffff::1]:1234", "{}"); w.Code != 429 || w.Header().Get("Retry-After") == "" {
			t.Fatalf("%s: a new address in the same /64 got %d, want 429 with Retry-After", tc.path, w.Code)
		}
		if w := post(h, tc.path, "[2001:db8:1:3::1]:1234", "{}"); w.Code != 400 {
			t.Fatalf("%s: another /64 got %d, want 400", tc.path, w.Code)
		}
	}
}

// AUTH-02f: spraying keys must cost far more than 10,000 entries, and the map
// stays bounded at 100,000 by failing closed for new keys.
func TestLimiterCapacity(t *testing.T) {
	now := time.Unix(1000, 0)
	var l attemptLimiter
	for i := range 10000 {
		l.retryAfter(fmt.Sprintf("spray%d", i), 10, now)
	}
	if d := l.retryAfter("fresh", 10, now.Add(time.Second)); d != 0 {
		t.Fatalf("fresh key rejected after 10,000 others: retry %d", d)
	}
	for i := 10000; len(l.windows) < 100000; i++ {
		if l.retryAfter(fmt.Sprintf("spray%d", i), 10, now.Add(time.Second)) != 0 {
			break
		}
	}
	if len(l.windows) != 100000 {
		t.Fatalf("limiter filled to %d entries, want 100000", len(l.windows))
	}
	if d := l.retryAfter("late", 10, now.Add(time.Second)); d == 0 {
		t.Fatal("new key admitted beyond the limiter cap")
	}
	if len(l.windows) > 100000 {
		t.Fatal("limiter grew beyond its cap")
	}
}

// AUTH-02g guard (M2): a full limiter must never evict a live window, or an
// attacker could reset its own counter by spraying other keys.
func TestNoEvictionReset(t *testing.T) {
	now := time.Unix(1000, 0)
	var l attemptLimiter
	for range 10 {
		l.retryAfter("victim", 10, now)
	}
	for i := range 100001 {
		l.retryAfter(fmt.Sprintf("spray%d", i), 10, now)
	}
	if l.retryAfter("victim", 10, now.Add(time.Second)) == 0 {
		t.Fatal("exhausted window was reset by spraying other keys")
	}
}

// captureLogs routes the default slog logger to a buffer for one test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

type logRecord struct {
	Msg       string `json:"msg"`
	RequestID string `json:"request_id"`
	Route     string `json:"route"`
	Outcome   string `json:"outcome"`
	Status    int    `json:"status"`
}

func records(t *testing.T, buf *bytes.Buffer) []logRecord {
	t.Helper()
	var out []logRecord
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var r logRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal("log line is not JSON")
		}
		out = append(out, r)
	}
	return out
}

func findRecord(rs []logRecord, requestID, outcome string) *logRecord {
	for i := range rs {
		if rs[i].RequestID == requestID && rs[i].Outcome == outcome {
			return &rs[i]
		}
	}
	return nil
}

// AUTH-02h: abuse branches log the server request ID and cause, never the
// handle, password, client address or body.
func TestAuthLogRedaction(t *testing.T) {
	buf := captureLogs(t)
	s := New(nil, false)
	h := guarded(s)
	const handle, password = "Secret-User", "hunter2hunter2hunter2"
	body := fmt.Sprintf(`{"handle":%q,"password":%q}`, handle, password)
	var limited *httptest.ResponseRecorder
	for range 31 {
		// The handle fails validation, so no request reaches the nil pool.
		limited = post(h, "/v1/login", "192.0.2.44:1234", body)
	}
	if limited.Code != 429 {
		t.Fatalf("got %d, want 429", limited.Code)
	}
	for len(s.slots) < cap(s.slots) {
		s.slots <- struct{}{}
	}
	busy := post(h, "/v1/signup", "192.0.2.45:1234", `{"handle":"newuser","password":"`+password+`"}`)
	if busy.Code != 429 {
		t.Fatalf("saturated hash budget: got %d, want 429", busy.Code)
	}
	rs := records(t, buf)
	for _, want := range []struct {
		w              *httptest.ResponseRecorder
		route, outcome string
	}{{limited, "/v1/login", "rate_limited"}, {busy, "/v1/signup", "busy"}} {
		r := findRecord(rs, want.w.Header().Get("X-Request-ID"), want.outcome)
		if r == nil || r.Route != want.route || r.Status != 429 {
			t.Fatalf("missing %s record with the response request ID", want.outcome)
		}
	}
	for _, secret := range []string{handle, "newuser", password, "192.0.2.44", "192.0.2.45", `"handle"`} {
		if strings.Contains(buf.String(), secret) {
			t.Fatal("log output contains a credential, handle, address or body")
		}
	}
}

// AUTH-02i: every auth POST requires the exact origin, the custom header and JSON.
func TestAuthPostGuards(t *testing.T) {
	h := guarded(New(nil, false))
	for _, path := range []string{"/v1/signup", "/v1/login", "/v1/logout"} {
		for _, tc := range []struct {
			name   string
			change func(*http.Request)
			status int
		}{
			{"missing_origin", func(r *http.Request) { r.Header.Del("Origin") }, 403},
			{"foreign_origin", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
			{"missing_header", func(r *http.Request) { r.Header.Del("X-Wallet-Request") }, 403},
			{"wrong_media", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		} {
			r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
			r.Header.Set("Origin", testOrigin)
			r.Header.Set("X-Wallet-Request", "1")
			r.Header.Set("Content-Type", "application/json")
			tc.change(r)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || w.Header().Get("Set-Cookie") != "" {
				t.Errorf("%s %s: got %d, want %d without cookie", path, tc.name, w.Code, tc.status)
			}
		}
	}
}
