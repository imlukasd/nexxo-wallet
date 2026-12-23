// nexxo-fp: aae2fec3
package edge

import (
	"errors"
	"net/http"
	"net/netip"
)

var (
	ErrUntrustedPeer = errors.New("connection is not from a trusted proxy")
	ErrClientUnknown = errors.New("client address cannot be resolved")
)

// ClientAddr returns the address that request limits belong to.
// Red checkpoint: this stub keeps the old behavior and ignores trusted.
func ClientAddr(r *http.Request, trusted []netip.Prefix) (netip.Addr, error) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, ErrClientUnknown
	}
	return peer.Addr().Unmap(), nil
}
