package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
)

const (
	statusOK   = "ok"
	statusInfo = "info"
	statusFail = "FAIL"
)

type result struct {
	Name, Status, Detail, Fix string
}

type doctorEnv struct {
	FindChrome    func() (string, error)
	ChromeVersion func(path string) string
	// Clients asks the daemon where Claude Code is and what it has of durablebrowsers.
	Clients func(c common) ([]connectTarget, error)
}

func realDoctorEnv() doctorEnv {
	return doctorEnv{FindChrome: chrome.Find, ChromeVersion: chromeVersion, Clients: func(c common) ([]connectTarget, error) {
		var list struct {
			Targets []connectTarget `json:"targets"`
		}
		err := ownerCallWith(connectClient, c, http.MethodGet, "/api/v1/connect", nil, &list)
		return list.Targets, err
	}}
}

var versionDir = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)

// chromeVersion reads a browser's version without running it: on Windows the install folder holds a
// folder named by the version next to chrome.exe, and running `chrome.exe --version` would open a
// window instead of answering.
func chromeVersion(path string) string {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && versionDir.MatchString(e.Name()) {
			return e.Name()
		}
	}
	return ""
}

// Only doctor uses it, to say what is on that port: it sends no token there.
func (c *common) url() string { return "http://127.0.0.1:" + strconv.Itoa(c.port) }

func doctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	var c common
	c.add(fs)
	_ = fs.Parse(args)
	if abs, err := filepath.Abs(c.data); err == nil {
		c.data = abs
	}
	results := runDoctor(context.Background(), c, realDoctorEnv())
	if printResults(os.Stdout, results) > 0 {
		return errors.New("doctor found a problem: see the lines marked FAIL")
	}
	return nil
}

func printResults(w io.Writer, results []result) int {
	failed := 0
	for _, r := range results {
		fmt.Fprintf(w, "%-5s %-9s %s\n", r.Status, r.Name, r.Detail)
		if r.Fix != "" {
			fmt.Fprintf(w, "      -> %s\n", r.Fix)
		}
		if r.Status == statusFail {
			failed++
		}
	}
	return failed
}

// runDoctor makes the checks in order: browser, data folder, port, /mcp, then Claude Code.
func runDoctor(ctx context.Context, c common, env doctorEnv) []result {
	var out []result
	out = append(out, checkBrowser(env))
	out = append(out, checkData(c))
	port, base := checkPort(ctx, c)
	out = append(out, port)
	out = append(out, checkMCP(ctx, c, base))
	out = append(out, checkClients(c, base, env)...)
	return out
}

// checkClients says, for each Claude Code with a line of durablebrowsers, whether it has the skill too.
func checkClients(c common, base string, env doctorEnv) []result {
	if base == "" || env.Clients == nil {
		return nil
	}
	targets, err := env.Clients(c)
	if err != nil {
		return []result{{"claude", statusInfo, "not checked: " + err.Error(), ""}}
	}
	var out []result
	for _, t := range targets {
		s := t.Setup
		if s == nil || s.State == "none" {
			continue
		}
		if s.Skill {
			out = append(out, result{"claude", statusOK, t.Name + ": the line of durablebrowsers and its skill", ""})
			continue
		}
		out = append(out, result{"claude", statusInfo, t.Name + ": " + skillMissing, skillFix(t.Distro)})
	}
	if len(out) == 0 {
		out = append(out, result{"claude", statusInfo, "no Claude Code here has a line of durablebrowsers", "`durablebrowsers connect claude` sets one up, with the skill"})
	}
	return out
}

func checkBrowser(env doctorEnv) result {
	path, err := env.FindChrome()
	if err != nil {
		return result{"browser", statusFail, "no Chrome or Chromium found",
			"install Google Chrome, or set " + chrome.EnvPath + " to the path of chrome.exe (Microsoft Edge is never used)"}
	}
	v := env.ChromeVersion(path)
	if v == "" {
		v = "version not read (the browser is not started to ask)"
	}
	return result{"browser", statusOK, path + ", " + v, ""}
}

func checkData(c common) result {
	info, err := os.Stat(c.data)
	switch {
	case errors.Is(err, os.ErrNotExist):
		parent := filepath.Dir(c.data)
		if _, perr := os.Stat(parent); perr != nil {
			return result{"data", statusFail, c.data + " does not exist and neither does its parent",
				"create " + parent + ", or pass --data with a folder that can be made"}
		}
		return result{"data", statusInfo, c.data + " does not exist yet: `durablebrowsers serve` makes it (first start)", ""}
	case err != nil:
		return result{"data", statusFail, c.data + ": " + err.Error(), "give the folder to your user, or pass another --data"}
	case !info.IsDir():
		return result{"data", statusFail, c.data + " is a file, not a folder", "pass --data with a folder"}
	}
	f, err := os.CreateTemp(c.data, ".doctor-*")
	if err != nil {
		return result{"data", statusFail, c.data + " cannot be written: " + err.Error(), "give the folder to your user, or pass another --data"}
	}
	f.Close()
	os.Remove(f.Name())
	return result{"data", statusOK, c.data + " can be written", ""}
}

// Only when none answers does it look at --port: free, held by a durablebrowsers daemon, or taken by
// something else.
func checkPort(ctx context.Context, c common) (result, string) {
	if base, err := findDaemon(c); err == nil {
		var h struct {
			Version string `json:"version"`
		}
		get(ctx, base+"/api/v1/health", &h)
		detail := strings.TrimPrefix(base, "http://") + " is held by the daemon of this data folder"
		if h.Version != "" {
			detail += ", durablebrowsers " + h.Version
		}
		return result{"port", statusOK, detail, ""}, base
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(c.port))
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		ln.Close()
		return result{"port", statusInfo, addr + " is free: no daemon runs", "start one with `durablebrowsers serve`"}, ""
	}
	var h struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if get(ctx, c.url()+"/api/v1/health", &h) && h.OK && h.Version != "" {
		return result{"port", statusOK, addr + " is held by durablebrowsers " + h.Version, ""}, c.url()
	}
	return result{"port", statusFail, addr + " is taken by something that is not durablebrowsers",
		"stop that program, or use another port: `durablebrowsers serve --port N` (and --port N on every command)"}, ""
}

func get(ctx context.Context, url string, into any) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(into) == nil
}

func checkMCP(ctx context.Context, c common, base string) result {
	if base == "" {
		return result{"mcp", statusInfo, "not checked: no daemon answers on " + c.url(), "start `durablebrowsers serve`, then run doctor again"}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/mcp", nil)
	if err != nil {
		return result{"mcp", statusFail, err.Error(), ""}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return result{"mcp", statusFail, base + "/mcp does not answer: " + err.Error(), "restart the daemon"}
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnauthorized:
		return result{"mcp", statusOK, base + "/mcp answers and asks for a key", ""}
	case http.StatusNotFound, http.StatusBadGateway, http.StatusServiceUnavailable:
		return result{"mcp", statusFail, base + "/mcp answered " + res.Status, "a proxy or another program is in the way: use the daemon's own address"}
	}
	return result{"mcp", statusFail, base + "/mcp answered " + res.Status + " without a key", "restart the daemon; this is not what a durablebrowsers daemon does"}
}
