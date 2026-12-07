package keys

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestKeys(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ws, err := st.CreateWorkspace("dev", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateWorkspace("dev", ""); !errors.Is(err, store.ErrExists) {
		t.Errorf("a second workspace of the same name: %v", err)
	}
	k, secret, err := Mint(st, ws.ID, "claude", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, Prefix) {
		t.Errorf("a key that does not start with %s", Prefix)
	}
	stored, _ := st.Key(k.ID)
	if bytes.Contains([]byte(secret), stored.Hash) || len(stored.Hash) != 32 {
		t.Error("the store holds something other than the secret's hash")
	}
	got, err := Check(st, secret)
	if err != nil || got.ID != k.ID || got.WorkspaceID != ws.ID {
		t.Fatalf("the key just made: %+v %v", got, err)
	}
	if used, _ := st.Key(k.ID); used.LastUsedAt == 0 {
		t.Error("a use that was not recorded")
	}
	for _, bad := range []string{"", "dbk_", secret[:len(secret)-1] + "0x", strings.Replace(secret, "dbk_", "xyz_", 1), "dbk_zzzzzzzz_" + strings.Repeat("a", 64)} {
		if _, err := Check(st, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("Check(%q): %v", bad, err)
		}
	}
	if err := st.RevokeKey(k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(st, secret); !errors.Is(err, ErrInvalid) {
		t.Errorf("a revoked key: %v", err)
	}
}

func TestOwner(t *testing.T) {
	dir := t.TempDir()
	o, err := LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadOwner(dir)
	if err != nil || again.Token() != o.Token() {
		t.Fatalf("the token changed between two starts: %v", err)
	}
	if !o.Made() || again.Made() {
		t.Errorf("Made: the first start %v, the second %v", o.Made(), again.Made())
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "owner.token")); strings.TrimSpace(string(data)) != o.Token() {
		t.Error("the file does not hold the token")
	}
	if !o.IsToken(o.Token()) || o.IsToken(o.Token()[1:]) || o.IsToken("") {
		t.Error("IsToken")
	}
}
