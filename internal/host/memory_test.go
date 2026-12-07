package host_test

import (
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

type pidBrowser struct {
	*browser
	pid int
	dir string
}

func (b pidBrowser) PID() int { return b.pid }

type fakeProcs struct {
	mu       sync.Mutex
	next     int
	browsers []pidBrowser
	extra    []chrome.Holder
	bytes    map[int]uint64
	cpu      map[int]float64
	credit   []int
	burned   int
	onAdd    func(pidBrowser)
}

func newFakeProcs() *fakeProcs {
	return &fakeProcs{bytes: map[int]uint64{}, cpu: map[int]float64{}}
}

func (f *fakeProcs) add(b *bench, dir string) (host.Browser, error) {
	hb, err := b.launch(dir)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.next += 100
	pb := pidBrowser{browser: hb.(*browser), pid: f.next, dir: dir}
	f.browsers = append(f.browsers, pb)
	f.bytes[pb.pid] = 50 << 20
	f.extra = append(f.extra, chrome.Holder{PID: pb.pid + 1, UserDataDir: dir, Type: "gpu-process"})
	f.bytes[pb.pid+1] = 20 << 20
	onAdd := f.onAdd
	f.mu.Unlock()
	pb.Processes = func() []cdptest.ProcessInfo {
		f.mu.Lock()
		defer f.mu.Unlock()
		for pb.Burned > f.burned {
			f.burned++
			for _, p := range f.credit {
				f.cpu[p] += 0.04
			}
		}
		var out []cdptest.ProcessInfo
		for pid, cpu := range f.cpu {
			out = append(out, cdptest.ProcessInfo{Type: "renderer", ID: pid, CPUTime: cpu})
		}
		return out
	}
	if onAdd != nil {
		onAdd(pb)
	}
	return pb, nil
}

func (f *fakeProcs) renderer(b pidBrowser, pid int, bytes uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.extra = append(f.extra, chrome.Holder{PID: pid, UserDataDir: b.dir, Type: "renderer"})
	f.bytes[pid] = bytes
	f.cpu[pid] = 1
}

func (f *fakeProcs) burnInto(pids ...int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.credit = pids
}

func (f *fakeProcs) holders() ([]chrome.Holder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []chrome.Holder
	for _, b := range f.browsers {
		out = append(out, chrome.Holder{PID: b.pid, UserDataDir: b.dir, Type: "browser"})
	}
	return append(out, f.extra...), nil
}

func (f *fakeProcs) memory(h chrome.Holder) (uint64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.bytes[h.PID]
	return n, ok
}

func (f *fakeProcs) set(pid int, bytes uint64) {
	f.mu.Lock()
	f.bytes[pid] = bytes
	f.mu.Unlock()
}

func memoryBench(t *testing.T, f *fakeProcs) *bench {
	t.Helper()
	var b *bench
	b = setupWith(t, 10, t.TempDir(), func(c *host.Config) {
		c.Launch = func(dir string) (host.Browser, error) { return f.add(b, dir) }
		c.Log = slog.New(slog.NewTextHandler(logLines{t}, &slog.HandlerOptions{Level: slog.LevelDebug}))
		c.Processes = f.holders
		c.ProcessMemory = f.memory
	})
	b.set(`{"retention":{"idleHibernate":"never"}}`)
	return b
}

func TestMemoryPerSession(t *testing.T) {
	f := newFakeProcs()
	b := memoryBench(t, f)
	prof := b.open("p", "work")
	t1 := b.open("t1", "")
	t2 := b.open("t2", "")
	if got := b.h.Memory(); len(got.Sessions) != 0 || got.Total != 0 {
		t.Fatalf("before a reading: %+v", got)
	}
	b.h.ReadMemory()
	m := b.h.Memory()
	if m.Sessions[prof.ID] != 70<<20 {
		t.Errorf("profile session: %d, want its browser and its GPU process, 70 MB", m.Sessions[prof.ID])
	}
	if m.Sessions[t1.ID]+m.Sessions[t2.ID] != 70<<20 || m.Sessions[t1.ID] < 35<<20-1 || m.Sessions[t1.ID] > 35<<20+1 {
		t.Errorf("tabs: %d and %d of 70 MB", m.Sessions[t1.ID], m.Sessions[t2.ID])
	}
	if m.Total != 140<<20 {
		t.Errorf("total %d, want 140 MB", m.Total)
	}
	var sum uint64
	for _, n := range m.Sessions {
		sum += n
	}
	if sum != m.Total {
		t.Errorf("sessions add to %d of %d", sum, m.Total)
	}

	b.h.StartMemory()
	f.set(f.browsers[0].pid, 500<<20)
	b.clock.Advance(5 * time.Second)
	waitFor(t, "the timer reads", func() bool { return b.h.Memory().Sessions[prof.ID] == 520<<20 })
}

func TestMemoryMoved(t *testing.T) {
	f := newFakeProcs()
	b := memoryBench(t, f)
	b.open("p", "work")
	if !b.h.ReadMemory() {
		t.Fatal("the first reading moved nothing")
	}
	if b.h.ReadMemory() {
		t.Fatal("the same reading moved")
	}
	f.set(f.browsers[0].pid, 54<<20)
	if b.h.ReadMemory() {
		t.Fatal("4 MB moved")
	}
	f.set(f.browsers[0].pid, 154<<20)
	if !b.h.ReadMemory() {
		t.Fatal("100 MB did not move")
	}
}

func TestMemoryOfAManagedTabIsItsRenderer(t *testing.T) {
	f := newFakeProcs()
	var shared pidBrowser
	f.onAdd = func(p pidBrowser) {
		shared = p
		f.renderer(p, p.pid+2, 8<<20)
		f.renderer(p, p.pid+3, 8<<20)
		f.renderer(p, p.pid+4, 60<<20)
		f.burnInto(p.pid + 4)
	}
	b := memoryBench(t, f)
	t1 := b.open("t1", "")
	waitFor(t, "the first tab's renderer", func() bool {
		b.h.ReadMemory()
		return b.h.Memory().Placed == 1 && b.h.Memory().Sessions[t1.ID] == 146<<20
	})

	f.renderer(shared, shared.pid+5, 90<<20)
	f.burnInto(shared.pid + 5)
	t2 := b.open("t2", "")
	waitFor(t, "the second tab's renderer", func() bool {
		b.h.ReadMemory()
		m := b.h.Memory()
		return m.Sessions[t2.ID] == 90<<20+43<<20
	})
	if got := b.h.Memory().Sessions[t1.ID]; got != 60<<20+43<<20 {
		t.Errorf("first tab %d, want 60 MB and half of 86", got)
	}

	f.renderer(shared, shared.pid+6, 70<<20)
	f.renderer(shared, shared.pid+7, 70<<20)
	f.burnInto(shared.pid+6, shared.pid+7)
	t3 := b.open("t3", "")
	time.Sleep(300 * time.Millisecond)
	for range 4 {
		b.h.ReadMemory()
		time.Sleep(50 * time.Millisecond)
	}
	m := b.h.Memory()
	if all := m.Sessions[t1.ID] + m.Sessions[t2.ID] + m.Sessions[t3.ID]; all != m.Total {
		t.Errorf("tabs add to %d of %d", all, m.Total)
	}
	if m.Sessions[t3.ID] > 100<<20 {
		t.Errorf("third tab %d: a renderer was guessed", m.Sessions[t3.ID])
	}
}
