// nexxo-fp: 7b9b9438
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The Compose service name is the only local database host beyond loopback.
func TestLocalDatabaseHost(t *testing.T) {
	for host, allowed := range map[string]bool{
		"127.0.0.1": true, "localhost": true, "db": true,
		"db.example.com": false, "10.0.0.5": false, "db,db.example.com": false,
	} {
		t.Run(host, func(t *testing.T) {
			setLocalDatabase(t, host, "5432")
			pool, err := localPool(t.Context())
			if pool != nil {
				pool.Close()
			}
			if (err == nil) != allowed {
				t.Fatalf("allowed = %v, want %v", err == nil, allowed)
			}
		})
	}
}

func setLocalDatabase(t *testing.T, host, port string) {
	t.Helper()
	for name, value := range map[string]string{
		"PGHOST": host, "PGPORT": port, "PGUSER": "wallet_app", "PGDATABASE": "wallet",
		"PGPASSWORD": "synthetic", "PGSSLMODE": "disable", "PGSERVICE": "", "PGSERVICEFILE": "", "PGPASSFILE": "",
	} {
		t.Setenv(name, value)
	}
}

// Default to loopback. Only an explicit setting opens the container interface.
func TestListenAddress(t *testing.T) {
	t.Run("invalid", func(t *testing.T) {
		cmd := command(t, "8080")
		cmd.Env = append(cmd.Env, "WALLET_HTTP_HOST=192.0.2.1")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		timer := time.AfterFunc(5*time.Second, func() { cmd.Process.Kill() })
		defer timer.Stop()
		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 ||
			!strings.Contains(stderr.String(), `"error":"invalid WALLET_HTTP_HOST"`) {
			t.Fatal("expected startup to reject WALLET_HTTP_HOST")
		}
	})
	// 127.0.0.2 reaches a wildcard listener but not one bound to 127.0.0.1.
	for host, wildcard := range map[string]bool{"": false, "0.0.0.0": true} {
		t.Run("host="+host, func(t *testing.T) {
			probe, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			_, port, _ := net.SplitHostPort(probe.Addr().String())
			probe.Close()
			cmd := command(t, port)
			if host != "" {
				cmd.Env = append(cmd.Env, "WALLET_HTTP_HOST="+host)
			}
			cmd.Stderr = io.Discard
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cmd.Process.Kill(); cmd.Wait() }()
			for range 100 {
				conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second)
				if err == nil {
					conn.Close()
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			conn, err := net.DialTimeout("tcp", "127.0.0.2:"+port, time.Second)
			if err == nil {
				conn.Close()
			}
			if (err == nil) != wildcard {
				t.Fatalf("reachable beyond 127.0.0.1 = %v, want %v", err == nil, wildcard)
			}
		})
	}
}

// A 503 from readiness must leave its cause and request ID in the log.
func TestReadinessLog(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(probe.Addr().String())
	probe.Close()
	setLocalDatabase(t, "127.0.0.1", port)
	pool, err := localPool(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	w := httptest.NewRecorder()
	w.Header().Set("X-Request-ID", "test-request")
	readiness(pool)(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	var got map[string]any
	if json.Unmarshal(logs.Bytes(), &got) != nil {
		t.Fatal("expected exactly one JSON record for a failed readiness check")
	}
	delete(got, "time")
	want := map[string]any{"level": "WARN", "msg": "edge", "request_id": "test-request",
		"route": "/readyz", "outcome": "database_unavailable", "status": float64(503)}
	if len(got) != len(want) {
		t.Fatal("unexpected log fields")
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %v, want %v", key, got[key], value)
		}
	}
}
