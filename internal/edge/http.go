// nexxo-fp: bf92a5e1
// Package edge owns the HTTP checks shared by the wallet services.
package edge

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
)

const maxBody = 8192

// Middleware wraps the API mux. Origin must be the configured browser origin,
// never a value derived from the incoming Host or forwarding headers.
func Middleware(origin string, next http.Handler) http.Handler {
	cookie := "__Host-wallet"
	if strings.HasPrefix(origin, "http://") {
		cookie = "wallet_dev"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Begin(w, strings.HasPrefix(origin, "https://"))
		if !admitBody(w, r) {
			return
		}
		if r.Method == http.MethodPost {
			if origin == "" || origin == "null" || single(r, "Origin") != origin {
				Reject(w, r, 403, "forbidden", "origin_rejected")
				return
			}
			if single(r, "X-Wallet-Request") != "1" {
				Reject(w, r, 403, "forbidden", "write_header_rejected")
				return
			}
			if !jsonMedia(r) {
				Fail(w, 415, "unsupported_media")
				return
			}
		}
		if duplicateCookie(r, cookie) {
			switch r.URL.Path {
			case "/v1/login", "/v1/signup", "/v1/logout":
				Fail(w, 400, "invalid_request")
			default:
				Fail(w, 401, "unauthorized")
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Begin names the request and sets the headers that every answer carries.
func Begin(w http.ResponseWriter, https bool) {
	var id [16]byte
	rand.Read(id[:])
	h := w.Header()
	h.Set("X-Request-ID", hex.EncodeToString(id[:]))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	if https {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}

// Check actual bytes before authorization, including requests with no declared length.
func admitBody(w http.ResponseWriter, r *http.Request) bool {
	if r.ContentLength > maxBody {
		Fail(w, 413, "too_large")
		return false
	}
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	r.Body.Close()
	if len(body) > maxBody {
		Fail(w, 413, "too_large")
		return false
	}
	if err != nil {
		Fail(w, 400, "invalid_request")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return true
}

func single(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

// Accept only the one optional UTF-8 parameter. A generic MIME parser can
// merge repeated parameters or accept extended parameter encodings.
var jsonContentType = regexp.MustCompile(`(?i)^application/json[ \t]*(;[ \t]*charset[ \t]*=[ \t]*(utf-8|"utf-8")[ \t]*)?$`)

func jsonMedia(r *http.Request) bool {
	return len(r.Header.Values("Content-Encoding")) == 0 && jsonContentType.MatchString(single(r, "Content-Type"))
}

func duplicateCookie(r *http.Request, name string) bool {
	found := false
	for _, line := range r.Header.Values("Cookie") {
		for item := range strings.SplitSeq(line, ";") {
			key, _, _ := strings.Cut(item, "=")
			if strings.TrimSpace(key) == name {
				if found {
					return true
				}
				found = true
			}
		}
	}
	return false
}

func JSON(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		status = http.StatusInternalServerError
		data = []byte(`{"error":"internal"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func Fail(w http.ResponseWriter, status int, code string) {
	JSON(w, status, struct {
		Error string `json:"error"`
	}{code})
}

// Reject sends the public error once and logs its internal cause. Outcome must
// be a constant, never error text. The mux may not have matched yet, so the
// path is caller-controlled: log known routes only.
func Reject(w http.ResponseWriter, r *http.Request, status int, code, outcome string) {
	slog.Warn("edge",
		"request_id", w.Header().Get("X-Request-ID"),
		"route", knownRoute(r),
		"outcome", outcome,
		"status", status)
	if outcome == "integrity_error" {
		Alarm(w, r)
	}
	Fail(w, status, code)
}

// Note logs an event that does not decide the response of this request.
func Note(w http.ResponseWriter, r *http.Request, outcome string) {
	slog.Warn("edge",
		"request_id", w.Header().Get("X-Request-ID"),
		"route", knownRoute(r),
		"outcome", outcome)
}

func knownRoute(r *http.Request) string {
	switch r.URL.Path {
	case "/v1/signup", "/v1/login", "/v1/logout", "/v1/logout-all", "/v1/password", "/v1/pin", "/v1/me", "/v1/recipient", "/v1/wallet", "/v1/activity", "/v1/balances", "/v1/transfers", "/v1/receipt", "/v1/batches", "/v1/batch-receipt", "/v1/agent-tokens", "/v1/agent-tokens/revoke", "/v1/agent-approval",
		"/v1/intents", "/v1/intent", "/v1/intents/dismiss", "/mcp", "/token", "/readyz":
		return r.URL.Path
	}
	return "other"
}
