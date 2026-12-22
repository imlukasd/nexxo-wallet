// nexxo-fp: deaaa979
// Command wallet serves the local wallet and its same-origin web bundle.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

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
		"POST /v1/signup", "POST /v1/login", "POST /v1/logout", "GET /v1/me",
		"GET /v1/wallet", "POST /v1/transfers", "GET /v1/receipt",
	} {
		mux.HandleFunc(pattern, unavailable)
	}
	return edge.Middleware(origin, mux)
}

func walletRoutes(origin string, pool *pgxpool.Pool, dist fs.FS) http.Handler {
	mux := baseMux()
	mux.HandleFunc("GET /readyz", readiness(pool))
	identity := auth.New(pool, false)
	identity.Register(mux)
	money.Register(mux, pool, edge.NewGuard(identity.Resolve))

	// Only the entry point and built assets are public. Never fall back to
	// index.html for an unknown API path or list a directory.
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, dist, "index.html")
	})
	mux.HandleFunc("GET /assets/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := "assets/" + r.PathValue("name")
		info, err := fs.Stat(dist, name)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, dist, name)
	})
	return edge.Middleware(origin, mux)
}

func run(ctx context.Context) error {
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
	origin := "http://localhost:" + port
	var handler http.Handler
	if os.Getenv("PGUSER") == "" && os.Getenv("PGDATABASE") == "" {
		handler = routes(origin)
	} else {
		pool, err := localPool(ctx)
		if err != nil {
			return err
		}
		defer pool.Close()
		dist, err := os.OpenRoot("web/dist")
		if err != nil {
			return errors.New("missing web/dist bundle")
		}
		defer dist.Close()
		if info, err := dist.Stat("index.html"); err != nil || !info.Mode().IsRegular() {
			return errors.New("missing web/dist/index.html")
		}
		handler = walletRoutes(origin, pool, dist.FS())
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
