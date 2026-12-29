// nexxo-fp: bf87b863
package money

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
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
	// The first page starts above every entry. A separate "no cursor" condition
	// would stop PostgreSQL from seeking to the cursor in a shared plan.
	limit := int64(math.MaxInt64)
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
	var balance *string
	err = tx.QueryRow(ctx, `
        SELECT (SELECT count(*)=1 AND bool_and(amount=1000000 AND debit='00000000-0000-0000-0000-000000000000')
                FROM app.journal WHERE kind='seed' AND credit=$1),
               (SELECT balance::text FROM app.wallets WHERE id=$1)`, actor).Scan(&opened, &balance)
	if err != nil {
		return walletPage{}, err
	}
	if !opened || balance == nil {
		return walletPage{}, errIntegrity
	}

	page.Balance, page.Currency = *balance, "VND"
	// Each branch walks its own (wallet, seq DESC) index and stops after one
	// page. A single OR condition reads the wallet's or the table's history
	// instead. An entry never has the same wallet on both sides, so no row repeats.
	// Keep "= ANY" and the wallet in ORDER BY. With "=" PostgreSQL may walk the
	// index on seq alone, through everybody's entries, to reach an idle wallet.
	rows, err := tx.Query(ctx, `
        SELECT j.id::text,
               CASE WHEN j.kind='seed' THEN 'seed' WHEN j.debit=$1 THEN 'out' ELSE 'in' END,
               u.handle,j.amount::text,j.recorded_at
        FROM (
            (SELECT id,seq,kind,debit,credit,amount,recorded_at FROM app.journal
             WHERE debit=ANY(ARRAY[$1::uuid]) AND seq<$2 ORDER BY debit,seq DESC LIMIT $3)
            UNION ALL
            (SELECT id,seq,kind,debit,credit,amount,recorded_at FROM app.journal
             WHERE credit=ANY(ARRAY[$1::uuid]) AND seq<$2 ORDER BY credit,seq DESC LIMIT $3)
        ) AS j
        LEFT JOIN app.users AS u ON u.id=CASE WHEN j.debit=$1 THEN j.credit ELSE j.debit END
        ORDER BY j.seq DESC LIMIT $3`, actor, limit, pageSize+1)
	if err != nil {
		return walletPage{}, err
	}
	if page.Items, page.Next, err = readMovements(rows); err != nil {
		return walletPage{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return walletPage{}, err
	}
	return page, nil
}

// readMovements takes one page from rows that hold one entry more if there is
// another page.
func readMovements(rows pgx.Rows) (items []movement, next *string, err error) {
	defer rows.Close()
	items = make([]movement, 0, pageSize)
	for rows.Next() {
		if len(items) == pageSize {
			next = &items[pageSize-1].ID
			break
		}
		var m movement
		if err = rows.Scan(&m.ID, &m.Direction, &m.Counterparty, &m.Amount, &m.RecordedAt); err != nil {
			return nil, nil, err
		}
		if (m.Direction == "seed") != (m.Counterparty == nil) {
			return nil, nil, errIntegrity
		}
		m.RecordedAt = m.RecordedAt.UTC()
		items = append(items, m)
	}
	rows.Close()
	return items, next, rows.Err()
}
