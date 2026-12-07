package host_test

import (
	"context"
	"errors"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestAppLimitsHoldAcrossItsWorkspaces(t *testing.T) {
	b := setup(t, 10)
	app := store.Key{ID: "k_app", Kind: store.KeyApp, Name: "softpipe", Hash: []byte("h"), CreatedAt: store.Now(),
		Limits: `{"maxWorkspaces":2,"maxSessions":3,"maxLive":2}`}
	if err := b.st.CreateKey(app); err != nil {
		t.Fatal(err)
	}
	wsA, err := b.h.CreateWorkspace("a", app.ID)
	if err != nil || wsA.ManagedBy != app.ID {
		t.Fatalf("a workspace of the app: %+v %v", wsA, err)
	}
	wsB, err := b.h.CreateWorkspace("b", app.ID)
	if err != nil {
		t.Fatal(err)
	}
	var limit *host.LimitError
	if _, err := b.h.CreateWorkspace("c", app.ID); !errors.Is(err, host.ErrBusy) || !errors.As(err, &limit) || limit.Setting != "maxWorkspaces" || limit.Used != 2 {
		t.Errorf("a third workspace: %v", err)
	}
	if _, err := b.h.CreateWorkspace("mine", ""); err != nil {
		t.Errorf("the owner's workspace beside a full app: %v", err)
	}

	open := func(ws, profile string) (host.Opened, error) {
		return b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws, KeyID: app.ID, Client: "w", Profile: profile, New: true})
	}
	kept, err := open(wsA.ID, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := open(wsB.ID, ""); err != nil {
		t.Fatal(err)
	}
	_, err = open(wsA.ID, "")
	if !errors.Is(err, host.ErrBusy) || !errors.As(err, &limit) || limit.Setting != "maxLive" || limit.Used != 2 || limit.Limit != 2 {
		t.Fatalf("a third live browser of the app: %v", err)
	}
	if limit.Error() == host.ErrBusy.Error() {
		t.Errorf("the refusal does not say which limit: %v", limit)
	}
	b.open("me", "")

	if err := b.h.Close(host.Everywhere(), kept.ID, true, "rest"); err != nil {
		t.Fatal(err)
	}
	if _, err := open(wsB.ID, ""); err != nil {
		t.Fatalf("a live browser after one went to rest: %v", err)
	}
	if _, err := open(wsA.ID, ""); !errors.As(err, &limit) || limit.Setting != "maxSessions" || limit.Used != 3 {
		t.Errorf("a fourth session of the app: %v", err)
	}

	if err := b.st.RevokeKey(app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := open(wsA.ID, ""); err != nil {
		t.Errorf("a session in a revoked app's workspace: %v", err)
	}
}
