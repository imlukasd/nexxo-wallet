// nexxo-fp: deaaa979
// Command wallet serves the local HTTP foundation until services are wired.
package main

import (
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"nexxo.local/wallet/internal/edge"
)

func routes(origin string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		edge.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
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

func main() {
	port := os.Getenv("WALLET_HTTP_PORT")
	if port == "" {
		port = "8080"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
		log.Fatal("invalid WALLET_HTTP_PORT")
	}
	server := http.Server{
		Addr:              "127.0.0.1:" + port,
		Handler:           routes("http://localhost:" + port),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	log.Fatal(server.ListenAndServe())
}
