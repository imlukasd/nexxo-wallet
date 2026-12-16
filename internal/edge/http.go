// nexxo-fp: bf92a5e1
// Package edge owns the HTTP checks shared by the wallet services.
package edge

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"io"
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
		var id [16]byte
		rand.Read(id[:])
		h := w.Header()
		h.Set("X-Request-ID", hex.EncodeToString(id[:]))
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if !admitBody(w, r) {
			return
		}
		if r.Method == http.MethodPost {
			if origin == "" || origin == "null" || single(r, "Origin") != origin || single(r, "X-Wallet-Request") != "1" {
				Fail(w, 403, "forbidden")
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
