// nexxo-fp: e30412d5
package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"nexxo.local/wallet/internal/edge"
)

var handlePattern = regexp.MustCompile("^[a-z0-9_]{3,20}$")

// Register mounts the authentication routes behind edge.Middleware.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/signup", s.signup)
	mux.HandleFunc("POST /v1/login", s.login)
	mux.HandleFunc("POST /v1/logout", s.logout)
	mux.HandleFunc("GET /v1/me", s.me)
	// The actor check matters here as well: a stale tab must not change the
	// password of whoever signed in since. There is no limit per user, because a
	// thief could use it up and keep the owner from ending the stolen session.
	guard := edge.Authorize(s.Resolve)
	mux.HandleFunc("POST /v1/password", guard(s.changePassword))
	mux.HandleFunc("POST /v1/logout-all", guard(s.logoutAll))
	// The page asks for these by itself, so that does not extend the session.
	look := edge.Authorize(func(r *http.Request) (edge.User, error) {
		current, err := s.session(r)
		return current.user, err
	})
	mux.HandleFunc("GET /v1/pin", look(s.pinState))
	mux.HandleFunc("POST /v1/pin", guard(s.setPIN))
	mux.HandleFunc("GET /v1/agent-tokens", look(s.agentTokens))
	mux.HandleFunc("POST /v1/agent-tokens", guard(s.createAgentToken))
	mux.HandleFunc("POST /v1/agent-tokens/revoke", guard(s.revokeAgentToken))
	mux.HandleFunc("GET /v1/agent-approval", look(s.reviewApproval))
	mux.HandleFunc("POST /v1/agent-approval", guard(s.approve))
	if s.AgentEndpoint != "" {
		// An assistant tries the address with the path of /mcp first.
		mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.protectedResource)
		mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.protectedResource)
		mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.authorizationServer)
	}
}

// fail maps an error to its response. Busy and storage branches are logged;
// a plain unauthorized result is logged by the caller only where it is an
// abuse signal (login), not for every anonymous /v1/me.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, edge.ErrUnauthorized):
		edge.Fail(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, errBusy):
		rateLimited(w, r, "busy", 1)
	default:
		outcome := "store_error"
		var dbErr *pgconn.PgError
		if errors.As(err, &dbErr) && dbErr.Code == edge.WritesStopped {
			outcome = "writes_stopped"
		} else if errors.Is(err, context.Canceled) {
			outcome = "canceled"
		}
		event(w, r, outcome, http.StatusServiceUnavailable)
		edge.Fail(w, http.StatusServiceUnavailable, "unavailable")
	}
}

func rateLimited(w http.ResponseWriter, r *http.Request, outcome string, seconds int) {
	event(w, r, outcome, http.StatusTooManyRequests)
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	edge.Fail(w, http.StatusTooManyRequests, "rate_limited")
}

// event records an auth failure with allowlisted fields only. Handles,
// addresses, credentials, cookies and bodies are never logged.
func event(w http.ResponseWriter, r *http.Request, outcome string, status int) {
	slog.Warn("auth",
		"request_id", w.Header().Get("X-Request-ID"),
		"route", r.URL.Path,
		"outcome", outcome,
		"status", status)
}

type identityResponse struct {
	User edge.User `json:"user"`
}

func identity(w http.ResponseWriter, user edge.User) {
	edge.JSON(w, http.StatusOK, identityResponse{user})
}

type credentials struct {
	Handle   string  `json:"handle"`
	Password *string `json:"password"`
}

