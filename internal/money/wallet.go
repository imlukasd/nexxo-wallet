// nexxo-fp: bf87b863
package money

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"nexxo.local/wallet/internal/edge"
)

const pageSize = 20

type walletPage struct {
	Balance  string     `json:"balance"`
	Currency string     `json:"currency"`
	Items    []movement `json:"items"`
	Next     *string    `json:"next"`
}

type movement struct {
	ID           string    `json:"id"`
	Direction    string    `json:"direction"`
	Counterparty *string   `json:"counterparty"`
	Amount       string    `json:"amount"`
	RecordedAt   time.Time `json:"recordedAt"`
}

var errCursor = errors.New("invalid wallet cursor")

func (s service) wallet(w http.ResponseWriter, r *http.Request, user edge.User) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	values, present := query["before"]
	if err != nil || (present && (len(values) != 1 || !uuid.MatchString(values[0]))) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	page, err := s.readWallet(ctx, user.ID, query.Get("before"))
	switch {
	case errors.Is(err, errCursor):
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
	case err != nil:
		fail(w, r, err)
	default:
		edge.JSON(w, http.StatusOK, page)
	}
}

// The cursor, current balance and items must see the same committed snapshot.
func (s service) readWallet(ctx context.Context, actor, before string) (page walletPage, err error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return walletPage{}, err
	}
	defer rollback(tx, &err)
	var limit *int64
	if before != "" {
		err = tx.QueryRow(ctx, `SELECT seq FROM app.journal
            WHERE id=$1 AND (debit=$2 OR credit=$2)`, before, actor).Scan(&limit)
		if errors.Is(err, pgx.ErrNoRows) {
			return walletPage{}, errCursor
		}
		if err != nil {
			return walletPage{}, err
		}
	}

	// A valid seed references an existing account whose non-cash ID is
	// constrained to equal its owner. The runtime cannot read app.accounts.
	var opened bool
	err = tx.QueryRow(ctx, `
        SELECT (SELECT count(*)=1 AND bool_and(amount=1000000 AND debit='00000000-0000-0000-0000-000000000000')
                FROM app.journal WHERE kind='seed' AND credit=$1),
               (COALESCE(sum(amount) FILTER (WHERE side='credit'),0)
              - COALESCE(sum(amount) FILTER (WHERE side='debit'),0))::text
        FROM app.postings WHERE account_id=$1`, actor).Scan(&opened, &page.Balance)
	if err != nil {
		return walletPage{}, err
	}
	if !opened || strings.HasPrefix(page.Balance, "-") {
		return walletPage{}, errIntegrity
	}

	page.Currency = "VND"
	rows, err := tx.Query(ctx, `
        SELECT j.id::text,
               CASE WHEN j.kind='seed' THEN 'seed' WHEN j.debit=$1 THEN 'out' ELSE 'in' END,
               u.handle,j.amount::text,j.recorded_at
        FROM app.journal AS j
        LEFT JOIN app.users AS u ON u.id=CASE WHEN j.debit=$1 THEN j.credit ELSE j.debit END
        WHERE (j.debit=$1 OR j.credit=$1) AND ($2::bigint IS NULL OR j.seq<$2)
        ORDER BY j.seq DESC LIMIT $3`, actor, limit, pageSize+1)
	if err != nil {
		return walletPage{}, err
	}
	defer rows.Close()
	page.Items = make([]movement, 0, pageSize)
	for rows.Next() {
		if len(page.Items) == pageSize {
			page.Next = &page.Items[pageSize-1].ID
			break
		}
		var m movement
		if err = rows.Scan(&m.ID, &m.Direction, &m.Counterparty, &m.Amount, &m.RecordedAt); err != nil {
			return walletPage{}, err
		}
		if (m.Direction == "seed") != (m.Counterparty == nil) {
			return walletPage{}, errIntegrity
		}
		m.RecordedAt = m.RecordedAt.UTC()
		page.Items = append(page.Items, m)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return walletPage{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return walletPage{}, err
	}
	return page, nil
}
