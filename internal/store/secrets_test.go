package store

import (
	"errors"
	"testing"
)

// A secret is one name a workspace, keeps its sealed bytes and sites, counts its uses, and goes with its workspace.
func TestSecrets(t *testing.T) {
	s := openTest(t)
	a, _ := s.CreateWorkspace("a", "")
	b, _ := s.CreateWorkspace("b", "")
	x, err := s.CreateSecret(Secret{ID: NewID("x_", 8), WorkspaceID: a.ID, Name: "shop", Sites: []string{"shop.example"}, Seal: "file", Sealed: []byte{1, 2, 3}, HasValue: true})
	if err != nil || x.CreatedAt == 0 {
		t.Fatalf("create: %+v %v", x, err)
	}
	if _, err := s.CreateSecret(Secret{ID: NewID("x_", 8), WorkspaceID: a.ID, Name: "shop", Seal: "file", Sealed: []byte{9}}); !errors.Is(err, ErrExists) {
		t.Errorf("a second secret of that name: %v", err)
	}
	if _, err := s.CreateSecret(Secret{ID: NewID("x_", 8), WorkspaceID: b.ID, Name: "shop", Seal: "file", Sealed: []byte{9}}); err != nil {
		t.Errorf("the same name in another workspace: %v", err)
	}
	if _, err := s.CreateSecret(Secret{ID: NewID("x_", 8), WorkspaceID: "ws_none", Name: "x", Seal: "file", Sealed: []byte{9}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a secret of no workspace: %v", err)
	}
	x.Sites, x.Sealed, x.HasCode = []string{"shop.example", "*.shop.example"}, []byte{4, 5}, true
	if _, err := s.UpdateSecret(x); err != nil {
		t.Fatal(err)
	}
	if err := s.UseSecret(x.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.Secret(a.ID, "shop")
	if err != nil || len(got.Sites) != 2 || string(got.Sealed) != "\x04\x05" || !got.HasValue || !got.HasCode || got.Uses != 1 || got.UsedAt == 0 {
		t.Errorf("after an update and a use: %+v %v", got, err)
	}
	if list, _ := s.Secrets(a.ID); len(list) != 1 || list[0].Name != "shop" {
		t.Errorf("list: %+v", list)
	}
	if err := s.DeleteSecret(a.ID, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete of none: %v", err)
	}
	if err := s.DeleteSecret(a.ID, "shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Secret(a.ID, "shop"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
	if err := s.DeleteWorkspace(b.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Secrets(b.ID); len(list) != 0 {
		t.Errorf("a deleted workspace keeps its secrets: %+v", list)
	}
}
