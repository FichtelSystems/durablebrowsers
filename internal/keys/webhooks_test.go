package keys

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
)

// A send is signed over the domain, the time and the body under the SHA-256 of the secret, and checks under the secret alone.
func TestWebhookSignature(t *testing.T) {
	secret, hash, err := MintWebhook("w_abc")
	if err != nil || !strings.HasPrefix(secret, "dbw_abc_") {
		t.Fatalf("%q %v", secret, err)
	}
	sum := sha256.Sum256([]byte(secret))
	if !hmac.Equal(hash, sum[:]) {
		t.Fatal("the hash is not the SHA-256 of the secret")
	}
	body := []byte(`{"events":[]}`)
	header := SignWebhook(hash, 1700000000123, body)
	m := hmac.New(sha256.New, sum[:])
	m.Write([]byte("durablebrowsers webhook v1\x00" + strconv.Itoa(1700000000123) + "." + string(body)))
	if want := "t=1700000000123,v1=" + hex.EncodeToString(m.Sum(nil)); header != want {
		t.Errorf("%s, want %s", header, want)
	}
	if at, ok := CheckWebhook(secret, header, body); !ok || at != 1700000000123 {
		t.Errorf("check: %d %v", at, ok)
	}
	for name, c := range map[string]struct{ secret, header, body string }{
		"another body":   {secret, header, `{"events":[1]}`},
		"another secret": {secret + "x", header, string(body)},
		"another time":   {secret, strings.Replace(header, "t=1700000000123", "t=1700000000124", 1), string(body)},
		"no signature":   {secret, "t=1", string(body)},
		"nothing":        {secret, "", string(body)},
	} {
		if _, ok := CheckWebhook(c.secret, c.header, []byte(c.body)); ok {
			t.Errorf("%s passed", name)
		}
	}
}
