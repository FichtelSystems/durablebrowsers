package settings

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWebhooksAllowPrivate(t *testing.T) {
	if data, _ := json.Marshal(Default()); !strings.Contains(string(data), `"webhooks":{"allowPrivate":false}`) {
		t.Errorf("the default: %s", data)
	}
	stored, w, err := Patch("", []byte(`{"webhooks": {"allowPrivate": true}}`))
	if err != nil || !w.Webhooks.AllowPrivate {
		t.Fatalf("%+v %v", w.Webhooks, err)
	}
	if _, w, _ = Patch(stored, []byte(`{"webhooks": {"allowPrivate": null}}`)); w.Webhooks.AllowPrivate {
		t.Error("null did not put the default back")
	}
	for _, patch := range []string{`{"webhooks": {"allowPrivate": "yes"}}`, `{"webhooks": {"allowPrivate": 1}}`} {
		var bad *Error
		if _, _, err := Patch(stored, []byte(patch)); !errors.As(err, &bad) || bad.Field != "webhooks.allowPrivate" {
			t.Errorf("%s: %v", patch, err)
		}
	}
}

// A setting that was never set shows its default.
func TestNothingSetIsTheDefault(t *testing.T) {
	for _, stored := range []string{"", "{}"} {
		w, err := Effective(stored)
		if err != nil || !reflect.DeepEqual(w, Default()) {
			t.Errorf("%q: %+v, %v", stored, w, err)
		}
	}
	data, _ := json.Marshal(Default())
	for _, want := range []string{`"evictAfterIdle":"2m"`, `"currentFor":"30m"`, `"idleHibernate":"10m"`, `"hibernatedClose":"7d"`,
		`"closedDelete":"30d"`, `"profileUnusedTrash":"never"`, `"trashPurge":"7d"`, `"replayDelete":"14d"`,
		`"profileCacheTrim":"500MB"`, `"diskQuota":"none"`, `"recycleAfter":"12h"`, `"device":"desktop"`, `"motion":"page"`, `"allowSchemes":[]`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the defaults lack %s: %s", want, data)
		}
	}
}

