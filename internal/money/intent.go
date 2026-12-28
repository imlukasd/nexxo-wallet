// nexxo-fp: b842a42c
package money

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"nexxo.local/wallet/internal/edge"
)

// An intent is a transfer that an assistant prepared. This file only shows and
// dismisses intents. Paying one goes through the same two routes as any other
// transfer, with the key of the intent.
type preparedIntent struct {
	ID             string         `json:"id"`
	Key            *string        `json:"key"` // only while it can still pay
	State          string         `json:"state"`
	Reason         *string        `json:"reason"`
	PreparedBy     string         `json:"preparedBy"`
	Total          string         `json:"total"`
	Currency       string         `json:"currency"`
	Lines          []preparedLine `json:"lines"`
	TransactionIDs []string       `json:"transactionIds"`
	CreatedAt      time.Time      `json:"createdAt"`
	ExpiresAt      time.Time      `json:"expiresAt"`
}

type preparedLine struct {
	To         string     `json:"to"`
	Amount     string     `json:"amount"`
	LastPaidAt *time.Time `json:"lastPaidAt"`
}

// claim ties a payment to the intent of its key, if there is one. It must run in
// the transaction of the payment. A claim that commits first would let the user
// dismiss an intent that is paid a moment later.
func claim(ctx context.Context, tx pgx.Tx, actor, key string, targets []string, amounts []int64) error {
	_, err := tx.Exec(ctx, "SELECT app.claim_intent($1,$2,$3,$4)", actor, key, targets, amounts)
	switch sqlState(err) {
	case "IT001":
		return edge.IntentClosed
	case "IT002":
		return errKeyReused
	}
	return err
}

const intentColumns = `SELECT id::text, k::text, state, reason, prepared_by, total::text, transaction_ids::text[],
    created_at, expires_at, targets, amounts, last_paid_at FROM app.wallet_intents `

func scanIntent(row pgx.CollectableRow) (preparedIntent, error) {
	i := preparedIntent{Currency: "VND"}
	var targets []string
	var amounts []int64
	var paid []*time.Time
	err := row.Scan(&i.ID, &i.Key, &i.State, &i.Reason, &i.PreparedBy, &i.Total, &i.TransactionIDs,
		&i.CreatedAt, &i.ExpiresAt, &targets, &amounts, &paid)
	if err != nil {
		return i, err
	}
	if len(targets) == 0 || len(amounts) != len(targets) || len(paid) != len(targets) {
		return i, errors.New("incomplete intent")
	}
	i.CreatedAt, i.ExpiresAt = i.CreatedAt.UTC(), i.ExpiresAt.UTC()
	for n, to := range targets {
		if paid[n] != nil {
			*paid[n] = paid[n].UTC()
		}
		i.Lines = append(i.Lines, preparedLine{to, strconv.FormatInt(amounts[n], 10), paid[n]})
	}
	return i, nil
}

// intents lists what waits for this user. now() lets the index skip old ones,
// and the state then decides with the exact time.
func (s service) intents(w http.ResponseWriter, r *http.Request, user edge.User) {
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	rows, _ := s.pool.Query(ctx, intentColumns+`WHERE owner=$1 AND expires_at > now() AND state='awaiting'
        ORDER BY created_at, id`, user.ID)
	items, err := pgx.CollectRows(rows, scanIntent)
	if err != nil {
		fail(w, r, err)
		return
	}
	edge.JSON(w, http.StatusOK, struct {
		Items []preparedIntent `json:"items"`
	}{items})
}

func (s service) intent(w http.ResponseWriter, r *http.Request, user edge.User) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["id"]) != 1 || !uuid.MatchString(query.Get("id")) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	read := func() (preparedIntent, error) {
		rows, _ := s.pool.Query(ctx, intentColumns+"WHERE owner=$1 AND id=$2", user.ID, query.Get("id"))
		return pgx.CollectExactlyOneRow(rows, scanIntent)
	}
	found, err := read()
	if err == nil && found.State == "expired" {
		// A payment that began in time can still be running. Dismissing waits for
		// it and changes nothing on an intent whose time is over.
		if _, err = s.pool.Exec(ctx, "SELECT app.dismiss_intent($1,$2)", user.ID, found.ID); err == nil {
			found, err = read()
		}
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		edge.Fail(w, http.StatusNotFound, "intent_not_found")
	case err != nil:
		fail(w, r, err)
	default:
		edge.JSON(w, http.StatusOK, found)
	}
}

// dismiss answers with the state after it. That is "posted" if the payment was
// faster.
func (s service) dismiss(w http.ResponseWriter, r *http.Request, user edge.User) {
	var body struct {
		ID string `json:"id"`
	}
	if !edge.StrictJSON(w, r, &body) {
		return
	}
	if !uuid.MatchString(body.ID) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	var state *string
	err := s.pool.QueryRow(ctx, "SELECT app.dismiss_intent($1,$2)", user.ID, body.ID).Scan(&state)
	switch {
	case err != nil:
		fail(w, r, err)
	case state == nil:
		edge.Fail(w, http.StatusNotFound, "intent_not_found")
	default:
		edge.JSON(w, http.StatusOK, struct {
			State string `json:"state"`
		}{*state})
	}
}
