// nexxo-fp: deaaa979
// Command wallet serves the local wallet and its same-origin web bundle.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nexxo.local/wallet/internal/agent"
	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
	"nexxo.local/wallet/internal/money"
)

func baseMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		edge.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	return mux
}

// Without a configured database only the local foundation is available.
func routes(origin string) http.Handler {
	mux := baseMux()
	unavailable := func(w http.ResponseWriter, r *http.Request) {
		edge.Fail(w, http.StatusServiceUnavailable, "unavailable")
	}
	mux.HandleFunc("GET /readyz", unavailable)
	for _, pattern := range []string{
		"POST /v1/signup", "POST /v1/login", "POST /v1/logout", "POST /v1/logout-all", "POST /v1/password", "GET /v1/me",
		"GET /v1/pin", "POST /v1/pin",
		"GET /v1/wallet", "POST /v1/transfers", "GET /v1/receipt", "POST /v1/batches", "GET /v1/batch-receipt",
		"GET /v1/recipient", "GET /v1/activity", "GET /v1/balances",
		"GET /v1/agent-tokens", "POST /v1/agent-tokens", "POST /v1/agent-tokens/revoke", "GET /v1/agent-approval", "POST /v1/agent-approval",
		"GET /v1/intents", "GET /v1/intent", "POST /v1/intents/dismiss",
	} {
		mux.HandleFunc(pattern, unavailable)
	}
	return edge.Middleware(origin, mux)
}

// Vite puts a hash of the content in these names, so new bytes get a new name.
// Files copied from web/public keep a fixed name and must not match.
var hashedAsset = regexp.MustCompile(`^.+-[A-Za-z0-9_-]{8}\.[a-z0-9]+$`)

// Without assistant, a pool of the weaker login, there is no /mcp.
func walletRoutes(origin string, live, hold, realIP bool, pool, assistant *pgxpool.Pool, dist fs.FS, proxies ...netip.Prefix) http.Handler {
	mux := baseMux()
	breaker := &edge.Breaker{
		Hold: hold,
		Save: func(ctx context.Context) error {
			_, err := pool.Exec(ctx, "SELECT app.stop_writes('integrity')")
			return err
		},
		Saved: func(ctx context.Context) (stopped bool, err error) {
			err = pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL)").Scan(&stopped)
			return stopped, err
		},
	}
	mux.HandleFunc("GET /readyz", readiness(pool))
	identity := auth.New(pool, live)
	identity.TrustedProxies = proxies
	identity.RealIP = realIP
	identity.Origin = origin
	if assistant != nil {
		identity.AgentEndpoint = origin + agent.Path
	}
	identity.Register(mux)
	money.Register(mux, pool, edge.NewGuard(identity.Resolve), identity.ApprovePIN)

	// Only the entry point and built assets are public. Never fall back to
	// index.html for an unknown API path or list a directory.
	page := func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, dist, "index.html") }
	mux.HandleFunc("GET /{$}", page)
	if assistant != nil {
		mux.HandleFunc("GET /authorize", page)
	}
	mux.HandleFunc("GET /assets/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := "assets/" + r.PathValue("name")
		info, err := fs.Stat(dist, name)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if hashedAsset.MatchString(r.PathValue("name")) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFileFS(w, r, dist, name)
	})
	return withAssistant(origin, assistant, identity.Token, edge.Middleware(origin, breaker.Wrap(mux)))
}

// withAssistant branches before edge.Middleware: an assistant sends no origin and
// no wallet header, and the rules of the page must not be loosened for it.
func withAssistant(origin string, pool *pgxpool.Pool, token http.HandlerFunc, page http.Handler) http.Handler {
	https := strings.HasPrefix(origin, "https://")
	door := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		edge.Begin(w, https)
		edge.Fail(w, http.StatusNotFound, "not_found")
	})
	if pool == nil {
		token = door
	} else {
		door = agent.Handler(pool, origin).ServeHTTP
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case agent.Path:
			door(w, r)
		case auth.TokenPath:
			token(w, r)
		default:
			page.ServeHTTP(w, r)
		}
	})
}

