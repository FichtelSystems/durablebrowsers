package api_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func jpegOf(t *testing.T, seed int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 80, 50))
	for x := 0; x < 80; x++ {
		img.Set(x, (x+seed)%50, color.RGBA{uint8(40 * seed), 90, 200, 255})
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (d *daemon) seedReplay(id string) map[string][]byte {
	d.t.Helper()
	all, err := d.st.Workspaces()
	if err != nil || len(all) == 0 {
		d.t.Fatal(err)
	}
	pics := map[string][]byte{"0001-b.jpg": jpegOf(d.t, 1), "0001-a.jpg": jpegOf(d.t, 2), "0002-a.jpg": jpegOf(d.t, 3), "0002-c001.jpg": jpegOf(d.t, 4), "0003-a.jpg": jpegOf(d.t, 5)}
	dir := d.h.ReplayDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		d.t.Fatal(err)
	}
	var size int64
	for name, b := range pics {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			d.t.Fatal(err)
		}
		size += int64(len(b))
	}
	at := time.Now().Add(-time.Hour).UnixMilli()
	steps := []store.Step{
		{SessionID: id, N: 1, Tool: "browser_navigate", Args: "url=https://shop.test", URLAfter: "https://shop.test/", At: at, Millis: 30, Width: 640, Height: 400, Before: "0001-b.jpg", After: "0001-a.jpg"},
		{SessionID: id, N: 2, Tool: "browser_type", Args: "ref=e1 text=••••", Elements: `[{"ref":"e1","line":"textbox \"Name\" [ref=e1]","locator":{"v":1,"role":"textbox","name":"Name","nth":1,"of":1},"box":{"x":10,"y":20,"width":100,"height":20}}]`,
			URLBefore: "https://shop.test/", URLAfter: "https://shop.test/", At: at + 1000, Millis: 20, Width: 640, Height: 400, Before: "0001-a.jpg", After: "0002-a.jpg", Clip: 1},
		{SessionID: id, N: 3, Tool: "browser_click", Args: "ref=e2", URLBefore: "https://shop.test/", URLAfter: "https://shop.test/done", At: at + 2000, Width: 640, Height: 400, Before: "0002-a.jpg", After: "0003-a.jpg"},
	}
	for i, st := range steps {
		b := int64(0)
		if i == 0 {
			b = size
		}
		if err := d.st.AddStep(all[0].ID, st, b); err != nil {
			d.t.Fatal(err)
		}
	}
	return pics
}

func (d *daemon) workspaceID() string {
	d.t.Helper()
	all, err := d.st.Workspaces()
	if err != nil || len(all) == 0 {
		d.t.Fatal(err)
	}
	return all[0].ID
}

func (d *daemon) send(method, path, auth string, body []byte) (int, []byte, http.Header) {
	d.t.Helper()
	req, _ := http.NewRequest(method, d.url+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+auth)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data, res.Header
}

type replayRow struct {
	Session   string `json:"session"`
	Workspace string `json:"workspace"`
	SavedAt   int64  `json:"savedAt"`
	Steps     int    `json:"steps"`
	Bytes     int64  `json:"bytes"`
	Name      string `json:"name"`
}

