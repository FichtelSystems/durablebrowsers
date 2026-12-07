package settings

import (
	"errors"
	"slices"
	"testing"
)

func TestHostPatternWithin(t *testing.T) {
	for _, c := range []struct {
		sub, sup string
		want     bool
	}{
		{"a.example.com", "*.example.com", true},
		{"a.b.example.com", "*.example.com", true},
		{"*.b.example.com", "*.example.com", true},
		{"*.example.com", "*.example.com", true},
		{"a.example.com", "a.example.com", true},
		{"A.Example.com", "a.example.com", true},
		{"a.example.com:8080", "*.example.com", true},
		{"a.example.com:8080", "a.example.com:8080", true},
		{"[::1]:443", "[::1]", true},
		{"10.0.0.1", "10.0.0.1", true},
		{"example.com", "*.example.com", false},
		{"*.example.com", "a.example.com", false},
		{"*.example.com", "*.a.example.com", false},
		{"badexample.com", "*.example.com", false},
		{"a.example.com.evil.test", "*.example.com", false},
		{"a.example.com", "*.other.com", false},
		{"a.example.com", "a.example.com:8080", false},
		{"a.example.com:9090", "a.example.com:8080", false},
		{"a.test:4310", "a.test:4300-4399", true},
		{"a.test:4310-4320", "a.test:4300-4399", true},
		{"a.test:4300-4399", "a.test:4300-4399", true},
		{"a.test:4290-4320", "a.test:4300-4399", false},
		{"a.test:4390-4400", "a.test:4300-4399", false},
		{"a.test", "a.test:4300-4399", false},
		{"a.test:4300-4399", "a.test:4310", false},
		{"a.test:4300-4399", "a.test", true},
		// An address never sits under a wildcard.
		{"1.2.3.4", "*.3.4", false},
		{"10.0.0.2", "10.0.0.1", false},
	} {
		sub, why := ParseHostPattern(c.sub)
		sup, why2 := ParseHostPattern(c.sup)
		if why != "" || why2 != "" {
			t.Fatalf("%s or %s: %s %s", c.sub, c.sup, why, why2)
		}
		if got := sub.Within(sup); got != c.want {
			t.Errorf("%s within %s: %v, want %v", c.sub, c.sup, got, c.want)
		}
	}
	if (HostPattern{}).Within(HostPattern{Host: "a.test"}) || (HostPattern{Host: "a.test"}).Within(HostPattern{}) {
		t.Error("a pattern that is not read was within another")
	}
}

func eff(t *testing.T, stored, layer string) Addresses {
	t.Helper()
	w, err := EffectiveFor(stored, layer)
	if err != nil {
		t.Fatal(err)
	}
	return w.Addresses
}

func byApp(t *testing.T, stored, layer, patch string) (string, string, error) {
	t.Helper()
	return PatchByApp(stored, layer, []byte(patch))
}

