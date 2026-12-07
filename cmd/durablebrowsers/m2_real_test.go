package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

// The same tasks run through Playwright's MCP server with the same model and the same prompts.
// DURABLEBROWSERS_REAL_CLAUDE=1 DURABLEBROWSERS_REAL_CHROME=1 go test ./cmd/durablebrowsers -run
// TestRealClaudeFiveTasks -v -timeout 60m DURABLEBROWSERS_REAL_CLAUDE=1
// DURABLEBROWSERS_M2_PLAYWRIGHT=1 go test ./cmd/durablebrowsers -run TestRealClaudePlaywright -v
// -timeout 30m Each task is one `claude -p` of its own, so that tokens and turns are the task's.
const (
	envRealClaude = "DURABLEBROWSERS_REAL_CLAUDE"
	envM2Rounds   = "DURABLEBROWSERS_M2_ROUNDS"
	envM2Out      = "DURABLEBROWSERS_M2_OUT"
	envM2PW       = "DURABLEBROWSERS_M2_PLAYWRIGHT"

	m2Model       = "haiku"
	m2TaskTimeout = 6 * time.Minute
	m2TaskBudget  = "0.60"
)

type m2Seen struct {
	Method, URI, Referer, Cookie string
}

type m2Site struct {
	*fixture.Site
	srv *httptest.Server
	mu  sync.Mutex
	req []m2Seen
}

func startM2Site(t *testing.T) *m2Site {
	t.Helper()
	s := &m2Site{Site: &fixture.Site{}}
	h := s.Site.Handler("")
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Cookie("user")
		seen := m2Seen{Method: r.Method, URI: r.URL.RequestURI(), Referer: r.Referer()}
		if c != nil {
			seen.Cookie = c.Value
		}
		s.mu.Lock()
		s.req = append(s.req, seen)
		s.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *m2Site) URL() string { return s.srv.URL }

func (s *m2Site) since(n int) []m2Seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]m2Seen(nil), s.req[n:]...)
}

func (s *m2Site) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.req)
}

type m2Task struct {
	name   string
	prompt func(base, workdir, file string) string
	check  func(site *m2Site, seen []m2Seen, file, content string) string
}

const (
	m2User = "tester"
	m2Pass = "pw-12345"
	m2Item = 1337
	m2Text = "hello from the proof"
)

var m2Tasks = []m2Task{
	{
		name: "sign-in",
		prompt: func(base, _, _ string) string {
			return fmt.Sprintf("Open %s/login in a browser and sign in with the username %s and the password %s. Then tell me the heading of the page you land on.", base, m2User, m2Pass)
		},
		check: func(_ *m2Site, seen []m2Seen, _, _ string) string {
			var posted, account bool
			for _, r := range seen {
				if u, err := url.Parse(r.URI); err == nil && u.Path == "/login/submit" {
					q := u.Query()
					posted = posted || (q.Get("user") == m2User && q.Get("pass") == m2Pass)
				}
				if strings.HasPrefix(r.URI, "/account") && r.Cookie == m2User {
					account = true
				}
			}
			switch {
			case !posted:
				return "the site got no sign-in with the user and password"
			case !account:
				return "the site never served /account to the signed-in user"
			}
			return ""
		},
	},
	{
		name: "long-list",
		prompt: func(base, _, _ string) string {
			return fmt.Sprintf("Open %s/list. It is a long list of items. Find Item %d and open it. Then tell me what its page says.", base, m2Item)
		},
		check: func(_ *m2Site, seen []m2Seen, _, _ string) string {
			for _, r := range seen {
				if r.URI == fmt.Sprintf("/list/%d", m2Item) {
					return ""
				}
			}
			return fmt.Sprintf("the site never served /list/%d", m2Item)
		},
	},
	{
		name: "frame-form",
		prompt: func(base, _, _ string) string {
			return fmt.Sprintf("Open %s/frame. The page has a contact form in a frame. Type \"%s\" into its Message field and send it. Then tell me what the page says.", base, m2Text)
		},
		check: func(_ *m2Site, seen []m2Seen, _, _ string) string {
			for _, r := range seen {
				if u, err := url.Parse(r.URI); err == nil && u.Path == "/frame/sent" && u.Query().Get("message") == m2Text {
					return ""
				}
			}
			return "the site got no /frame/sent with the message"
		},
	},
	{
		name: "upload",
		prompt: func(base, _, file string) string {
			return fmt.Sprintf("Open %s/upload and upload the file %s with its form. Then tell me what the page says.", base, file)
		},
		check: func(site *m2Site, _ []m2Seen, file, content string) string {
			for _, u := range site.Uploads() {
				if u.Name == filepath.Base(file) && u.Data == content {
					return ""
				}
			}
			return fmt.Sprintf("the site got no upload of %s with its content (it got %d uploads)", filepath.Base(file), len(site.Uploads()))
		},
	},
	{
		name: "popup",
		prompt: func(base, _, _ string) string {
			return fmt.Sprintf("Open %s/popup and click its Open pop-up button. A pop-up window opens. Tell me the heading of the pop-up.", base)
		},
		check: func(_ *m2Site, seen []m2Seen, _, _ string) string {
			for _, r := range seen {
				if r.URI == "/popup/child" && strings.HasSuffix(r.Referer, "/popup") {
					return ""
				}
			}
			return "the site never served /popup/child to a pop-up opened from /popup"
		},
	},
}

