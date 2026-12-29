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

const (
	storeTimeout = 3 * time.Second
	// For each of the two reads that take a range of time.
	readsPerMinute = 60
)

var (
	intentKey    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	uuid         = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	handle       = regexp.MustCompile(`^[a-z0-9_]{3,20}$`)
	pinDigits    = regexp.MustCompile(`^[0-9]{6}$`)
	amountVND    = regexp.MustCompile(`^([1-9][0-9]{0,5}|1000000)$`)
	errIntegrity = errors.New("inconsistent wallet data")
	errTooSmall  = errors.New("new payment below the minimum")
)

type service struct {
	pool    *pgxpool.Pool
	approve edge.Approve
	lines   edge.Spend
}

// Register uses the same session guard and per-actor send budget for all routes.
func Register(mux *http.ServeMux, pool *pgxpool.Pool, guard edge.Guard, approve edge.Approve) {
	s := service{pool, approve, edge.Budget(linesPerMinute)}
	mux.HandleFunc("POST /v1/transfers", guard(s.transfer))
	mux.HandleFunc("GET /v1/receipt", guard(s.receipt))
	mux.HandleFunc("POST /v1/batches", guard(s.batch))
	mux.HandleFunc("GET /v1/batch-receipt", guard(s.batchReceipt))
	mux.HandleFunc("GET /v1/intents", guard(s.intents))
	mux.HandleFunc("GET /v1/intent", guard(s.intent))
	mux.HandleFunc("POST /v1/intents/dismiss", guard(s.dismiss))
	mux.HandleFunc("GET /v1/wallet", guard(s.wallet))
	mux.HandleFunc("GET /v1/activity", guard(edge.Limit(readsPerMinute, s.activity)))
	mux.HandleFunc("GET /v1/balances", guard(edge.Limit(readsPerMinute, s.balances)))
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
	refusal, refused := errors.AsType[edge.Refusal](err)
	switch {
	case errors.Is(err, errTooSmall):
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
	case refused:
		edge.Reject(w, r, http.StatusForbidden, string(refusal), string(refusal))
	case errors.Is(err, edge.ErrBusy):
		w.Header().Set("Retry-After", "1")
		edge.Reject(w, r, http.StatusTooManyRequests, "rate_limited", "busy")
	case errors.Is(err, errUncertain):
		if integrity {
			edge.Alarm(w, r)
		}
		edge.Reject(w, r, http.StatusServiceUnavailable, "unavailable", "commit_uncertain")
	case integrity:
		edge.Reject(w, r, http.StatusInternalServerError, "internal", "integrity_error")
	case sqlState(err) == "PN001":
		// The PIN was replaced after its check. The transaction was rolled back.
		edge.Reject(w, r, http.StatusForbidden, string(edge.PINRequired), "pin_changed")
	case sqlState(err) == "IT003":
		// A route sent the key of an intent without claiming it. The ledger refused.
		edge.Reject(w, r, http.StatusServiceUnavailable, "unavailable", "intent_not_claimed")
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
	if !handle.MatchString(body.To) || !amountVND.MatchString(body.Amount) ||
		(body.PIN != nil && !pinDigits.MatchString(*body.PIN)) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	amount, err := strconv.ParseInt(body.Amount, 10, 64)
	if err != nil {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	p := payment{actor: user.ID, key: key, to: body.To, amount: amount}
	if p.pinVersion, err = s.approved(w, r, user, key, amount, body.PIN); err != nil {
		fail(w, r, err)
		return
	}
	result, err := s.send(r.Context(), p, func() { edge.Note(w, r, "deadlock_retried") })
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
