package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const mcpForm = "http://<address>/mcp/c/<label>"

// appInfo is what `app-info` says: what an app that starts agents needs to wire this daemon in, and
// nothing secret.
type appInfo struct {
	Binary  string         `json:"binary"`
	Version string         `json:"version"`
	Data    string         `json:"data"`
	Running bool           `json:"running"`
	Daemon  *appInfoDaemon `json:"daemon"`
	MCP     string         `json:"mcp"`
}

type appInfoDaemon struct {
	Address string `json:"address"`
	URL     string `json:"url"`
	MCP     string `json:"mcp"`
}

// It needs no key and no token, sends none, and never starts the daemon: a daemon that is not there is
// an answer, not an error.
func appInfoCommand(args []string, out io.Writer) error {
	c := newCLI("app-info")
	words, err := c.parse(args)
	if err != nil || len(words) != 0 {
		return errors.New("usage: durablebrowsers app-info [--data DIR] [--json]")
	}
	if c.data, err = filepath.Abs(c.data); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	info := appInfo{Binary: exe, Version: Version, Data: c.data, MCP: mcpForm}
	// findDaemon sends a challenge, never a token; any failure is "none runs".
	if base, err := findDaemon(c.common); err == nil {
		info.Running = true
		info.Daemon = &appInfoDaemon{Address: strings.TrimPrefix(base, "http://"), URL: base, MCP: base + "/mcp/c/<label>"}
	}
	if c.json {
		return show(out, info)
	}
	fmt.Fprintf(out, "binary   %s\nversion  %s\ndata     %s\n", info.Binary, info.Version, info.Data)
	if info.Daemon != nil {
		fmt.Fprintf(out, "daemon   %s\nmcp      %s\n", info.Daemon.URL, info.Daemon.MCP)
	} else {
		fmt.Fprintf(out, "daemon   none runs (`durablebrowsers start --data %s`)\nmcp      %s\n", info.Data, info.MCP)
	}
	return nil
}
