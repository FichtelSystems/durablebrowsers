package address

import (
	"net/netip"
	"testing"
)

func TestMetadataNamesAndMoreAddresses(t *testing.T) {
	for _, h := range []string{"metadata", "METADATA.", "metadata.google.internal", "Metadata.Google.Internal."} {
		if !MetadataName(h) {
			t.Errorf("%q is a metadata name", h)
		}
	}
	for _, h := range []string{"metadata.example.com", "mymetadata", "google.internal", "metadata.google.internal.evil.test"} {
		if MetadataName(h) {
			t.Errorf("%q is no metadata name", h)
		}
	}
	for _, a := range []string{"169.254.170.2", "100.100.100.200", "::ffff:100.100.100.200"} {
		if Classify(netip.MustParseAddr(a)) != Metadata {
			t.Errorf("%s is metadata", a)
		}
	}
	if got := Unembed(netip.MustParseAddr("64:ff9b::a00:1")); got != netip.MustParseAddr("10.0.0.1") {
		t.Errorf("Unembed NAT64: %v", got)
	}
	if got := Unembed(netip.MustParseAddr("2001:db8::1")); got != netip.MustParseAddr("2001:db8::1") {
		t.Errorf("Unembed leaves another address: %v", got)
	}
}
