// nexxo-fp: 570b45c9
package edge

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// A write admitted before the fault may finish. Writes arriving later may not,
// and simultaneous detections raise one alarm.
func TestBreaker(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	entered, release := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("GET /v1/wallet", func(w http.ResponseWriter, r *http.Request) {
		Reject(w, r, http.StatusInternalServerError, "internal", "integrity_error")
	})
	h := new(Breaker).Wrap(mux)
	call := func(method, path string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Code
	}

	admitted := make(chan int, 1)
	go func() { admitted <- call("POST", "/v1/transfers") }()
	<-entered
	var detections sync.WaitGroup
	for range 20 {
		detections.Go(func() {
			if call("GET", "/v1/wallet") != 500 {
				t.Error("a damaged read must keep its own error")
			}
		})
	}
	detections.Wait()
	for _, r := range [][2]string{{"POST", "/v1/transfers"}, {"POST", "/v1/signup"}, {"GET", "/readyz"}} {
		if got := call(r[0], r[1]); got != 503 {
			t.Errorf("%s = %d, want 503", r[1], got)
		}
	}
	close(release)
	if got := <-admitted; got != 201 {
		t.Errorf("admitted transfer = %d, want 201", got)
	}
	if n := strings.Count(logs.String(), `"msg":"writes stopped"`); n != 1 {
		t.Errorf("alarms = %d, want 1", n)
	}
}
