package store

import "testing"

func TestWorkspaceNarrowingIsALayerOfItsOwn(t *testing.T) {
	s, _ := fresh(t)
	w, err := s.CreateWorkspace("shop", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Workspace(w.ID); got.Narrowing != "{}" {
		t.Errorf("a new workspace's narrowing: %q", got.Narrowing)
	}
	if _, err := s.UpdateWorkspaceLayers(w.ID, "", func(settings, narrowing string) (string, string, error) {
		return `{"motion":"off"}`, `{"allowPrivate":false}`, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateWorkspace(w.ID, "", func(string) (string, error) { return `{"motion":"page"}`, nil }); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Workspace(w.ID)
	if got.Settings != `{"motion":"page"}` || got.Narrowing != `{"allowPrivate":false}` {
		t.Errorf("the layers: %+v", got)
	}
}
