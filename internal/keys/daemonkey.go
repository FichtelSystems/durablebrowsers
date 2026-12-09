package keys

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
)

// The daemon proves itself to the page (#108): a key pair of this start, in memory only, whose public half the
// page is handed with its login and checks the daemon's signature on its own challenge with, at each bearer and
// before it sends what the owner typed. A program that took the daemon's port while the daemon was away has no
// key the page knows.

const daemonDomain = "durablebrowsers daemon v1\x00"

// DaemonKey is the key of one start of the daemon. It is never written anywhere.
type DaemonKey struct {
	priv *ecdsa.PrivateKey
	spki string
}

func NewDaemonKey() (*DaemonKey, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, err
	}
	return &DaemonKey{priv: priv, spki: base64.RawURLEncoding.EncodeToString(der)}, nil
}

// Public is the public half as SPKI in base64url, as the page imports it.
func (k *DaemonKey) Public() string { return k.spki }

// DaemonMessage is what the daemon signs for a challenge of the page's: the domain string, the challenge and
// the daemon's address as the page's origin names it ("<label>.localhost:4330").
func DaemonMessage(challenge, addr string) []byte {
	return []byte(daemonDomain + challenge + "\x00" + addr)
}

// Prove signs the challenge for addr as Web Crypto verifies a signature: r and s of 32 bytes each, in
// base64url.
func (k *DaemonKey) Prove(challenge, addr string) (string, error) {
	sum := sha256.Sum256(DaemonMessage(challenge, addr))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, sum[:])
	if err != nil {
		return "", err
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	s.FillBytes(out[32:])
	return base64.RawURLEncoding.EncodeToString(out), nil
}

// CheckDaemon reports whether sig is the proof of the daemon whose public key is spki (base64url SPKI, as
// Public gives it) for the challenge on addr: what the page checks, for a command or a test.
func CheckDaemon(spki, challenge, addr, sig string) bool {
	der, err := base64.RawURLEncoding.DecodeString(spki)
	if err != nil {
		return false
	}
	pub, err := ParseLoginKey(der)
	if err != nil {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}
	return verify(pub, DaemonMessage(challenge, addr), raw)
}
