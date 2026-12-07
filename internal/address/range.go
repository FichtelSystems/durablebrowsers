package address

import (
	"net/netip"
	"strings"
)

// Kind says what an IP address is to a browser that must not reach the owner's own network.
type Kind int

const (
	Public Kind = iota
	Private
	Metadata
)

var privateRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"),
}

var (
	nat64    = netip.MustParsePrefix("64:ff9b::/96")
	sixTo    = netip.MustParsePrefix("2002::/16")
	v4Compat = netip.MustParsePrefix("::/96")
)

var metadata = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("169.254.170.2"),
	netip.MustParseAddr("100.100.100.200"),
}

func MetadataName(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "metadata" || host == "metadata.google.internal"
}

func Unembed(a netip.Addr) netip.Addr {
	a = a.Unmap().WithZone("")
	if !a.Is6() {
		return a
	}
	b := a.As16()
	switch {
	case nat64.Contains(a):
		return netip.AddrFrom4([4]byte(b[12:16]))
	case sixTo.Contains(a):
		return netip.AddrFrom4([4]byte(b[2:6]))
	case v4Compat.Contains(a) && !a.IsUnspecified() && !a.IsLoopback():
		return netip.AddrFrom4([4]byte(b[12:16]))
	}
	return a
}

func Classify(a netip.Addr) Kind {
	a = Unembed(a)
	for _, m := range metadata {
		if a == m {
			return Metadata
		}
	}
	if a.IsLoopback() || a.IsUnspecified() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() {
		return Private
	}
	for _, p := range privateRanges {
		if p.Contains(a) {
			return Private
		}
	}
	return Public
}
