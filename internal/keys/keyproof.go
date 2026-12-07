package keys

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const keyProofDomain = "durablebrowsers key proof v1\x00"

const decoyDomain = "durablebrowsers key proof decoy v1\x00"

const KeyProofs = 2

// ValidKeyID reports whether id may be the id of a key, as it stands in "dbk_<id>_<secret>".
func ValidKeyID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

func keyProof(k []byte, id, challenge string) string {
	m := hmac.New(sha256.New, k)
	m.Write([]byte(keyProofDomain + id + "\x00" + challenge))
	return hex.EncodeToString(m.Sum(nil))
}

// A slot with no secret behind it (an unknown, revoked or ended key, or no kept secret) gets a decoy.
func (o *Owner) ProveKey(st *store.Store, id, challenge string, now time.Time) ([KeyProofs]string, error) {
	var hashes [KeyProofs][]byte
	k, err := st.Key("k_" + id)
	switch {
	case err == nil:
		at := now.UnixMilli()
		if k.Valid(at) {
			hashes[0] = k.Hash
			if k.PrevHash != nil && at < k.PrevUntil {
				hashes[1] = k.PrevHash
			}
		}
	case !errors.Is(err, store.ErrNotFound):
		return [KeyProofs]string{}, err
	}
	var out [KeyProofs]string
	for i, h := range hashes {
		d := hmac.New(sha256.New, []byte(o.token))
		d.Write([]byte(decoyDomain))
		d.Write([]byte{byte(i)})
		decoy := d.Sum(nil)
		if len(h) == 0 {
			h = decoy
		}
		out[i] = keyProof(h, id, challenge)
	}
	return out, nil
}

// KeyProof is what the holder of the key sent ("dbk_<id>_<secret>") expects of ProveKey for the challenge.
func KeyProof(sent, challenge string) (id, proof string, ok bool) {
	id, secret, ok := split(sent, Prefix)
	if !ok || !ValidKeyID(id) {
		return "", "", false
	}
	sum := sha256.Sum256([]byte(secret))
	return id, keyProof(sum[:], id, challenge), true
}