// admitNetwork applies the per-network limit and returns the client network key
// used for login pair limits.
func (s *Service) admitNetwork(w http.ResponseWriter, r *http.Request, addresses *attemptLimiter, limit int) (string, bool) {
	resolve := edge.ClientAddr
	if s.RealIP {
		resolve = edge.RealIP
	}
	addr, err := resolve(r, s.TrustedProxies)
	if err != nil {
		// A deployment fault, not a client error. Counting it under the proxy
		// would silently put every client back under one limit.
		outcome := "client_address_unknown"
		if errors.Is(err, edge.ErrUntrustedPeer) {
			outcome = "untrusted_peer"
		}
		event(w, r, outcome, http.StatusServiceUnavailable)
		edge.Fail(w, http.StatusServiceUnavailable, "unavailable")
		return "", false
	}
	network := clientNetwork(addr)
	if delay := addresses.retryAfter(network, limit, time.Now()); delay > 0 {
		rateLimited(w, r, "rate_limited", delay)
		return "", false
	}
	return network, true
}

// readCredentials applies the per-network limit, then validates the body.
func (s *Service) readCredentials(w http.ResponseWriter, r *http.Request, addresses *attemptLimiter, limit int) (credentials, string, bool) {
	network, ok := s.admitNetwork(w, r, addresses, limit)
	if !ok {
		return credentials{}, "", false
	}
	var body credentials
	if !edge.StrictJSON(w, r, &body) {
		return credentials{}, "", false
	}
	if !handlePattern.MatchString(body.Handle) || body.Password == nil {
		edge.Fail(w, 400, "invalid_request")
		return credentials{}, "", false
	}
	return body, network, true
}

const (
	// Attempts per handle from one client network. Fewer than about 10 other
	// networks cannot exhaust the window of the network the owner signs in from.
	pairLimit = 10
	// Attempts per handle across all networks per one-minute fixed window:
	// up to 200 across a window boundary and about 144,000 a day. This is a
	// rate bound, not NIST's limit on consecutive failures.
	handleLimit = 100
)

func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	body, network, ok := s.readCredentials(w, r, &s.loginAddresses, 30)
	if !ok {
		return
	}
	pair, ok := s.reserveGuess(w, r, body.Handle, network)
	if !ok {
		return
	}
	user, version, err := s.authenticate(r.Context(), body.Handle, *body.Password)
	if errors.Is(err, edge.ErrUnauthorized) {
		event(w, r, "unauthorized", http.StatusUnauthorized)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	s.pairs.release(pair)
	s.handles.refund(body.Handle)
	token, err := rotate(r.Context(), s.pool, s.sessionDigest(r), user.ID, version)
	if err != nil {
		fail(w, r, err)
		return
	}
	http.SetCookie(w, s.sessionCookie(token))
	identity(w, user)
}

// authenticate reads the hash and its version together. Whoever acts on the
// result passes the version on, so a password change in between is noticed.
func (s *Service) authenticate(ctx context.Context, handle, raw string) (edge.User, int, error) {
	var user edge.User
	var encoded string
	var version int
	// Bound the returned record and release the pool connection before hashing.
	queryCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	err := s.pool.QueryRow(queryCtx, `
        SELECT id::text,handle,
               CASE WHEN octet_length(password_phc) = $2 THEN password_phc ELSE '' END, auth_version
        FROM app.users WHERE handle = $1`, handle, len(dummyPHC)).Scan(&user.ID, &user.Handle, &encoded, &version)
	cancel()
	missing := errors.Is(err, pgx.ErrNoRows)
	if missing {
		encoded = dummyPHC
	} else if err != nil {
		return edge.User{}, 0, err
	}
	match, err := s.verifyPassword(ctx, raw, encoded)
	if err != nil {
		return edge.User{}, 0, err
	}
	if missing || !match {
		return edge.User{}, 0, edge.ErrUnauthorized
	}
	return user, version, nil
}

func (s *Service) me(w http.ResponseWriter, r *http.Request) {
	current, err := s.session(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	// Reading this does not extend the session, so a page can ask at any time.
	w.Header().Set("X-Session-Seconds", strconv.Itoa(current.seconds))
	identity(w, current.user)
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if !edge.StrictJSON(w, r, &struct{}{}) {
		return
	}
	if err := s.revoke(r.Context(), s.sessionDigest(r)); err != nil {
		fail(w, r, err)
		return
	}
	http.SetCookie(w, s.sessionCookie(""))
	w.WriteHeader(http.StatusNoContent)
}
