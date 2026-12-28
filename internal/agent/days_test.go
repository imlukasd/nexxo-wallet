// nexxo-fp: 2b8cc43b
package agent

import (
	"testing"
	"time"
)

// A day begins at its first instant, also where a clock change removes or
// repeats midnight. Expected instants are worked out by hand from the zone rules.
func TestDaysAtClockChanges(t *testing.T) {
	for _, c := range []struct{ zone, day, since, until string }{
		{"Asia/Ho_Chi_Minh", "2026-12-01", "2026-11-30T17:00:00Z", "2026-12-01T17:00:00Z"},
		{"America/New_York", "2026-03-08", "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z"},
		// Midnight does not exist: 00:00 is already 01:00.
		{"America/Havana", "2026-03-08", "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z"},
		{"Africa/Cairo", "2026-04-24", "2026-04-23T22:00:00Z", "2026-04-24T21:00:00Z"},
		// Midnight comes twice: 01:00 goes back to 00:00.
		{"America/Havana", "2025-11-02", "2025-11-02T04:00:00Z", "2025-11-03T05:00:00Z"},
		{"Atlantic/Azores", "2026-10-25", "2026-10-25T00:00:00Z", "2026-10-26T01:00:00Z"},
		// This day does not exist at all.
		{"Pacific/Apia", "2011-12-30", "2011-12-30T10:00:00Z", "2011-12-30T10:00:00Z"},
	} {
		zone, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		since, until, err := days(c.day, c.day, zone)
		if err != nil {
			t.Fatalf("%s %s: %v", c.zone, c.day, err)
		}
		if got := since.UTC().Format(time.RFC3339); got != c.since {
			t.Errorf("%s %s begins at %s, want %s", c.zone, c.day, got, c.since)
		}
		if got := until.UTC().Format(time.RFC3339); got != c.until {
			t.Errorf("%s %s ends at %s, want %s", c.zone, c.day, got, c.until)
		}
	}
}
