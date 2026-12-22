// nexxo-fp: b0a0106e
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Re-run this binary as the real command so tests see its actual stderr.
func TestMain(m *testing.M) {
	if os.Getenv("WALLET_TEST_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func command(t *testing.T, port string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = []string{"WALLET_TEST_MAIN=1", "WALLET_HTTP_PORT=" + port, "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}
	return cmd
}

// Log collectors need one JSON object per line, including a failed start.
func TestJSONLogs(t *testing.T) {
	t.Run("failed_start", func(t *testing.T) {
		cmd := command(t, "bad")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatal("expected exit code 1")
		}
		var got map[string]any
		if json.Unmarshal([]byte(stderr.String()), &got) != nil || got["level"] != "ERROR" ||
			got["msg"] != "wallet stopped" || got["error"] != "invalid WALLET_HTTP_PORT" {
			t.Fatal("expected exactly one JSON error record")
		}
	})
	t.Run("rejected_request", func(t *testing.T) {
		probe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := probe.Addr().String()
		probe.Close()
		_, port, _ := net.SplitHostPort(address)
		cmd := command(t, port)
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		timer := time.AfterFunc(10*time.Second, func() { cmd.Process.Kill() })
		defer func() { timer.Stop(); cmd.Process.Kill(); io.Copy(io.Discard, stderr); cmd.Wait() }()
		client := &http.Client{Timeout: 2 * time.Second}
		var resp *http.Response
		for range 100 {
			if resp, err = client.Post("http://"+address+"/v1/transfers", "application/json", strings.NewReader("{}")); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if err != nil {
			t.Fatal("server did not start")
		}
		resp.Body.Close()
		line, err := bufio.NewReader(stderr).ReadBytes('\n')
		var got map[string]any
		if err != nil || json.Unmarshal(line, &got) != nil || got["level"] != "WARN" ||
			got["outcome"] != "origin_rejected" || got["request_id"] != resp.Header.Get("X-Request-ID") || resp.StatusCode != 403 {
			t.Fatal("expected one JSON record for the rejected request")
		}
	})
}

func TestFoundationRoutes(t *testing.T) {
	const origin = "http://localhost:8080"
	h := routes(origin)
	for _, path := range []string{"/healthz", "/readyz", "/v1/wallet", "/v1/me", "/v1/receipt", "/v1/login", "/v1/logout", "/v1/signup", "/v1/transfers"} {
		method := "GET"
		switch path {
		case "/v1/login", "/v1/logout", "/v1/signup", "/v1/transfers":
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Wallet-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if path == "/healthz" {
			if w.Code != 200 {
				t.Fatal("liveness failed")
			}
			continue
		}
		if w.Code != 503 || strings.TrimSpace(w.Body.String()) != "{\"error\":\"unavailable\"}" || w.Header().Get("X-Request-ID") == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: expected unavailable with request ID and no-store, got %d", path, w.Code)
		}
	}
}
