// nexxo-fp: 1ef8669d
package main

import (
	"errors"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// PROXY-10: a misspelled header would answer 503 to everyone or trust a header
// the client controls, so only the one supported name starts, in live mode.
func TestClientHeaderSetting(t *testing.T) {
	for name, changes := range map[string]map[string]string{
		"unknown header":  {"WALLET_CLIENT_HEADER": "X-Client-IP"},
		"lower case":      {"WALLET_CLIENT_HEADER": "x-real-ip"},
		"list of headers": {"WALLET_CLIENT_HEADER": "X-Real-IP,X-Forwarded-For"},
		"without proxies": {"WALLET_CLIENT_HEADER": "X-Real-IP", "WALLET_TRUSTED_PROXIES": ""},
		"header in local mode": {"WALLET_CLIENT_HEADER": "X-Real-IP", "WALLET_MODE": "", "WALLET_ORIGIN": "",
			"PGHOST": "127.0.0.1", "PGSSLMODE": "disable", "WALLET_TRUSTED_PROXIES": ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reason := "invalid WALLET_CLIENT_HEADER"
			if name == "without proxies" {
				reason = "invalid WALLET_TRUSTED_PROXIES"
			}
			cmd, stderr, _ := startLive(t, changes)
			timer := time.AfterFunc(3*time.Second, func() { cmd.Process.Kill() })
			defer timer.Stop()
			var exit *exec.ExitError
			if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatal("expected exit code 1")
			}
			if !strings.Contains(stderr.String(), `"error":"`+reason+`"`) {
				t.Fatalf("expected the reason %q", reason)
			}
		})
	}
	t.Run("supported header", func(t *testing.T) {
		t.Parallel()
		cmd, _, base := startLive(t, map[string]string{"WALLET_CLIENT_HEADER": "X-Real-IP"})
		defer func() { cmd.Process.Kill(); cmd.Wait() }()
		client := &http.Client{Timeout: 2 * time.Second}
		for range 60 {
			if resp, err := client.Get(base + "/healthz"); err == nil {
				resp.Body.Close()
				if resp.StatusCode != 200 {
					t.Fatalf("got %d, want 200", resp.StatusCode)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("live server did not start")
	})
}
