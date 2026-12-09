package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const browsersUsage = `usage: durablebrowsers browsers [ls]
       durablebrowsers browsers install [stable | beta | dev | canary | MILESTONE | VERSION]
       durablebrowsers browsers rm VERSION
       durablebrowsers browsers pin PROFILE VERSION|installed [--workspace default]
  (each takes --data DIR and --json)`

// installClient waits for a download of a build: about 200 MB.
var installClient = &http.Client{
	Timeout:       20 * time.Minute,
	Transport:     &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type browserBuild struct {
	Version   string `json:"version"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes"`
	Profiles  []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		WorkspaceID string `json:"workspaceId"`
		Trashed     bool   `json:"trashed"`
	} `json:"profiles"`
	Live []string `json:"live"`
}

type browserList struct {
	Installed *struct {
		Name    string `json:"name"`
		Path    string `json:"path"`
		Version string `json:"version"`
	} `json:"installed"`
	Builds   []browserBuild `json:"builds"`
	Platform string         `json:"platform"`
}

func browsersCommand(args []string, out io.Writer) error {
	c := newCLI("browsers")
	ws := c.fs.String("workspace", "default", "pin: the profile's workspace, by name or id")
	words, err := c.parse(args)
	if err != nil {
		return errors.New(browsersUsage)
	}
	if len(words) == 0 {
		words = []string{"ls"}
	}
	switch {
	case words[0] == "ls" && len(words) == 1:
		return browsersList(c, out)
	case words[0] == "install" && len(words) <= 2:
		want := "stable"
		if len(words) == 2 {
			want = words[1]
		}
		return browsersInstall(c, want, out)
	case words[0] == "rm" && len(words) == 2:
		if err := ownerCall(c.common, http.MethodDelete, "/api/v1/browsers/"+url.PathEscape(words[1]), nil, nil); err != nil {
			return err
		}
		if c.json {
			return show(out, map[string]string{"version": words[1], "state": "removed"})
		}
		fmt.Fprintf(out, "Chrome for Testing %s removed\n", words[1])
		return nil
	case words[0] == "pin" && len(words) == 3:
		return browsersPin(c, *ws, words[1], words[2], out)
	}
	return errors.New(browsersUsage)
}

func browsersList(c *cli, out io.Writer) error {
	var list browserList
	if err := ownerCall(c.common, http.MethodGet, "/api/v1/browsers", nil, &list); err != nil {
		return err
	}
	if list.Builds == nil {
		list.Builds = []browserBuild{}
	}
	if c.json {
		return show(out, list)
	}
	s, err := c.state()
	if err != nil {
		return err
	}
	var rows [][]string
	if in := list.Installed; in != nil {
		rows = append(rows, []string{in.Name + " (installed)", dash(in.Version), "-", "the others", in.Path})
	} else {
		rows = append(rows, []string{"Chrome (installed)", "-", "-", "-", "none found: install Google Chrome"})
	}
	for _, b := range list.Builds {
		var who []string
		for _, p := range b.Profiles {
			name := s.workspaceName(p.WorkspaceID) + "/" + p.Name
			if p.Trashed {
				name += " (in the trash)"
			}
			who = append(who, name)
		}
		pins := dash(strings.Join(who, ", "))
		if len(b.Live) > 0 {
			pins += fmt.Sprintf("; %d running", len(b.Live))
		}
		rows = append(rows, []string{"Chrome for Testing", b.Version, megabytes(b.SizeBytes), pins, b.Path})
	}
	table(out, "BROWSER\tVERSION\tSIZE\tPROFILES\tPATH", rows)
	if list.Platform == "" {
		fmt.Fprintln(out, "Chrome for Testing has no build for this system.")
	}
	return nil
}

func megabytes(n int64) string {
	if n <= 0 {
		return "-"
	}
	return fmt.Sprintf("%d MB", (n+(1<<19))>>20)
}

func browsersInstall(c *cli, want string, out io.Writer) error {
	if !c.json {
		fmt.Fprintf(os.Stderr, "Chrome for Testing %s: the daemon downloads it into %s (about 200 MB)…\n", want, c.data)
	}
	var made struct {
		Build browserBuild `json:"build"`
		Fresh bool         `json:"fresh"`
	}
	err := ownerCallWith(installClient, c.common, http.MethodPost, "/api/v1/browsers", map[string]string{"version": want}, &made)
	if errors.Is(err, errCallTimeout) {
		return fmt.Errorf("the download did not end within %s: `durablebrowsers browsers` shows whether it came", installClient.Timeout)
	}
	if err != nil {
		return err
	}
	if c.json {
		return show(out, made)
	}
	if made.Fresh {
		fmt.Fprintf(out, "Chrome for Testing %s installed: %s\n", made.Build.Version, made.Build.Path)
	} else {
		fmt.Fprintf(out, "Chrome for Testing %s was installed already: %s\n", made.Build.Version, made.Build.Path)
	}
	fmt.Fprintf(out, "A profile runs on it with `durablebrowsers browsers pin PROFILE %s`.\n", made.Build.Version)
	return nil
}

func browsersPin(c *cli, ws, name, version string, out io.Writer) error {
	list, err := c.profiles(ws, false)
	if err != nil {
		return err
	}
	p, ok := find(list, name)
	if !ok {
		return fmt.Errorf("no profile %q in workspace %s: `durablebrowsers profile ls` lists them", name, ws)
	}
	var pin any = version
	if version == "installed" {
		pin = nil
	}
	var made profile
	if err := ownerCall(c.common, http.MethodPatch, "/api/v1/profiles/"+url.PathEscape(p.ID), map[string]any{"settings": map[string]any{"browser": pin}}, &made); err != nil {
		return err
	}
	if c.json {
		return show(out, made)
	}
	on := "the installed Chrome"
	if pin != nil {
		on = "Chrome for Testing " + version
	}
	fmt.Fprintf(out, "profile %s runs on %s\n", made.Name, on)
	if made.HeldBy != nil {
		fmt.Fprintf(out, "its session %s runs on it from its next call\n", made.HeldBy.Session)
	}
	return nil
}
