// nexxo-fp: b13fb819
package edge_test

import (
	"errors"
	"net/http/httptest"
	"net/netip"
	"testing"

	"nexxo.local/wallet/internal/edge"
)

// PROXY-03: every proxy appends the address it saw, so only the part to the
// right of the first untrusted hop is evidence. The rest is the client's claim.
func TestClientAddr(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("2001:db8:ffff::/48")}
	const proxy = "10.0.0.5:4000"
	for _, tc := range []struct {
		name    string
		trusted []netip.Prefix
		peer    string
		header  []string
		want    string
		err     error
	}{
		{"no list ignores the header", nil, "203.0.113.9:4000", []string{"198.51.100.7"}, "203.0.113.9", nil},
		{"one hop", trusted, proxy, []string{"203.0.113.9"}, "203.0.113.9", nil},
		{"forged address", trusted, proxy, []string{"198.51.100.7, 203.0.113.9"}, "203.0.113.9", nil},
		{"forged trusted address", trusted, proxy, []string{"10.9.9.9, 203.0.113.9"}, "203.0.113.9", nil},
		{"forged garbage", trusted, proxy, []string{"unknown,, 203.0.113.9"}, "203.0.113.9", nil},
		{"forged separate line", trusted, proxy, []string{"198.51.100.7", "203.0.113.9"}, "203.0.113.9", nil},
		{"trusted chain", trusted, proxy, []string{"198.51.100.7, 203.0.113.9, 10.0.0.7", "10.0.0.6"}, "203.0.113.9", nil},
		{"spaces and tabs", trusted, proxy, []string{"198.51.100.7 ,\t 203.0.113.9 \t"}, "203.0.113.9", nil},
		{"IPv6 client", trusted, proxy, []string{"2001:db8:1:2::9"}, "2001:db8:1:2::9", nil},
		{"IPv6 proxy", trusted, "[2001:db8:ffff::5]:4000", []string{"203.0.113.9, 2001:db8:ffff::6"}, "203.0.113.9", nil},
		{"IPv4-mapped everywhere", trusted, "[::ffff:10.0.0.5]:4000", []string{"::ffff:203.0.113.9, ::ffff:10.0.0.7"}, "203.0.113.9", nil},

		{"untrusted peer", trusted, "192.0.2.1:4000", []string{"203.0.113.9"}, "", edge.ErrUntrustedPeer},
		{"no header", trusted, proxy, nil, "", edge.ErrClientUnknown},
		{"empty header", trusted, proxy, []string{""}, "", edge.ErrClientUnknown},
		{"empty deciding hop", trusted, proxy, []string{"203.0.113.9,"}, "", edge.ErrClientUnknown},
		{"malformed deciding hop", trusted, proxy, []string{"203.0.113.9, unknown"}, "", edge.ErrClientUnknown},
		{"malformed hop behind a proxy", trusted, proxy, []string{"203.0.113.9, unknown, 10.0.0.7"}, "", edge.ErrClientUnknown},
		{"only trusted hops", trusted, proxy, []string{"10.0.0.8, 10.0.0.7"}, "", edge.ErrClientUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/v1/login", nil)
			r.RemoteAddr = tc.peer
			for _, line := range tc.header {
				r.Header.Add("X-Forwarded-For", line)
			}
			got, err := edge.ClientAddr(r, tc.trusted)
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
