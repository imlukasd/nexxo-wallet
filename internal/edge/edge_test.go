// nexxo-fp: 91207993
package edge_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nexxo.local/wallet/internal/edge"
)

const origin = "http://localhost:8080"
const actor = "12345678-1234-1234-1234-123456789012"

type transfer struct {
	To     string `json:"to"`
	Amount string `json:"amount"`
}

const valid = `{"to":"binh","amount":"120000"}`

func request(body string) *http.Request {
	r := httptest.NewRequest("POST", "/v1/transfers", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-Wallet-Request", "1")
	r.Header.Set("X-Actor-ID", actor)
	return r
}

func check(t *testing.T, h http.Handler, r *http.Request, status int, code string) string {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	id := w.Header().Get("X-Request-ID")
	if w.Code != status || id == "" || w.Header().Get("Cache-Control") != "no-store" ||
		w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got HTTP %d, check response headers and expected %d", w.Code, status)
	}
	if code != "" && strings.TrimSpace(w.Body.String()) != "{\"error\":\""+code+"\"}" {
		t.Fatalf("expected exactly one %s error", code)
	}
	if status == 429 && w.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	return id
}

func TestAdmission(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    func(*http.Request)
		failure error
		status  int
		code    string
	}{
		{"streamed limit first", func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(strings.Repeat(" ", 8193)))
			r.ContentLength = -1
			r.Header.Del("Origin")
		}, nil, 413, "too_large"},
		{"foreign origin before session", func(r *http.Request) { r.Header.Set("Origin", "https://other.invalid") }, edge.ErrUnauthorized, 403, "forbidden"},
		{"duplicate origin", func(r *http.Request) { r.Header.Add("Origin", origin) }, nil, 403, "forbidden"},
		{"missing marker", func(r *http.Request) { r.Header.Del("X-Wallet-Request") }, nil, 403, "forbidden"},
		{"repeated marker", func(r *http.Request) { r.Header.Add("X-Wallet-Request", "1") }, nil, 403, "forbidden"},
		{"media before session", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, edge.ErrUnauthorized, 415, "unsupported_media"},
		{"extra charset", func(r *http.Request) { r.Header.Set("Content-Type", "application/json; charset=latin1") }, nil, 415, "unsupported_media"},
		{"ambiguous media", func(r *http.Request) { r.Header.Add("Content-Type", "application/json") }, nil, 415, "unsupported_media"},
		{"encoded", func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }, nil, 415, "unsupported_media"},
		{"session before JSON", nil, edge.ErrUnauthorized, 401, "unauthorized"},
		{"session outage", nil, errors.New("store failed"), 503, "unavailable"},
		{"duplicate session", func(r *http.Request) { r.Header.Set("Cookie", "wallet_dev=a; wallet_dev=b") }, nil, 401, "unauthorized"},
		{"missing actor", func(r *http.Request) { r.Header.Del("X-Actor-ID") }, nil, 400, "invalid_request"},
		{"invalid actor", func(r *http.Request) { r.Header.Set("X-Actor-ID", "alice") }, nil, 400, "invalid_request"},
		{"repeated actor", func(r *http.Request) { r.Header.Add("X-Actor-ID", actor) }, nil, 400, "invalid_request"},
		{"stale tab", func(r *http.Request) { r.Header.Set("X-Actor-ID", "12345678-1234-1234-1234-123456789013") }, nil, 403, "forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := request("{")
			if tc.edit != nil {
				tc.edit(r)
			}
			guard := edge.NewGuard(func(*http.Request) (edge.User, error) { return edge.User{ID: actor}, tc.failure })
			h := edge.Middleware(origin, guard(func(http.ResponseWriter, *http.Request, edge.User) { t.Fatal("reached money handler") }))
			check(t, h, r, tc.status, tc.code)
		})
	}
}

func TestStrictJSON(t *testing.T) {
	h := edge.Middleware(origin, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body transfer
		if !edge.StrictJSON(w, r, &body) {
			return
		}
		if body.To != "binh" || body.Amount != "120000" {
			t.Fatal("wrong decoded transfer")
		}
		edge.JSON(w, 200, body)
	}))
	for _, bad := range []string{`null`, `[]`, `{"to":null}`, `{"amount":1}`, `{"to":false}`, `{"to":{}}`, `{"to":[]}`, `{"To":"binh"}`, `{"sender":"alice"}`, `{"to":"a","\u0074o":"b"}`, `{"to":"\ud800"}`, `{"to":"\udfff"}`, `{"to":"` + "\xff" + `"}`, valid + `{}`, valid + `!`} {
		check(t, h, request(bad), 400, "invalid_request")
	}
	first := check(t, h, request(valid+strings.Repeat(" ", 8192-len(valid))), 200, "")
	second := check(t, h, request(valid), 200, "")
	if first == second {
		t.Fatal("per-attempt request ID reused")
	}
}