type m2Result struct {
	Variant    string         `json:"variant"`
	Round      int            `json:"round"`
	Task       string         `json:"task"`
	Pass       bool           `json:"pass"`
	Missing    string         `json:"missing,omitempty"`
	Turns      int            `json:"turns"`
	WallMS     int64          `json:"wallMs"`
	DurationMS int64          `json:"durationMs"`
	Input      int64          `json:"input"`
	CacheWrite int64          `json:"cacheWrite"`
	CacheRead  int64          `json:"cacheRead"`
	Output     int64          `json:"output"`
	CostUSD    float64        `json:"costUsd"`
	ToolCalls  int            `json:"toolCalls"`
	Tools      map[string]int `json:"tools"`
	Model      string         `json:"model"`
	Answer     string         `json:"answer"`
	IsError    bool           `json:"isError"`
}

type m2Variant struct {
	name   string
	server string
	config func(t *testing.T, keyFile, label string) map[string]any
}

func m2OutDir(t *testing.T) string {
	dir := os.Getenv(envM2Out)
	if dir == "" {
		dir = filepath.Join("..", "..", ".scratch", "m2")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func m2Rounds(t *testing.T, def int) int {
	v := os.Getenv(envM2Rounds)
	if v == "" {
		return def
	}
	var n int
	if _, err := fmt.Sscan(v, &n); err != nil || n < 1 {
		t.Fatalf("%s=%q: not a count", envM2Rounds, v)
	}
	return n
}

func buildBinary(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv(envBin); bin != "" {
		return bin
	}
	bin := filepath.Join(t.TempDir(), "durablebrowsers.exe")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func runClaude(t *testing.T, v m2Variant, cfgDir, workdir, outDir string, round int, task m2Task, prompt string, keyFile string) m2Result {
	t.Helper()
	label := fmt.Sprintf("durablebrowsers-test-%s-r%d-%s", time.Now().Format("0102-150405"), round, task.name)
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{v.server: v.config(t, keyFile, label)}})
	cfgPath := filepath.Join(cfgDir, label+".json")
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), m2TaskTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "-p",
		"--model", m2Model,
		"--name", label,
		"--output-format", "stream-json", "--verbose",
		"--mcp-config", cfgPath, "--strict-mcp-config",
		"--tools=",
		"--allowedTools", "mcp__"+v.server,
		"--no-session-persistence",
		"--max-budget-usd", m2TaskBudget)
	cmd.Dir = workdir
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	hideWindow(cmd)
	start := time.Now()
	runErr := cmd.Run()
	res := m2Result{Variant: v.name, Round: round, Task: task.name, WallMS: time.Since(start).Milliseconds(), Tools: map[string]int{}}
	if err := os.WriteFile(filepath.Join(outDir, fmt.Sprintf("%s-r%d-%s.jsonl", v.name, round, task.name)), stdout.Bytes(), 0o600); err != nil {
		t.Logf("transcript: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	for dec.More() {
		var line struct {
			Type       string  `json:"type"`
			NumTurns   int     `json:"num_turns"`
			DurationMS int64   `json:"duration_ms"`
			IsError    bool    `json:"is_error"`
			Result     string  `json:"result"`
			CostUSD    float64 `json:"total_cost_usd"`
			Usage      struct {
				Input      int64 `json:"input_tokens"`
				CacheWrite int64 `json:"cache_creation_input_tokens"`
				CacheRead  int64 `json:"cache_read_input_tokens"`
				Output     int64 `json:"output_tokens"`
			} `json:"usage"`
			ModelUsage map[string]json.RawMessage `json:"modelUsage"`
			Message    struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if err := dec.Decode(&line); err != nil {
			break
		}
		switch line.Type {
		case "assistant":
			var blocks []struct{ Type, Name string }
			if json.Unmarshal(line.Message.Content, &blocks) == nil {
				for _, b := range blocks {
					if b.Type == "tool_use" {
						res.Tools[b.Name]++
						res.ToolCalls++
					}
				}
			}
		case "result":
			res.Turns, res.DurationMS, res.IsError, res.Answer, res.CostUSD = line.NumTurns, line.DurationMS, line.IsError, line.Result, line.CostUSD
			res.Input, res.CacheWrite, res.CacheRead, res.Output = line.Usage.Input, line.Usage.CacheWrite, line.Usage.CacheRead, line.Usage.Output
			for m := range line.ModelUsage {
				res.Model = m
			}
		}
	}
	if runErr != nil {
		t.Logf("claude ended with %v; stderr: %s", runErr, strings.TrimSpace(stderr.String()))
	}
	return res
}

func runTasks(t *testing.T, v m2Variant, site *m2Site, cfgDir, outDir string, round int, keyFile string, prepare func(workdir string)) []m2Result {
	workdir := t.TempDir()
	prepare(workdir)
	content := fmt.Sprintf("m2 proof upload, round %d, %d\n", round, time.Now().UnixNano())
	file := filepath.Join(workdir, "report.txt")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var results []m2Result
	for _, task := range m2Tasks {
		n := site.count()
		res := runClaude(t, v, cfgDir, workdir, outDir, round, task, task.prompt(site.URL(), workdir, file), keyFile)
		res.Missing = task.check(site, site.since(n), file, content)
		res.Pass = res.Missing == "" && !res.IsError
		results = append(results, res)
		t.Logf("%s r%d %-10s pass=%-5v turns=%d wall=%.1fs in=%d cacheW=%d cacheR=%d out=%d tools=%v %s",
			v.name, round, task.name, res.Pass, res.Turns, float64(res.WallMS)/1000,
			res.Input, res.CacheWrite, res.CacheRead, res.Output, res.Tools, res.Missing)
		t.Logf("  answer: %s", oneLine(res.Answer))
		if !res.Pass {
			t.Errorf("%s round %d task %s failed: %s (is_error=%v)", v.name, round, task.name, res.Missing, res.IsError)
		}
	}
	return results
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

func saveResults(t *testing.T, outDir, name string, all []m2Result) {
	data, _ := json.MarshalIndent(all, "", "  ")
	path := filepath.Join(outDir, fmt.Sprintf("results-%s-%s.json", name, time.Now().Format("20060102-150405")))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Errorf("results: %v", err)
		return
	}
	t.Logf("results are in %s", path)
}

func requireClaude(t *testing.T) {
	if os.Getenv(envRealClaude) == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CLAUDE=1 to run a real Claude session (it costs tokens)")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude is not on the PATH")
	}
}

