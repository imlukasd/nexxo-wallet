// nexxo-fp: 037c9fc3
package auth

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func BenchmarkPasswordHash(b *testing.B) {
	var salt [passwordSaltBytes]byte
	normalized := passwordNFC(strings.Repeat("a", 15))
	for b.Loop() {
		derivePasswordHash(normalized, salt)
	}
}

// peakRSS reads the process high-water mark in KiB (Linux only).
func peakRSS(t *testing.T) int {
	t.Helper()
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Skip("peak RSS needs /proc")
	}
	for _, line := range strings.Split(string(status), "\n") {
		if rest, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			kib, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(rest), " kB"))
			if err != nil {
				t.Fatal("unreadable VmHWM")
			}
			return kib
		}
	}
	t.Fatal("missing VmHWM")
	return 0
}

// HASH-M: rate limits bound attempts per minute, not concurrent hashes. Offer
// more concurrent verifications than the budget allows and record that peak
// memory follows the slot count, not the offered load.
func TestHashCapacity(t *testing.T) {
	if os.Getenv("AUTH_MEASURE") != "1" {
		t.Skip("set AUTH_MEASURE=1 to measure hash capacity")
	}
	s := New(nil, false)
	encoded, err := s.hashPassword(t.Context(), strings.Repeat("a", 15))
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	base := peakRSS(t)
	peaks := map[int]int{}
	for _, offered := range []int{1, 2, 8} {
		var wg sync.WaitGroup
		var mu sync.Mutex
		busy, done := 0, 0
		var slowest time.Duration
		start := make(chan struct{})
		for range offered {
			wg.Go(func() {
				<-start
				for range 4 {
					began := time.Now()
					_, err := s.verifyPassword(t.Context(), strings.Repeat("a", 15), encoded)
					elapsed := time.Since(began)
					mu.Lock()
					switch {
					case errors.Is(err, errBusy):
						busy++
					case err == nil:
						done++
						slowest = max(slowest, elapsed)
					default:
						t.Error("unexpected verification error")
					}
					mu.Unlock()
				}
			})
		}
		began := time.Now()
		close(start)
		wg.Wait()
		peaks[offered] = peakRSS(t)
		t.Logf("offered=%d slots=%d verified=%d busy=%d wall=%v slowest=%v VmHWM=%dKiB (base %dKiB)",
			offered, cap(s.slots), done, busy, time.Since(began).Round(time.Millisecond), slowest.Round(time.Millisecond), peaks[offered], base)
	}
	if peaks[8] > peaks[2]*3/2 {
		t.Fatalf("peak RSS grew with offered load: %d KiB at 8 vs %d KiB at 2", peaks[8], peaks[2])
	}
}
