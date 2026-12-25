// nexxo-fp: 50f7d906
// Command measure compares payments to one wallet with and without shards. It
// runs the real transfer route without PIN hashing, which would hide the lock.
// Run it through test/hot/measure.sh. It asserts no speed, only a right ledger.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"nexxo.local/wallet/internal/edge"
	"nexxo.local/wallet/internal/money"
)

const (
	most   = 64
	warmUp = 300 * time.Millisecond
	window = 1500 * time.Millisecond
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func newKey() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type bench struct {
	db  *pgx.Conn
	mux *http.ServeMux
	ids map[string]string
}

func (b *bench) pay(from, to string, amount int64) int {
	body := strings.NewReader(fmt.Sprintf(`{"to":"%s","amount":"%d","pin":"482915"}`, to, amount))
	r := httptest.NewRequest("POST", "/v1/transfers", body)
	r.Header.Set("X-Actor-ID", b.ids[from])
	r.Header.Set("Idempotency-Key", newKey())
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r)
	return w.Code
}

// load lets n people pay 1 VND again and again until the context ends.
func (b *bench) load(ctx context.Context, n int, to func(int) string) (codes map[int]int, times []time.Duration) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	codes = map[int]int{}
	begin := time.Now().Add(warmUp)
	for i := range n {
		wg.Go(func() {
			own := map[int]int{}
			var spent []time.Duration
			for ctx.Err() == nil {
				start := time.Now()
				code := b.pay("payer"+strconv.Itoa(i), to(i), 1)
				if start.After(begin) {
					own[code]++
					spent = append(spent, time.Since(start))
				}
			}
			mu.Lock()
			defer mu.Unlock()
			for code, count := range own {
				codes[code] += count
			}
			times = append(times, spent...)
		})
	}
	wg.Wait()
	return codes, times
}

func quantiles(times []time.Duration) string {
	if len(times) == 0 {
		return "none"
	}
	slices.Sort(times)
	ms := func(q float64) float64 { return float64(times[int(q*float64(len(times)-1))].Microseconds()) / 1000 }
	return fmt.Sprintf("p50 %.1f ms, p95 %.1f ms, max %.1f ms", ms(.5), ms(.95), ms(1))
}

func errorsIn(codes map[int]int) string {
	codes = maps.Clone(codes)
	delete(codes, http.StatusCreated)
	if len(codes) == 0 {
		return ""
	}
	return fmt.Sprintf(", other answers %v", codes)
}

// payouts pays one VND more than the wallet row holds, so each has to empty the
// shards while many people pay in.
func (b *bench) payouts(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*window)
	defer cancel()
	done := make(chan map[int]int)
	go func() {
		codes, _ := b.load(ctx, most, func(int) string { return name })
		done <- codes
	}()
	time.Sleep(warmUp)
	var times []time.Duration
	codes := map[int]int{}
	for ctx.Err() == nil {
		var row int64
		must(b.db.QueryRow(context.Background(), "SELECT balance FROM app.accounts WHERE id=$1", b.ids[name]).Scan(&row))
		amount := min(row+1, 1000000)
		if name == "ordinary" {
			amount = 1 // It has no shards to empty.
		}
		start := time.Now()
		code := b.pay(name, "sink", amount)
		codes[code]++
		if code == http.StatusCreated {
			times = append(times, time.Since(start))
		}
	}
	in := <-done
	fmt.Printf("payout  %-9s %4d paid out, %s%s; %d paid in%s\n", name, len(times), quantiles(times), errorsIn(codes), in[201], errorsIn(in))
}

func main() {
	if os.Getenv("HOT_DISPOSABLE_PG") != "1" {
		log.Fatal("run sh test/hot/measure.sh")
	}
	rounds, err := strconv.Atoi(os.Args[1])
	must(err)
	ctx := context.Background()
	const socket = "host=/tmp sslmode=disable dbname=hot_base user="
	db, err := pgx.Connect(ctx, socket+"postgres")
	must(err)
	pool, err := pgxpool.New(ctx, socket+"wallet_app pool_max_conns=70 pool_min_conns=70")
	must(err)
	b := &bench{db: db, mux: http.NewServeMux(), ids: map[string]string{}}
	guard := func(next edge.Endpoint) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, edge.User{ID: r.Header.Get("X-Actor-ID")}) }
	}
	approve := func(http.ResponseWriter, *http.Request, string, string) (int, error) { return 1, nil }
	money.Register(b.mux, pool, guard, approve)

	_, err = db.Exec(ctx, `INSERT INTO app.users(handle,password_phc) SELECT name,'synthetic' FROM unnest(ARRAY['ordinary','shards16','shards64','sink']
        || ARRAY(SELECT 'payer'||g FROM generate_series(0,63) g) || ARRAY(SELECT 'own'||g FROM generate_series(0,63) g)) name`)
	must(err)
	_, err = db.Exec(ctx, "INSERT INTO app.transfer_pins(user_id,pin_phc,version,tries) SELECT id,'synthetic',1,0 FROM app.users")
	must(err)
	rows, err := db.Query(ctx, "SELECT handle,id::text FROM app.users")
	must(err)
	var name, id string
	_, err = pgx.ForEachRow(rows, []any{&name, &id}, func() error { b.ids[name] = id; return nil })
	must(err)
	_, err = db.Exec(ctx, "SELECT app.mark_busy($1,16),app.mark_busy($2,64)", b.ids["shards16"], b.ids["shards64"])
	must(err)

	targets := []string{"ordinary", "shards16", "shards64", "own"}
	for round := range rounds {
		for _, n := range []int{4, 16, most} {
			for i := range targets {
				// Another order in each round, so no target always comes first.
				target := targets[(i+round)%len(targets)]
				to := func(int) string { return target }
				if target == "own" {
					to = func(i int) string { return "own" + strconv.Itoa(i) }
				}
				ctx, cancel := context.WithTimeout(ctx, warmUp+window)
				codes, times := b.load(ctx, n, to)
				cancel()
				fmt.Printf("round %d, %2d paying  %-9s %5.0f per second, %s%s\n", round+1, n, target,
					float64(codes[201])/window.Seconds(), quantiles(times), errorsIn(codes))
			}
		}
		for _, name := range []string{"ordinary", "shards16", "shards64"} {
			b.payouts(name)
		}
	}
	var wrong int
	must(db.QueryRow(ctx, `SELECT count(*) FROM app.wallets w WHERE w.balance IS DISTINCT FROM
        (SELECT sum(CASE WHEN d.credit=w.id THEN d.amount ELSE -d.amount END) FROM app.decisions d
         WHERE d.outcome='posted' AND w.id IN (d.debit,d.credit))`).Scan(&wrong))
	if wrong != 0 {
		must(errors.New("balances differ from the ledger"))
	}
	fmt.Println("every balance equals its ledger entries")
}
