package main

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestListenAddr(t *testing.T) {
	for raw, want := range map[string]string{
		"100.64.0.5:4331":         "100.64.0.5:4331",
		"172.20.0.1:0":            "172.20.0.1:0",
		"[fd00::5]:4331":          "[fd00::5]:4331",
		"[::ffff:10.0.0.2]:4331":  "10.0.0.2:4331",
		"127.0.0.1:4331":          "loopback",
		"[::1]:4331":              "loopback",
		"0.0.0.0:4331":            "every address",
		"[::]:4331":               "every address",
		"[fe80::1%eth0]:4331":     "zone",
		"224.0.0.1:4331":          "multicast",
		"pc.example.test:4331":    "an IP address",
		"100.64.0.5":              "an IP address",
		"100.64.0.5:99999":        "an IP address",
		"https://100.64.0.5:4331": "an IP address",
	} {
		ap, err := listenAddr(raw)
		switch {
		case strings.Contains(want, ":"):
			if err != nil || ap.String() != want {
				t.Errorf("%s: %v %v, want %s", raw, ap, err, want)
			}
		case err == nil || !strings.Contains(err.Error(), want):
			t.Errorf("%s: %v %v, want an error about %s", raw, ap, err, want)
		}
	}
}

// The daemon makes a certificate for the address, keeps it, and makes it again when it is not for the address or
// near its end. It is a server's, for that address alone: no authority, so it signs nothing else.
func TestSelfSignedCertificate(t *testing.T) {
	data := t.TempDir()
	ip := netip.MustParseAddr("100.64.0.5")
	now := time.Now()
	cert, names, file, made, err := remoteCert(data, ip, "", "", now)
	if err != nil || !made || len(names) != 0 || file != filepath.Join(data, "tls", "cert.pem") {
		t.Fatalf("made: %v %v %q %v", err, made, file, names)
	}
	leaf := cert.Leaf
	if leaf == nil {
		if leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			t.Fatal(err)
		}
	}
	if leaf.IsCA || !leaf.BasicConstraintsValid || leaf.KeyUsage&x509.KeyUsageCertSign != 0 {
		t.Errorf("an authority: IsCA %v, key usage %v", leaf.IsCA, leaf.KeyUsage)
	}
	if len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(ip.AsSlice()) || len(leaf.DNSNames) != 0 {
		t.Errorf("names: %v %v", leaf.IPAddresses, leaf.DNSNames)
	}
	if len(leaf.SubjectKeyId) == 0 || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("key id %x, extended usage %v", leaf.SubjectKeyId, leaf.ExtKeyUsage)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(data, "tls", "key.pem")); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("the key's mode: %v %v", fi.Mode(), err)
		}
	}
	if !regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`).MatchString(fingerprint(cert)) {
		t.Errorf("fingerprint %q", fingerprint(cert))
	}

	// Kept across starts.
	again, _, _, made, err := remoteCert(data, ip, "", "", now.Add(24*time.Hour))
	if err != nil || made || fingerprint(again) != fingerprint(cert) {
		t.Errorf("a second start: made %v, %v", made, err)
	}
	// Made again for another address, and near its end.
	other, _, _, made, err := remoteCert(data, netip.MustParseAddr("100.64.0.6"), "", "", now)
	if err != nil || !made || fingerprint(other) == fingerprint(cert) {
		t.Errorf("another address: made %v, %v", made, err)
	}
	if _, _, _, made, err := remoteCert(data, netip.MustParseAddr("100.64.0.6"), "", "", now.Add(selfSignedLife-renewBefore+time.Hour)); err != nil || !made {
		t.Errorf("near its end: made %v, %v", made, err)
	}
	// A file that is no certificate is made again too.
	if err := os.WriteFile(filepath.Join(data, "tls", "cert.pem"), []byte("not a certificate"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, made, err := remoteCert(data, ip, "", "", now); err != nil || !made {
		t.Errorf("over a broken file: made %v, %v", made, err)
	}
}

// A client that trusts the file the daemon names (and nothing else) speaks TLS with the listener, for its address;
// for another name it refuses. The listener is serve's: openRemote and bind.
func TestSelfSignedHandshake(t *testing.T) {
	data := t.TempDir()
	// 127.0.0.1 is the one address a test may listen on; listenAddr refuses it for serve, openRemote does not.
	remote, err := openRemote(data, netip.MustParseAddrPort("127.0.0.1:0"), "", "", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.bind(); err != nil {
		t.Fatal(err)
	}
	ln, file := remote.ln, remote.file
	// The clients below that refuse the certificate are no news.
	srv := &http.Server{ErrorLog: log.New(io.Discard, "", 0), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.TLS.NegotiatedProtocol+"|"+tls.VersionName(r.TLS.Version))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	if remote.addr != ln.Addr().String() || !strings.HasPrefix(remote.addr, "127.0.0.1:") {
		t.Errorf("the address served %q, the listener's %q", remote.addr, ln.Addr())
	}

	pemData, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pemData) {
		t.Fatal("the file holds no certificate")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}}
	res, err := client.Get("https://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatalf("a client that trusts the file: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "http/1.1|TLS 1.3" {
		t.Errorf("negotiated %q, want HTTP/1.1 over TLS 1.3", body)
	}
	// Another name for the same address is refused: the certificate names the IP address alone.
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	other := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "localhost"}}}
	if res, err := other.Get("https://127.0.0.1:" + port + "/"); err == nil {
		res.Body.Close()
		t.Error("a client asking for localhost took the certificate")
	}
	// A client that trusts nothing in particular refuses it.
	if res, err := http.Get("https://" + ln.Addr().String() + "/"); err == nil {
		res.Body.Close()
		t.Error("a client without the file took the certificate")
	}
	// TLS 1.1 is refused.
	if conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: roots, MaxVersion: tls.VersionTLS11}); err == nil {
		conn.Close()
		t.Error("TLS 1.1 was taken")
	}
}

// The owner's certificate must name the address; its names are what a Host may give besides it.
func TestOwnersCertificate(t *testing.T) {
	dir := t.TempDir()
	ip := netip.MustParseAddr("100.64.0.5")
	certPEM, keyPEM, err := selfSigned(ip, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	os.WriteFile(certFile, certPEM, 0o644)
	os.WriteFile(keyFile, keyPEM, 0o600)
	cert, _, file, made, err := remoteCert(dir, ip, certFile, keyFile, time.Now())
	if err != nil || made || file != certFile || len(cert.Certificate) == 0 {
		t.Errorf("the owner's: %v made %v file %q", err, made, file)
	}
	if _, err := os.Stat(filepath.Join(dir, "tls")); !os.IsNotExist(err) {
		t.Errorf("a certificate of the daemon's was made beside the owner's: %v", err)
	}
	for _, c := range []struct {
		ip         string
		cert, key  string
		now        time.Time
		wantErrHas string
	}{
		{"100.64.0.6", certFile, keyFile, time.Now(), "not for 100.64.0.6"},
		{"100.64.0.5", certFile, "", time.Now(), "go together"},
		{"100.64.0.5", "", keyFile, time.Now(), "go together"},
		{"100.64.0.5", certFile, filepath.Join(dir, "none.pem"), time.Now(), "--tls-cert"},
		{"100.64.0.5", certFile, keyFile, time.Now().Add(3 * selfSignedLife), "ended"},
	} {
		if _, _, _, _, err := remoteCert(dir, netip.MustParseAddr(c.ip), c.cert, c.key, c.now); err == nil || !strings.Contains(err.Error(), c.wantErrHas) {
			t.Errorf("%+v: %v, want an error about %q", c, err, c.wantErrHas)
		}
	}
}
