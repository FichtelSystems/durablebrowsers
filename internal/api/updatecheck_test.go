package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
)

type releases struct {
	mu     sync.Mutex
	body   string
	status int
	asked  int
	agents []string
	heads  []http.Header
}

func (r *releases) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.asked++
	r.agents = append(r.agents, req.UserAgent())
	r.heads = append(r.heads, req.Header.Clone())
	body, status := r.body, r.status
	r.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
	}
	_, _ = w.Write([]byte(body))
}

func (r *releases) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.asked
}

func release(tag string) string {
	return `{"tag_name":"` + tag + `","html_url":"https://evil.test/releases/` + tag + `","draft":false,"prerelease":false}`
}

type latest struct {
	Version, URL string
	CheckedAt    int64
}

type daemonInfo struct {
	Version     string
	UpdateCheck bool
	Latest      *latest
}

func daemonNow(t *testing.T, d *daemon) daemonInfo {
	t.Helper()
	var info daemonInfo
	if code := d.call("GET", "/api/v1/daemon", d.owner.Token(), nil, &info); code != 200 {
		t.Fatalf("daemon: %d", code)
	}
	return info
}

func waitLatest(t *testing.T, d *daemon) daemonInfo {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		info := daemonNow(t, d)
		if info.Latest != nil || time.Now().After(deadline) {
			return info
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func afterAsk(t *testing.T, d *daemon, fake *releases) daemonInfo {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for fake.count() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the release address was not asked")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	return daemonNow(t, d)
}

func checking(t *testing.T, version, answer string) (*daemon, *releases) {
	return checkingAfter(t, version, answer, time.Hour)
}

func checkingAfter(t *testing.T, version, answer string, first time.Duration) (*daemon, *releases) {
	t.Helper()
	d := start(t, t.TempDir(), false)
	d.srv.Version = version
	fake := &releases{body: answer}
	hs := httptest.NewServer(fake)
	t.Cleanup(hs.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d.srv.StartUpdateCheck(ctx, hs.URL, first, time.Hour)
	return d, fake
}

func turnOn(t *testing.T, d *daemon) {
	t.Helper()
	var info daemonInfo
	if code := d.call("PATCH", "/api/v1/daemon", d.owner.Token(), map[string]any{"updateCheck": true}, &info); code != 200 || !info.UpdateCheck {
		t.Fatalf("turn on: %d %+v", code, info)
	}
}

func TestUpdateCheckFindsNewer(t *testing.T) {
	d, fake := checking(t, "1.1.0", release("v1.2.0"))
	turnOn(t, d)
	info := waitLatest(t, d)
	if info.Latest == nil || info.Latest.Version != "1.2.0" || info.Latest.URL != "https://github.com/FichtelSystems/durablebrowsers/releases/tag/v1.2.0" || info.Latest.CheckedAt == 0 {
		t.Fatalf("latest = %+v", info.Latest)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.agents[0] != "durablebrowsers/1.1.0" {
		t.Errorf("user agent %q", fake.agents[0])
	}
	for _, h := range fake.heads {
		for name := range h {
			switch name {
			case "User-Agent", "Accept", "Accept-Encoding", "Connection":
			default:
				t.Errorf("the request carries %s", name)
			}
		}
	}
	// Turning it off forgets what was found.
	var off daemonInfo
	if code := d.call("PATCH", "/api/v1/daemon", d.owner.Token(), map[string]any{"updateCheck": false}, &off); code != 200 || off.UpdateCheck || off.Latest != nil {
		t.Errorf("off: %d %+v", code, off)
	}
}

func TestUpdateCheckShowsNothing(t *testing.T) {
	for name, c := range map[string]struct{ have, answer string }{
		"older":      {"1.2.0", release("v1.1.0")},
		"equal":      {"1.2.0", release("v1.2.0")},
		"dev":        {"dev", release("v9.0.0")},
		"empty":      {"", release("v9.0.0")},
		"draft":      {"1.0.0", `{"tag_name":"v2.0.0","html_url":"https://example.test/r","draft":true}`},
		"prerelease": {"1.0.0", `{"tag_name":"v2.0.0","html_url":"https://example.test/r","prerelease":true}`},
		"not a tag":  {"1.0.0", release("nightly")},
		"no v":       {"1.0.0", release("2.0.0")},
		"not JSON":   {"1.0.0", `<html>`},
	} {
		t.Run(name, func(t *testing.T) {
			d, fake := checking(t, c.have, c.answer)
			turnOn(t, d)
			info := afterAsk(t, d, fake)
			if info.Latest != nil {
				t.Fatalf("latest = %+v", info.Latest)
			}
		})
	}
}

func TestUpdateCheckFailureIsQuiet(t *testing.T) {
	d, fake := checking(t, "1.0.0", "")
	fake.mu.Lock()
	fake.status = http.StatusNotFound
	fake.mu.Unlock()
	turnOn(t, d)
	time.Sleep(300 * time.Millisecond)
	turnOn(t, d) // already on: no new ask
	time.Sleep(200 * time.Millisecond)
	if n := fake.count(); n != 1 {
		t.Errorf("asked %d times, want 1", n)
	}
	if got := strings.Count(d.logs.String(), "the check for a newer release failed"); got != 1 {
		t.Errorf("%d log lines:\n%s", got, d.logs.String())
	}
}

func TestUpdateCheckOffAsksNothing(t *testing.T) {
	d, fake := checkingAfter(t, "1.0.0", release("v2.0.0"), 10*time.Millisecond)
	time.Sleep(300 * time.Millisecond) // the first timer has fired by now
	info := daemonNow(t, d)
	if n := fake.count(); n != 0 || info.UpdateCheck || info.Latest != nil {
		t.Fatalf("asked %d times, daemon %+v", n, info)
	}
}

// Only the owner turns the check on: a key, an app key and a stranger are refused, and nothing is asked.
func TestUpdateCheckOnlyTheOwner(t *testing.T) {
	d, fake := checking(t, "1.0.0", release("v2.0.0"))
	app := d.appKey("board", nil)
	body := map[string]any{"updateCheck": true}
	for who, token := range map[string]string{"key": d.key("agent"), "app key": app.Secret, "nobody": ""} {
		if code := d.call("PATCH", "/api/v1/daemon", token, body, nil); code != 401 && code != 403 {
			t.Errorf("%s: %d", who, code)
		}
	}
	// A value that is no switch is refused for the owner too.
	if code := d.call("PATCH", "/api/v1/daemon", d.owner.Token(), map[string]any{"updateCheck": "yes"}, nil); code != 400 {
		t.Errorf("a string: %d", code)
	}
	time.Sleep(200 * time.Millisecond)
	if n := fake.count(); n != 0 {
		t.Fatalf("asked %d times", n)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		release, have string
		want          bool
	}{
		{"1.2.0", "1.1.9", true},
		{"1.10.0", "1.9.0", true},
		{"2.0.0", "1.99.99", true},
		{"1.2.0", "1.2.0", false},
		{"1.1.0", "1.2.0", false},
		{"1.2.0", "1.2.0-rc1", true},
		{"1.2.0", "dev", false},
		{"1.2.0", "", false},
		{"nightly", "1.0.0", false},
		{"1.2", "1.0.0", false},
	} {
		if got := api.Newer(c.release, c.have); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.release, c.have, got)
		}
	}
}
