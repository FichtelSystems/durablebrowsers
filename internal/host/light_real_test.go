package host_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
)

// A light run must not have fetched a picture and must be smaller in memory and no slower.
func TestRealLightPages(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	b := setupWith(t, 2, t.TempDir(), func(c *host.Config) {
		c.Launch = func(dir string) (host.Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir})
			if err != nil {
				return nil, err
			}
			return realChrome{p}, nil
		}
	})
	b.set(`{"retention":{"idleHibernate":"never"}}`)
	light, err := settings.ParseLightSet([]byte(`{"images":true,"media":true,"fonts":true}`))
	if err != nil {
		t.Fatal(err)
	}

	type run struct {
		load   time.Duration
		memory uint64
		images int
	}
	var runs = map[bool][]run{}
	for i := range 3 {
		for _, on := range []bool{false, true} {
			name := fmt.Sprintf("heavy%d-%v", i, on)
			x := b.open("light", name)
			if on {
				if err := b.h.SetLight(host.Everywhere(), x.ID, light); err != nil {
					t.Fatal(err)
				}
			}
			before := countHits(site, "/heavy/image.png")
			began := time.Now()
			b.navigate(x.ID, site.URL+"/heavy")
			r := run{load: time.Since(began)}
			time.Sleep(2 * time.Second)
			for range 20 {
				b.h.ReadMemory()
				if r.memory = b.h.Memory().Sessions[x.ID]; r.memory > 0 {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			r.images = countHits(site, "/heavy/image.png") - before
			t.Logf("light=%v: loaded in %v, %.0f MB, %d pictures fetched", on, r.load.Round(time.Millisecond), float64(r.memory)/1e6, r.images)
			runs[on] = append(runs[on], r)
			if err := b.h.Close(host.Everywhere(), x.ID, false, "test"); err != nil {
				t.Fatal(err)
			}
		}
	}
	mean := func(on bool) (load time.Duration, mem float64) {
		for _, r := range runs[on] {
			load += r.load
			mem += float64(r.memory)
		}
		n := len(runs[on])
		return load / time.Duration(n), mem / float64(n) / 1e6
	}
	plainLoad, plainMem := mean(false)
	lightLoad, lightMem := mean(true)
	t.Logf("without: %v, %.0f MB; with: %v, %.0f MB (%.0f%% of the memory, %.0f%% of the time)",
		plainLoad.Round(time.Millisecond), plainMem, lightLoad.Round(time.Millisecond), lightMem, 100*lightMem/plainMem, 100*float64(lightLoad)/float64(plainLoad))
	for _, r := range runs[true] {
		if r.images != 0 {
			t.Errorf("a light page fetched %d pictures", r.images)
		}
	}
	for _, r := range runs[false] {
		if r.images < 6 {
			t.Errorf("a plain page fetched %d of 6 pictures: the measurement is not of what it says", r.images)
		}
	}
	if lightMem >= plainMem {
		t.Errorf("light memory %.0f MB is not below plain %.0f MB", lightMem, plainMem)
	}
	if lightLoad > plainLoad {
		t.Errorf("light load %v is slower than plain %v", lightLoad, plainLoad)
	}
}

func countHits(s *fixture.Site, prefix string) int {
	n := 0
	for _, h := range s.Hits() {
		if strings.HasPrefix(h, prefix) {
			n++
		}
	}
	return n
}
