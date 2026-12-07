package keys

import (
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

const proofChallenge = "0123456789abcdef0123456789abcdef"

func idOf(t *testing.T, sent string) string {
	t.Helper()
	id, _, ok := split(sent, Prefix)
	if !ok {
		t.Fatalf("not a key: %q", sent)
	}
	return id
}

func TestProveKeyMatchesTheHolder(t *testing.T) {
	st, ws := testStore(t)
	o, err := LoadOwner(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, sent, err := Mint(st, ws.ID, "bridge", "")
	if err != nil {
		t.Fatal(err)
	}
	id, want, ok := KeyProof(sent, proofChallenge)
	if !ok || id != idOf(t, sent) {
		t.Fatalf("KeyProof: %q %v", id, ok)
	}
	got, err := o.ProveKey(st, id, proofChallenge, time.Now())
	if err != nil || got[0] != want || got[1] == want {
		t.Errorf("the proofs: %v %v, want %q first", got, err, want)
	}
	if strings.Contains(want, strings.TrimPrefix(sent, Prefix+id+"_")) {
		t.Error("the proof holds the secret")
	}
	if other, _ := o.ProveKey(st, id, strings.Repeat("b", 32), time.Now()); other[0] == want {
		t.Error("the proof does not depend on the challenge")
	}
	// A wrong secret of the right id does not match.
	if _, bad, _ := KeyProof(Prefix+id+"_"+strings.Repeat("0", 64), proofChallenge); bad == got[0] || bad == got[1] {
		t.Error("a wrong secret matches")
	}
	for _, s := range []string{"", "dbk_", "dbk_id", "xyz_a_b", "dbk_bad!id_secret"} {
		if _, _, ok := KeyProof(s, proofChallenge); ok {
			t.Errorf("%q made a proof", s)
		}
	}
}

// For the time of a rotation's grace the second proof is under the secret it kept.
func TestProveKeyRotatedAndRevoked(t *testing.T) {
	st, ws := testStore(t)
	o, _ := LoadOwner(t.TempDir())
	_, old, err := Mint(st, ws.ID, "bridge", "")
	if err != nil {
		t.Fatal(err)
	}
	id := idOf(t, old)
	now := time.Now()
	_, fresh, err := Rotate(st, "k_"+id, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	_, wantOld, _ := KeyProof(old, proofChallenge)
	_, wantNew, _ := KeyProof(fresh, proofChallenge)
	got, _ := o.ProveKey(st, id, proofChallenge, now)
	if got[0] != wantNew || got[1] != wantOld {
		t.Errorf("in the grace: %v, want %q and %q", got, wantNew, wantOld)
	}
	if got, _ := o.ProveKey(st, id, proofChallenge, now.Add(2*time.Hour)); got[0] != wantNew || got[1] == wantOld {
		t.Errorf("after the grace: %v", got)
	}
	if err := st.RevokeKey("k_" + id); err != nil {
		t.Fatal(err)
	}
	if got, _ := o.ProveKey(st, id, proofChallenge, now); got[0] == wantNew || got[1] == wantOld {
		t.Errorf("a revoked key still proves: %v", got)
	}
}

func TestProveKeyUnknownIDIsAlike(t *testing.T) {
	st, ws := testStore(t)
	dir := t.TempDir()
	o, _ := LoadOwner(dir)
	_, sent, err := Mint(st, ws.ID, "bridge", "")
	if err != nil {
		t.Fatal(err)
	}
	known, _ := o.ProveKey(st, idOf(t, sent), proofChallenge, time.Now())
	unknown, err := o.ProveKey(st, "nosuchkey", proofChallenge, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	shape := func(p [KeyProofs]string) bool {
		for _, s := range p {
			if b, err := hex.DecodeString(s); err != nil || len(b) != 32 {
				return false
			}
		}
		return p[0] != p[1]
	}
	if !shape(known) || !shape(unknown) {
		t.Errorf("shapes: %v %v", known, unknown)
	}
	again, _ := o.ProveKey(st, "nosuchkey", proofChallenge, time.Now())
	restarted, _ := LoadOwner(dir)
	afterRestart, _ := restarted.ProveKey(st, "nosuchkey", proofChallenge, time.Now())
	if again != unknown || afterRestart != unknown {
		t.Errorf("an unknown id's proofs change: %v %v %v", unknown, again, afterRestart)
	}
	if other, _ := o.ProveKey(st, "nosuchkez", proofChallenge, time.Now()); other[0] == unknown[0] || other[1] == unknown[1] {
		t.Error("two unknown ids get the same proofs")
	}
	if another, _ := LoadOwner(t.TempDir()); func() bool {
		p, _ := another.ProveKey(st, "nosuchkey", proofChallenge, time.Now())
		return p == unknown
	}() {
		t.Error("the decoys do not depend on the owner's token")
	}
}
