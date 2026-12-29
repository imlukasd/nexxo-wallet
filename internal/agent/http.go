// nexxo-fp: 641b26f4
// Package agent serves /mcp, where an AI assistant reads one user's wallet and
// prepares transfers that only the wallet itself can confirm. It works through a
// database login of its own that can neither read a table nor move money, so a
// fault here cannot become a payment.
package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"nexxo.local/wallet/internal/edge"
)

const (
	// Path is where an assistant connects.
	Path = "/mcp"

	perMinute = 60
	maxBody   = 64 << 10
	// Longer than the statement limit of the role, so the database gives up first.
	callTimeout = 4 * time.Second
)

// ErrUnsafe means that the database login of the assistant is not exactly as
// weak as it must be. The pool reports it for every connection it hands out.
var ErrUnsafe = errors.New("agent database role is unsafe")

type service struct {
	pool   *pgxpool.Pool
	origin string // of the wallet, for links. Never taken from a request
	names  func(actor string, n int) (retryAfter int)
}

// caller is what a tool may know about its request.
type caller struct {
	digest    []byte
	userID    string
	requestID string
	prepare   bool // the user also allowed to prepare transfers
}

type callerKey struct{}

// Handler must sit outside edge.Middleware. No browser page calls this address,
// so it reads no cookie and refuses every request that names an origin.
func Handler(pool *pgxpool.Pool, origin string) http.Handler {
	https := strings.HasPrefix(origin, "https://")
	s := &service{pool: pool, origin: origin, names: edge.Quota(namesPerMinute)}
	reads, prepares := s.server(false), s.server(true)
	rpc := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if from(r.Context()).prepare {
			return prepares
		}
		return reads
	},
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxBody})
	spend := edge.Budget(perMinute)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		edge.Begin(w, https)
		if len(r.Header.Values("Origin")) != 0 {
			edge.Reject(w, r, http.StatusForbidden, "forbidden", "origin_rejected")
			return
		}
		raw := bearer(r)
		if raw == nil {
			s.unauthorized(w, r)
			return
		}
		// A token from a sign-in is bound to this address, a pasted one is not.
		digest := edge.AudienceDigest(origin+Path, raw)
		user, prepare, err := s.identify(r.Context(), digest)
		if errors.Is(err, pgx.ErrNoRows) {
			pasted := sha256.Sum256(raw)
			digest = pasted[:]
			user, prepare, err = s.identify(r.Context(), digest)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			s.unauthorized(w, r)
			return
		}
		if err != nil {
			edge.Reject(w, r, http.StatusServiceUnavailable, "unavailable", outcome(err))
			return
		}
		if !spend(w, r, user, 1) {
			return
		}
		// Older versions of the protocol allow a list of calls in one request,
		// which would pass the limit above.
		limited := http.MaxBytesReader(w, r.Body, maxBody)
		body := bufio.NewReader(limited)
		if startsList(body) {
			edge.Reject(w, r, http.StatusBadRequest, "invalid_request", "batch_rejected")
			return
		}
		r.Body = struct {
			io.Reader
			io.Closer
		}{body, limited}
		requestID := w.Header().Get("X-Request-ID")
		seen := &statusWriter{ResponseWriter: w}
		rpc.ServeHTTP(seen, r.WithContext(context.WithValue(r.Context(), callerKey{}, caller{digest, user.ID, requestID, prepare})))
		if seen.status >= 400 {
			record(requestID, "protocol_rejected", seen.status)
		}
	})
}

// startsList skips the white space that JSON allows in front of a value. The
// limit of the body ends the loop, and then every later read fails as well.
func startsList(body *bufio.Reader) bool {
	for {
		char, err := body.ReadByte()
		if err != nil {
			return false
		}
		if !strings.ContainsRune(" \t\r\n", rune(char)) {
			_ = body.UnreadByte()
			return char == '['
		}
	}
}

// unauthorized also tells an assistant where to sign in and what it can ask for.
// The document and the rights belong to internal/auth.
func (s *service) unauthorized(w http.ResponseWriter, r *http.Request) {
	challenge := `Bearer realm="Nexxo Wallet", resource_metadata="` + s.origin +
		`/.well-known/oauth-protected-resource/mcp", scope="wallet:read transfers:prepare"`
	if len(r.Header.Values("Authorization")) != 0 {
		challenge += `, error="invalid_token"`
	}
	w.Header().Set("WWW-Authenticate", challenge)
	edge.Reject(w, r, http.StatusUnauthorized, "unauthorized", "token_rejected")
}

// The form of a token, as internal/auth creates it.
const tokenPrefix = "nxw_"

var tokenEncoding = base64.RawURLEncoding.Strict()

func bearer(r *http.Request) []byte {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return nil
	}
	scheme, token, _ := strings.Cut(values[0], " ")
	encoded, ours := strings.CutPrefix(token, tokenPrefix)
	if !strings.EqualFold(scheme, "Bearer") || !ours {
		return nil
	}
	raw, err := tokenEncoding.DecodeString(encoded)
	if err != nil || len(raw) != 32 {
		return nil
	}
	return raw
}

func (s *service) identify(ctx context.Context, digest []byte) (user edge.User, prepare bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err = s.pool.QueryRow(ctx, "SELECT user_id::text, handle, can_prepare FROM app.agent_identity($1)", digest).Scan(&user.ID, &user.Handle, &prepare)
	return user, prepare, err
}

// outcome names the cause of a failure for the log.
func outcome(err error) string {
	var rejected *pgconn.PgError
	switch {
	case errors.Is(err, ErrUnsafe):
		return "agent_role_unsafe"
	case errors.Is(err, pgx.ErrNoRows):
		return "integrity_error"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &rejected) && rejected.Code == "57014":
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return "agent_store_error"
}

// record writes one line about a request that failed. Arguments, names, amounts
// and tokens never reach it.
func record(requestID, outcome string, status int) {
	slog.Warn("agent", "request_id", requestID, "route", Path, "outcome", outcome, "status", status)
}

// statusWriter notes the status and keeps the rule against caching, which the
// library would loosen.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.Header().Set("Cache-Control", "no-store")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