// publicOrigin returns the exact Origin header browsers send. Live mode needs
// an explicit HTTPS origin and never derives one from a request.
func publicOrigin(live bool, port string) (string, error) {
	value := os.Getenv("WALLET_ORIGIN")
	if !live {
		if value != "" {
			return "", errors.New("invalid WALLET_ORIGIN")
		}
		return "http://localhost:" + port, nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.Port() == "443" ||
		value != "https://"+strings.ToLower(u.Host) {
		return "", errors.New("invalid WALLET_ORIGIN")
	}
	return value, nil
}

// trustedProxies reads the ingress ranges. Live mode always sits behind an
// ingress, so a missing list would put every visitor under one shared limit.
func trustedProxies(live bool) ([]netip.Prefix, error) {
	invalid := errors.New("invalid WALLET_TRUSTED_PROXIES")
	value := os.Getenv("WALLET_TRUSTED_PROXIES")
	if !live {
		if value != "" {
			return nil, invalid
		}
		return nil, nil
	}
	var ranges []netip.Prefix
	for item := range strings.SplitSeq(value, ",") {
		prefix, err := netip.ParsePrefix(item)
		if err != nil || prefix.Bits() == 0 {
			return nil, invalid
		}
		ranges = append(ranges, prefix)
	}
	return ranges, nil
}

// clientHeader reports whether the ingress names the client in X-Real-IP. Any
// other name stops the start: a wrong one could trust what a client sends.
func clientHeader(live bool) (realIP bool, err error) {
	switch value := os.Getenv("WALLET_CLIENT_HEADER"); {
	case value == "":
		return false, nil
	case live && value == "X-Real-IP":
		return true, nil
	default:
		return false, errors.New("invalid WALLET_CLIENT_HEADER")
	}
}

func run(ctx context.Context) error {
	var live bool
	switch os.Getenv("WALLET_MODE") {
	case "", "local":
	case "live":
		live = true
	default:
		return errors.New("invalid WALLET_MODE")
	}
	var hold bool
	switch os.Getenv("WALLET_WRITES") {
	case "":
	case "stopped":
		hold = true
		slog.Warn("writes stopped by WALLET_WRITES")
	default:
		return errors.New("invalid WALLET_WRITES")
	}
	port := os.Getenv("WALLET_HTTP_PORT")
	if port == "" {
		port = "8080"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
		return errors.New("invalid WALLET_HTTP_PORT")
	}
	// Loopback by default. A container needs 0.0.0.0, and its published port
	// decides who can reach it.
	host := os.Getenv("WALLET_HTTP_HOST")
	switch host {
	case "":
		host = "127.0.0.1"
	case "127.0.0.1", "0.0.0.0":
	default:
		return errors.New("invalid WALLET_HTTP_HOST")
	}
	origin, err := publicOrigin(live, port)
	if err != nil {
		return err
	}
	proxies, err := trustedProxies(live)
	if err != nil {
		return err
	}
	realIP, err := clientHeader(live)
	if err != nil {
		return err
	}
	var handler http.Handler
	if !live && os.Getenv("PGUSER") == "" && os.Getenv("PGDATABASE") == "" {
		handler = routes(origin)
	} else {
		open := localPool
		if live {
			open = livePool
		}
		pool, err := open(ctx)
		if err != nil {
			return err
		}
		defer pool.Close()
		assistant, err := assistantPool(ctx, live, pool.Config())
		if err != nil {
			return err
		}
		if assistant != nil {
			defer assistant.Close()
		}
		dist, err := os.OpenRoot("web/dist")
		if err != nil {
			return errors.New("missing web/dist bundle")
		}
		defer dist.Close()
		if info, err := dist.Stat("index.html"); err != nil || !info.Mode().IsRegular() {
			return errors.New("missing web/dist/index.html")
		}
		handler = walletRoutes(origin, live, hold, realIP, pool, assistant, dist.FS(), proxies...)
	}
	server := http.Server{
		Addr:              host + ":" + port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(stop); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}
}

func main() {
	// One JSON object per line. The platform collects and retains stderr.
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		slog.Error("wallet stopped", "error", err.Error())
		os.Exit(1)
	}
}
