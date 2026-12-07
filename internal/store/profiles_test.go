package store

import (
	"errors"
	"slices"
	"testing"
)

func names(list []Profile) []string {
	out := []string{}
	for _, p := range list {
		out = append(out, p.Name)
	}
	return out
}

func TestProfileLifecycle(t *testing.T) {
	s, ws := fresh(t)
	shop, err := s.CreateProfile(ws.ID, "shop", `{"device":"ipad"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProfile(ws.ID, "shop", ""); !errors.Is(err, ErrExists) {
		t.Errorf("a second shop: %v", err)
	}
	if _, err := s.CreateProfile("w_nobody", "x", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("a profile in no workspace: %v", err)
	}
	if _, err := s.EnsureProfile(ws.ID, "mail"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Profiles(ws.ID, false)
	if got := names(list); !slices.Equal(got, []string{"mail", "shop"}) {
		t.Errorf("the list: %v", got)
	}
	if list[0].Settings != "{}" || list[1].Settings != `{"device":"ipad"}` {
		t.Errorf("the settings: %q %q", list[0].Settings, list[1].Settings)
	}

	p, err := s.UpdateProfile(shop.ID, "store", func(old string) (string, error) { return old, nil })
	if err != nil || p.Name != "store" || p.Settings != `{"device":"ipad"}` {
		t.Fatalf("rename: %+v %v", p, err)
	}
	if _, err := s.UpdateProfile(shop.ID, "mail", func(old string) (string, error) { return old, nil }); !errors.Is(err, ErrExists) {
		t.Errorf("a rename to a taken name: %v", err)
	}
	if got, _ := s.Profile(shop.ID); got.Name != "store" {
		t.Errorf("a refused rename changed the name to %q", got.Name)
	}

	if err := s.TrashProfile(shop.ID, 1000); err != nil {
		t.Fatal(err)
	}
	if err := s.TrashProfile("p_nobody", 1000); !errors.Is(err, ErrNotFound) {
		t.Errorf("trash of nothing: %v", err)
	}
	if _, err := s.UpdateProfile(shop.ID, "x", func(old string) (string, error) { return old, nil }); !errors.Is(err, ErrTrashed) {
		t.Errorf("a change in the trash: %v", err)
	}
	list, _ = s.Profiles(ws.ID, false)
	trashed, _ := s.Profiles(ws.ID, true)
	if !slices.Equal(names(list), []string{"mail"}) || !slices.Equal(names(trashed), []string{"store"}) || trashed[0].TrashedAt != 1000 {
		t.Errorf("after the trash: %v and %+v", names(list), trashed)
	}

	again, err := s.CreateProfile(ws.ID, "store", "")
	if err != nil || again.ID == shop.ID {
		t.Fatalf("the name after the trash: %+v %v", again, err)
	}
	if _, err := s.RestoreProfile(shop.ID); !errors.Is(err, ErrExists) {
		t.Errorf("restore under a taken name: %v", err)
	}
	if got, _ := s.Profile(shop.ID); got.TrashedAt == 0 {
		t.Error("a refused restore took it out of the trash")
	}
	if err := s.TrashProfile(again.ID, 2000); err != nil {
		t.Fatal(err)
	}
	if back, err := s.RestoreProfile(shop.ID); err != nil || back.TrashedAt != 0 || back.Settings != `{"device":"ipad"}` {
		t.Errorf("restore: %+v %v", back, err)
	}

	old, _ := s.TrashedBefore(1500)
	if len(old) != 0 {
		t.Errorf("trashed before 1500: %v", names(old))
	}
	if err := s.TrashProfile(shop.ID, 500); err != nil {
		t.Fatal(err)
	}
	if old, _ = s.TrashedBefore(1500); len(old) != 1 || old[0].ID != shop.ID {
		t.Errorf("trashed before 1500: %v", names(old))
	}

	if err := s.PurgeProfile(mailID(t, s, ws.ID)); !errors.Is(err, ErrNotFound) {
		t.Errorf("a purge of a profile outside the trash: %v", err)
	}
	if err := s.PurgeProfile(shop.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Profile(shop.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after the purge: %v", err)
	}
}

func mailID(t *testing.T, s *Store, ws string) string {
	t.Helper()
	p, err := s.EnsureProfile(ws, "mail")
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func TestProfileOfADeletedWorkspaceStaysInTheTrash(t *testing.T) {
	s, ws := fresh(t)
	if _, err := s.CreateWorkspace("other", ""); err != nil {
		t.Fatal(err)
	}
	p, _ := s.EnsureProfile(ws.ID, "shop")
	if err := s.DeleteWorkspace(ws.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreProfile(p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("restore into a deleted workspace: %v", err)
	}
}

func TestProfileSettingsStartEmpty(t *testing.T) {
	s, ws := fresh(t)
	p, err := s.EnsureProfile(ws.ID, "gitlab")
	if err != nil || p.Settings != "{}" {
		t.Fatalf("a profile made by a session: %+v %v", p, err)
	}
	got, _ := s.Profile(p.ID)
	if got.Settings != "{}" {
		t.Errorf("its settings: %q", got.Settings)
	}
}
