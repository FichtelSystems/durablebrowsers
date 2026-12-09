package keys

import (
	"strings"
	"testing"
)

func TestTheDaemonKeyProves(t *testing.T) {
	k, err := NewDaemonKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewDaemonKey()
	if err != nil {
		t.Fatal(err)
	}
	if k.Public() == other.Public() || k.Public() == "" {
		t.Fatal("two starts with one key")
	}
	challenge, addr := strings.Repeat("ab", 32), "0123456789abcdef0123456789abcdef.localhost:4330"
	sig, err := k.Prove(challenge, addr)
	if err != nil {
		t.Fatal(err)
	}
	if !CheckDaemon(k.Public(), challenge, addr, sig) {
		t.Fatal("a proof does not check with its key")
	}
	otherSig, _ := other.Prove(challenge, addr)
	for what, ok := range map[string]bool{
		"another key's proof":       CheckDaemon(k.Public(), challenge, addr, otherSig),
		"under another key":         CheckDaemon(other.Public(), challenge, addr, sig),
		"of another challenge":      CheckDaemon(k.Public(), strings.Repeat("ba", 32), addr, sig),
		"for another address":       CheckDaemon(k.Public(), challenge, "localhost:4330", sig),
		"no proof":                  CheckDaemon(k.Public(), challenge, addr, ""),
		"no key":                    CheckDaemon("", challenge, addr, sig),
		"a page's session message":  verifyRaw(k, SessionMessage("l_x", challenge, addr), sig),
		"a key that is not base64":  CheckDaemon("!!", challenge, addr, sig),
		"a proof that is not b64":   CheckDaemon(k.Public(), challenge, addr, "!!"),
		"a proof of the wrong size": CheckDaemon(k.Public(), challenge, addr, sig[:40]),
	} {
		if ok {
			t.Errorf("%s checks", what)
		}
	}
}

func verifyRaw(k *DaemonKey, msg []byte, sig string) bool {
	return CheckDaemon(k.Public(), string(msg), "", sig)
}
