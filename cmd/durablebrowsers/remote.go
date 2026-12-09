package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

// The listener beyond loopback (#71): `serve --listen IP:PORT` serves the API and MCP there over TLS, to keys
// alone (api.Remote). The certificate is the owner's (--tls-cert, --tls-key) or one the daemon makes for the
// address and keeps in the data folder (tls/cert.pem), self-signed: a client trusts that file. It is no
// authority: whoever takes its key can pass for this one address and nothing else.

const (
	tlsDir         = "tls"
	tlsCertName    = "cert.pem"
	tlsKeyName     = "key.pem"
	selfSignedLife = 2 * 365 * 24 * time.Hour
	// renewBefore is how long before its end a self-signed certificate is made again.
	renewBefore = 30 * 24 * time.Hour
)

// listenAddr reads --listen: an IP address of this machine and a port. Loopback is served already, and every
// address at once (0.0.0.0, [::]) is not what the owner chose: the address is the one clients reach.
func listenAddr(raw string) (netip.AddrPort, error) {
	bad := func(why string) (netip.AddrPort, error) {
		return netip.AddrPort{}, fmt.Errorf("--listen %q: %s", raw, why)
	}
	ap, err := netip.ParseAddrPort(raw)
	if err != nil {
		return bad("an IP address of this machine and a port, such as 100.64.0.5:4331 or [fd00::5]:4331")
	}
	ip := ap.Addr().Unmap()
	switch {
	case ip.Zone() != "":
		return bad("an address with a zone (%eth0) is not taken: name an address that is not link-local")
	case ip.IsLoopback():
		return bad("loopback is served already (127.0.0.1 and [::1] on --port): --listen is an address other machines reach")
	case ip.IsUnspecified():
		return bad("0.0.0.0 and [::] are every address of this machine: name the one clients reach (WSL's adapter, a VPN address)")
	case ip.IsMulticast():
		return bad("a multicast address is no address of this machine")
	}
	return netip.AddrPortFrom(ip, ap.Port()), nil
}

// remoteCert is the certificate the listener beyond loopback serves, the names it is for besides its IP
// address, and the file a client trusts: the owner's files when given (they must name ip), else the
// self-signed one in the data folder, made when it is missing, not for ip, or near its end.
func remoteCert(data string, ip netip.Addr, certFile, keyFile string, now time.Time) (cert tls.Certificate, names []string, file string, made bool, err error) {
	if certFile != "" || keyFile != "" {
		if certFile == "" || keyFile == "" {
			return tls.Certificate{}, nil, "", false, errors.New("--tls-cert and --tls-key go together")
		}
		cert, err = tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return tls.Certificate{}, nil, "", false, fmt.Errorf("--tls-cert, --tls-key: %w", err)
		}
		if why := unfit(cert.Leaf, ip, now, 0); why != "" {
			return tls.Certificate{}, nil, "", false, fmt.Errorf("--tls-cert %s: %s", certFile, why)
		}
		return cert, remoteNames(cert.Leaf.DNSNames), certFile, false, nil
	}
	dir := filepath.Join(data, tlsDir)
	file = filepath.Join(dir, tlsCertName)
	keyPath := filepath.Join(dir, tlsKeyName)
	if c, err := tls.LoadX509KeyPair(file, keyPath); err == nil && unfit(c.Leaf, ip, now, renewBefore) == "" && !c.Leaf.IsCA {
		// Kept: the key is closed to others again, whatever was done to it meanwhile.
		if err := winapp.RestrictDir(dir); err != nil {
			return tls.Certificate{}, nil, "", false, fmt.Errorf("the certificate's folder: %w", err)
		}
		if err := winapp.RestrictFile(keyPath); err != nil {
			return tls.Certificate{}, nil, "", false, fmt.Errorf("the certificate's key: %w", err)
		}
		return c, nil, file, false, nil
	}
	certPEM, keyPEM, err := selfSigned(ip, now)
	if err != nil {
		return tls.Certificate{}, nil, "", false, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tls.Certificate{}, nil, "", false, err
	}
	if err := writeSecretFile(keyPath, keyPEM); err != nil {
		return tls.Certificate{}, nil, "", false, fmt.Errorf("the certificate's key: %w", err)
	}
	if err := writeFileWhole(file, certPEM, 0o644); err != nil {
		return tls.Certificate{}, nil, "", false, fmt.Errorf("the certificate: %w", err)
	}
	cert, err = tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, nil, "", false, err
	}
	return cert, nil, file, true, nil
}

