package api_test

import "testing"

func TestLightPagesInTheSessionState(t *testing.T) {
	d := start(t, t.TempDir(), false)
	type light struct {
		Images, Media, Fonts bool
		Block                []string
	}
	var x struct {
		ID    string
		Light *light
	}
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", d.owner.Token(), map[string]any{}, &x); code != 201 || x.Light != nil {
		t.Fatalf("a plain session: %d, light %+v", code, x.Light)
	}

	var y struct {
		ID    string
		Light *light
	}
	in := map[string]any{"light": map[string]any{"images": true, "block": []string{"*.Ads.example"}}}
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", d.owner.Token(), in, &y); code != 201 {
		t.Fatalf("a light session: %d", code)
	}
	if y.Light == nil || !y.Light.Images || y.Light.Media || len(y.Light.Block) != 1 || y.Light.Block[0] != "*.ads.example" {
		t.Errorf("the light session says %+v", y.Light)
	}
	var got struct{ Light *light }
	if code := d.call("GET", "/api/v1/sessions/"+y.ID, d.owner.Token(), nil, &got); code != 200 || got.Light == nil || !got.Light.Images {
		t.Errorf("read back: %d %+v", code, got.Light)
	}

	var bad struct {
		Error struct{ Code, Field string }
	}
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", d.owner.Token(), map[string]any{"light": map[string]any{"images": "yes"}}, &bad); code != 400 || bad.Error.Code != "bad_field" || bad.Error.Field != "light.images" {
		t.Errorf("a wrong member: %d %+v", code, bad)
	}

	// The workspace's setting lights the plain session too.
	if code := d.call("PATCH", "/api/v1/workspaces/default", d.owner.Token(), map[string]any{"settings": map[string]any{"light": map[string]any{"fonts": true}}}, nil); code != 200 {
		t.Fatalf("patch the workspace: %d", code)
	}
	if code := d.call("GET", "/api/v1/sessions/"+x.ID, d.owner.Token(), nil, &got); code != 200 || got.Light == nil || !got.Light.Fonts || got.Light.Images {
		t.Errorf("the plain session after the workspace turned fonts off: %d %+v", code, got.Light)
	}
}
