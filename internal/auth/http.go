// nexxo-fp: e30412d5
package auth

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"nexxo.local/wallet/internal/edge"
)

var handlePattern = regexp.MustCompile("^[a-z0-9_]{3,20}$")

// Register mounts the authentication routes behind edge.Middleware.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/signup", s.signup)
	mux.HandleFunc("POST /v1/login", s.login)
	mux.HandleFunc("POST /v1/logout", s.logout)
	mux.HandleFunc("GET /v1/me", s.me)
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, edge.ErrUnauthorized):
		edge.Fail(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, errBusy):
		rateLimited(w, 1)
	default:
		edge.Fail(w, http.StatusServiceUnavailable, "unavailable")
	}
}

func rateLimited(w http.ResponseWriter, seconds int) {
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	edge.Fail(w, http.StatusTooManyRequests, "rate_limited")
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

func readCredentials(w http.ResponseWriter, r *http.Request, addresses *attemptLimiter, limit int) (credentials, bool) {
	// Only the immediate peer is trusted. A proxy needs explicit ingress configuration.
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		edge.Fail(w, 400, "invalid_request")
		return credentials{}, false
	}
	if delay := addresses.retryAfter(peer.Addr().Unmap().String(), limit, time.Now()); delay > 0 {
		rateLimited(w, delay)
		return credentials{}, false
	}
	var body credentials
	if !edge.StrictJSON(w, r, &body) {
		return credentials{}, false
	}
	if !handlePattern.MatchString(body.Handle) || body.Password == nil {
		edge.Fail(w, 400, "invalid_request")
		return credentials{}, false
	}
	return body, true
}

func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	body, ok := readCredentials(w, r, &s.loginAddresses, 30)
	if !ok {
		return
	}
	if delay := s.handles.retryAfter(body.Handle, 10, time.Now()); delay > 0 {
		rateLimited(w, delay)
		return
	}
	user, err := s.authenticate(r.Context(), body.Handle, *body.Password)
	if err != nil {
		fail(w, err)
		return
	}
	token, err := rotate(r.Context(), s.pool, s.sessionDigest(r), user.ID)
	if err != nil {
		fail(w, err)
		return
	}
	http.SetCookie(w, s.sessionCookie(token))
	identity(w, user)
}

func (s *Service) authenticate(ctx context.Context, handle, raw string) (edge.User, error) {
	var user edge.User
	var encoded string
	// Bound the returned record and release the pool connection before hashing.
	queryCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	err := s.pool.QueryRow(queryCtx, `
        SELECT id::text,handle,
               CASE WHEN octet_length(password_phc) = $2 THEN password_phc ELSE '' END
        FROM app.users WHERE handle = $1`, handle, len(dummyPHC)).Scan(&user.ID, &user.Handle, &encoded)
	cancel()
	missing := errors.Is(err, pgx.ErrNoRows)
	if missing {
		encoded = dummyPHC
	} else if err != nil {
		return edge.User{}, err
	}
	match, err := s.verifyPassword(ctx, raw, encoded)
	if err != nil {
		return edge.User{}, err
	}
	if missing || !match {
		return edge.User{}, edge.ErrUnauthorized
	}
	return user, nil
}

func (s *Service) me(w http.ResponseWriter, r *http.Request) {
	user, err := s.Resolve(r)
	if err != nil {
		fail(w, err)
		return
	}
	identity(w, user)
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if !edge.StrictJSON(w, r, &struct{}{}) {
		return
	}
	if err := s.revoke(r.Context(), s.sessionDigest(r)); err != nil {
		fail(w, err)
		return
	}
	http.SetCookie(w, s.sessionCookie(""))
	w.WriteHeader(http.StatusNoContent)
}