// unfit says why a certificate does not do for ip now (or within margin of now), "" when it does.
func unfit(leaf *x509.Certificate, ip netip.Addr, now time.Time, margin time.Duration) string {
	if leaf == nil {
		return "no certificate in the file"
	}
	if err := leaf.VerifyHostname(ip.String()); err != nil {
		return "it is not for " + ip.String() + ", so a client would refuse it"
	}
	if now.Before(leaf.NotBefore) {
		return "it is not valid yet"
	}
	if !now.Add(margin).Before(leaf.NotAfter) {
		return "it ended, or ends within " + margin.String()
	}
	return ""
}

// selfSigned makes a certificate for ip alone, signed by its own key (ECDSA P-256): a server's, not an
// authority's, so that it can sign nothing else.
func selfSigned(ip netip.Addr, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, err
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	var spki struct {
		Algorithm pkix.AlgorithmIdentifier
		PublicKey asn1.BitString
	}
	if _, err := asn1.Unmarshal(pub, &spki); err != nil {
		return nil, nil, err
	}
	skid := sha1.Sum(spki.PublicKey.Bytes)
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "durablebrowsers " + ip.String()},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(selfSignedLife),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		IPAddresses:           []net.IP{ip.AsSlice()},
		SubjectKeyId:          skid[:],
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), nil
}

// fingerprint is a certificate's SHA-256 as a client shows it: AB:CD:…
func fingerprint(cert tls.Certificate) string {
	if len(cert.Certificate) == 0 {
		return ""
	}
	sum := sha256.Sum256(cert.Certificate[0])
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var b strings.Builder
	for i := 0; i < len(h); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(h[i : i+2])
	}
	return b.String()
}

// remoteTLS is the listener's TLS: 1.2 at least, HTTP/1.1 alone (a socket upgrades on it), the certificate of
// the moment.
func remoteTLS(get func(*tls.ClientHelloInfo) (*tls.Certificate, error)) *tls.Config {
	return &tls.Config{GetCertificate: get, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
}

// remoteListener is the listener beyond loopback, with what serve says of it.
type remoteListener struct {
	at    netip.AddrPort
	addr  string       // what it listens on, IP:PORT
	names []string     // its certificate's host names besides the IP address
	file  string       // the certificate a client trusts
	sum   string       // its SHA-256 at the start
	made  bool         // the daemon made it now
	certs *certSource  // what each handshake is served
	ln    net.Listener // TLS; nil until bind
}

const (
	// maxRemoteConns is how many connections the listener beyond loopback holds at once: a peer that opens more
	// waits, and loopback is not starved of descriptors.
	maxRemoteConns = 256
	// bindAgain is how often an address that is not there yet (a VPN that comes up after the daemon) is tried.
	bindAgain = 10 * time.Second
	// certCheckEvery is how often the certificate's files are looked at again while the daemon runs.
	certCheckEvery = time.Minute
)

// openRemote makes or loads the certificate for at; bind listens.
func openRemote(data string, at netip.AddrPort, certFile, keyFile string, log *slog.Logger) (*remoteListener, error) {
	now := time.Now()
	cert, names, file, made, err := remoteCert(data, at.Addr(), certFile, keyFile, now)
	if err != nil {
		return nil, err
	}
	src := &certSource{data: data, ip: at.Addr(), certFile: certFile, keyFile: keyFile, log: log, cert: &cert,
		stamp: fileStamp(certFile, keyFile), checked: now, now: time.Now}
	if certFile != "" && !now.Add(renewBefore).Before(cert.Leaf.NotAfter) {
		log.Warn("the certificate ends soon: renew its files, the daemon takes them within a minute", "certificate", certFile,
			"ends", cert.Leaf.NotAfter.Format(time.DateOnly))
	}
	return &remoteListener{at: at, addr: at.String(), names: names, file: file, sum: fingerprint(cert), made: made, certs: src}, nil
}

// bind listens on the address, TLS on a cap of connections. On port 0 the address it got is the one served.
func (r *remoteListener) bind() error {
	ln, err := net.Listen("tcp", r.at.String())
	if err != nil {
		return err
	}
	if r.at.Port() == 0 {
		r.addr = ln.Addr().String()
	}
	r.ln = tls.NewListener(capped(ln, maxRemoteConns), remoteTLS(r.certs.get))
	return nil
}

// certSource is the certificate each handshake is served: the owner's files taken again when they change (a
// certificate renewed on disk), the daemon's own made again near its end, each looked at once a minute at most.
type certSource struct {
	data, certFile, keyFile string
	ip                      netip.Addr
	log                     *slog.Logger
	now                     func() time.Time

	mu      sync.Mutex
	cert    *tls.Certificate
	stamp   string
	checked time.Time
}

func (c *certSource) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := c.now(); now.Sub(c.checked) >= certCheckEvery {
		c.checked = now
		c.refresh(now)
	}
	return c.cert, nil
}

