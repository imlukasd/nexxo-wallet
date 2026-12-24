// nexxo-fp: d682707e
package auth

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Sign-in and transfers share the hashing slots. Both wait for a short time, so
// a steady flow of transfers cannot keep everyone else from signing in.
func TestSlotPatience(t *testing.T) {
	raw := strings.Repeat("a", 15)
	full := func() *Service {
		s := New(nil, false)
		for range cap(s.slots) {
			s.slots <- struct{}{}
		}
		return s
	}
	t.Run("a slot that frees up in time is used", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := full()
			time.AfterFunc(slotPatience-time.Millisecond, func() { <-s.slots })
			if ok, err := s.verifyPassword(t.Context(), raw, dummyPHC); ok || err != nil {
				t.Fatalf("expected a completed comparison, got %v, %v", ok, err)
			}
		})
	})
	t.Run("the wait is bounded", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := full()
			began := time.Now()
			_, err := s.verifyPassword(t.Context(), raw, dummyPHC)
			if !errors.Is(err, errBusy) || time.Since(began) != slotPatience {
				t.Fatalf("expected busy after %v, got %v after %v", slotPatience, err, time.Since(began))
			}
		})
	})
}
