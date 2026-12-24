// nexxo-fp: d4dc8363
package edge_test

import (
	"errors"
	"net/http/httptest"
	"net/netip"
	"testing"

	"nexxo.local/wallet/internal/edge"
)

// PROXY-07: some hosts put a CDN hop with changing addresses behind the client
// in X-Forwarded-For, but overwrite X-Real-IP with the client they saw. That
// header counts only from a trusted peer, and nothing replaces it when it fails.
func TestRealIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("2001:db8:ffff::/48")}
	const proxy = "100.64.0.2:4000"
	const chain = "203.0.113.9, 192.0.2.98"
	for _, tc := range []struct {
		name      string
		trusted   []netip.Prefix
		peer      string
		realIP    []string
		forwarded string
		want      string
		err       error
	}{
		{"client before a CDN hop", trusted, proxy, []string{"203.0.113.9"}, chain, "203.0.113.9", nil},
		{"forged X-Forwarded-For", trusted, proxy, []string{"203.0.113.9"}, "198.51.100.7", "203.0.113.9", nil},
		{"no X-Forwarded-For", trusted, proxy, []string{"203.0.113.9"}, "", "203.0.113.9", nil},
		{"IPv6 client", trusted, proxy, []string{"2001:db8:1:2::9"}, "", "2001:db8:1:2::9", nil},
		{"IPv6 proxy", trusted, "[2001:db8:ffff::5]:4000", []string{"203.0.113.9"}, "", "203.0.113.9", nil},
		{"IPv4-mapped everywhere", trusted, "[::ffff:100.64.0.2]:4000", []string{"::ffff:203.0.113.9"}, "", "203.0.113.9", nil},

		{"untrusted peer", trusted, "192.0.2.1:4000", []string{"203.0.113.9"}, chain, "", edge.ErrUntrustedPeer},
		{"no trusted range", nil, proxy, []string{"203.0.113.9"}, chain, "", edge.ErrUntrustedPeer},
		{"missing header", trusted, proxy, nil, chain, "", edge.ErrClientUnknown},
		{"empty header", trusted, proxy, []string{""}, chain, "", edge.ErrClientUnknown},
		{"malformed header", trusted, proxy, []string{"unknown"}, chain, "", edge.ErrClientUnknown},
		{"address with port", trusted, proxy, []string{"203.0.113.9:4000"}, chain, "", edge.ErrClientUnknown},
		{"list of addresses", trusted, proxy, []string{chain}, chain, "", edge.ErrClientUnknown},
		{"two header lines", trusted, proxy, []string{"203.0.113.9", "198.51.100.7"}, chain, "", edge.ErrClientUnknown},
		{"address of a proxy", trusted, proxy, []string{"100.64.0.7"}, chain, "", edge.ErrClientUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/v1/login", nil)
			r.RemoteAddr = tc.peer
			for _, line := range tc.realIP {
				r.Header.Add("X-Real-IP", line)
			}
			if tc.forwarded != "" {
				r.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			got, err := edge.RealIP(r, tc.trusted)
			if tc.err != nil {
				if !errors.Is(err, tc.err) {
					t.Fatalf("got %v and error %v, want error %v", got, err, tc.err)
				}
				return
			}
			if err != nil || got != netip.MustParseAddr(tc.want) {
				t.Fatalf("got %v and error %v, want %s", got, err, tc.want)
			}
		})
	}
}