func TestAppNarrows(t *testing.T) {
	_, layer, err := byApp(t, "{}", "{}", `{"addresses": {"allowedHosts": ["Shop.example.com"], "blockedHosts": ["ads.test"], "allowPrivate": false}}`)
	if err != nil {
		t.Fatal(err)
	}
	a := eff(t, "{}", layer)
	if !slices.Equal(a.AllowedHosts, []string{"shop.example.com"}) || !slices.Equal(a.BlockedHosts, []string{"ads.test"}) || a.AllowPrivate {
		t.Errorf("narrowed: %+v", a)
	}
	if a.NotAllowed("shop.example.com", "443") || !a.NotAllowed("other.test", "443") {
		t.Error("the narrowed list does not hold")
	}
	next, _, _ := byApp(t, "{}", "{}", `{"addresses": {"allowedHosts": ["a.test"]}, "motion": "off"}`)
	if next != `{"motion":"off"}` {
		t.Errorf("the owner's layer: %s", next)
	}

	owner := `{"addresses":{"allowedHosts":["*.example.com"],"blockedHosts":["x.example.com"],"allowPrivate":true}}`
	_, layer, err = byApp(t, owner, "{}", `{"addresses": {"allowedHosts": ["a.example.com", "*.b.example.com"], "blockedHosts": ["y.example.com"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	a = eff(t, owner, layer)
	if !slices.Equal(a.AllowedHosts, []string{"a.example.com", "*.b.example.com"}) {
		t.Errorf("allowed: %v", a.AllowedHosts)
	}
	if !slices.Equal(a.BlockedHosts, []string{"x.example.com", "y.example.com"}) || !a.AllowPrivate {
		t.Errorf("blocked: %+v", a)
	}
	for _, patch := range []string{`{"addresses": {"allowedHosts": null}}`, `{"addresses": {"allowedHosts": []}}`} {
		_, back, err := byApp(t, owner, layer, patch)
		if err != nil || len(eff(t, owner, back).AllowedHosts) != 1 {
			t.Errorf("%s: %v %v", patch, err, back)
		}
	}
	_, off, _ := byApp(t, "{}", "{}", `{"addresses": {"allowPrivate": false}}`)
	_, on, err := byApp(t, "{}", off, `{"addresses": {"allowPrivate": true}}`)
	if err != nil || !eff(t, "{}", on).AllowPrivate {
		t.Errorf("on again: %v %s", err, on)
	}
}

func TestAppNeverWidens(t *testing.T) {
	owner := `{"addresses":{"allowedHosts":["*.example.com","one.test:8080"],"allowPrivate":false}}`
	for patch, field := range map[string]string{
		`{"addresses": {"allowedHosts": ["other.test"]}}`:                          "settings.addresses.allowedHosts",
		`{"addresses": {"allowedHosts": ["a.example.com", "example.com"]}}`:        "settings.addresses.allowedHosts",
		`{"addresses": {"allowedHosts": ["one.test"]}}`:                            "settings.addresses.allowedHosts",
		`{"addresses": {"allowedHosts": ["*.com"]}}`:                               "settings.addresses.allowedHosts",
		`{"addresses": {"allowPrivate": true}}`:                                    "settings.addresses.allowPrivate",
		`{"addresses": {"allowPrivate": true, "allowedHosts": ["a.example.com"]}}`: "settings.addresses.allowPrivate",
		`{"allowSchemes": ["file"]}`:                                               "settings.allowSchemes",
		`{"addresses": null}`:                                                      "settings.addresses.allowedHosts",
		`null`:                                                                     "settings.addresses.allowedHosts",
	} {
		next, layer, err := byApp(t, owner, "{}", patch)
		var w *Widening
		if !errors.As(err, &w) || w.Field != field {
			t.Errorf("%s: %v, want %s", patch, err, field)
		}
		if next != "" || layer != "" {
			t.Errorf("%s changed something", patch)
		}
	}
	if _, _, err := byApp(t, "{}", "{}", `{"addresses": {"allowedHosts": ["http://a.test"]}}`); err == nil {
		t.Error("a wrong pattern passed")
	} else if _, ok := err.(*Error); !ok {
		t.Errorf("a wrong pattern: %T", err)
	}
	if _, _, err := byApp(t, "{}", "{}", `{"addresses": {"nope": 1}}`); err == nil {
		t.Error("an unknown member passed")
	}
}

func TestOwnerAndAppLayersCompose(t *testing.T) {
	owner := `{"addresses":{"allowedHosts":["*.example.com"]}}`
	_, layer, _ := byApp(t, owner, "{}", `{"addresses": {"allowedHosts": ["a.example.com"], "allowPrivate": false}}`)

	widened, layer2, err := PatchByOwner(owner, layer, []byte(`{"addresses": {"allowedHosts": ["*.example.com", "other.test"], "allowPrivate": true}}`))
	if err != nil || layer2 != layer {
		t.Fatalf("the owner widens: %v %s", err, layer2)
	}
	w, _ := Effective(widened)
	if !slices.Equal(w.Addresses.AllowedHosts, []string{"*.example.com", "other.test"}) {
		t.Errorf("the owner's layer: %v", w.Addresses.AllowedHosts)
	}
	a := eff(t, widened, layer2)
	if !slices.Equal(a.AllowedHosts, []string{"a.example.com"}) || a.AllowPrivate {
		t.Errorf("the effective rule is the owner's narrowed by the app's: %+v", a)
	}
	anyHost, _, _ := PatchByOwner(widened, layer, []byte(`{"addresses": {"allowedHosts": []}}`))
	if a := eff(t, anyHost, layer); !slices.Equal(a.AllowedHosts, []string{"a.example.com"}) {
		t.Errorf("owner allows any: %v", a.AllowedHosts)
	}
	narrower, _, _ := PatchByOwner(owner, layer, []byte(`{"addresses": {"allowedHosts": ["b.example.com"]}}`))
	if a := eff(t, narrower, layer); len(a.AllowedHosts) != 1 || !a.NotAllowed("a.example.com", "443") || !a.NotAllowed("b.example.com", "443") {
		t.Errorf("no common host: %v", a.AllowedHosts)
	}
	_, wild, _ := byApp(t, owner, "{}", `{"addresses": {"allowedHosts": ["*.example.com"]}}`)
	narrower, _, _ = PatchByOwner(owner, wild, []byte(`{"addresses": {"allowedHosts": ["b.example.com"]}}`))
	if a := eff(t, narrower, wild); !slices.Equal(a.AllowedHosts, []string{"b.example.com"}) {
		t.Errorf("the owner's narrower host: %v", a.AllowedHosts)
	}
	_, cleared, _ := PatchByOwner(owner, layer, []byte(`{"addresses": {"allowedHosts": null}}`))
	if a := eff(t, owner, cleared); len(a.AllowedHosts) != 1 || a.AllowPrivate {
		t.Errorf("the owner nulls one member: %+v %s", a, cleared)
	}
	for _, patch := range []string{`{"addresses": null}`, `null`} {
		_, cleared, _ = PatchByOwner(owner, layer, []byte(patch))
		if cleared != "{}" {
			t.Errorf("%s leaves %s", patch, cleared)
		}
	}
	ownerBlocked := `{"addresses":{"blockedHosts":["x.test"]}}`
	_, bl, _ := byApp(t, ownerBlocked, "{}", `{"addresses": {"blockedHosts": ["y.test", "x.test"]}}`)
	if a := eff(t, ownerBlocked, bl); !slices.Equal(a.BlockedHosts, []string{"x.test", "y.test"}) {
		t.Errorf("blocked: %v", a.BlockedHosts)
	}
	if a := eff(t, "{}", `not json`); a.AllowPrivate || !a.NotAllowed("a.test", "443") {
		t.Errorf("an unreadable layer: %+v", a)
	}
}