func (c *certSource) refresh(now time.Time) {
	if c.certFile != "" {
		stamp := fileStamp(c.certFile, c.keyFile)
		if stamp == c.stamp {
			return
		}
		c.stamp = stamp
		cert, err := tls.LoadX509KeyPair(c.certFile, c.keyFile)
		if err == nil {
			if why := unfit(cert.Leaf, c.ip, now, 0); why != "" {
				err = errors.New(why)
			}
		}
		if err != nil {
			c.log.Warn("the certificate's files changed and do not do: the one in use is kept", "certificate", c.certFile, "err", err)
			return
		}
		c.cert = &cert
		c.log.Info("took the certificate's files again", "certificate", c.certFile, "sha256", fingerprint(cert))
		return
	}
	if unfit(c.cert.Leaf, c.ip, now, renewBefore) == "" {
		return
	}
	cert, _, file, _, err := remoteCert(c.data, c.ip, "", "", now)
	if err != nil {
		c.log.Warn("the certificate ends soon and no new one could be made", "err", err)
		return
	}
	c.cert = &cert
	c.log.Info("made a new certificate for the address beyond loopback: clients trust the new file", "certificate", file,
		"sha256", fingerprint(cert))
}

// fileStamp says whether files changed: their times and sizes.
func fileStamp(paths ...string) string {
	var b strings.Builder
	for _, p := range paths {
		if p == "" {
			continue
		}
		if fi, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%d/%d|", fi.ModTime().UnixNano(), fi.Size())
		} else {
			b.WriteString("none|")
		}
	}
	return b.String()
}

// remoteNames are the DNS names of the owner's certificate that a Host may give beyond loopback: none of this
// machine (localhost and the names under it, which a mkcert certificate holds) and no IP address written as a
// name.
func remoteNames(dns []string) []string {
	var out []string
	for _, n := range dns {
		n = strings.ToLower(strings.TrimSuffix(n, "."))
		if n == "" || n == "localhost" || strings.HasSuffix(n, ".localhost") || net.ParseIP(n) != nil {
			continue
		}
		out = append(out, n)
	}
	return out
}

// capped holds at most n connections of ln at once: Accept waits for one to close.
func capped(ln net.Listener, n int) net.Listener {
	return &cappedListener{Listener: ln, room: make(chan struct{}, n), done: make(chan struct{})}
}

type cappedListener struct {
	net.Listener
	room chan struct{}
	done chan struct{}
	once sync.Once
}

func (l *cappedListener) Accept() (net.Conn, error) {
	select {
	case l.room <- struct{}{}:
	case <-l.done:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.room
		return nil, err
	}
	return &cappedConn{Conn: c, free: sync.OnceFunc(func() { <-l.room })}, nil
}

func (l *cappedListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type cappedConn struct {
	net.Conn
	free func()
}

func (c *cappedConn) Close() error {
	err := c.Conn.Close()
	c.free()
	return err
}

// serverLog writes what net/http says of the listener beyond loopback: a handshake that failed (a scanner, a
// client without the certificate) is no news at the default level, anything else is.
type serverLog struct{ log *slog.Logger }

func (s serverLog) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	if strings.Contains(msg, "TLS handshake error") {
		s.log.Debug(msg)
	} else {
		s.log.Warn(msg)
	}
	return len(p), nil
}

// writeSecretFile writes a file only this user reads, whole: a temporary file renamed into place.
func writeSecretFile(path string, data []byte) error {
	if err := writeFileWhole(path, data, 0o600); err != nil {
		return err
	}
	return winapp.RestrictFile(path)
}

func writeFileWhole(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		// Windows takes a mode only as read-only or not; the folder's access list holds there.
		if runtime.GOOS != "windows" {
			tmp.Close()
			return err
		}
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
