package clientmetadata

import (
	"errors"
	"net/netip"
	"syscall"
)

// errAddressRefused means a client ID resolved to an address this server will
// not connect to.
var errAddressRefused = errors.New("address is not a public one")

// specialUse lists the special-purpose address blocks (RFC 6890 and the IANA
// registries it started) that net/netip has no predicate for. None of them is
// a place a client's metadata can legitimately live.
var specialUse = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("192.88.99.0/24"),  // 6to4 relay anycast
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, and broadcast
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64: an IPv4 address in disguise
	netip.MustParsePrefix("64:ff9b:1::/48"),  // local-use NAT64
	netip.MustParsePrefix("100::/64"),        // discard-only
	netip.MustParsePrefix("2001::/23"),       // IETF protocol assignments, Teredo included
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("2002::/16"),       // 6to4: an IPv4 address in disguise
	netip.MustParsePrefix("3fff::/20"),       // documentation
	netip.MustParsePrefix("5f00::/16"),       // segment routing
}

// isPublic reports whether addr is an ordinary address on the public
// Internet. Fetching a URL a stranger chose must never reach this machine, its
// private network, a cloud metadata service or anything else that is only
// reachable from the inside.
func isPublic(addr netip.Addr) bool {
	// An IPv4 address written as IPv6 (::ffff:10.0.0.1) is still that IPv4 address.
	addr = addr.Unmap()

	switch {
	case !addr.IsValid(), !addr.IsGlobalUnicast(), addr.IsPrivate(), addr.IsLoopback():
		return false
	}
	for _, block := range specialUse {
		if block.Contains(addr) {
			return false
		}
	}
	return true
}

// refuseNonPublic is a net.Dialer control function. It runs on the address a
// connection is actually about to be made to, after name resolution, so a host
// name that resolves to an internal address is refused however it got there
// (including a second, different answer from the name server).
func refuseNonPublic(_, address string, _ syscall.RawConn) error {
	addrPort, err := netip.ParseAddrPort(address)
	if err != nil || !isPublic(addrPort.Addr()) {
		return errAddressRefused
	}
	return nil
}
