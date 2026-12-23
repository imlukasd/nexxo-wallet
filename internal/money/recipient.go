// nexxo-fp: 7d339a05
package money

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"nexxo.local/wallet/internal/edge"
)

type knownRecipient struct {
	Handle     string `json:"handle"`
	Since      string `json:"since"`
	PaidBefore bool   `json:"paidBefore"`
}

// recipient helps the sender notice a typing error or a new recipient before
// paying. It is only a hint: the transfer resolves the handle again. Everyone
// can see the month a wallet was opened, but not the day. The handle comes in a
// header, because proxies often log the URL.
func (s service) recipient(w http.ResponseWriter, r *http.Request, user edge.User) {
	names := r.Header.Values("X-Recipient")
	if len(names) != 1 || !handle.MatchString(names[0]) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	found := knownRecipient{Handle: names[0]}
	var since *string
	err := s.pool.QueryRow(ctx, `
        SELECT to_char(j.recorded_at AT TIME ZONE 'UTC', 'YYYY-MM'),
               EXISTS (SELECT FROM app.journal WHERE debit = $2 AND credit = u.id)
        FROM app.users AS u LEFT JOIN app.journal AS j ON j.kind = 'seed' AND j.credit = u.id
        WHERE u.handle = $1`, names[0], user.ID).Scan(&since, &found.PaidBefore)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		edge.Fail(w, http.StatusNotFound, "recipient_not_found")
	case err != nil:
		fail(w, r, err)
	case since == nil:
		// A wallet without its opening credit is damage, not an unknown handle.
		fail(w, r, errIntegrity)
	default:
		found.Since = *since
		edge.JSON(w, http.StatusOK, found)
	}
}
