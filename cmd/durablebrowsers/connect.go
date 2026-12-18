package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"time"
)

// A setup runs Claude Code twice and the bridge once, each within 30 s, and looks at the target between.
var connectClient = &http.Client{
	Timeout:       3 * time.Minute,
	Transport:     &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type connectStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type connectCheck struct {
	OK     bool   `json:"ok"`
	Tools  int    `json:"tools"`
	MS     int64  `json:"ms"`
	Detail string `json:"detail"`
	Skill  string `json:"skill"`
}

const skillMissing = "Claude Code there has the line but not the durablebrowsers skill: its agents are not told how the tools work or what the full set adds"

// skillFix is how the skill is installed where Claude Code has the line without it.
func skillFix(distro string) string {
	again := "durablebrowsers connect claude"
	if distro != "" {
		again += " --wsl " + distro
	}
	return "`" + again + "` installs it with the line (a new key: give --tools and --workspace as the old one had)"
}

type connectTarget struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Distro  string `json:"distro,omitempty"`
	Running *bool  `json:"running,omitempty"`
	Probed  bool   `json:"probed"`
	Claude  *struct {
		Found   bool   `json:"found"`
		Path    string `json:"path"`
		Version string `json:"version"`
	} `json:"claude"`
	WSL *struct {
		Networking string `json:"networking"`
		Interop    bool   `json:"interop"`
	} `json:"wsl,omitempty"`
	Setup *struct {
		State     string `json:"state"`
		KeyID     string `json:"keyId"`
		KeyName   string `json:"keyName"`
		Workspace string `json:"workspace"`
		KeyAlive  bool   `json:"keyAlive"`
		KeyFile   string `json:"keyFile"`
		Skill     bool   `json:"skill"`
		Command   string `json:"command"`
	} `json:"setup"`
	Problem string `json:"problem"`
	Label   string `json:"label"`
}

func connectCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers connect | connect claude [--wsl DISTRO] [--workspace default] [--tools core|full|NAME,NAME] [--no-skill] [--replace] | check [--wsl DISTRO] | remove [--wsl DISTRO] | line [--wsl DISTRO] [--workspace default] [--tools ...]  [--data DIR] [--json]"
	c := newCLI("connect")
	distro := c.fs.String("wsl", "", "the WSL distro, as `wsl -l` names it; without it Windows (or this machine)")
	ws := c.fs.String("workspace", "default", "claude, line: the workspace of the key, its name or id")
	set := c.fs.String("tools", "", "claude, line: core (the default), full, or tool names separated by commas")
	noSkill := c.fs.Bool("no-skill", false, "claude: do not write the durablebrowsers skill")
	replace := c.fs.Bool("replace", false, "claude: replace a line of durablebrowsers that a failed setup could not put back")
	words, err := c.parse(args)
	if err != nil || len(words) > 1 {
		return errors.New(usage)
	}
	target := "windows"
	if runtime.GOOS != "windows" {
		target = "local"
	}
	if *distro != "" {
		target = "wsl:" + *distro
	}
	path := "/api/v1/connect/" + url.PathEscape(target)
	call := func(method, path string, in, res any) error {
		return ownerCallWith(connectClient, c.common, method, path, in, res)
	}
	keyArgs := func() map[string]any {
		in := map[string]any{"workspace": *ws}
		if *set != "" {
			in["tools"] = toolsArg(*set)
		}
		return in
	}
	verb := ""
	if len(words) == 1 {
		verb = words[0]
	}
	switch verb {
	case "":
		var list struct {
			Targets []connectTarget `json:"targets"`
		}
		if err := call(http.MethodGet, "/api/v1/connect", nil, &list); err != nil {
			return err
		}
		if c.json {
			return show(out, list)
		}
		printTargets(out, list.Targets)
		return nil
	case "claude":
		in := keyArgs()
		in["skill"] = !*noSkill
		in["replace"] = *replace
		var res struct {
			OK     bool          `json:"ok"`
			Steps  []connectStep `json:"steps"`
			Target connectTarget `json:"target"`
			Check  *connectCheck `json:"check"`
		}
		if err := call(http.MethodPost, path, in, &res); err != nil {
			return err
		}
		if c.json {
			return show(out, res)
		}
		printSteps(out, res.Steps)
		if !res.OK {
			return fmt.Errorf("%s is not set up: the step that failed says why, and what was done was undone", res.Target.Name)
		}
		fmt.Fprintf(out, "\nClaude Code (%s) has durablebrowsers: %d tools answered. A new Claude Code session has them.\n", res.Target.Name, res.Check.Tools)
		return nil
	case "check":
		var res connectCheck
		if err := call(http.MethodPost, path+"/check", nil, &res); err != nil {
			return err
		}
		if c.json {
			return show(out, res)
		}
		if !res.OK {
			return errors.New("the line of Claude Code does not work: " + res.Detail)
		}
		fmt.Fprintf(out, "The line of Claude Code works: %d tools in %d ms.\n", res.Tools, res.MS)
		if res.Skill == "none" {
			fmt.Fprintf(out, "%s.\n%s.\n", skillMissing, skillFix(*distro))
		}
		return nil
	case "remove":
		var res struct {
			OK     bool          `json:"ok"`
			Steps  []connectStep `json:"steps"`
			Target connectTarget `json:"target"`
		}
		if err := call(http.MethodDelete, path, nil, &res); err != nil {
			return err
		}
		if c.json {
			return show(out, res)
		}
		printSteps(out, res.Steps)
		if !res.OK {
			return errors.New("not everything was removed: see the step that failed")
		}
		return nil
	case "line":
		var res struct {
			KeyID   string        `json:"keyId"`
			KeyFile string        `json:"keyFile"`
			Line    string        `json:"line"`
			Steps   []connectStep `json:"steps"`
		}
		if err := call(http.MethodPost, path+"/key", keyArgs(), &res); err != nil {
			return err
		}
		if c.json {
			return show(out, res)
		}
		if res.Line == "" {
			printSteps(out, res.Steps)
			return errors.New("no key file was written")
		}
		where := "in a terminal"
		if *distro != "" {
			where = "in a shell of " + *distro
		}
		fmt.Fprintf(out, "The key %s is in %s (shown nowhere else). Run this %s:\n\n  %s\n", res.KeyID, res.KeyFile, where, res.Line)
		return nil
	}
	return errors.New(usage)
}

func printSteps(out io.Writer, steps []connectStep) {
	rows := [][]string{}
	for _, s := range steps {
		ok := "ok"
		if !s.OK {
			ok = "FAILED"
		}
		rows = append(rows, []string{ok, s.Name, s.Detail})
	}
	table(out, "\tSTEP\tDETAIL", rows)
}

func printTargets(out io.Writer, all []connectTarget) {
	rows := [][]string{}
	for _, t := range all {
		claude, state, key := "-", "-", "-"
		switch {
		case !t.Probed:
			claude = "not looked at: the distro is stopped (connect claude --wsl " + t.Distro + " starts it)"
		case t.Claude != nil && t.Claude.Found:
			claude = t.Claude.Version
		case t.Claude != nil:
			claude = "not found"
		}
		if s := t.Setup; s != nil {
			state = s.State
			if s.Skill {
				state += ", skill"
			}
			if s.KeyID != "" {
				key = s.KeyID
				if !s.KeyAlive {
					key += " (revoked or unknown)"
				}
			}
		}
		rows = append(rows, []string{t.ID, claude, state, key, t.Problem})
	}
	table(out, "TARGET\tCLAUDE CODE\tDURABLEBROWSERS\tKEY\tPROBLEM", rows)
}
