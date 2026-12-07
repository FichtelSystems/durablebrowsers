package api_test

import "testing"

func TestLightProfileAndForkRoutes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	type prof struct{ ID, Name, Mode string }
	type sess struct{ ID, Profile, ForkOf, Kind, State string }
	var bad errOut

	var mail prof
	if code := d.call("POST", profiles, owner, map[string]any{"name": "mail", "mode": "light"}, &mail); code != 201 || mail.Mode != "light" {
		t.Fatalf("create light: %d %+v", code, mail)
	}
	if code := d.call("POST", profiles, owner, map[string]any{"name": "odd", "mode": "heavy"}, &bad); code != 400 || bad.Error.Field != "mode" {
		t.Errorf("an unknown mode: %d %+v", code, bad)
	}
	const sessions = "/api/v1/workspaces/default/sessions"
	var own sess
	if code := d.call("POST", sessions, owner, map[string]any{"profile": "mail"}, &own); code != 201 || own.Kind != "tab" || own.Profile != "mail" || own.ForkOf != "" {
		t.Fatalf("a session on the light profile: %d %+v", code, own)
	}
	var fork sess
	if code := d.call("POST", sessions, owner, map[string]any{"profile": "mail", "fork": true}, &fork); code != 201 || fork.Kind != "tab" || fork.Profile != "" || fork.ForkOf != "mail" || fork.ID == own.ID {
		t.Fatalf("a fork: %d %+v", code, fork)
	}
	if code := d.call("POST", sessions, owner, map[string]any{"fork": true}, &bad); code != 400 {
		t.Errorf("a fork of no profile named: %d %+v", code, bad)
	}
	if code := d.call("POST", sessions, owner, map[string]any{"profile": "nothing", "fork": true}, &bad); code != 404 {
		t.Errorf("a fork of a profile that is not there: %d %+v", code, bad)
	}

	var full prof
	if code := d.call("PATCH", "/api/v1/profiles/"+mail.ID, owner, map[string]any{"mode": "full"}, &full); code != 200 || full.Mode != "full" {
		t.Fatalf("to full: %d %+v", code, full)
	}
	var now sess
	if code := d.call("GET", "/api/v1/sessions/"+own.ID, owner, nil, &now); code != 200 || now.Kind != "browser" || now.State != "hibernated" {
		t.Errorf("its session after the change: %d %+v", code, now)
	}
	if code := d.call("PATCH", "/api/v1/profiles/"+mail.ID, owner, map[string]any{"mode": 3}, &bad); code != 400 || bad.Error.Field != "mode" {
		t.Errorf("a mode that is no string: %d %+v", code, bad)
	}
}
