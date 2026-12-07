package settings

import (
	"errors"
	"testing"
)

func TestAppLimits(t *testing.T) {
	if got := EffectiveApp("{}"); got != DefaultApp() || got != (App{MaxWorkspaces: 20, MaxSessions: 30, MaxLive: 4}) {
		t.Errorf("nothing set: %+v", got)
	}
	next, a, err := PatchApp("{}", []byte(`{"maxLive": 2, "maxSessions": 5}`))
	if err != nil || a != (App{MaxWorkspaces: DefaultApp().MaxWorkspaces, MaxSessions: 5, MaxLive: 2}) {
		t.Fatalf("a patch: %+v %v", a, err)
	}
	next, a, err = PatchApp(next, []byte(`{"maxLive": null, "maxWorkspaces": 1}`))
	if err != nil || a.MaxLive != DefaultApp().MaxLive || a.MaxWorkspaces != 1 || a.MaxSessions != 5 || next != `{"maxSessions":5,"maxWorkspaces":1}` {
		t.Errorf("a reset and a set: %s %+v %v", next, a, err)
	}
	if next, a, err = PatchApp(next, []byte(`null`)); err != nil || next != "{}" || a != DefaultApp() {
		t.Errorf("every one back: %s %+v %v", next, a, err)
	}
	for patch, field := range map[string]string{
		`{"maxLive": -1}`:      "maxLive",
		`{"maxLive": "2"}`:     "maxLive",
		`{"maxTabs": 1}`:       "maxTabs",
		`[1]`:                  "limits",
		`{"maxSessions": 2.5}`: "maxSessions",
	} {
		var bad *Error
		if _, _, err := PatchApp("{}", []byte(patch)); !errors.As(err, &bad) || bad.Field != field {
			t.Errorf("%s: %v, want a fault of %s", patch, err, field)
		}
	}
}
