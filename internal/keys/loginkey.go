package keys

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The page never sends a secret again.

const sessionDomain = "durablebrowsers session v1\x00"

const maxLoginKey = 256

func ValidLoginID(id string) bool {
	rest, ok := strings.CutPrefix(id, "l_")
	if !ok || len(rest) < 1 || len(rest) > 64 {
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func ParseLoginKey(spki []byte) (*ecdsa.PublicKey, error) {
	if len(spki) == 0 || len(spki) > maxLoginKey {
		return nil, errors.New("the public key is no ECDSA P-256 key in SPKI")
	}
	k, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, errors.New("the public key is no ECDSA P-256 key in SPKI")
	}
	pub, ok := k.(*ecdsa.PublicKey)
	if !ok || pub.Curve.Params().Name != "P-256" {
		return nil, errors.New("the public key is no ECDSA P-256 key in SPKI")
	}
	return pub, nil
}

func RegisterLogin(st *store.Store, madeBy string, spki []byte, addr string) (store.Login, error) {
	if madeBy != MadeByPage && madeBy != MadeByWindow {
		return store.Login{}, fmt.Errorf("a login is made by the page or the window, not %q", madeBy)
	}
	if _, err := ParseLoginKey(spki); err != nil {
		return store.Login{}, err
	}
	if addr == "" {
		return store.Login{}, errors.New("a login needs the address it signs in at")
	}
	now := store.Now()
	if err := st.PruneLogins(now - keepEnded.Milliseconds()); err != nil {
		return store.Login{}, err
	}
	l := store.Login{ID: store.NewID("l_", 8), PublicKey: append([]byte(nil), spki...), Addr: addr, MadeBy: madeBy, CreatedAt: now, LastUsedAt: now, EndsAt: now + LoginLife.Milliseconds()}
	if err := st.CreateLogin(l); err != nil {
		return store.Login{}, err
	}
	return l, nil
}

func EndLoginsAtStart(st *store.Store) ([]string, error) {
	return st.RevokeLoginsMadeBy(MadeByPage)
}

// The daemon checks it with the address it listens on, never one the request names.
func SessionMessage(id, nonce, addr string) []byte {
	return []byte(sessionDomain + id + "\x00" + nonce + "\x00" + addr)
}

func verify(pub *ecdsa.PublicKey, msg, sig []byte) bool {
	if len(sig) != 64 {
		return false
	}
	der, err := asn1.Marshal(struct{ R, S *big.Int }{new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])})
	if err != nil {
		return false
	}
	sum := sha256.Sum256(msg)
	return ecdsa.VerifyASN1(pub, sum[:], der)
}

// Any refusal is ErrInvalid, which never says why.
func CheckSession(st *store.Store, id, nonce, addr string, sig []byte) (store.Login, error) {
	if !ValidLoginID(id) || addr == "" {
		return store.Login{}, ErrInvalid
	}
	l, err := st.Login(id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Login{}, ErrInvalid
	}
	if err != nil {
		return store.Login{}, err
	}
	now := store.Now()
	if !l.Valid(now) || l.Addr != addr {
		return store.Login{}, ErrInvalid
	}
	pub, err := ParseLoginKey(l.PublicKey)
	if err != nil || !verify(pub, SessionMessage(id, nonce, addr), sig) {
		return store.Login{}, ErrInvalid
	}
	TouchLogin(st, &l, now)
	return l, nil
}

func TouchLogin(st *store.Store, l *store.Login, now int64) {
	if now-l.LastUsedAt >= touchEvery.Milliseconds() {
		_ = st.TouchLogin(l.ID, now)
		l.LastUsedAt = now
	}
}
