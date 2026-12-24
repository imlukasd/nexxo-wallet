// nexxo-fp: aae2fec3
package edge

import (
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

var (
	ErrUntrustedPeer = errors.New("connection is not from a trusted proxy")
	ErrClientUnknown = errors.New("client address cannot be resolved")
)

// ClientAddr returns the address that request limits belong to. Without trusted
// ranges that is the peer. Otherwise the peer must be a trusted proxy. Each
// proxy appends the address it saw to X-Forwarded-For, so the first untrusted
// hop from the right is the client. Everything left of it is the client's own
// claim and is never read.
func ClientAddr(r *http.Request, trusted []netip.Prefix) (netip.Addr, error) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, ErrClientUnknown
	}
	addr := peer.Addr().Unmap()
	if len(trusted) == 0 {
		return addr, nil
	}
	if !within(trusted, addr) {
		return netip.Addr{}, ErrUntrustedPeer
	}
	for _, line := range slices.Backward(r.Header.Values("X-Forwarded-For")) {
		for more := true; more; {
			hop := line
			if i := strings.LastIndexByte(line, ','); i >= 0 {
				line, hop = line[:i], line[i+1:]
			} else {
				more = false
			}
			addr, err := netip.ParseAddr(strings.Trim(hop, " \t"))
			if err != nil {
				return netip.Addr{}, ErrClientUnknown
			}
			if addr = addr.Unmap(); !within(trusted, addr) {
				return addr, nil
			}
		}
	}
	return netip.Addr{}, ErrClientUnknown
}

// RealIP is for a host that overwrites X-Real-IP with the client it saw, and
// whose own hops in X-Forwarded-For have no stable range. Only a trusted peer
// is believed. A missing or odd value never falls back to another header.
func RealIP(r *http.Request, trusted []netip.Prefix) (netip.Addr, error) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, ErrClientUnknown
	}
	if !within(trusted, peer.Addr().Unmap()) {
		return netip.Addr{}, ErrUntrustedPeer
	}
	values := r.Header.Values("X-Real-IP")
	if len(values) != 1 {
		return netip.Addr{}, ErrClientUnknown
	}
	addr, err := netip.ParseAddr(values[0])
	addr = addr.Unmap()
	if err != nil || addr.IsUnspecified() || addr.Zone() != "" || within(trusted, addr) {
		return netip.Addr{}, ErrClientUnknown
	}
	return addr, nil
}

func within(ranges []netip.Prefix, addr netip.Addr) bool {
	return slices.ContainsFunc(ranges, func(p netip.Prefix) bool { return p.Contains(addr) })
}
