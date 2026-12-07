package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

func TestWaitArgument(t *testing.T) {
	for args, want := range map[string]time.Duration{
		`{}`:                        host.DefaultWait,
		`{"wait": 5}`:               5 * time.Second,
		`{"wait": 0}`:               0,
		`{"wait": -3}`:              0,
		`{"wait": 1000}`:            host.MaxWait,
		`{"wait": 1.5}`:             1500 * time.Millisecond,
		`{"wait": "soon"}`:          host.DefaultWait,
		`{"url": "a.test", "x": 1}`: host.DefaultWait,
	} {
		if got := host.WaitOf(withWait(context.Background(), json.RawMessage(args))); got != want {
			t.Errorf("%s: a wait of %v, want %v", args, got, want)
		}
	}
	// browser_open shows it; the core list's budget leaves it to that one.
	for _, tool := range base {
		var s struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tool.Schema, &s); err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
		_, has := s.Properties["wait"]
		if want := tool.Name == "browser_open"; has != want {
			t.Errorf("%s shows wait: %v", tool.Name, has)
		}
	}
}

func TestBusyAnswersWithItsPlace(t *testing.T) {
	g := newRig(t)
	for i := range 4 {
		g.c.Client = fmt.Sprint("c", i)
		if res := g.call("browser_open", `{}`); res.IsError {
			t.Fatal(res.Text)
		}
	}
	g.c.Client = "late"
	res := g.call("browser_navigate", `{"url": "https://a.test/", "wait": 0}`)
	if !res.IsError || !strings.Contains(res.Text, "every browser is in use") || !strings.Contains(res.Text, "place 1 in line") {
		t.Errorf("without a wait: %+v", res)
	}
	start := time.Now()
	res = g.call("browser_navigate", `{"url": "https://a.test/", "wait": 1}`)
	if !res.IsError || !strings.Contains(res.Text, "waited 1s, place 1 of 1 in line") {
		t.Errorf("after a wait of 1 s: %+v", res)
	}
	if d := time.Since(start); d < time.Second {
		t.Errorf("a wait of 1 s answered after %v", d)
	}
}
