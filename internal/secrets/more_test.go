package secrets

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A secret is a password by default.
func TestKindAndLength(t *testing.T) {
	b, _, ws := openBox(t)
	inf, _, err := b.Set(ws, "pw", Change{Sites: &[]string{"a.example"}, Value: ptr("long-enough")})
	if err != nil || inf.Kind != KindPassword {
		t.Fatalf("a new secret: %+v %v", inf, err)
	}
	if inf, _, err = b.Set(ws, "user", Change{Sites: &[]string{"a.example"}, Value: ptr("dw-user"), Kind: ptr(KindText)}); err != nil || inf.Kind != KindText {
		t.Fatalf("a text secret: %+v %v", inf, err)
	}
	if inf, _, err = b.Set(ws, "user", Change{Kind: ptr(KindPassword)}); err != nil || inf.Kind != KindPassword || !inf.HasValue {
		t.Errorf("a change of the kind alone: %+v %v", inf, err)
	}
	var inv *Invalid
	if _, _, err := b.Set(ws, "user", Change{Kind: ptr("search")}); !errors.As(err, &inv) || inv.Field != "kind" {
		t.Errorf("an unknown kind: %v", err)
	}
	if _, _, err := b.Set(ws, "short", Change{Sites: &[]string{"a.example"}, Value: ptr("abc")}); !errors.As(err, &inv) || !strings.Contains(err.Error(), "at least 4") || strings.Contains(err.Error(), "abc") {
		t.Errorf("a value of 3 characters: %v", err)
	}
}

type otherKey struct{ Sealer }

func TestUnsealableRowTakesANewValue(t *testing.T) {
	b, st, ws := openBox(t)
	if _, _, err := b.Set(ws, "shop", Change{Sites: &[]string{"a.example"}, Value: ptr("old-value"), Seed: ptr(strings.Repeat("A", 16))}); err != nil {
		t.Fatal(err)
	}
	other, err := FileSealer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	moved := New(st, otherKey{other})
	if _, _, err := moved.Text(context.Background(), ws, "shop", false); err == nil {
		t.Fatal("another key opened the row")
	}
	if _, _, err := moved.Set(ws, "shop", Change{Sites: &[]string{"b.example"}}); err == nil || !strings.Contains(err.Error(), "secret rm shop") {
		t.Errorf("a change of the sites of a row that does not unseal: %v", err)
	}
	inf, created, err := moved.Set(ws, "shop", Change{Value: ptr("new-value")})
	if err != nil || created || !inf.HasValue || inf.HasCode {
		t.Fatalf("a new value: %+v %v %v", inf, created, err)
	}
	if got, row, err := moved.Text(context.Background(), ws, "shop", false); err != nil || got != "new-value" || row.Sites[0] != "a.example" {
		t.Errorf("after the new value: %v %+v", err, row)
	}
}
