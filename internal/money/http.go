// nexxo-fp: b234a0d2
// Package money exposes authenticated transfers and owner-scoped ledger reads.
package money

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"nexxo.local/wallet/internal/edge"
)

const storeTimeout = 3 * time.Second

var (
	intentKey    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	uuid         = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	handle       = regexp.MustCompile(`^[a-z0-9_]{3,20}$`)
	amountVND    = regexp.MustCompile(`^([1-9][0-9]{0,5}|1000000)$`)
	errIntegrity = errors.New("inconsistent wallet data")
)

type service struct{ pool *pgxpool.Pool }

// Register uses the same session guard and per-actor send budget for all routes.
func Register(mux *http.ServeMux, pool *pgxpool.Pool, guard edge.Guard, _ edge.Approve) {
	s := service{pool: pool}
	mux.HandleFunc("POST /v1/transfers", guard(s.transfer))
	mux.HandleFunc("GET /v1/receipt", guard(s.receipt))
	mux.HandleFunc("GET /v1/wallet", guard(s.wallet))
	mux.HandleFunc("GET /v1/recipient", guard(edge.Limit(30, s.recipient)))
}

func readKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !intentKey.MatchString(keys[0]) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return "", false
	}
	return keys[0], true
}

// fail logs the cause of a storage failure. An uncertain commit wins over every
// other cause: it is the only 503 after which the money may have moved.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	integrity := errors.Is(err, errIntegrity) || sqlState(err) == "XX001"
	switch {
	case errors.Is(err, errUncertain):
		if integrity {
			edge.Alarm(w, r)
		}
		edge.Reject(w, r, http.StatusServiceUnavailable, "unavailable", "commit_uncertain")
	case integrity:
		edge.Reject(w, r, http.StatusInternalServerError, "internal", "integrity_error")
	case sqlState(err) == edge.WritesStopped:
		edge.Reject(w, r, http.StatusServiceUnavailable, "unavailable", "writes_stopped")
	case errors.Is(err, context.Canceled):
		edge.Reject(w, r, http.StatusServiceUnavailable, "unavailable", "canceled")
	default:
		edge.Reject(w, r, http.StatusServiceUnavailable, "unavailable", "store_error")
	}
}

func (s service) transfer(w http.ResponseWriter, r *http.Request, user edge.User) {
	key, ok := readKey(w, r)
	if !ok {
		return
	}
	var body struct {
		To     string  `json:"to"`
		Amount string  `json:"amount"`
		PIN    *string `json:"pin"`
	}
	if !edge.StrictJSON(w, r, &body) {
		return
	}
	if !handle.MatchString(body.To) || !amountVND.MatchString(body.Amount) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	amount, err := strconv.ParseInt(body.Amount, 10, 64)
	if err != nil {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	result, err := s.send(r.Context(), payment{actor: user.ID, key: key, to: body.To, amount: amount})
	switch {
	case errors.Is(err, errKeyReused):
		edge.Fail(w, http.StatusConflict, "key_reused")
	case err != nil:
		fail(w, r, err)
	case result.Outcome == "posted":
		edge.JSON(w, http.StatusCreated, result)
	default:
		edge.JSON(w, http.StatusUnprocessableEntity, result)
	}
}
