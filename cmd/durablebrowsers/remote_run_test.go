package main

import (
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// While the daemon runs, the owner's certificate is taken again when its files change and still fit; one that does
// not fit leaves the one in use. The daemon's own is made again near its end.
func TestCertificateTakenAgain(t *testing.T) {
	dir := t.TempDir()
	ip := netip.MustParseAddr("100.64.0.5")
	now := time.Now()
	write := func(certFile, keyFile string, forIP netip.Addr) {
		t.Helper()
		c, k, err := selfSigned(forIP, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(certFile, c, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keyFile, k, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	certFile, keyFile := filepath.Join(dir, "own.crt"), filepath.Join(dir, "own.key")
	write(certFile, keyFile, ip)
	remote, err := openRemote(dir, netip.AddrPortFrom(ip, 4331), certFile, keyFile, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	clock := now
	remote.certs.now, remote.certs.checked = func() time.Time { return clock }, clock
	served := func(src *certSource) string {
		t.Helper()
		c, err := src.get(nil)
		if err != nil {
			t.Fatal(err)
		}
		return fingerprint(*c)
	}
	first := served(remote.certs)
	touch := func(n int) {
		at := now.Add(time.Duration(n) * time.Second)
		os.Chtimes(certFile, at, at)
	}

	// Renewed on disk: taken at the next look, not before.
	write(certFile, keyFile, ip)
	touch(1)
	if served(remote.certs) != first {
		t.Error("taken before a minute passed")
	}
	clock = clock.Add(certCheckEvery)
	second := served(remote.certs)
	if second == first {
		t.Fatal("the renewed files were not taken")
	}
	// Files that do not fit (another address) are not taken.
	write(certFile, keyFile, netip.MustParseAddr("100.64.0.6"))
	touch(2)
	clock = clock.Add(certCheckEvery)
	if served(remote.certs) != second {
		t.Error("a certificate for another address was taken")
	}

	// The daemon's own: made again once it is within 30 days of its end, into the file clients trust.
	own, err := openRemote(t.TempDir(), netip.AddrPortFrom(ip, 4331), "", "", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	clock = now
	own.certs.now, own.certs.checked = func() time.Time { return clock }, clock
	before := served(own.certs)
	clock = now.Add(selfSignedLife - renewBefore + time.Hour)
	after := served(own.certs)
	if after == before {
		t.Error("the daemon's certificate was not made again near its end")
	}
	if c, _, _, made, err := remoteCert(filepath.Dir(filepath.Dir(own.file)), ip, "", "", clock); err != nil || made || fingerprint(c) != after {
		t.Errorf("the file clients trust is not the new certificate: made %v, %v", made, err)
	}
}

// The names of the owner's certificate a Host may give beyond loopback: none of this machine.
func TestRemoteNames(t *testing.T) {
	got := remoteNames([]string{"pc.example.net", "LOCALHOST", "localhost.", "x.localhost", "*.localhost", "*.corp.example", "127.0.0.1", "::1", "PC2.Example.Net."})
	if want := []string{"pc.example.net", "*.corp.example", "pc2.example.net"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// The listener beyond loopback holds a cap of connections: one more waits until one closes.
func TestCappedListener(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := capped(raw, 1)
	defer ln.Close()
	accepted := make(chan net.Conn, 2)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()
	dial := func() {
		c, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
	}
	dial()
	first := <-accepted
	dial()
	select {
	case <-accepted:
		t.Fatal("a second connection was taken over the cap")
	case <-time.After(200 * time.Millisecond):
	}
	first.Close()
	select {
	case c := <-accepted:
		c.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting connection was not taken after one closed")
	}
	if !strings.HasPrefix(raw.Addr().String(), "127.0.0.1:") {
		t.Errorf("listened on %s", raw.Addr())
	}
}
