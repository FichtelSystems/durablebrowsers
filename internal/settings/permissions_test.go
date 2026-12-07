package settings

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestPermissions(t *testing.T) {
	_, w, err := Patch("", []byte(`{"permissions": ["microphone", "camera", "camera"]}`))
	if err != nil || len(w.Permissions) != 2 || w.Permissions[0] != "camera" || w.Permissions[1] != "microphone" {
		t.Fatalf("permissions: %+v %v", w.Permissions, err)
	}
	for _, bad := range []string{`["usb"]`, `"camera"`, `[1]`, `[""]`} {
		var e *Error
		if _, _, err := Patch("", []byte(`{"permissions": `+bad+`}`)); !errors.As(err, &e) || e.Field != "permissions" {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if w, err := Effective(`{"permissions":["usb","geolocation"]}`); err != nil || len(w.Permissions) != 1 || w.Permissions[0] != "geolocation" {
		t.Errorf("stored permissions: %+v %v", w.Permissions, err)
	}
	if d := Default(); d.Permissions == nil || len(d.Permissions) != 0 {
		t.Errorf("the default: %#v", d.Permissions)
	}
	if got := OwnerOnlyIn(json.RawMessage(`{"permissions": ["camera"]}`), ""); got != "settings.permissions" {
		t.Errorf("owner only: %q", got)
	}
}
