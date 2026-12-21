// nexxo-fp: 04255d7e
package moneyhttp_test

import (
	"context"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// Run the production entry point in the network-isolated test container.
// Wait for exit before starting another process with the same DB and sessions.
func (f *fixture) withWallet(t *testing.T, exercise func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "./wallet")
	cmd.Env = []string{
		"PGHOST=127.0.0.1", "PGUSER=wallet_app", "PGSSLMODE=disable",
		"PGDATABASE=" + f.pool.Config().ConnConfig.Database, "WALLET_HTTP_PORT=8082",
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Errorf("stop wallet: %v", err)
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("wallet exit: %v", err)
		}
	}()
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:8082"}
	proxy := httputil.NewSingleHostReverseProxy(target)
	transport := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 4 * time.Second}
	proxy.Transport = transport
	f.handler = proxy
	ready, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ready, "GET", target.String()+"/readyz", nil)
	if err != nil {
		t.Fatal(err)
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		resp, err := transport.RoundTrip(req.Clone(ready))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		select {
		case <-ready.Done():
			t.Fatal("wallet did not become ready on the private database")
		case <-tick.C:
		}
	}
	t.Logf("wallet process %d ready", cmd.Process.Pid)
	exercise()
}

func TestID03Restart(t *testing.T) {
	t.Run("posted_and_denied", func(t *testing.T) {
		f := setupCluster(t, true)
		var posted, denied decision
		f.withWallet(t, func() {
			posted = f.decide(t, intent{alice, key(1), "binh", "600000"}, 201, "posted")
			denied = f.decide(t, intent{alice, key(2), "binh", "600000"}, 422, "insufficient_funds")
			f.count(t, 2)
		})
		f.withWallet(t, func() {
			posted.replay(t, f)
			denied.replay(t, f)
			f.count(t, 2)
			f.history(t, alice, "400000")
			f.history(t, binh, "1600000")
		})
	})
	t.Run("older_than_25_hours", func(t *testing.T) {
		f := setupCluster(t, true)
		p := payment(1)
		// Backdate only during owner setup in a separate disposable database.
		f.exec(t, "SET ROLE wallet_owner")
		f.exec(t, `INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome,recorded_at)
            VALUES('send',$1,$2,$3,'binh',120000,'posted',clock_timestamp()-interval '25 hours')`,
			alice, binh, p.key)
		f.exec(t, "RESET ROLE")
		id := f.stored(t, p, "posted")
		checkAge := func() {
			f.check(t, "original decision is at least 25 hours old",
				`SELECT recorded_at <= clock_timestamp()-interval '25 hours' FROM app.decisions WHERE id=$1`, id)
		}
		checkAge()
		f.withWallet(t, func() {
			if f.receipt(t, f.call(p.get(t, f)), 200, p, "posted") != id {
				t.Fatal("old decision missing before restart")
			}
		})
		f.withWallet(t, func() {
			if f.decide(t, p, 201, "posted").id != id || f.receipt(t, f.call(p.get(t, f)), 200, p, "posted") != id {
				t.Fatal("restart replaced the old decision")
			}
			checkAge()
			f.count(t, 1)
			f.history(t, alice, "880000")
			f.history(t, binh, "1120000")
		})
	})
}
