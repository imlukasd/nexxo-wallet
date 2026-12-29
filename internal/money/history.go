// nexxo-fp: 6d841b98
package money

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"nexxo.local/wallet/internal/edge"
)

const (
	// 32 days or 24 hours need 33 edges at most, also when the clocks change.
	maxEdges = 33
	maxSpan  = 400 * 24 * time.Hour
)

var unixSecond = regexp.MustCompile(`^(0|[1-9][0-9]{0,9})$`)

// always is later than every entry.
var always = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

type activityPage struct {
	Items []movement `json:"items"`
	Next  *string    `json:"next"`
}

// span is what one request asks for. The browser knows the calendar of its user,
// so it sends moments and the server never guesses a time zone.
type span struct {
	from, to          time.Time
	direction, before string
}

func moment(value string) (time.Time, bool) {
	if !unixSecond.MatchString(value) {
		return time.Time{}, false
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	return time.Unix(seconds, 0), err == nil
}

// readSpan refuses unknown and repeated names. A filter that is silently
// ignored would show the wrong entries as the right ones.
func readSpan(raw string) (s span, ok bool) {
	query, err := url.ParseQuery(raw)
	s.to = always
	ok = err == nil
	for name, values := range query {
		valid := len(values) == 1
		switch name {
		case "from":
			s.from, ok = moment(values[0])
		case "to":
			s.to, ok = moment(values[0])
		case "direction":
			s.direction = values[0]
			ok = s.direction == "in" || s.direction == "out"
		case "before":
			s.before = values[0]
			ok = uuid.MatchString(s.before)
		default:
			ok = false
		}
		if !ok || !valid {
			return span{}, false
		}
	}
	return s, ok && s.from.Before(s.to)
}

func (s service) activity(w http.ResponseWriter, r *http.Request, user edge.User) {
	wanted, ok := readSpan(r.URL.RawQuery)
	if !ok {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	page, err := s.readActivity(ctx, user.ID, wanted)
	switch {
	case errors.Is(err, errCursor):
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
	case err != nil:
		fail(w, r, err)
	default:
		edge.JSON(w, http.StatusOK, page)
	}
}

// readActivity orders by time and then by ledger order, because it selects by
// time. Each branch walks its own (wallet, recorded_at, seq) index of migration
// 013 from the end of the range or the cursor and stops after one page.
func (s service) readActivity(ctx context.Context, actor string, wanted span) (activityPage, error) {
	last, lastSeq := wanted.to, int64(0)
	if wanted.before != "" {
		err := s.pool.QueryRow(ctx, `SELECT recorded_at, seq FROM app.journal
            WHERE id=$1 AND (debit=$2 OR credit=$2)`, wanted.before, actor).Scan(&last, &lastSeq)
		if errors.Is(err, pgx.ErrNoRows) {
			return activityPage{}, errCursor
		}
		if err != nil {
			return activityPage{}, err
		}
	}
	rows, err := s.pool.Query(ctx, `
        SELECT j.id::text,
               CASE WHEN j.kind='seed' THEN 'seed' WHEN j.debit=$1 THEN 'out' ELSE 'in' END,
               u.handle,j.amount::text,j.recorded_at
        FROM (
            (SELECT id,seq,kind,debit,credit,amount,recorded_at FROM app.journal
             WHERE $6<>'in' AND debit=$1 AND recorded_at>=$2 AND recorded_at<$3 AND (recorded_at,seq)<($4,$5)
             ORDER BY recorded_at DESC,seq DESC LIMIT $7)
            UNION ALL
            (SELECT id,seq,kind,debit,credit,amount,recorded_at FROM app.journal
             WHERE $6<>'out' AND credit=$1 AND recorded_at>=$2 AND recorded_at<$3 AND (recorded_at,seq)<($4,$5)
                 AND (kind<>'seed' OR $6='')
             ORDER BY recorded_at DESC,seq DESC LIMIT $7)
        ) AS j
        LEFT JOIN app.users AS u ON u.id=CASE WHEN j.debit=$1 THEN j.credit ELSE j.debit END
        ORDER BY j.recorded_at DESC,j.seq DESC LIMIT $7`,
		actor, wanted.from, wanted.to, last, lastSeq, wanted.direction, pageSize+1)
	if err != nil {
		return activityPage{}, err
	}
	items, next, err := readMovements(rows)
	return activityPage{items, next}, err
}

type period struct {
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`
	Sent          string    `json:"sent"`
	Received      string    `json:"received"`
	OpeningCredit string    `json:"openingCredit"`
	Count         int64     `json:"count"`
	Balance       string    `json:"balance"`
}

type balancePage struct {
	Currency string   `json:"currency"`
	Opening  string   `json:"opening"`
	Periods  []period `json:"periods"`
}

func readEdges(raw string) ([]time.Time, bool) {
	query, err := url.ParseQuery(raw)
	if err != nil || len(query) != 1 || len(query["edges"]) != 1 {
		return nil, false
	}
	parts := strings.Split(query["edges"][0], ",")
	if len(parts) < 2 || len(parts) > maxEdges {
		return nil, false
	}
	edges := make([]time.Time, len(parts))
	for i, part := range parts {
		at, ok := moment(part)
		if !ok || (i > 0 && !at.After(edges[i-1])) {
			return nil, false
		}
		edges[i] = at
	}
	return edges, edges[len(edges)-1].Sub(edges[0]) <= maxSpan
}

func (s service) balances(w http.ResponseWriter, r *http.Request, user edge.User) {
	edges, ok := readEdges(r.URL.RawQuery)
	if !ok {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	page, err := s.readBalances(ctx, user.ID, edges)
	if err != nil {
		fail(w, r, err)
		return
	}
	edge.JSON(w, http.StatusOK, page)
}

// readBalances undoes everything that happened since an edge, starting from the
// stored balance. One statement sees one snapshot, so the figures always add up.
// It reads every entry since the first edge. If that takes longer than the time
// limit, the answer is an error and never a part of the sum.
func (s service) readBalances(ctx context.Context, actor string, edges []time.Time) (balancePage, error) {
	rows, err := s.pool.Query(ctx, `
        WITH moved AS (
            SELECT recorded_at,'out' AS side,amount FROM app.journal WHERE debit=$1 AND recorded_at>=$3
            UNION ALL
            SELECT recorded_at,CASE kind WHEN 'seed' THEN 'seed' ELSE 'in' END,amount FROM app.journal
            WHERE credit=$1 AND recorded_at>=$3
        ), sums AS (
            SELECT width_bucket(recorded_at,$2::timestamptz[]) AS period,
                COALESCE(sum(amount) FILTER (WHERE side='out'),0)::bigint AS sent,
                COALESCE(sum(amount) FILTER (WHERE side='in'),0)::bigint AS received,
                COALESCE(sum(amount) FILTER (WHERE side='seed'),0)::bigint AS opened,
                count(*) AS entries
            FROM moved GROUP BY 1
        )
        SELECT w.balance,COALESCE(s.period,0),COALESCE(s.sent,0),COALESCE(s.received,0),COALESCE(s.opened,0),COALESCE(s.entries,0)
        FROM app.wallets AS w LEFT JOIN sums AS s ON true WHERE w.id=$1`, actor, edges, edges[0])
	if err != nil {
		return balancePage{}, err
	}
	type sum struct{ sent, received, opened, entries int64 }
	// The last one is everything after the last edge.
	sums := make([]sum, len(edges))
	var balance int64
	var at int
	var found sum
	tag, err := pgx.ForEachRow(rows, []any{&balance, &at, &found.sent, &found.received, &found.opened, &found.entries}, func() error {
		if at > 0 {
			sums[at-1] = found
		}
		return nil
	})
	if err != nil {
		return balancePage{}, err
	}
	if tag.RowsAffected() == 0 {
		return balancePage{}, errIntegrity
	}
	digits := func(n int64) string { return strconv.FormatInt(n, 10) }
	page := balancePage{Currency: "VND", Periods: make([]period, len(edges)-1)}
	for i := len(edges) - 1; i >= 0; i-- {
		if i < len(page.Periods) {
			page.Periods[i] = period{edges[i].UTC(), edges[i+1].UTC(), digits(sums[i].sent), digits(sums[i].received),
				digits(sums[i].opened), sums[i].entries, digits(balance)}
		}
		balance += sums[i].sent - sums[i].received - sums[i].opened
	}
	page.Opening = digits(balance)
	return page, nil
}
