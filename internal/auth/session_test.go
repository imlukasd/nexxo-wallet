// nexxo-fp: 57e3139b
package auth

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nexxo.local/wallet/internal/edge"
)

func TestTokenAndCookiePolicy(t *testing.T) {
	value, digest := newSessionToken()
	other, _ := newSessionToken()
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != 32 || value == other || sha256.Sum256(raw) != digest {
		t.Fatal("invalid token or digest")
	}
	for _, live := range []bool{false, true} {
		s := New(nil, live)
		name := "wallet_dev"
		if live {
			name = "__Host-wallet"
		}
		for _, v := range []string{value, ""} {
			c := s.sessionCookie(v)
			if c.Name != name || c.Value != v || c.Secure != live || c.Domain != "" || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatal("incorrect cookie scope")
			}
			if v == "" && c.MaxAge >= 0 || v != "" && c.MaxAge != 43200 {
				t.Fatal("incorrect lifetime")
			}
		}
		r := httptest.NewRequest("GET", "/v1/me", nil)
		r.AddCookie(s.sessionCookie(value))
		if !bytes.Equal(s.sessionDigest(r), digest[:]) {
			t.Fatal("cookie did not resolve to token digest")
		}
		r.AddCookie(s.sessionCookie(other))
		if _, err := s.Resolve(r); !errors.Is(err, edge.ErrUnauthorized) {
			t.Fatal("ambiguous cookie accepted")
		}
		for _, bad := range []string{"", value + "=", value[:42], strings.Repeat("!", 43), value[:42] + "B"} {
			r := httptest.NewRequest("GET", "/v1/me", nil)
			r.AddCookie(s.sessionCookie(bad))
			if _, err := s.Resolve(r); !errors.Is(err, edge.ErrUnauthorized) {
				t.Fatal("invalid token reached storage")
			}
		}
	}
}

func TestAdmissionWithoutStorage(t *testing.T) {
	s := New(nil, false)
	mux := http.NewServeMux()
	s.Register(mux)
	const origin = "http://localhost:8081"
	h := edge.Middleware(origin, mux)
	for _, tc := range []struct {
		method, path, body string
		duplicate          bool
		status             int
	}{
		{"GET", "/v1/me", "", false, 401},
		{"GET", "/v1/me", "", true, 401},
		{"POST", "/v1/login", "{}", false, 400},
		{"POST", "/v1/login", `{"handle":"ALICE","password":""}`, false, 400},
		{"POST", "/v1/login", `{"handle":"abc","password":"","id":"x"}`, false, 400},
		{"POST", "/v1/login", "{}", true, 400},
		{"POST", "/v1/logout", "{}", true, 400},
		{"POST", "/v1/logout", `{"id":"x"}`, false, 400},
		{"POST", "/v1/logout", "{}", false, 204},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Wallet-Request", "1")
		if tc.duplicate {
			value, _ := newSessionToken()
			r.AddCookie(s.sessionCookie(value))
			r.AddCookie(s.sessionCookie(value))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s: got %d, want %d", tc.path, w.Code, tc.status)
		}
		if tc.status == 204 && (w.Body.Len() != 0 || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge >= 0) {
			t.Fatal("logout did not clear cookie")
		}
	}
}

func TestLoginLimits(t *testing.T) {
	now := time.Unix(1000, 0)
	var l attemptLimiter
	for range 10 {
		if l.retryAfter("alice", 10, now) != 0 {
			t.Fatal("limited too early")
		}
	}
	if l.retryAfter("alice", 10, now) != 60 || l.retryAfter("alice", 10, now.Add(59*time.Second)) != 1 {
		t.Fatal("bad retry delay")
	}
	if l.retryAfter("other", 10, now) != 0 || l.retryAfter("alice", 10, now.Add(time.Minute)) != 0 {
		t.Fatal("limit leaked between keys or windows")
	}
}