func TestPatchMergesAndNullResets(t *testing.T) {
	stored, w, err := Patch("", []byte(`{"limits": {"maxLive": 5}, "motion": "off"}`))
	if err != nil {
		t.Fatal(err)
	}
	if w.Limits.MaxLive != 5 || w.Motion != MotionOff || w.Limits.CurrentFor != Duration(30*time.Minute) {
		t.Errorf("after the first patch: %+v", w)
	}
	stored, w, err = Patch(stored, []byte(`{"limits": {"currentFor": "1h"}, "retention": {"hibernatedClose": "never", "diskQuota": "20GB"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if w.Limits.MaxLive != 5 || w.Limits.CurrentFor != Duration(time.Hour) || !w.Retention.HibernatedClose.Never() || w.Retention.DiskQuota != 20*GB || w.Motion != MotionOff {
		t.Errorf("after the second patch: %+v", w)
	}
	stored, w, err = Patch(stored, []byte(`{"limits": {"maxLive": null}, "motion": null}`))
	if err != nil {
		t.Fatal(err)
	}
	if w.Limits.MaxLive != 0 || w.Motion != MotionPage || w.Limits.CurrentFor != Duration(time.Hour) {
		t.Errorf("after resetting two: %+v", w)
	}
	if strings.Contains(stored, "maxLive") || strings.Contains(stored, "motion") {
		t.Errorf("a reset setting is still stored: %s", stored)
	}
	if stored, w, err = Patch(stored, []byte(`null`)); err != nil || stored != "{}" || !reflect.DeepEqual(w, Default()) {
		t.Errorf("a patch of null: %s %+v %v", stored, w, err)
	}
}

// A wrong patch names the setting and changes nothing.
func TestWrongPatchNamesTheField(t *testing.T) {
	stored := `{"limits":{"maxLive":5}}`
	for patch, field := range map[string]string{
		`{"limits": {"maxLve": 5}}`:                                    "limits.maxLve",
		`{"colour": "red"}`:                                            "colour",
		`{"limits": {"maxLive": "5"}}`:                                 "limits.maxLive",
		`{"limits": {"maxLive": 2.5}}`:                                 "limits.maxLive",
		`{"limits": {"maxLive": -1}}`:                                  "limits.maxLive",
		`{"limits": {"maxLive": 1e3}}`:                                 "limits.maxLive",
		`{"limits": 5}`:                                                "limits",
		`{"retention": {"idleHibernate": 600}}`:                        "retention.idleHibernate",
		`{"retention": {"idleHibernate": "10x"}}`:                      "retention.idleHibernate",
		`{"retention": {"diskQuota": "5 GB"}}`:                         "retention.diskQuota",
		`{"recycleAfter": "4000d"}`:                                    "recycleAfter",
		`{"motion": "fast"}`:                                           "motion",
		`{"device": ""}`:                                               "device",
		`{"allowSchemes": "file"}`:                                     "allowSchemes",
		`{"allowSchemes": ["file://"]}`:                                "allowSchemes",
		`{"allowSchemes": ["javascript"]}`:                             "allowSchemes",
		`{"allowSchemes": ["File"]}`:                                   "allowSchemes",
		`[1]`:                                                          "settings",
		`{"device": "no such phone"}`:                                  "device",
		`{"devices": [{"name": "kiosk", "width": 50, "height": 900}]}`: "devices[0]",
		`{"devices": [{"name": "", "width": 500, "height": 900}]}`:     "devices[0].name",
		`{"devices": [{"name": "a", "width": 500, "height": 900}, {"name": "A", "width": 500, "height": 900}]}`:             "devices[1].name",
		`{"devices": [{"name": "a", "width": 500, "height": 900, "colour": 1}]}`:                                            "devices",
		`{"devices": [{"name": "Kiosk-1", "width": 500, "height": 900}, {"name": "kiosk 1", "width": 500, "height": 900}]}`: "devices[1].name",
		`{"devices": [{"name": "--", "width": 500, "height": 900}]}`:                                                        "devices[0].name",
		`{"devices": [{"name": "a", "width": 500, "height": 900, "userAgent": "x\r\nCookie: y"}]}`:                          "devices[0].userAgent",
		`{"devices": [{"name": "a", "width": 8000, "height": 900, "scale": 3}]}`:                                            "devices[0]",
		`{"limits": {"maxLve": null}}`: "limits.maxLve",
		`{"colour": null}`:             "colour",
	} {
		next, _, err := Patch(stored, []byte(patch))
		var e *Error
		if !errors.As(err, &e) || e.Field != field {
			t.Errorf("%s: %v, want an error about %s", patch, err, field)
			continue
		}
		if next != "" {
			t.Errorf("%s: a wrong patch gave settings to store: %s", patch, next)
		}
	}
}

func TestDurationsAndSizesRoundTrip(t *testing.T) {
	for _, text := range []string{"90s", "10m", "12h", "7d", "never"} {
		var d Duration
		if err := json.Unmarshal([]byte(`"`+text+`"`), &d); err != nil || d.String() != text {
			t.Errorf("%s: %s, %v", text, d, err)
		}
	}
	if Duration(90*time.Minute).String() != "90m" || Duration(36*time.Hour).String() != "36h" {
		t.Error("a time is not written in its largest whole unit")
	}
	for _, text := range []string{"500MB", "2GB", "1TB", "64KB", "none"} {
		var s Size
		if err := json.Unmarshal([]byte(`"`+text+`"`), &s); err != nil || s.String() != text {
			t.Errorf("%s: %s, %v", text, s, err)
		}
	}
	if (1024 * MB).String() != "1GB" {
		t.Error("a size is not written in its largest whole unit")
	}
}

func TestStoredSettingThatIsNotTakenIsItsDefault(t *testing.T) {
	w, err := Effective(`{"motion": "fast", "gone": 1, "limits": {"maxLive": 5, "maxSessions": "x"}}`)
	if err != nil || w.Motion != MotionPage || w.Limits.MaxLive != 5 || w.Limits.MaxSessions != 0 {
		t.Errorf("%+v, %v", w, err)
	}
	stored, w, err := Patch(`{"motion": "fast"}`, []byte(`{"limits": {"maxLive": 2}}`))
	if err != nil || w.Limits.MaxLive != 2 || w.Motion != MotionPage {
		t.Errorf("a patch beside a setting that is not taken: %s %+v %v", stored, w, err)
	}
}

func TestStoredSchemesAreReadOneByOne(t *testing.T) {
	w, err := Effective(`{"allowSchemes": ["ftp", "file", "file", "javascript", "chrome"]}`)
	if err != nil || !reflect.DeepEqual(w.AllowSchemes, []string{"file", "chrome"}) || !w.Allows("file") || w.Allows("ftp") {
		t.Errorf("%q, %v", w.AllowSchemes, err)
	}
	for _, patch := range []string{`{"allowSchemes": ["ftp", "file"]}`, `{"allowSchemes": ["file", "file"]}`} {
		if _, _, err := Patch("", []byte(patch)); err == nil {
			t.Errorf("%s was taken", patch)
		}
	}
}

func TestOwnDevicesAndTheStartDevice(t *testing.T) {
	stored, w, err := Patch("", []byte(`{"devices": [{"name": "Lobby kiosk", "width": 1080, "height": 1920, "touch": true}], "device": "lobby kiosk"}`))
	if err != nil {
		t.Fatal(err)
	}
	if d := w.StartDevice(); d.Name != "Lobby kiosk" || d.Width != 1080 || !d.Touch || d.Scale != 1 {
		t.Errorf("the start device: %+v", d)
	}
	// Taking the device away while it is named is refused.
	if _, _, err := Patch(stored, []byte(`{"devices": []}`)); err == nil {
		t.Error("an own device that is named as the start device was taken away")
	}
	if _, w, err = Patch(stored, []byte(`{"device": "iphone 15"}`)); err != nil || w.StartDevice().Name != "iPhone 15" {
		t.Errorf("a device of the catalogue: %+v %v", w.StartDevice(), err)
	}
	if w, _ := Effective(`{"device": "gone"}`); w.Device != "desktop" || w.StartDevice().Width != 1440 {
		t.Errorf("a stored device that is gone: %+v", w.StartDevice())
	}
}

// A device name stored before the catalogue checked it does not block a change that leaves the devices alone.
func TestOldDeviceNameBlocksNothing(t *testing.T) {
	if _, w, err := Patch(`{"device": "mobile"}`, []byte(`{"motion": "reduced"}`)); err != nil || w.Motion != MotionReduced || w.Device != "desktop" {
		t.Errorf("a change beside an old device name: %+v %v", w, err)
	}
	if _, _, err := Patch(`{"device": "mobile"}`, []byte(`{"device": "mobile"}`)); err == nil {
		t.Error("naming a device that is not one was taken")
	}
}

func TestProfileSettings(t *testing.T) {
	ws, err := Effective(`{"devices": [{"name": "kiosk", "width": 1080, "height": 1920, "scale": 1, "touch": true}]}`)
	if err != nil {
		t.Fatal(err)
	}
	stored, p, err := PatchProfile("", []byte(`{"device": "kiosk"}`), ws)
	if err != nil || p.Device != "kiosk" || stored != `{"device":"kiosk"}` {
		t.Fatalf("an own device: %q %+v %v", stored, p, err)
	}
	if d, ok := p.StartDevice(ws); !ok || d.Width != 1080 {
		t.Errorf("its start device: %+v %v", d, ok)
	}
	stored, p, err = PatchProfile(stored, []byte(`{"device": "iphone 15"}`), ws)
	if err != nil || p.Device != "iPhone 15" {
		t.Errorf("a catalogue device by a part of its name: %q %+v %v", stored, p, err)
	}
	for _, bad := range []string{`{"device": "no such"}`, `{"device": 3}`, `{"colour": "red"}`, `[]`, `3`} {
		var e *Error
		if _, _, err := PatchProfile(stored, []byte(bad), ws); !errors.As(err, &e) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if stored, p, err = PatchProfile(stored, []byte(`{"device": null}`), ws); err != nil || p.Device != "" || stored != `{}` {
		t.Errorf("null: %q %+v %v", stored, p, err)
	}
	if _, ok := p.StartDevice(ws); ok {
		t.Error("a profile without a device names one")
	}
	if got := EffectiveProfile(`{"device":"kiosk"}`, Default()); got.Device != "" {
		t.Errorf("a device that went away: %+v", got)
	}
	if got := EffectiveProfile(`not json`, ws); got.Device != "" {
		t.Errorf("broken settings: %+v", got)
	}
}

func TestProfileBrowser(t *testing.T) {
	ws := Default()
	stored, p, err := PatchProfile(`{"motion":"off"}`, []byte(`{"browser": "131.0.6778.85"}`), ws)
	if err != nil || p.Browser != "131.0.6778.85" || stored != `{"browser":"131.0.6778.85","motion":"off"}` {
		t.Fatalf("a pin: %q %+v %v", stored, p, err)
	}
	for _, bad := range []string{`{"browser": ""}`, `{"browser": "stable"}`, `{"browser": "131"}`, `{"browser": "../131.0.6778.85"}`, `{"browser": 131}`} {
		var e *Error
		if _, _, err := PatchProfile(stored, []byte(bad), ws); !errors.As(err, &e) || e.Field != "browser" {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if stored, p, err = PatchProfile(stored, []byte(`{"browser": null}`), ws); err != nil || p.Browser != "" || stored != `{"motion":"off"}` {
		t.Errorf("null: %q %+v %v", stored, p, err)
	}
	if got := EffectiveProfile(`{"browser":"stable"}`, ws); got.Browser != "" {
		t.Errorf("a stored pin that is no version: %+v", got)
	}
}

func TestOwnerOnlyHoldsWhatWidensReach(t *testing.T) {
	notWidening := map[string]string{ // path: why it is not the owner's
		"light.block": "it refuses requests of pages, it never lets one through",
	}
	var walk func(v reflect.Type, path string)
	walk = func(v reflect.Type, path string) {
		for i := range v.NumField() {
			f := v.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if path != "" {
				name = path + "." + name
			}
			switch {
			case f.Type.Kind() == reflect.Struct && f.Type != reflect.TypeFor[Duration]() && f.Type != reflect.TypeFor[Size]():
				walk(f.Type, name)
			case f.Type == reflect.TypeFor[[]string]() || strings.HasPrefix(name[strings.LastIndex(name, ".")+1:], "allow"):
				if !slices.Contains(OwnerOnly, name) && notWidening[name] == "" {
					t.Errorf("%s is a list or allow setting that is not in OwnerOnly: an app key could widen what a page reaches with it", name)
				}
			}
		}
	}
	walk(reflect.TypeFor[Workspace](), "")
	for _, path := range OwnerOnly {
		v := reflect.ValueOf(Default())
		for _, part := range strings.Split(path, ".") {
			f, ok := member(v, part)
			if !ok {
				t.Fatalf("OwnerOnly names %s, which is no setting", path)
			}
			v = f
		}
	}
}

func TestOwnerOnlyIn(t *testing.T) {
	stored := `{"uploadFolders":["C:\\x"],"retention":{"diskQuota":"2GB"},"motion":"off"}`
	for patch, want := range map[string]string{
		`{"uploadFolders": ["C:\\Users"]}`:    "settings.uploadFolders",
		`{"uploadFolders": null}`:             "settings.uploadFolders",
		`null`:                                "settings.retention.diskQuota",
		`{"retention": null}`:                 "settings.retention.diskQuota",
		`{"retention": {"diskQuota": "1GB"}}`: "settings.retention.diskQuota",
		`{"retention": {"trashPurge": "1d"}}`: "",
		`{"allowSchemes": []}`:                "settings.allowSchemes",
		`{"motion": "page"}`:                  "",
		`{"UploadFolders": []}`:               "",
	} {
		if got := OwnerOnlyIn(json.RawMessage(patch), stored); got != want {
			t.Errorf("%s: %q, want %q", patch, got, want)
		}
	}
	if got := OwnerOnlyIn(json.RawMessage(`null`), `{"motion":"off"}`); got != "" {
		t.Errorf("a null over settings without the owner's: %q", got)
	}
	if got := OwnerOnlyIn(json.RawMessage(`null`), `{"uploadFolders":["C:\\x"]}`); got != "settings.uploadFolders" {
		t.Errorf("a null over upload folders: %q", got)
	}
}

func TestProfileMotion(t *testing.T) {
	ws := Default()
	stored, p, err := PatchProfile(`{"device":"iPhone 15"}`, []byte(`{"motion": "off"}`), ws)
	if err != nil || p.Motion != MotionOff || p.Device != "iPhone 15" {
		t.Fatalf("off: %q %+v %v", stored, p, err)
	}
	for _, bad := range []string{`{"motion": "slow"}`, `{"motion": 1}`, `{"motion": ""}`} {
		var e *Error
		if _, _, err := PatchProfile(stored, []byte(bad), ws); !errors.As(err, &e) || e.Field != "motion" {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if stored, p, err = PatchProfile(stored, []byte(`{"motion": null}`), ws); err != nil || p.Motion != "" || stored != `{"device":"iPhone 15"}` {
		t.Errorf("null: %q %+v %v", stored, p, err)
	}
	if got := EffectiveProfile(`{"motion":"fast"}`, ws); got.Motion != "" {
		t.Errorf("a stored motion that is not one: %+v", got)
	}
}

func TestMotionOf(t *testing.T) {
	ws := Default()
	ws.Motion = MotionReduced
	for _, tc := range []struct{ session, profile, want string }{
		{"", "", MotionReduced},
		{"", MotionOff, MotionOff},
		{MotionPage, MotionOff, MotionPage},
		{"bogus", "", MotionReduced},
	} {
		if got := MotionOf(tc.session, Profile{Motion: tc.profile}, ws); got != tc.want {
			t.Errorf("MotionOf(%q, %q) = %q, want %q", tc.session, tc.profile, got, tc.want)
		}
	}
	if got := MotionOf("", Profile{}, Workspace{}); got != MotionPage {
		t.Errorf("nothing set: %q", got)
	}
}

func TestUploadFolders(t *testing.T) {
	abs := t.TempDir()
	patch, _ := json.Marshal(map[string]any{"uploadFolders": []string{abs, abs + string(filepath.Separator), abs}})
	_, w, err := Patch("", patch)
	if err != nil || len(w.UploadFolders) != 1 || w.UploadFolders[0] != filepath.Clean(abs) {
		t.Fatalf("folders: %+v %v", w.UploadFolders, err)
	}
	for _, bad := range []string{`["uploads"]`, `[""]`, `["\\\\server\\share"]`, `["//server/share"]`, `"C:\\x"`, `[1]`} {
		var e *Error
		if _, _, err := Patch("", []byte(`{"uploadFolders": `+bad+`}`)); !errors.As(err, &e) || e.Field != "uploadFolders" {
			t.Errorf("%s: %v", bad, err)
		}
	}
	stored, _ := json.Marshal(map[string]any{"uploadFolders": []string{"relative", abs}})
	if w, err := Effective(string(stored)); err != nil || len(w.UploadFolders) != 1 {
		t.Errorf("stored folders are read one by one: %+v %v", w.UploadFolders, err)
	}
	if d := Default(); d.UploadFolders == nil || len(d.UploadFolders) != 0 {
		t.Errorf("the default: %#v", d.UploadFolders)
	}
}
