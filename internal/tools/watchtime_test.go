package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestWatchShortAnswersAtItsEnd(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	id := g.tab().ID
	go func() {
		time.Sleep(400 * time.Millisecond)
		g.browser().Edit(id, func(t *cdptest.Tab) { t.Title = "Build finished" })
	}()
	res := g.call("browser_watch", `{"text": "build finished", "every": 0.25, "limit": 5}`)
	if res.IsError {
		t.Fatal(res.Text)
	}
	for _, want := range []string{`watch w1 ended after `, `: text "build finished" appeared`, ", every 0.25 s", "browser_watch {\"id\": \"w1\", \"frame\": n} shows one"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("no %q:\n%s", want, res.Text)
		}
	}
	if _, err := jpeg.Decode(bytes.NewReader(res.Image)); err != nil {
		t.Errorf("the sheet: %v", err)
	}
	one := g.call("browser_watch", `{"id": "w1", "frame": 1}`)
	if one.IsError || !strings.Contains(one.Text, "picture 1 of ") || len(one.Image) == 0 {
		t.Errorf("frame 1: %+v", one)
	}
	if bad := g.call("browser_watch", `{"id": "w1", "frame": 99}`); !bad.IsError {
		t.Errorf("frame 99: %s", bad.Text)
	}
}

func TestWatchLongRunsAsAJob(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.browser().Edit(g.tab().ID, func(t *cdptest.Tab) { t.Media = &cdptest.Media{Duration: 20, Step: 1, Paused: true} })
	res := g.call("browser_watch", `{"ended": true, "play": true}`)
	if res.IsError {
		t.Fatal(res.Text)
	}
	for _, want := range []string{"watch w1 runs: ", "of at most ", `browser_watch {"id": "w1"} waits up to 10 s`} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("no %q:\n%s", want, res.Text)
		}
	}
	if res.Image != nil {
		t.Error("a running watch answered a picture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	busy, err := g.r.Call(ctx, g.c, "browser_snapshot", json.RawMessage(`{}`))
	cancel()
	if err != nil || !busy.IsError || !strings.Contains(busy.Text, `watch w1 has it: browser_watch {"id": "w1"} reads it`) {
		t.Errorf("a call beside the watch: %+v, %v", busy, err)
	}
	if again := g.call("browser_watch", `{"text": "x"}`); !again.IsError || !strings.Contains(again.Text, "watch w1 runs on session") {
		t.Errorf("a second watch: %s", again.Text)
	}
	var end *Result
	for range 3 {
		if end = g.call("browser_watch", `{"id": "w1"}`); strings.Contains(end.Text, "ended after") {
			break
		}
	}
	for _, want := range []string{": the media ended", "media: video ", " to 0:20.0 of 0:20.0, ended", "of the media's time"} {
		if !strings.Contains(end.Text, want) {
			t.Errorf("no %q:\n%s", want, end.Text)
		}
	}
	if _, err := jpeg.Decode(bytes.NewReader(end.Image)); err != nil {
		t.Errorf("the sheet: %v", err)
	}
	// The session is free again.
	if snap := g.call("browser_snapshot", `{}`); snap.IsError {
		t.Error(snap.Text)
	}
}

func TestWatchStopAndClose(t *testing.T) {
	g := newRig(t)
	s := g.open("watched")
	on := `"session": "` + s + `"`
	if res := g.call("browser_watch", `{"text": "never", "limit": 60, `+on+`}`); res.IsError || !strings.Contains(res.Text, "watch w1 runs") {
		t.Fatal(res.Text)
	}
	stopped := g.call("browser_watch", `{"id": "w1", "stop": true}`)
	if !strings.Contains(stopped.Text, ": stopped by browser_watch") || stopped.Image == nil {
		t.Errorf("stop:\n%s", stopped.Text)
	}
	if res := g.call("browser_watch", `{"gone": "Go", "limit": 60, `+on+`}`); res.IsError || !strings.Contains(res.Text, "watch w2 runs") {
		t.Fatal(res.Text)
	}
	if res := g.call("browser_close", `{`+on+`}`); res.IsError {
		t.Fatal(res.Text)
	}
	closed := g.call("browser_watch", `{"id": "w2"}`)
	if !strings.Contains(closed.Text, "watch w2 ended after ") || !strings.Contains(closed.Text, "the session was closed or put to sleep") {
		t.Errorf("close:\n%s", closed.Text)
	}
}

func TestWatchRefusals(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	for args, want := range map[string]string{
		`{"ended": true}`:                    "no video or audio",
		`{"at": ["soon"]}`:                   "a point of at is seconds",
		`{"every": 0.1}`:                     "every is in seconds, at least 0.25",
		`{"stop": true}`:                     "give its id",
		`{"id": "w9"}`:                       "no watch w9",
		`{"limit": 4000}`:                    "limit is in seconds, up to 1800",
		`{"every": 1, "at": [1], "play": 1}`: "do not fit the tool's schema",
	} {
		res := g.call("browser_watch", args)
		if !res.IsError || !strings.Contains(res.Text, want) {
			t.Errorf("%s: %s", args, res.Text)
		}
	}
	// A watch that never began is no watch to read.
	if res := g.call("browser_watch", `{"id": "w1"}`); !res.IsError {
		t.Errorf("w1: %s", res.Text)
	}
}
