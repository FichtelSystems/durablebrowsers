package keys

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type pageKey struct {
	priv *ecdsa.PrivateKey
	spki []byte
}

func testKey(t *testing.T) pageKey {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return pageKey{priv, spki}
}

func (k pageKey) sign(t *testing.T, msg []byte) []byte {
	t.Helper()
	sum := sha256.Sum256(msg)
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	s.FillBytes(out[32:])
	return out
}

const (
	vectorKey = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEhmSIInyLLI08HTgQwvd-zA2zWarQcns1R9YPrHoxJWxkZa6nQsCK0OVFkwmD39XliL1qrHuSFXJBU4e75WUj2g"
	vectorSig = "CPyv87N27nZ2boNmQ25qh6Ag_9KpyXnvxw4gC-_A31zQVVTFy2uMxa4MqDtwYjDMBnVbOmREWvemdY_WGuWJaA"
)

func TestSessionSignatureOfWebCrypto(t *testing.T) {
	spki, _ := base64.RawURLEncoding.DecodeString(vectorKey)
	sig, _ := base64.RawURLEncoding.DecodeString(vectorSig)
	pub, err := ParseLoginKey(spki)
	if err != nil {
		t.Fatal(err)
	}
	n := strings.Repeat("n", 32)
	if !verify(pub, SessionMessage("l_abc", n, "127.0.0.1:4330"), sig) {
		t.Fatal("Web Crypto's signature does not check")
	}
	for name, msg := range map[string][]byte{
		"another address": SessionMessage("l_abc", n, "127.0.0.1:4331"),
		"another login":   SessionMessage("l_abd", n, "127.0.0.1:4330"),
		"another nonce":   SessionMessage("l_abc", strings.Repeat("m", 32), "127.0.0.1:4330"),
	} {
		if verify(pub, msg, sig) {
			t.Errorf("the signature checks for %s", name)
		}
	}
}

func TestParseLoginKey(t *testing.T) {
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der384, _ := x509.MarshalPKIXPublicKey(&p384.PublicKey)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 1024)
	derRSA, _ := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	for name, bad := range map[string][]byte{"none": nil, "garbage": []byte("not a key"), "P-384": der384, "RSA": derRSA, "too long": make([]byte, 300)} {
		if _, err := ParseLoginKey(bad); err == nil {
			t.Errorf("%s taken for a key", name)
		}
	}
	if _, err := ParseLoginKey(testKey(t).spki); err != nil {
		t.Error(err)
	}
}

func TestLoginOfAKey(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	k := testKey(t)
	const addr = "127.0.0.1:4330"
	if _, err := RegisterLogin(st, "cookie", k.spki, addr); err == nil {
		t.Error("a login made by something that is neither the page nor the window")
	}
	if _, err := RegisterLogin(st, MadeByPage, []byte("x"), addr); err == nil {
		t.Error("a login of no key")
	}
	if _, err := RegisterLogin(st, MadeByPage, k.spki, ""); err == nil {
		t.Error("a login of no address")
	}
	l, err := RegisterLogin(st, MadeByPage, k.spki, addr)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidLoginID(l.ID) || l.Addr != addr || l.EndsAt-l.CreatedAt != LoginLife.Milliseconds() || len(l.Hash) != 0 {
		t.Errorf("the login: %+v", l)
	}
	n := strings.Repeat("a", 64)
	if got, err := CheckSession(st, l.ID, n, addr, k.sign(t, SessionMessage(l.ID, n, addr))); err != nil || got.ID != l.ID {
		t.Fatalf("a session of the login: %+v %v", got, err)
	}
	other := testKey(t)
	for name, try := range map[string]func() (store.Login, error){
		"on another address, signed for it": func() (store.Login, error) {
			return CheckSession(st, l.ID, n, "127.0.0.1:4331", k.sign(t, SessionMessage(l.ID, n, "127.0.0.1:4331")))
		},
		"on another address, signed for its own": func() (store.Login, error) {
			return CheckSession(st, l.ID, n, "127.0.0.1:4331", k.sign(t, SessionMessage(l.ID, n, addr)))
		},
		"another key": func() (store.Login, error) {
			return CheckSession(st, l.ID, n, addr, other.sign(t, SessionMessage(l.ID, n, addr)))
		},
		"another nonce": func() (store.Login, error) {
			return CheckSession(st, l.ID, n, addr, k.sign(t, SessionMessage(l.ID, "b"+n[1:], addr)))
		},
		"a short signature": func() (store.Login, error) { return CheckSession(st, l.ID, n, addr, []byte("x")) },
		"no such login": func() (store.Login, error) {
			return CheckSession(st, "l_nobody", n, addr, k.sign(t, SessionMessage("l_nobody", n, addr)))
		},
		"a bad id": func() (store.Login, error) { return CheckSession(st, "l_a b", n, addr, nil) },
	} {
		if _, err := try(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := st.RevokeLogin(l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckSession(st, l.ID, n, addr, k.sign(t, SessionMessage(l.ID, n, addr))); !errors.Is(err, ErrInvalid) {
		t.Errorf("an ended login: %v", err)
	}
}

func TestValidLoginID(t *testing.T) {
	for id, ok := range map[string]bool{"l_abc23": true, "l_a-b": true, "": false, "l_": false, "abc": false, "l_a_b": false, "l_a b": false, "l_" + strings.Repeat("a", 65): false, "l_" + strings.Repeat("a", 64): true} {
		if ValidLoginID(id) != ok {
			t.Errorf("%q: want %v", id, ok)
		}
	}
}