func TestReplayExportImportRoundTrip(t *testing.T) {
	a := start(t, t.TempDir(), false)
	b := start(t, t.TempDir(), false)
	pics := a.seedReplay("s_seed01")
	owner := a.owner.Token()

	var patched replayRow
	if code := a.call("PATCH", "/api/v1/sessions/s_seed01/replay", owner, map[string]any{"name": "buy a thing", "saved": true}, &patched); code != 200 || patched.Name != "buy a thing" || patched.SavedAt == 0 {
		t.Fatalf("patch: %d %+v", code, patched)
	}
	var list struct{ Replays []replayRow }
	if code := a.call("GET", "/api/v1/workspaces/"+a.workspaceID()+"/replays", owner, nil, &list); code != 200 || len(list.Replays) != 1 || list.Replays[0].Name != "buy a thing" || list.Replays[0].Steps != 3 {
		t.Fatalf("list: %d %+v", code, list)
	}

	code, file, head := a.send("GET", "/api/v1/sessions/s_seed01/replay/export", owner, nil)
	if code != 200 || head.Get("Content-Type") != "application/zip" || !strings.Contains(head.Get("Content-Disposition"), "replay-s_seed01.dbreplay") {
		t.Fatalf("export: %d %v", code, head)
	}

	var made replayRow
	if code, data, _ := b.send("POST", "/api/v1/workspaces/"+b.workspaceID()+"/replays/import", b.owner.Token(), file); code != 201 {
		t.Fatalf("import: %d %s", code, data)
	} else if err := json.Unmarshal(data, &made); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(made.Session, "r_") || made.Name != "buy a thing" || made.SavedAt == 0 || made.Steps != 3 || made.Workspace != b.workspaceID() || made.Bytes == 0 {
		t.Fatalf("imported: %+v", made)
	}
	var got replayOut
	if code := b.call("GET", "/api/v1/sessions/"+made.Session+"/replay", b.owner.Token(), nil, &got); code != 200 || len(got.Steps) != 3 {
		t.Fatalf("read: %d %+v", code, got)
	}
	if got.Steps[1].Tool != "browser_type" || got.Steps[1].Args != "ref=e1 text=••••" || len(got.Steps[1].Elements) != 1 || got.Steps[2].Before != got.Steps[1].After {
		t.Errorf("steps: %+v", got.Steps)
	}
	// Every picture is the same bytes, at an address of the new replay.
	for name, want := range pics {
		code, data, _ := b.send("GET", "/api/v1/sessions/"+made.Session+"/replay/pictures/"+name, b.owner.Token(), nil)
		if code != 200 || !bytes.Equal(data, want) {
			t.Errorf("picture %s: %d, same bytes %v", name, code, bytes.Equal(data, want))
		}
	}
	// And it exports again, to a file that imports again.
	code, again, _ := b.send("GET", "/api/v1/sessions/"+made.Session+"/replay/export", b.owner.Token(), nil)
	if code != 200 {
		t.Fatalf("export of the import: %d", code)
	}
	if code, data, _ := a.send("POST", "/api/v1/workspaces/"+a.workspaceID()+"/replays/import", owner, again); code != 201 {
		t.Fatalf("import of that: %d %s", code, data)
	}

	// Delete: rows and folder.
	if code := b.call("DELETE", "/api/v1/sessions/"+made.Session+"/replay", b.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := b.call("GET", "/api/v1/sessions/"+made.Session+"/replay", b.owner.Token(), nil, nil); code != 404 {
		t.Errorf("read after delete: %d", code)
	}
	if _, err := os.Stat(b.h.ReplayDir(made.Session)); !os.IsNotExist(err) {
		t.Errorf("the folder after delete: %v", err)
	}
	if code := b.call("DELETE", "/api/v1/sessions/"+made.Session+"/replay", b.owner.Token(), nil, nil); code != 404 {
		t.Errorf("delete twice: %d", code)
	}
	// Unsaved again, renamed to nothing.
	if code := a.call("PATCH", "/api/v1/sessions/s_seed01/replay", owner, map[string]any{"name": "", "saved": false}, &patched); code != 200 || patched.Name != "" || patched.SavedAt != 0 {
		t.Errorf("unsave: %d %+v", code, patched)
	}
	for _, bad := range []map[string]any{{}, {"name": strings.Repeat("x", 81)}, {"name": "a\nb"}, {"name": " x"}} {
		if code := a.call("PATCH", "/api/v1/sessions/s_seed01/replay", owner, bad, nil); code != 400 {
			t.Errorf("patch %v: %d, want 400", bad, code)
		}
	}
}

func TestReplayFileRoutesAreOwnerOnly(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.seedReplay("s_seed01")
	key := d.key("agent")
	ws := d.workspaceID()
	for method, path := range map[string]string{
		"GET":    "/api/v1/sessions/s_seed01/replay/export",
		"PATCH":  "/api/v1/sessions/s_seed01/replay",
		"DELETE": "/api/v1/sessions/s_seed01/replay",
	} {
		if code, _, _ := d.send(method, path, key, []byte(`{"saved":true}`)); code != 403 {
			t.Errorf("%s %s as a key: %d, want 403", method, path, code)
		}
	}
	for method, path := range map[string]string{"GET": "/api/v1/workspaces/" + ws + "/replays", "POST": "/api/v1/workspaces/" + ws + "/replays/import"} {
		if code, _, _ := d.send(method, path, key, nil); code != 403 {
			t.Errorf("%s %s as a key: %d, want 403", method, path, code)
		}
		if code, _, _ := d.send(method, path, "", nil); code != 401 {
			t.Errorf("%s %s without a caller: %d, want 401", method, path, code)
		}
	}
	if code, _, _ := d.send("GET", "/api/v1/sessions/s_nothing/replay/export", d.owner.Token(), nil); code != 404 {
		t.Errorf("export of none: %d", code)
	}
	if code, _, _ := d.send("POST", "/api/v1/workspaces/ws_none/replays/import", d.owner.Token(), nil); code != 404 {
		t.Errorf("import into none: %d", code)
	}
}

// A file that is not a replay file is refused whole, and nothing of it stays: no row, no folder.
func TestReplayImportRefuses(t *testing.T) {
	a := start(t, t.TempDir(), false)
	a.seedReplay("s_seed01")
	_, good, _ := a.send("GET", "/api/v1/sessions/s_seed01/replay/export", a.owner.Token(), nil)
	zr, err := zip.NewReader(bytes.NewReader(good), int64(len(good)))
	if err != nil {
		t.Fatal(err)
	}
	// The good file with an entry changed or added.
	remake := func(edit func(name string, data []byte) (string, []byte), extra ...[2]string) []byte {
		var out bytes.Buffer
		zw := zip.NewWriter(&out)
		for _, f := range zr.File {
			rc, _ := f.Open()
			data, _ := io.ReadAll(rc)
			rc.Close()
			name := f.Name
			if edit != nil {
				name, data = edit(name, data)
			}
			w, _ := zw.Create(name)
			w.Write(data)
		}
		for _, e := range extra {
			w, _ := zw.Create(e[0])
			w.Write([]byte(e[1]))
		}
		zw.Close()
		return out.Bytes()
	}
	files := map[string][]byte{
		"not a file at all":   []byte("MZ this is not a replay"),
		"nothing":             {},
		"an entry that walks": remake(nil, [2]string{"../../outside.txt", "x"}),
		"a picture that is text": remake(func(n string, d []byte) (string, []byte) {
			if n == "pictures/0001-b.jpg" {
				return n, []byte("<html>not a picture</html>")
			}
			return n, d
		}),
		"typed text": remake(func(n string, d []byte) (string, []byte) {
			if n == "replay.json" {
				return n, bytes.ReplaceAll(d, []byte("text=••••"), []byte("text=hunter2"))
			}
			return n, d
		}),
		"a login in an address": remake(func(n string, d []byte) (string, []byte) {
			if n == "replay.json" {
				return n, bytes.ReplaceAll(d, []byte("https://shop.test/done"), []byte("https://bob:pw@shop.test/done"))
			}
			return n, d
		}),
	}
	for name, data := range files {
		code, body, _ := a.send("POST", "/api/v1/workspaces/"+a.workspaceID()+"/replays/import", a.owner.Token(), data)
		if code != 400 || !strings.Contains(string(body), "bad_file") {
			t.Errorf("%s: %d %s, want 400 bad_file", name, code, body)
		}
	}
	var list struct{ Replays []replayRow }
	a.call("GET", "/api/v1/workspaces/"+a.workspaceID()+"/replays", a.owner.Token(), nil, &list)
	if len(list.Replays) != 1 {
		t.Errorf("replays after the refusals: %+v", list.Replays)
	}
	entries, _ := os.ReadDir(filepath.Dir(a.h.ReplayDir("x")))
	for _, e := range entries {
		if e.Name() != "s_seed01" && e.Name() != ".incoming" {
			t.Errorf("left in replays/: %s", e.Name())
		}
	}
	if left, _ := os.ReadDir(filepath.Join(filepath.Dir(a.h.ReplayDir("x")), ".incoming")); len(left) != 0 {
		t.Errorf("left waiting: %d files", len(left))
	}
	if _, err := os.Stat(filepath.Join(a.dir, "outside.txt")); err == nil {
		t.Error("an entry of the file was written outside")
	}
}
