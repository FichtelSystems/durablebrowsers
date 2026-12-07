package host_test

import (
	"slices"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
)

func lightSet(t *testing.T, json string) settings.LightSet {
	t.Helper()
	s, err := settings.ParseLightSet([]byte(json))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (b *bench) settled(br interface{ Waiting() int }) {
	b.t.Helper()
	waitFor(b.t, "every stopped request to be answered", func() bool { return br.Waiting() == 0 })
}

// A light session's images and the hosts of its list are refused; a plain session in the same shared
// browser loads both, and a document is never refused by the list.
func TestLightSessionRefusesWhatItLeavesOut(t *testing.T) {
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) { c.SharedContexts = 3 })
	light := b.open("a", "")
	plain := b.open("b", "")
	if err := b.h.SetLight(host.Everywhere(), light.ID, lightSet(t, `{"images":true,"block":["*.ads.example"]}`)); err != nil {
		t.Fatal(err)
	}
	lt, pt := b.targetOf(light.ID), b.targetOf(plain.ID)
	br := b.last()

	br.RequestOfType(lt, "https://site.example/a.png", "Image")
	br.RequestOfType(lt, "https://site.example/a.woff2", "Font")
	br.RequestOfType(lt, "https://x.ads.example/t.js", "Script")
	br.RequestOfType(lt, "https://x.ads.example/frame", "Document")
	br.RequestOfType(pt, "https://site.example/b.png", "Image")
	br.RequestOfType(pt, "https://x.ads.example/t.js", "Script")
	b.settled(br)

	got := br.Stopped()
	slices.Sort(got)
	want := []string{"https://site.example/a.png", "https://x.ads.example/t.js"}
	if !slices.Equal(got, want) {
		t.Errorf("refused %v, want %v", got, want)
	}
	if br.Paused() != 5 {
		t.Errorf("%d requests were stopped to ask: the font must not be", br.Paused())
	}
}

func TestLightFollowsTheWorkspaceSetting(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "prof")
	target := b.targetOf(x.ID)
	br := b.last()

	br.RequestOfType(target, "https://site.example/a.png", "Image")
	if br.Paused() != 0 {
		t.Fatal("an image was stopped on a workspace that is not light")
	}
	b.set(`{"light":{"images":true}}`)
	b.call(x.ID)
	br.RequestOfType(target, "https://site.example/a.png", "Image")
	b.settled(br)
	if len(br.Stopped()) != 1 {
		t.Fatalf("refused %v after the workspace turned it on", br.Stopped())
	}
	b.set(`{}`)
	b.call(x.ID)
	br.RequestOfType(target, "https://site.example/b.png", "Image")
	if br.Paused() != 1 {
		t.Errorf("%d stopped: an image was stopped after the setting went", br.Paused())
	}
}