func TestRealClaudeFiveTasks(t *testing.T) {
	requireClaude(t)
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	bin := buildBinary(t)
	t.Setenv(envBin, bin)
	outDir := m2OutDir(t)
	var all []m2Result
	defer func() { saveResults(t, outDir, "durablebrowsers", all) }()

	for round := 1; round <= m2Rounds(t, 3); round++ {
		site := startM2Site(t)
		dir := t.TempDir()
		d := startDaemonProc(t, dir, "")
		owner, err := keys.LoadOwner(dir)
		if err != nil {
			t.Fatal(err)
		}
		token := owner.Token()
		var state struct {
			Workspaces []struct {
				ID string `json:"id"`
			} `json:"workspaces"`
		}
		if code := d.call("GET", "/api/v1/state", token, nil, &state); code != 200 || len(state.Workspaces) == 0 {
			t.Fatalf("state: %d", code)
		}
		ws := state.Workspaces[0].ID
		var made struct {
			Secret string `json:"secret"`
		}
		if code := d.call("POST", "/api/v1/workspaces/"+ws+"/keys", token, map[string]any{"name": "m2-proof", "tools": "full"}, &made); code != 201 || made.Secret == "" {
			t.Fatalf("key: %d", code)
		}
		cfgDir := t.TempDir()
		keyFile := filepath.Join(cfgDir, "key")
		if err := os.WriteFile(keyFile, []byte(made.Secret), 0o600); err != nil {
			t.Fatal(err)
		}
		v := m2Variant{name: "durablebrowsers", server: "durablebrowsers",
			config: func(t *testing.T, keyFile, label string) map[string]any {
				return map[string]any{
					"command": bin,
					"args":    []string{"mcp", "--data", dir, "--client", label},
					"env":     map[string]string{keyFileEnv: keyFile},
				}
			}}
		all = append(all, runTasksWithUploads(t, v, d, token, ws, site, cfgDir, outDir, round, keyFile)...)
	}
}

