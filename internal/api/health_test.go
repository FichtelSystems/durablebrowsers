package api_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

// Health proves the daemon holds the owner's token without sending it: a command checks the proof before it
// sends the token anywhere.
func TestHealthProvesTheOwnersToken(t *testing.T) {
	d := start(t, t.TempDir(), false)
	var h struct {
		OK    bool   `json:"ok"`
		Proof string `json:"proof"`
	}
	read := func(challenge string) int {
		h.Proof = ""
		res, err := http.Get(d.url + "/api/v1/health?challenge=" + url.QueryEscape(challenge))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode == 200 {
			if err := json.NewDecoder(res.Body).Decode(&h); err != nil || !h.OK {
				t.Fatalf("health: %v %+v", err, h)
			}
		}
		return res.StatusCode
	}
	res, err := http.Get(d.url + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Errorf("health without a challenge: %d", res.StatusCode)
	}

	challenge := strings.Repeat("aB3_-", 7) // 35
	if code := read(challenge); code != 200 {
		t.Fatalf("a good challenge: %d", code)
	}
	token := d.owner.Token()
	if h.Proof != keys.Prove(token, challenge) || strings.Contains(h.Proof, token) {
		t.Errorf("the proof: %q", h.Proof)
	}
	if h.Proof == keys.Prove("another token", challenge) {
		t.Error("another token makes the same proof")
	}
	// Not the HMAC of the bare challenge, which is what anything else keyed by the token might make.
	bare := hmac.New(sha256.New, []byte(token))
	bare.Write([]byte(challenge))
	if h.Proof == hex.EncodeToString(bare.Sum(nil)) {
		t.Error("the proof is the HMAC of the bare challenge")
	}

	for name, bad := range map[string]string{
		"too short":     strings.Repeat("a", 31),
		"too long":      strings.Repeat("a", 129),
		"bad character": strings.Repeat("a", 31) + "!",
		"a space":       strings.Repeat("a", 31) + " ",
		"empty":         "",
	} {
		if code := read(bad); code != 400 || h.Proof != "" {
			t.Errorf("a challenge that is %s: %d, proof %q", name, code, h.Proof)
		}
	}
	if code := read(strings.Repeat("a", 32)); code != 200 {
		t.Errorf("32 characters: %d", code)
	}
	if code := read(strings.Repeat("a", 128)); code != 200 {
		t.Errorf("128 characters: %d", code)
	}
}

func TestHealthKeyProofsAreLimited(t *testing.T) {
	d := start(t, t.TempDir(), false)
	frozen := time.Now()
	d.srv.SigninClock(func() time.Time { return frozen })
	d.srv.KeyProofRate(2)
	challenge := strings.Repeat("c", 32)
	get := func(query string) int {
		res, err := http.Get(d.url + "/api/v1/health?" + query)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for i, want := range []int{200, 200, 429, 429} {
		if code := get("challenge=" + challenge + "&key=abc"); code != want {
			t.Errorf("key proof %d: %d, want %d", i, code, want)
		}
	}
	if code := get("challenge=" + challenge); code != 200 {
		t.Errorf("health without a key under the limit: %d", code)
	}
	var nonce struct{ Nonce string }
	if code := d.call("POST", "/api/v1/owner/challenge", "", nil, &nonce); code != 200 {
		t.Errorf("a sign-in's nonce under the key proofs' limit: %d", code)
	}
	frozen = frozen.Add(time.Second)
	if code := get("challenge=" + challenge + "&key=abc"); code != 200 {
		t.Errorf("the next second: %d", code)
	}
}

// A key's holder asks with the key's id and gets proofs it checks against its own secret.
func TestHealthProvesAKey(t *testing.T) {
	d := start(t, t.TempDir(), false)
	sent := d.keyWith("bridge", nil)
	challenge := strings.Repeat("c", 32)
	type answer struct {
		code      int
		raw       []byte
		KeyProofs []string `json:"keyProofs"`
	}
	ask := func(query string) answer {
		res, err := http.Get(d.url + "/api/v1/health?" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		a := answer{code: res.StatusCode}
		a.raw, _ = io.ReadAll(res.Body)
		if a.code == 200 {
			if err := json.Unmarshal(a.raw, &a); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	matches := func(a answer, want string) bool {
		for _, p := range a.KeyProofs {
			if p == want {
				return true
			}
		}
		return false
	}

	id, want, ok := keys.KeyProof(sent, challenge)
	if !ok {
		t.Fatal("the key made no proof")
	}
	known := ask("challenge=" + challenge + "&key=" + id)
	if known.code != 200 || len(known.KeyProofs) != keys.KeyProofs || !matches(known, want) {
		t.Fatalf("a known key: %d %s", known.code, known.raw)
	}
	if strings.Contains(string(known.raw), sent[len(keys.Prefix)+len(id)+1:]) {
		t.Error("the answer holds the secret")
	}

	_, wrong, _ := keys.KeyProof(keys.Prefix+id+"_"+strings.Repeat("0", 64), challenge)
	unknownID := "zzzzzzzz"
	_, unknownWant, _ := keys.KeyProof(keys.Prefix+unknownID+"_"+strings.Repeat("0", 64), challenge)
	unknown := ask("challenge=" + challenge + "&key=" + unknownID)
	if matches(known, wrong) || matches(unknown, unknownWant) {
		t.Error("a wrong secret or an unknown id matched")
	}
	if unknown.code != known.code || len(unknown.raw) != len(known.raw) || len(unknown.KeyProofs) != len(known.KeyProofs) {
		t.Errorf("an unknown id is told apart: %d %s against %s", unknown.code, unknown.raw, known.raw)
	}
	for i, p := range unknown.KeyProofs {
		if len(p) != len(known.KeyProofs[i]) {
			t.Errorf("proof %d: %q against %q", i, p, known.KeyProofs[i])
		}
	}

	// No key proofs without the key; none without a challenge; a malformed id is refused for its form alone.
	if a := ask("challenge=" + challenge); a.code != 200 || len(a.KeyProofs) != 0 {
		t.Errorf("without a key: %d %s", a.code, a.raw)
	}
	for name, q := range map[string]string{
		"no challenge":  "key=" + id,
		"a bad id":      "challenge=" + challenge + "&key=a-b",
		"an empty id":   "challenge=" + challenge + "&key=",
		"a too long id": "challenge=" + challenge + "&key=" + strings.Repeat("a", 65),
	} {
		if a := ask(q); a.code != 400 || strings.Contains(string(a.raw), "keyProofs") {
			t.Errorf("%s: %d %s", name, a.code, a.raw)
		}
	}
}
