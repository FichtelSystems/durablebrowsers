package settings

import (
	"reflect"
	"testing"
)

func TestLightWorkspaceSetting(t *testing.T) {
	if Default().Light.Is() {
		t.Fatal("a workspace is not light by default")
	}
	_, w, err := Patch("", []byte(`{"light":{"images":true,"fonts":true,"block":["*.Tracker.example","cdn.example:8000-8999"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Light{Images: true, Fonts: true, Block: []string{"*.tracker.example", "cdn.example:8000-8999"}}
	if !reflect.DeepEqual(w.Light, want) {
		t.Fatalf("light = %+v, want %+v", w.Light, want)
	}
	for _, bad := range []string{`{"light":{"images":"yes"}}`, `{"light":{"block":["a b"]}}`, `{"light":{"block":"x"}}`, `{"light":{"video":true}}`} {
		if _, _, err := Patch("", []byte(bad)); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
}

func TestLightBlocks(t *testing.T) {
	l := Light{Images: true, Block: []string{"*.ads.example", "cdn.example:8000-8999"}}
	for _, c := range []struct {
		url, typ string
		want     bool
	}{
		{"https://site.example/a.png", "Image", true},
		{"https://site.example/a.mp4", "Media", false},
		{"https://site.example/a.woff2", "Font", false},
		{"https://x.ads.example/t.js", "Script", true},
		{"https://ads.example/t.js", "Script", false},
		{"https://cdn.example:8500/a.js", "Script", true},
		{"https://cdn.example:9000/a.js", "Script", false},
		{"https://cdn.example/a.js", "Script", false},
		{"https://x.ads.example/frame", "Document", false},
	} {
		if got := l.Blocks(c.url, c.typ); got != c.want {
			t.Errorf("Blocks(%s, %s) = %v, want %v", c.url, c.typ, got, c.want)
		}
	}
}

func TestLightOfMembersOverEachOther(t *testing.T) {
	yes, no := true, false
	none := []string{}
	ws := Light{Images: true, Media: true, Block: []string{"a.example"}}
	prof := LightSet{Media: &no, Fonts: &yes}
	own := LightSet{Block: &none}
	got := LightOf(own, prof, ws)
	want := Light{Images: true, Fonts: true, Block: []string{}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if LightOf(LightSet{}, LightSet{}, ws).Media != true {
		t.Fatal("nothing set is the workspace's")
	}
}

func TestLightProfileSetting(t *testing.T) {
	next, p, err := PatchProfile("", []byte(`{"light":{"images":true,"block":["x.example"]}}`), Default())
	if err != nil {
		t.Fatal(err)
	}
	if p.Light.Images == nil || !*p.Light.Images || p.Light.Block == nil || (*p.Light.Block)[0] != "x.example" {
		t.Fatalf("profile light = %+v", p.Light)
	}
	if _, _, err := PatchProfile(next, []byte(`{"light":{"images":1}}`), Default()); err == nil {
		t.Fatal("a number was taken for images")
	}
	_, p, err = PatchProfile(next, []byte(`{"light":null}`), Default())
	if err != nil || p.Light.Set() {
		t.Fatalf("null left %+v, %v", p.Light, err)
	}
}

func TestParseLightSet(t *testing.T) {
	s, err := ParseLightSet([]byte(`{"media":false}`))
	if err != nil || s.Media == nil || *s.Media || s.Images != nil {
		t.Fatalf("got %+v, %v", s, err)
	}
	if ReadLightSet(s.Marshal()).Media == nil {
		t.Fatal("not kept by its writing")
	}
	if (LightSet{}).Marshal() != "" {
		t.Fatal("an empty setting is stored as nothing")
	}
	if _, err := ParseLightSet([]byte(`[]`)); err == nil {
		t.Fatal("a list was taken")
	}
}
