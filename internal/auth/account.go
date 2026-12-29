// nexxo-fp: 00655a4d
package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"nexxo.local/wallet/internal/edge"
)

type passwordChange struct {
	Current  *string `json:"current"`
	Password *string `json:"password"`
}

// changePassword asks for the current password, so a stolen session alone
// cannot take over the account. It ends every other session.
func (s *Service) changePassword(w http.ResponseWriter, r *http.Request, user edge.User) {
	network, ok := s.admitNetwork(w, r, &s.loginAddresses, 30)
	if !ok {
		return
	}
	var body passwordChange
	if !edge.StrictJSON(w, r, &body) {
		return
	}
	if body.Current == nil || body.Password == nil {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	next, valid := normalizeNewPassword(*body.Password)
	if !valid || next == passwordNFC(*body.Current) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	version, ok := s.confirmPassword(w, r, user.Handle, network, *body.Current)
	if !ok {
		return
	}
	phc, err := s.hashPassword(r.Context(), next)
	if err != nil {
		fail(w, r, err)
		return
	}
	token, digest := newSessionToken()
	if err = s.endSessions(r, "SELECT app.change_password($1,$2,$3,$4)", version, phc, digest[:]); err != nil {
		fail(w, r, err)
		return
	}
	done(w, r, "password_changed", http.StatusNoContent)
	http.SetCookie(w, s.sessionCookie(token))
	w.WriteHeader(http.StatusNoContent)
}

// confirmPassword checks the password of a signed-in user again. A guess here
// counts like a guess at sign-in. On false the response is complete.
func (s *Service) confirmPassword(w http.ResponseWriter, r *http.Request, handle, network, password string) (int, bool) {
	pair, ok := s.reserveGuess(w, r, handle, network)
	if !ok {
		return 0, false
	}
	_, version, err := s.authenticate(r.Context(), handle, password)
	if errors.Is(err, edge.ErrUnauthorized) {
		event(w, r, "wrong_password", http.StatusUnprocessableEntity)
		edge.Fail(w, http.StatusUnprocessableEntity, "wrong_password")
		return 0, false
	}
	if err != nil {
		fail(w, r, err)
		return 0, false
	}
	s.pairs.release(pair)
	s.handles.refund(handle)
	return version, true
}

func (s *Service) logoutAll(w http.ResponseWriter, r *http.Request, _ edge.User) {
	if !edge.StrictJSON(w, r, &struct{}{}) {
		return
	}
	current, err := s.session(r)
	if err == nil {
		err = s.endSessions(r, "SELECT app.end_sessions($1,$2)", current.version)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	done(w, r, "sessions_ended", http.StatusNoContent)
	http.SetCookie(w, s.sessionCookie(""))
	w.WriteHeader(http.StatusNoContent)
}

// endSessions runs a function of migration 007, 009, 013 or 016. Each is a single atomic
// statement that refuses a session or version that is no longer current.
func (s *Service) endSessions(r *http.Request, sql string, args ...any) error {
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	var changed bool
	err := s.pool.QueryRow(ctx, sql, append([]any{s.sessionDigest(r)}, args...)...).Scan(&changed)
	if err == nil && !changed {
		return edge.ErrUnauthorized
	}
	return err
}

// done records a completed security change without naming the user.
func done(w http.ResponseWriter, r *http.Request, outcome string, status int) {
	slog.Info("auth", "request_id", w.Header().Get("X-Request-ID"), "route", r.URL.Path,
		"outcome", outcome, "status", status)
}

// reserveGuess counts one password attempt before hashing, so concurrent
// guesses cannot overshoot. Success gives attempts back, and a rejection by the
// per-handle limit returns the per-network attempt it reserved.
func (s *Service) reserveGuess(w http.ResponseWriter, r *http.Request, handle, network string) (string, bool) {
	now := time.Now()
	pair := handle + "\x00" + network
	if delay := s.pairs.retryAfter(pair, pairLimit, now); delay > 0 {
		rateLimited(w, r, "rate_limited", delay)
		return "", false
	}
	if delay := s.handles.retryAfter(handle, handleLimit, now); delay > 0 {
		s.pairs.refund(pair)
		rateLimited(w, r, "rate_limited", delay)
		return "", false
	}
	return pair, true
}