func TestGuard(t *testing.T) {
	guard := edge.NewGuard(func(*http.Request) (edge.User, error) { return edge.User{ID: actor, Handle: "alice"}, nil })
	h := edge.Middleware(origin, guard(func(w http.ResponseWriter, r *http.Request, u edge.User) {
		if u.ID != actor || u.Handle != "alice" {
			t.Fatal("lost resolved identity")
		}
		edge.JSON(w, 200, u)
	}))
	for range 20 {
		check(t, h, request(valid), 200, "")
	}
	check(t, h, request(valid), 429, "rate_limited")
	for _, path := range []string{"/v1/wallet", "/v1/receipt"} {
		r := httptest.NewRequest("GET", path, nil)
		check(t, h, r, 400, "invalid_request")
		r.Header.Set("X-Actor-ID", actor)
		check(t, h, r, 200, "")
	}
}

// One public body can have several causes, so only the log separates a stale
// tab from a cross-origin attempt. Paths are caller-controlled before the mux.
func TestRejectionLogs(t *testing.T) {
	const other = "12345678-1234-1234-1234-123456789013"
	stale := func(r *http.Request) { r.Header.Set("X-Actor-ID", other) }
	keep := func(*http.Request) {}
	for _, tc := range []struct {
		name, method, path, route, outcome string
		edit                               func(*http.Request)
		failure                            error
		status                             int
		code                               string
	}{
		{"foreign origin", "POST", "/v1/transfers", "/v1/transfers", "origin_rejected", func(r *http.Request) { r.Header.Set("Origin", "https://secret.invalid") }, nil, 403, "forbidden"},
		{"missing marker", "POST", "/v1/login", "/v1/login", "write_header_rejected", func(r *http.Request) { r.Header.Del("X-Wallet-Request") }, nil, 403, "forbidden"},
		{"unknown path", "POST", "/secret-path", "other", "origin_rejected", func(r *http.Request) { r.Header.Del("Origin") }, nil, 403, "forbidden"},
		{"stale send", "POST", "/v1/transfers", "/v1/transfers", "actor_mismatch", stale, nil, 403, "forbidden"},
		{"stale receipt", "GET", "/v1/receipt", "/v1/receipt", "actor_mismatch", stale, nil, 403, "forbidden"},
		{"stale wallet", "GET", "/v1/wallet", "/v1/wallet", "actor_mismatch", stale, nil, 403, "forbidden"},
		{"session outage", "GET", "/v1/wallet", "/v1/wallet", "session_store_error", keep, errors.New("secret_dsn"), 503, "unavailable"},
		{"client left", "GET", "/v1/wallet", "/v1/wallet", "canceled", keep, fmt.Errorf("secret_dsn: %w", context.Canceled), 503, "unavailable"},
		{"throttled", "POST", "/v1/transfers", "/v1/transfers", "rate_limited", keep, nil, 429, "rate_limited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guard := edge.NewGuard(func(*http.Request) (edge.User, error) {
				return edge.User{ID: actor, Handle: "secret_handle"}, tc.failure
			})
			reached := 0
			h := edge.Middleware(origin, guard(func(w http.ResponseWriter, _ *http.Request, _ edge.User) {
				reached++
				edge.JSON(w, 200, nil)
			}))
			build := func() *http.Request {
				r := request(`{"to":"secret_body"}`)
				r.Method = tc.method
				r.URL.Path = tc.path
				r.URL.RawQuery = "before=secret_query"
				r.Header.Set("Idempotency-Key", "secret_key")
				r.Header.Set("Cookie", "wallet_dev=secret_cookie")
				tc.edit(r)
				return r
			}
			var buf bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			admitted := 0
			if tc.status == 429 {
				admitted = 20
				for range admitted {
					check(t, h, build(), 200, "")
				}
				if buf.Len() != 0 {
					t.Fatal("logged an accepted request")
				}
			}
			id := check(t, h, build(), tc.status, tc.code)
			if reached != admitted {
				t.Fatal("rejected request reached the money handler")
			}
			var got map[string]any
			if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
				t.Fatal("expected exactly one JSON log record")
			}
			delete(got, "time")
			want := map[string]any{"level": "WARN", "msg": "edge", "request_id": id, "route": tc.route, "outcome": tc.outcome, "status": float64(tc.status)}
			if !maps.Equal(got, want) {
				t.Fatalf("log fields differ from the allowlist, want outcome %s on %s", tc.outcome, tc.route)
			}
		})
	}
}
