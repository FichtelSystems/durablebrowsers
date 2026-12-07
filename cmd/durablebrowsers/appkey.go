package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func appKeyCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers app-key create --name NAME [--max-workspaces N] [--max-sessions N] [--max-live N] [--tools full|core|NAME,NAME] [--cdp] [--key-file PATH] | ls | revoke ID  [--data DIR] [--json]"
	c := newCLI("app-key")
	name := c.fs.String("name", "", "create: what the app is called")
	c.fs.Int("max-workspaces", 0, "create: workspaces the app may have (0: no cap of its own; default 20)")
	c.fs.Int("max-sessions", 0, "create: sessions that are not closed over all its workspaces (0: no cap; default 30)")
	c.fs.Int("max-live", 0, "create: sessions with a browser over all its workspaces (0: no cap; default 4)")
	set := c.fs.String("tools", "", "create: the tools the app and its keys may have: full (the default), core, or tool names separated by commas")
	door := c.fs.Bool("cdp", false, "create: the app may open the CDP door of its workspaces' sessions; off by default")
	keyPath := c.fs.String("key-file", "", "create: write the key to this new file (mode 0600) instead of printing it")
	words, err := c.parse(args)
	if err != nil || len(words) == 0 {
		return errors.New(usage)
	}
	switch words[0] {
	case "create":
		if len(words) != 1 {
			return errors.New(usage)
		}
		if *name == "" {
			return errors.New("an app key needs --name")
		}
		names := map[string]string{"max-workspaces": "maxWorkspaces", "max-sessions": "maxSessions", "max-live": "maxLive"}
		limits := map[string]int{}
		c.fs.Visit(func(f *flag.Flag) {
			if n, ok := names[f.Name]; ok {
				v, _ := strconv.Atoi(f.Value.String())
				limits[n] = v
			}
		})
		body := map[string]any{"name": *name}
		if len(limits) > 0 {
			body["limits"] = limits
		}
		if *set != "" {
			body["tools"] = toolsArg(*set)
		}
		if *door {
			body["cdp"] = true
		}
		var made struct {
			Key    apiKey `json:"key"`
			Secret string `json:"secret"`
		}
		// The file is made first, new, so that a key is never made that nobody holds.
		file, path, err := newKeyFile(*keyPath)
		if err != nil {
			return err
		}
		if err := ownerCall(c.common, http.MethodPost, "/api/v1/app-keys", body, &made); err != nil {
			file.discard()
			return err
		}
		if file != nil {
			if err := file.write(made.Secret, made.Key.ID, "app-key revoke"); err != nil {
				return err
			}
			made.Secret = ""
			if c.json {
				return show(out, made)
			}
			fmt.Fprintf(out, "The key is in %s (shown nowhere else). It is the app's key: it makes and manages workspaces of its own, within %s.\n", path, limitWords(made.Key.Limits))
			return nil
		}
		if c.json {
			// The one place the secret is shown, by the call that made it.
			return show(out, made)
		}
		fmt.Fprintf(out, "%s\n\nShown once. It is the app's key: it makes and manages workspaces of its own, within %s.\n", made.Secret, limitWords(made.Key.Limits))
		return nil
	case "ls":
		if len(words) != 1 {
			return errors.New(usage)
		}
		s, err := c.state()
		if err != nil {
			return err
		}
		list := []apiKey{}
		for _, k := range s.Keys {
			if k.Kind == "app" {
				list = append(list, k)
			}
		}
		if c.json {
			return show(out, list)
		}
		rows := [][]string{}
		for _, k := range list {
			rows = append(rows, []string{k.ID, k.Name, limitWords(k.Limits), setText(k.Tools), dash(strings.Join(s.managed(k.ID), ",")), when(k.CreatedAt), when(k.LastUsedAt)})
		}
		table(out, "ID\tNAME\tLIMITS\tTOOLS\tWORKSPACES\tCREATED\tLAST USED", rows)
		return nil
	case "revoke":
		if len(words) != 2 {
			return errors.New(usage)
		}
		s, err := c.state()
		if err != nil {
			return err
		}
		isApp := false
		for _, k := range s.Keys {
			isApp = isApp || (k.ID == words[1] && k.Kind == "app")
		}
		if !isApp {
			return fmt.Errorf("no app key %q: `durablebrowsers app-key ls` lists them", words[1])
		}
		stays := s.managed(words[1])
		if err := ownerCall(c.common, http.MethodDelete, "/api/v1/keys/"+url.PathEscape(words[1]), nil, nil); err != nil {
			return err
		}
		if c.json {
			return show(out, map[string]any{"id": words[1], "revoked": true, "workspaces": stays})
		}
		fmt.Fprintf(out, "%s revoked\n", words[1])
		if len(stays) > 0 {
			fmt.Fprintf(out, "Its workspaces stay with you, with their keys and sessions: %s\n", strings.Join(stays, ", "))
		}
		return nil
	}
	return errors.New(usage)
}

func limitWords(l *appLimits) string {
	if l == nil {
		return "-"
	}
	return fmt.Sprintf("workspaces %d, sessions %d, live %d", l.MaxWorkspaces, l.MaxSessions, l.MaxLive)
}

func (s state) managed(keyID string) []string {
	out := []string{}
	for _, w := range s.Workspaces {
		if w.ManagedBy != nil && w.ManagedBy.ID == keyID {
			out = append(out, w.Name)
		}
	}
	return out
}
