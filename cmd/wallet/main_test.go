// nexxo-fp: b0a0106e
package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFoundationRoutes(t *testing.T) {
	const origin = "http://localhost:8080"
	h := routes(origin)
	for _, path := range []string{"/healthz", "/readyz", "/v1/wallet", "/v1/me", "/v1/receipt", "/v1/login", "/v1/logout", "/v1/signup", "/v1/transfers"} {
		method := "GET"
		switch path {
		case "/v1/login", "/v1/logout", "/v1/signup", "/v1/transfers":
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Wallet-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if path == "/healthz" {
			if w.Code != 200 {
				t.Fatal("liveness failed")
			}
			continue
		}
		if w.Code != 503 || strings.TrimSpace(w.Body.String()) != "{\"error\":\"unavailable\"}" || w.Header().Get("X-Request-ID") == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: expected unavailable with request ID and no-store, got %d", path, w.Code)
		}
	}
}
