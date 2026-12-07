package api_test

import (
	"testing"
)

type packOut struct {
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Site      string `json:"site"`
	On        bool   `json:"on"`
	Workflows []struct {
		Name  string `json:"name"`
		Saved bool   `json:"saved"`
		Steps []struct {
			Tool  string `json:"tool"`
			Value string `json:"value"`
		} `json:"steps"`
		Params []struct{ Name, Kind string } `json:"params"`
	} `json:"workflows"`
}

func TestPackRoutes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	w := d.world()
	owner, view := d.owner.Token(), w.callers["view"]
	packs := "/api/v1/workspaces/" + w.ws + "/packs"
	var list struct{ Packs []packOut }
	if code := d.call("GET", packs, view, nil, &list); code != 200 || len(list.Packs) != 2 {
		t.Fatalf("a view key reads the packs: %d %+v", code, list)
	}
	npm, wiki := list.Packs[0], list.Packs[1]
	if npm.ID != "npm" || npm.Site != "www.npmjs.com" || !npm.On || len(npm.Workflows) != 2 || wiki.ID != "wikipedia" || !wiki.On ||
		wiki.Workflows[0].Name != "search" || wiki.Workflows[0].Steps[0].Tool != "browser_navigate" || wiki.Workflows[0].Params[0].Name != "query" {
		t.Fatalf("the packs: %+v", list.Packs)
	}

	for who, want := range map[string]int{"key": 403, "view": 403, "otherApp": 404, "app": 200} {
		if code := d.call("PATCH", packs+"/wikipedia", w.callers[who], map[string]any{"on": false}, nil); code != want && !(want == 404 && code == 403) {
			t.Errorf("%s turns a pack off: %d, want %d", who, code, want)
		}
	}
	var one packOut
	if code := d.call("PATCH", packs+"/npm", owner, map[string]any{"on": false}, &one); code != 200 || one.ID != "npm" || one.On {
		t.Errorf("the owner turns npm off: %d %+v", code, one)
	}
	if code := d.call("PATCH", packs+"/nothing", owner, map[string]any{"on": false}, nil); code != 404 {
		t.Errorf("no such pack: %d", code)
	}
	if code := d.call("PATCH", packs+"/npm", owner, map[string]any{}, nil); code != 400 {
		t.Errorf("no on: %d", code)
	}
	if code := d.call("GET", packs, owner, nil, &list); code != 200 || list.Packs[0].On || list.Packs[1].On {
		t.Errorf("both off: %+v", list.Packs)
	}
	if code := d.call("PATCH", packs+"/wikipedia", owner, map[string]any{"on": true}, &one); code != 200 || !one.On {
		t.Errorf("on again: %d %+v", code, one)
	}

	// The workspace's own "search" for Wikipedia takes the pack's place.
	steps := []map[string]any{{"tool": "browser_navigate", "value": "https://en.wikipedia.org/wiki/Special:Search"}}
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", owner, map[string]any{"name": "Search", "steps": steps}, nil); code != 201 {
		t.Fatalf("the workspace's own search: %d", code)
	}
	var site struct {
		Packs    int       `json:"packs"`
		PackList []packOut `json:"packList"`
	}
	if code := d.call("GET", "/api/v1/workspaces/"+w.ws+"/sites/en.wikipedia.org", view, nil, &site); code != 200 || site.Packs != 1 || len(site.PackList) != 1 ||
		site.PackList[0].ID != "wikipedia" || !site.PackList[0].On || !site.PackList[0].Workflows[0].Saved {
		t.Errorf("the site: %d %+v", code, site)
	}
	if code := d.call("GET", "/api/v1/workspaces/"+w.ws+"/sites/example.com", view, nil, &site); code != 200 || site.Packs != 0 || len(site.PackList) != 0 {
		t.Errorf("a site without a pack: %d %+v", code, site)
	}
	var sites struct {
		Sites []struct {
			Site             string
			Packs, Workflows int
		}
	}
	if code := d.call("GET", "/api/v1/workspaces/"+w.ws+"/sites", view, nil, &sites); code != 200 || len(sites.Sites) != 3 ||
		sites.Sites[0].Site != "en.wikipedia.org" || sites.Sites[0].Packs != 1 || sites.Sites[0].Workflows != 1 || sites.Sites[2].Packs != 1 {
		t.Errorf("the sites: %d %+v", code, sites)
	}
}
