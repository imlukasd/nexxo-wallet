// nexxo-fp: f1679a07
package main

import (
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const livePassword = "synthetic-live-password"

// startLive runs the real command with a complete live configuration plus changes.
func startLive(t *testing.T, changes map[string]string) (*exec.Cmd, *strings.Builder, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "web", "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "dist", "index.html"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	_, port, _ := net.SplitHostPort(address)
	probe.Close()
	env := map[string]string{
		"WALLET_MODE": "live", "WALLET_ORIGIN": "https://wallet.example.com",
		"PGHOST": "db.example.com", "PGDATABASE": "wallet", "PGUSER": "wallet_app",
		"PGPASSWORD": livePassword, "PGSSLMODE": "verify-full",
		"WALLET_TRUSTED_PROXIES": "10.20.0.0/16,2001:db8:ffff::/48",
	}
	maps.Copy(env, changes)
	cmd := command(t, port)
	cmd.Dir = dir
	for name, value := range env {
		if value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd, &stderr, "http://" + address
}

// Every unsafe setting must stop the process before it listens. The reason
// names the setting and never repeats its value.
func TestLiveConfigurationRejected(t *testing.T) {
	const (
		mode     = "invalid WALLET_MODE"
		origin   = "invalid WALLET_ORIGIN"
		database = "live mode needs a database host, name and wallet_app login"
		password = "live mode needs its own database password"
		tls      = "live mode needs PGSSLMODE=verify-full"
		proxies  = "invalid WALLET_TRUSTED_PROXIES"
	)
	for name, c := range map[string]struct {
		changes map[string]string
		reason  string
	}{
		"unknown mode":          {map[string]string{"WALLET_MODE": "production"}, mode},
		"origin without mode":   {map[string]string{"WALLET_MODE": "", "PGHOST": "127.0.0.1", "PGSSLMODE": "disable", "WALLET_TRUSTED_PROXIES": ""}, origin},
		"missing origin":        {map[string]string{"WALLET_ORIGIN": ""}, origin},
		"plain HTTP origin":     {map[string]string{"WALLET_ORIGIN": "http://wallet.example.com"}, origin},
		"origin with path":      {map[string]string{"WALLET_ORIGIN": "https://wallet.example.com/"}, origin},
		"origin with user":      {map[string]string{"WALLET_ORIGIN": "https://a@wallet.example.com"}, origin},
		"origin without host":   {map[string]string{"WALLET_ORIGIN": "https://"}, origin},
		"origin in upper case":  {map[string]string{"WALLET_ORIGIN": "https://Wallet.example.com"}, origin},
		"no database":           {map[string]string{"PGHOST": "", "PGDATABASE": "", "PGUSER": ""}, database},
		"missing database host": {map[string]string{"PGHOST": ""}, database},
		"migration login":       {map[string]string{"PGUSER": "wallet_migrator"}, database},
		"demo password":         {map[string]string{"PGPASSWORD": "local-demo-app"}, password},
		"missing password":      {map[string]string{"PGPASSWORD": ""}, password},
		"TLS default":           {map[string]string{"PGSSLMODE": ""}, tls},
		"TLS disabled":          {map[string]string{"PGSSLMODE": "disable"}, tls},
		"TLS preferred":         {map[string]string{"PGSSLMODE": "prefer"}, tls},
		"TLS required only":     {map[string]string{"PGSSLMODE": "require"}, tls},
		"TLS authority only":    {map[string]string{"PGSSLMODE": "verify-ca"}, tls},
		// PROXY-04
		"no trusted proxy":    {map[string]string{"WALLET_TRUSTED_PROXIES": ""}, proxies},
		"proxy without range": {map[string]string{"WALLET_TRUSTED_PROXIES": "10.20.0.5"}, proxies},
		"malformed proxy":     {map[string]string{"WALLET_TRUSTED_PROXIES": "10.20.0.0/16,ingress"}, proxies},
		"trailing comma":      {map[string]string{"WALLET_TRUSTED_PROXIES": "10.20.0.0/16,"}, proxies},
		"every IPv4 address":  {map[string]string{"WALLET_TRUSTED_PROXIES": "10.20.0.0/16,0.0.0.0/0"}, proxies},
		"every IPv6 address":  {map[string]string{"WALLET_TRUSTED_PROXIES": "::/0"}, proxies},
		"proxies without mode": {map[string]string{"WALLET_MODE": "", "WALLET_ORIGIN": "", "PGHOST": "127.0.0.1",
			"PGSSLMODE": "disable"}, proxies},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd, stderr, _ := startLive(t, c.changes)
			timer := time.AfterFunc(3*time.Second, func() { cmd.Process.Kill() })
			defer timer.Stop()
			var exit *exec.ExitError
			if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatal("expected exit code 1")
			}
			if strings.Contains(stderr.String(), livePassword) {
				t.Fatal("password in the log")
			}
			if value := c.changes["WALLET_TRUSTED_PROXIES"]; value != "" && strings.Contains(stderr.String(), value) {
				t.Fatal("proxy range in the log")
			}
			if !strings.Contains(stderr.String(), `"error":"`+c.reason+`"`) {
				t.Fatalf("expected the reason %q", c.reason)
			}
		})
	}
}

// A complete configuration starts even while the database is unreachable.
func TestLiveConfigurationAccepted(t *testing.T) {
	cmd, _, base := startLive(t, nil)
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	client := &http.Client{Timeout: 2 * time.Second}
	var resp *http.Response
	var err error
	for range 60 {
		if resp, err = client.Get(base + "/healthz"); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal("live server did not start")
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Strict-Transport-Security") != "max-age=31536000" {
		t.Fatal("expected liveness and HSTS in live mode")
	}
}

// HSTS on localhost would break every other local HTTP project.
func TestLocalHasNoHSTS(t *testing.T) {
	cmd, _, base := startLive(t, map[string]string{"WALLET_MODE": "", "WALLET_ORIGIN": "",
		"PGHOST": "127.0.0.1", "PGSSLMODE": "disable", "WALLET_TRUSTED_PROXIES": ""})
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	client := &http.Client{Timeout: 2 * time.Second}
	for range 60 {
		resp, err := client.Get(base + "/healthz")
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Header.Get("Strict-Transport-Security") != "" {
			t.Fatal("expected local liveness without HSTS")
		}
		return
	}
	t.Fatal("local server did not start")
}
