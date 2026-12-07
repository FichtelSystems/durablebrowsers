package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type replayOut struct {
	Replay struct {
		Session string `json:"session"`
		Steps   int    `json:"steps"`
	} `json:"replay"`
	Steps []struct {
		N        int    `json:"n"`
		Tool     string `json:"tool"`
		Args     string `json:"args"`
		Before   string `json:"before"`
		After    string `json:"after"`
		Elements []struct {
			Line string `json:"line"`
		} `json:"elements"`
	} `json:"steps"`
	Next string `json:"next"`
}

func TestReplayRoutes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("agent")
	agent := d.agent(key, "worker")
	id := sessionOf(t, tool(t, agent, false, "browser_navigate", map[string]any{"url": "https://shop.test/"}))
	tool(t, agent, false, "browser_snapshot", map[string]any{})
	tool(t, agent, false, "browser_type", map[string]any{"ref": "e1", "text": "hunter2"})

	var out replayOut
	deadline := time.Now().Add(10 * time.Second)
	for {
		out = replayOut{}
		code := d.call("GET", "/api/v1/sessions/"+id+"/replay", d.owner.Token(), nil, &out)
		if code == 200 && len(out.Steps) == 2 && out.Steps[1].After != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the replay: %d %+v", code, out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if out.Replay.Session != id || out.Replay.Steps != 2 || out.Steps[0].Tool != "browser_navigate" || out.Steps[1].Tool != "browser_type" ||
		!strings.Contains(out.Steps[1].Args, "text=••••") || len(out.Steps[1].Elements) != 1 || out.Steps[1].Elements[0].Line != `textbox "Search" [ref=e1]` {
		t.Fatalf("the replay: %+v", out)
	}
	pic := out.Steps[1].Before
	if !strings.HasPrefix(pic, "/api/v1/sessions/"+id+"/replay/pictures/") {
		t.Fatalf("a picture's address: %q", pic)
	}
	get := func(path, auth string) (int, string, []byte) {
		req, _ := http.NewRequest("GET", d.url+path, nil)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Content-Type"), b
	}
	if code, typ, b := get(pic, d.owner.Token()); code != 200 || typ != "image/jpeg" || len(b) == 0 {
		t.Errorf("the picture: %d %s %d bytes", code, typ, len(b))
	}

	var page replayOut
	if code := d.call("GET", "/api/v1/sessions/"+id+"/replay?limit=1", d.owner.Token(), nil, &page); code != 200 || len(page.Steps) != 1 || page.Next != "1" {
		t.Errorf("the first page: %d %+v", code, page)
	}
	if code := d.call("GET", "/api/v1/sessions/"+id+"/replay?after=1", d.owner.Token(), nil, &page); code != 200 || len(page.Steps) != 1 || page.Steps[0].N != 2 || page.Next != "" {
		t.Errorf("the page after step 1: %d %+v", code, page)
	}
	for path, want := range map[string]int{
		"/api/v1/sessions/" + id + "/replay?limit=0":                  400,
		"/api/v1/sessions/s_none/replay":                              404,
		"/api/v1/sessions/" + id + "/replay/pictures/..%2Ft.db":       404,
		"/api/v1/sessions/" + id + "/replay/pictures/0009-b.jpg":      404,
		"/api/v1/sessions/s_none/replay/pictures/0001-b.jpg":          404,
		"/api/v1/sessions/" + id + "/replay/pictures/durablebrowsers": 404,
	} {
		if code, _, _ := get(path, d.owner.Token()); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
	// Owner only, for now.
	for _, path := range []string{"/api/v1/sessions/" + id + "/replay", pic} {
		if code, _, _ := get(path, key); code != 403 {
			t.Errorf("a key reads %s: %d", path, code)
		}
	}
}