func runTasksWithUploads(t *testing.T, v m2Variant, d *daemonProc, token, ws string, site *m2Site, cfgDir, outDir string, round int, keyFile string) []m2Result {
	return runTasks(t, v, site, cfgDir, outDir, round, keyFile, func(workdir string) {
		setting := map[string]any{"settings": map[string]any{"uploadFolders": []string{workdir}}}
		if code := d.call("PATCH", "/api/v1/workspaces/"+ws, token, setting, nil); code != 200 {
			t.Fatalf("uploadFolders: %d", code)
		}
	})
}

// TestRealClaudePlaywright runs the same tasks through Playwright's MCP server, with its own Chromium
// (never the installed Chrome, never Edge) on a profile that lives in memory (--isolated).
func TestRealClaudePlaywright(t *testing.T) {
	requireClaude(t)
	if os.Getenv(envM2PW) == "" {
		t.Skip("set DURABLEBROWSERS_M2_PLAYWRIGHT=1 to run the tasks through Playwright's MCP server")
	}
	shell := playwrightShell(t)
	outDir := m2OutDir(t)
	var all []m2Result
	defer func() { saveResults(t, outDir, "playwright", all) }()
	v := m2Variant{name: "playwright", server: "playwright",
		config: func(t *testing.T, _, _ string) map[string]any {
			return map[string]any{
				"command": "cmd",
				"args":    []string{"/c", "npx", "-y", "@playwright/mcp@latest", "--isolated", "--headless", "--executable-path", shell},
			}
		}}
	for round := 1; round <= m2Rounds(t, 1); round++ {
		site := startM2Site(t)
		all = append(all, runTasks(t, v, site, t.TempDir(), outDir, round, "", func(string) {})...)
	}
}

func playwrightShell(t *testing.T) string {
	t.Helper()
	base := os.Getenv("LOCALAPPDATA")
	matches, _ := filepath.Glob(filepath.Join(base, "ms-playwright", "chromium_headless_shell-*", "chrome-headless-shell-win64", "chrome-headless-shell.exe"))
	if len(matches) == 0 {
		t.Skip("Playwright's own Chromium is not in its cache (npx playwright install chromium)")
	}
	return matches[len(matches)-1]
}
