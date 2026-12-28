// nexxo-fp: 2c73c871
package edge

import (
	"sync"
	"sync/atomic"
	"testing"
)

// Calls that arrive together must not each see the same units as free.
func TestQuotaTogether(t *testing.T) {
	take := Quota(60)
	var granted atomic.Int32
	var all sync.WaitGroup
	for range 50 {
		all.Go(func() {
			if take("gia", 20) == 0 {
				granted.Add(1)
			}
		})
	}
	all.Wait()
	if granted.Load() != 3 {
		t.Fatalf("expected 3 of 50 calls for 20 units each, got %d", granted.Load())
	}
	if wait := take("gia", 1); wait < 1 || wait > 60 {
		t.Fatalf("expected to wait for the rest of the minute, got %d seconds", wait)
	}
	if take("hoa", 60) != 0 || take("hoa", 1) == 0 {
		t.Fatal("expected a budget of 60 for somebody else")
	}
}
