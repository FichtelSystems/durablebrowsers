package address

import (
	"net/netip"
	"testing"
)

func TestClassify(t *testing.T) {
	for addr, want := range map[string]Kind{
		"127.0.0.1": Private, "127.9.9.9": Private, "::1": Private, "0.0.0.0": Private, "::": Private,
		"10.0.0.1": Private, "172.16.0.1": Private, "172.31.255.255": Private, "192.168.0.1": Private,
		"169.254.1.1": Private, "fe80::1": Private, "fd12::1": Private, "fc00::1": Private, "100.64.0.1": Private,
		"100.127.255.255": Private, "198.18.0.1": Private, "224.0.0.1": Private, "ff02::1": Private, "fec0::1": Private,
		"0.1.2.3":         Private,
		"::ffff:10.0.0.1": Private, "::ffff:127.0.0.1": Private, "64:ff9b::a00:1": Private, "2002:a00:1::": Private,
		"::10.0.0.1": Private, "64:ff9b:1::1": Private, "2001:0:1::1": Private,
		"::ffff:8.8.8.8": Public, "64:ff9b::808:808": Public, "2002:808:808::": Public,
		"8.8.8.8": Public, "172.15.0.1": Public, "172.32.0.1": Public, "100.63.255.255": Public, "100.128.0.1": Public,
		"192.169.0.1": Public, "2606:4700::1111": Public, "2001:db8::1": Public,
		"169.254.169.254": Metadata, "fd00:ec2::254": Metadata, "::ffff:169.254.169.254": Metadata,
		"64:ff9b::a9fe:a9fe": Metadata, "2002:a9fe:a9fe::": Metadata, "::169.254.169.254": Metadata,
	} {
		if got := Classify(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Classify(%s) = %d, want %d", addr, got, want)
		}
	}
}
