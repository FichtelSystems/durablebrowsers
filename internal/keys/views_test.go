package keys

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestViewTokens(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ws, err := st.CreateWorkspace("dev", "")
	if err != nil {
		t.Fatal(err)
	}
	x, err := st.CreateSession(store.Session{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateLive})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateSession(store.Session{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateLive})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	v, value, err := MintView(st, x.ID, "", "", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if !IsView(value) || strings.HasPrefix(value, Prefix) {
		t.Errorf("a view token of the wrong form: %s…", value[:4])
	}
	if stored, _ := st.ViewToken(v.ID); bytes.Contains([]byte(value), stored.Hash) || len(stored.Hash) != 32 {
		t.Error("the store holds something other than the secret's hash")
	}
	if v.EndsAt-v.CreatedAt != ViewMinLife.Milliseconds() {
		t.Errorf("a life of 0 is taken as %d ms, not the least", v.EndsAt-v.CreatedAt)
	}
	if long, _, _ := MintView(st, x.ID, "", "", 1000*time.Hour, now); long.EndsAt-long.CreatedAt != ViewMaxLife.Milliseconds() {
		t.Errorf("a long life is taken as %d ms, not the most", long.EndsAt-long.CreatedAt)
	}
	if got, err := CheckView(st, value, x.ID, now); err != nil || got.ID != v.ID {
		t.Fatalf("the token just made: %+v %v", got, err)
	}
	if _, err := Check(st, value); !errors.Is(err, ErrInvalid) {
		t.Errorf("a view token as a key: %v", err)
	}
	for _, bad := range []string{"", "dbv_", value[:len(value)-1] + "x", strings.Replace(value, ViewPrefix, Prefix, 1)} {
		if _, err := CheckView(st, bad, x.ID, now); !errors.Is(err, ErrInvalid) {
			t.Errorf("CheckView(%q…): %v", bad[:min(len(bad), 6)], err)
		}
	}
	if _, err := CheckView(st, value, other.ID, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("a token of another session: %v", err)
	}
	if _, err := CheckView(st, value, x.ID, now.Add(ViewMinLife)); !errors.Is(err, ErrInvalid) {
		t.Errorf("a token at its end: %v", err)
	}

	k, _, err := Mint(st, ws.ID, "board", "")
	if err != nil {
		t.Fatal(err)
	}
	kv, kvalue, err := MintView(st, x.ID, k.ID, "", ViewLife, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeKey(k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckView(st, kvalue, x.ID, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("a token of a revoked key: %v", err)
	}
	if err := RecheckView(st, kv.ID, x.ID, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("a recheck of a token of a revoked key: %v", err)
	}

	l, err := RegisterLogin(st, MadeByPage, testKey(t).spki, "127.0.0.1:4330")
	if err != nil {
		t.Fatal(err)
	}
	_, lvalue, err := MintView(st, x.ID, "", l.ID, ViewLife, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckView(st, lvalue, x.ID, now); err != nil {
		t.Errorf("a token of a login: %v", err)
	}
	if err := st.RevokeLogin(l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckView(st, lvalue, x.ID, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("a token of an ended login: %v", err)
	}

	if err := st.SetState(x.ID, store.StateClosed, "done"); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckView(st, value, x.ID, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("a token of a closed session: %v", err)
	}
	if _, _, err := MintView(st, x.ID, "", "", ViewLife, now); !errors.Is(err, store.ErrSessionClosed) {
		t.Errorf("a token made for a closed session: %v", err)
	}
}
