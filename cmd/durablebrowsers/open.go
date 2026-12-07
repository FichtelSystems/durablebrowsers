package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
)

// pageFile is the page `open` writes into the data folder: it leads the browser to the address with
// its ticket, so that the ticket is in a file the owner alone may read and on no command line.
const pageFile = api.OpenPage

type opener struct {
	web   func(target string) (cmd *exec.Cmd, why string)
	start func(*exec.Cmd) error
	// address opens an address the way the system opens one: the fallback, which puts the address on a
	// command line.
	address func(address string) error
}

func systemOpener() opener {
	return opener{
		web: webProgram,
		start: func(cmd *exec.Cmd) error {
			if err := cmd.Start(); err != nil {
				return err
			}
			return cmd.Process.Release()
		},
		address: launchAddress,
	}
}

func open(args []string) error {
	return openWith(args, systemOpener(), os.Stdout, os.Stderr)
}

func openWith(args []string, o opener, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("open", flag.ExitOnError)
	var c common
	c.add(fs)
	print := fs.Bool("print", false, "print the address instead of opening it")
	_ = fs.Parse(args)

	base, err := findDaemon(c)
	if err != nil {
		return err
	}
	var t struct {
		Ticket string `json:"ticket"`
	}
	if err := ownerCall(c, http.MethodPost, "/api/v1/owner/ticket", nil, &t); err != nil {
		return err
	}
	address, err := pageAddress(base, t.Ticket)
	if err != nil {
		return err
	}
	if *print {
		fmt.Fprintln(stdout, address)
		return nil
	}
	data, err := filepath.Abs(c.data)
	if err != nil {
		return err
	}
	path := filepath.Join(data, pageFile)
	if err := writePage(path, address); err != nil {
		return err
	}
	cmd, why := o.web(fileURL(path))
	if cmd != nil {
		if err := o.start(cmd); err != nil {
			_ = os.Remove(path)
			return fmt.Errorf("the program that opens http addresses (%s) did not start: %w", filepath.Base(cmd.Path), err)
		}
		fmt.Fprintf(stdout, "The page opens in %s.\n", filepath.Base(cmd.Path))
		return nil
	}
	_ = os.Remove(path)
	if why == "" {
		why = "no program that opens http addresses was found"
	}
	fmt.Fprintf(stderr, "%s: the address is opened as it is, so its ticket is on a command line for a moment. It works once, within a minute.\n", why)
	return o.address(address)
}

func writePage(path, address string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	js, _ := json.Marshal(address)
	a := html.EscapeString(address)
	page := `<!doctype html>
<meta charset="utf-8">
<meta name="referrer" content="no-referrer">
<title>durablebrowsers</title>
<script>location.replace(` + string(js) + `)</script>
<noscript><meta http-equiv="refresh" content="0;url=` + a + `"></noscript>
<p><a href="` + a + `">Open durablebrowsers</a></p>
`
	if _, err := f.WriteString(page); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func fileURL(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func launchAddress(address string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", address).Start()
	case "darwin":
		return exec.Command("open", address).Start()
	}
	return exec.Command("xdg-open", address).Start()
}

// windowsCommand makes the command line of a program from the command the registry holds for it
// ("…\chrome.exe" --single-argument %1) and the target for %1.
func windowsCommand(template, target string) (program, cmdline string, err error) {
	template = strings.TrimSpace(template)
	if strings.HasPrefix(template, `"`) {
		end := strings.Index(template[1:], `"`)
		if end < 0 {
			return "", "", errors.New("a command whose quote does not end")
		}
		program = template[1 : end+1]
	} else if i := strings.Index(strings.ToLower(template), ".exe"); i >= 0 {
		program = template[:i+4]
	} else {
		program, _, _ = strings.Cut(template, " ")
	}
	if program == "" {
		return "", "", errors.New("a command without a program")
	}
	if !strings.Contains(template, "%1") && !strings.Contains(strings.ToLower(template), "%l") {
		template += ` "%1"`
	}
	cmdline = strings.NewReplacer("%1", target, "%L", target, "%l", target, "%*", "").Replace(template)
	return program, strings.TrimSpace(cmdline), nil
}

// sandboxed reports whether the Exec line of a browser starts it in a sandbox (a snap or a flatpak)
// that cannot read a hidden folder in home, where the data folder is.
func sandboxed(line string) bool {
	return strings.Contains(line, "/snap/") || strings.Contains(line, "flatpak")
}

// desktopExec makes the arguments of a program from the Exec line of its .desktop file
// (google-chrome-stable %U) and the address for it.
func desktopExec(line, address string) []string {
	var args []string
	var cur strings.Builder
	quoted, has, used := false, false, false
	flush := func() {
		if has {
			args = append(args, cur.String())
		}
		cur.Reset()
		has = false
	}
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case ch == '"':
			quoted = !quoted
			has = true
		case ch == '\\' && quoted && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		case (ch == ' ' || ch == '\t') && !quoted:
			flush()
		case ch == '%' && i+1 < len(line):
			i++
			switch line[i] {
			case '%':
				cur.WriteByte('%')
				has = true
			case 'u', 'U', 'f', 'F':
				if !used {
					cur.WriteString(address)
					has, used = true, true
				}
			}
		default:
			cur.WriteByte(ch)
			has = true
		}
	}
	flush()
	if len(args) > 0 && !used {
		args = append(args, address)
	}
	return args
}

// pageAddress is the address that signs the page in: the daemon's page under a query the browser has
// never seen, so that the page itself is fetched from the daemon and not taken from the browser's
// cache (where a stranger on the daemon's port may have left an answer for the bare address), and the
// ticket in the fragment, which is sent to no server.
func pageAddress(base, ticket string) (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base + "/?v=" + hex.EncodeToString(raw) + "#ticket=" + url.QueryEscape(ticket), nil
}
