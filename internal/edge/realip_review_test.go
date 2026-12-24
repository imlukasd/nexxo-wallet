// nexxo-fp: fa884162
package edge_test

import (
	"errors"
	"net/http/httptest"
	"net/netip"
	"testing"

	"nexxo.local/wallet/internal/edge"
)

// PROXY-15: values that name no single remote client are refused.
func TestRealIPRefusesOddAddresses(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("2001:db8:ffff::/48")}
	for _, value := range []string{"0.0.0.0", "::", "::ffff:0.0.0.0", "fe80::1%eth0", "2001:db8:ffff::6%eth0", " ", "203.0.113.9 "} {
		t.Run(value, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/v1/login", nil)
			r.RemoteAddr = "100.64.0.2:4000"
			r.Header.Set("X-Real-IP", value)
			if got, err := edge.RealIP(r, trusted); !errors.Is(err, edge.ErrClientUnknown) {
				t.Fatalf("got %v and error %v, want %v", got, err, edge.ErrClientUnknown)
			}
		})
	}
}
