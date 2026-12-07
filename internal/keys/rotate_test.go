package keys

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func testStore(t *testing.T) (*store.Store, store.Workspace) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws, err := st.CreateWorkspace("dev", "")
	if err != nil {
		t.Fatal(err)
	}
	return st, ws
}

// A key with an end works before it and is refused from it on, as a revoked one is.
func TestExpiredKeyIsRefused(t *testing.T) {
	st, ws := testStore(t)
	now := time.Now()
	k, secret, err := MintKey(st, "", store.Key{WorkspaceID: ws.ID, Name: "short", ExpiresAt: now.Add(time.Hour).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	if k.Role != store.RoleControl {
		t.Errorf("a key without a role: %q", k.Role)
	}
	if _, err := CheckAt(st, secret, now); err != nil {
		t.Errorf("before its end: %v", err)
	}
	if _, err := CheckAt(st, secret, now.Add(time.Hour)); !errors.Is(err, ErrInvalid) {
		t.Errorf("at its end: %v", err)
	}
	if _, err := st.SetKeyExpiry(k.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckAt(st, secret, now.Add(time.Hour)); err != nil {
		t.Errorf("with its end taken away: %v", err)
	}
}

// During a rotation both secrets work.
func TestRotation(t *testing.T) {
	st, ws := testStore(t)
	now := time.Now()
	k, old, err := MintKey(st, "", store.Key{WorkspaceID: ws.ID, Name: "rotating", Role: store.RoleView})
	if err != nil {
		t.Fatal(err)
	}
	checkedOld, err := CheckAt(st, old, now)
	if err != nil {
		t.Fatal(err)
	}
	k2, fresh, err := Rotate(st, k.ID, 10*time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(fresh, Prefix+strings.TrimPrefix(k.ID, "k_")+"_") || fresh == old || k2.Role != store.RoleView {
		t.Errorf("the new secret is not of the same key: %+v", k2)
	}
	for _, s := range []string{old, fresh} {
		if c, err := CheckAt(st, s, now.Add(9*time.Minute)); err != nil || c.Key.ID != k.ID {
			t.Errorf("during the rotation: %v", err)
		}
	}
	stored, _ := st.Key(k.ID)
	if until, ok := Accepts(stored, checkedOld.Secret, now); !ok || until != now.Add(10*time.Minute).UnixMilli() {
		t.Errorf("the old secret is accepted until %d, %v", until, ok)
	}
	checkedNew, _ := CheckAt(st, fresh, now)
	if until, ok := Accepts(stored, checkedNew.Secret, now); !ok || until != 0 {
		t.Errorf("the new secret is accepted until %d, %v", until, ok)
	}
	if _, err := CheckAt(st, old, now.Add(10*time.Minute)); !errors.Is(err, ErrInvalid) {
		t.Errorf("the old secret after the grace: %v", err)
	}
	if _, err := CheckAt(st, fresh, now.Add(10*time.Minute)); err != nil {
		t.Errorf("the new secret after the grace: %v", err)
	}
	// A check after the grace forgets the kept secret's hash.
	if stored, _ := st.Key(k.ID); stored.PrevHash != nil || stored.PrevUntil != 0 {
		t.Errorf("the kept secret after its grace: %+v", stored)
	}

	if _, _, err := Rotate(st, k.ID, 30*24*time.Hour, now); err != nil {
		t.Fatal(err)
	}
	stored, _ = st.Key(k.ID)
	if _, err := CheckAt(st, old, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("the first secret after a second rotation: %v", err)
	}
	if _, ok := Accepts(stored, checkedOld.Secret, now); ok {
		t.Error("Accepts still takes the first secret")
	}
	if until, ok := Accepts(stored, checkedNew.Secret, now); !ok || until != now.Add(RotateMaxGrace).UnixMilli() {
		t.Errorf("the second secret is accepted until %d, %v", until, ok)
	}

	// Without a grace the old secret ends at once.
	if _, _, err := Rotate(st, k.ID, 0, now); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckAt(st, fresh, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("the replaced secret of a rotation without grace: %v", err)
	}
	if err := st.RevokeKey(k.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Rotate(st, k.ID, 0, now); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a rotation of a revoked key: %v", err)
	}
}

func TestViewEndsWithItsKeysEnd(t *testing.T) {
	st, ws := testStore(t)
	now := time.Now()
	k, _, err := MintKey(st, "", store.Key{WorkspaceID: ws.ID, Name: "board", ExpiresAt: now.Add(time.Minute).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	x, err := st.CreateSession(store.Session{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateLive})
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := MintView(st, x.ID, k.ID, "", time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckView(st, token, x.ID, now); err != nil {
		t.Errorf("before the key's end: %v", err)
	}
	if _, err := CheckView(st, token, x.ID, now.Add(time.Minute)); !errors.Is(err, ErrInvalid) {
		t.Errorf("after the key's end: %v", err)
	}
}
