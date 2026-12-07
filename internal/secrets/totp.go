package secrets

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Another algorithm, step or length is refused when the seed is set, not when a code is typed.
const (
	codeStep   = 30 * time.Second
	codeDigits = 6
	minSeed    = 10
)

// Its errors never repeat it.
func parseSeed(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(strings.ToLower(s), "otpauth://") {
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(u.Host, "totp") {
			return nil, fmt.Errorf("an otpauth address of a TOTP code (otpauth://totp/...), not another kind")
		}
		q := u.Query()
		if a := q.Get("algorithm"); a != "" && !strings.EqualFold(a, "SHA1") {
			return nil, fmt.Errorf("only codes of HMAC-SHA1 are made, not another algorithm")
		}
		if d := q.Get("digits"); d != "" && d != "6" {
			return nil, fmt.Errorf("only codes of 6 digits are made")
		}
		if p := q.Get("period"); p != "" && p != "30" {
			return nil, fmt.Errorf("only codes of a 30 second step are made")
		}
		s = q.Get("secret")
	}
	s = strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(s))
	s = strings.TrimRight(s, "=")
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("a seed in base32 (the letters A to Z and digits 2 to 7), or an otpauth://totp address")
	}
	if len(seed) < minSeed {
		return nil, fmt.Errorf("a seed of at least 16 base32 characters")
	}
	return seed, nil
}

func totpCode(seed []byte, at time.Time) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(at.Unix()/int64(codeStep/time.Second)))
	mac := hmac.New(sha1.New, seed)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", codeDigits, n%1000000)
}

func left(at time.Time) time.Duration {
	step := int64(codeStep)
	return time.Duration(step - at.UnixNano()%step)
}
