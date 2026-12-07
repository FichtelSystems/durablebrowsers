package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
)

// Never a flag: a command line is shown by every process list and by the lines an app gives to paste.
const (
	keyEnv     = "DURABLEBROWSERS_KEY"
	keyFileEnv = "DURABLEBROWSERS_KEY_FILE"
)

type bridge struct {
	common
	key     string
	client  string
	agent   string
	dir     string
	remote  string
	waitFor time.Duration

	url string
	// proofData is the --data folder when it was given: its owner.token checks the proof of the daemon at
	// --url.
	proofData string

	startDaemon func(c common) error
}

func mcpCommand(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	var b bridge
	b.add(fs)
	keyFile := fs.String("key-file", "", "a file that holds the key (or "+keyFileEnv+"); the key itself is in "+keyEnv)
	fs.StringVar(&b.url, "url", "", "the daemon at this loopback address, such as http://127.0.0.1:4330 (a port forwarded over SSH): no daemon is started. the daemon proves it knows the key before the key is sent (with --data: that it holds that folder's owner.token)")
	fs.StringVar(&b.client, "client", "", "the client's label: key, label and working folder share one browser")
	fs.StringVar(&b.agent, "agent", "", "the program's name, for the project view")
	_ = fs.Parse(args)
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "data" {
			b.proofData = f.Value.String()
		}
	})

	key, err := readKey(*keyFile)
	if err != nil {
		return err
	}
	b.key = key
	if b.url != "" {
		if _, err := loopbackBase(b.url); err != nil {
			return err
		}
	}
	if b.data, err = filepath.Abs(b.data); err != nil {
		return err
	}
	if b.dir, err = os.Getwd(); err != nil {
		return err
	}
	b.remote = remoteOf(b.dir)
	b.waitFor = 30 * time.Second
	b.startDaemon = spawnDaemon

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return b.run(ctx, &mcp.StdioTransport{})
}

func readKey(file string) (string, error) {
	if file == "" {
		file = os.Getenv(keyFileEnv)
	}
	key := os.Getenv(keyEnv)
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("the key file: %w", err)
		}
		key = string(data)
	}
	if key = strings.TrimSpace(key); key == "" {
		return "", errors.New("no key: set " + keyEnv + " or " + keyFileEnv + " (a key is made by `durablebrowsers key create`)")
	}
	return key, nil
}

// remoteWait bounds the question to git: a folder on a network share or a stopped WSL distro must not
// hold the bridge's start.
const remoteWait = 5 * time.Second

// A folder of a WSL distro (the working directory of a client in WSL, which Windows names
// \\wsl.localhost\Distro\...) is asked of the distro's own git: Windows' git refuses a repository of
// another owner ("dubious ownership").
func remoteOf(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), remoteWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin")
	if distro, path, ok := wslFolder(dir); ok {
		cmd = exec.CommandContext(ctx, "wsl.exe", "-d", distro, "--cd", path, "--exec", "git", "remote", "get-url", "origin")
	}
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return cleanRemote(strings.TrimSpace(string(out)))
}

// wslFolder splits a path of a WSL distro's file system as Windows names it
// (\\wsl.localhost\Distro\home\me or \\wsl$\Distro\home\me, with either slash) into the distro and the
// Linux path.
func wslFolder(dir string) (distro, path string, ok bool) {
	p := strings.ReplaceAll(dir, `\`, "/")
	var rest string
	switch lower := strings.ToLower(p); {
	case strings.HasPrefix(lower, "//wsl.localhost/"):
		rest = p[len("//wsl.localhost/"):]
	case strings.HasPrefix(lower, "//wsl$/"):
		rest = p[len("//wsl$/"):]
	default:
		return "", "", false
	}
	distro, path, _ = strings.Cut(rest, "/")
	if distro == "" {
		return "", "", false
	}
	return distro, "/" + path, true
}

// cleanRemote drops what a remote may carry that is a secret: the user and password of an https
// address.
func cleanRemote(remote string) string {
	if u, err := url.Parse(remote); err == nil && u.Scheme != "" && u.User != nil {
		u.User = nil
		return u.String()
	}
	return remote
}

func (b *bridge) run(ctx context.Context, t mcp.Transport) error {
	base, err := b.ensureDaemon(ctx)
	if err != nil {
		return err
	}
	p, err := b.prover(base)
	if err != nil {
		return err
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "durablebrowsers-bridge", Version: Version}, nil)
	upstream, err := c.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: base + "/mcp",
		HTTPClient: &http.Client{
			Transport:     b.headers(p.transport()),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return fmt.Errorf("the daemon on %s did not take the key: %w", base, err)
	}
	defer upstream.Close()

	opts := &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{}}
	if init := upstream.InitializeResult(); init != nil {
		opts.Instructions = init.Instructions
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "durablebrowsers", Version: Version}, opts)
	for tool, err := range upstream.Tools(ctx, nil) {
		if err != nil {
			return err
		}
		if tool.Name == renderTool {
			tool = withDir(tool)
		}
		srv.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args, note := req.Params.Arguments, ""
			if req.Params.Name == renderTool {
				var err error
				if args, note, err = expandDir(args, b.dir); err != nil {
					return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
				}
			}
			res, err := upstream.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: args})
			if err == nil && res != nil && note != "" {
				res.Content = append(res.Content, &mcp.TextContent{Text: note})
			}
			return res, err
		})
	}
	return srv.Run(ctx, t)
}

func (b *bridge) headers(next http.RoundTripper) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+b.key)
		set := func(name, value string) {
			if value != "" {
				r.Header.Set(name, value)
			}
		}
		set(mcpserver.ClientHeader, b.client)
		set(mcpserver.AgentHeader, b.agent)
		set(mcpserver.ProjectHeader, filepath.ToSlash(b.dir))
		set(mcpserver.ProjectRemoteHeader, b.remote)
		return next.RoundTrip(r)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// ensureDaemon starts a daemon when the data folder's own does not answer, and waits for it.
func (b *bridge) ensureDaemon(ctx context.Context) (string, error) {
	if b.url != "" {
		return b.findGiven()
	}
	if base, err := findDaemon(b.common); err == nil {
		return base, nil
	}
	if err := b.startDaemon(b.common); err != nil {
		return "", fmt.Errorf("no daemon runs on the data folder %s and none started: %w", b.data, err)
	}
	for deadline := time.Now().Add(b.waitFor); time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if base, err := findDaemon(b.common); err == nil {
			return base, nil
		}
	}
	return "", fmt.Errorf("a daemon was started and does not answer for the data folder %s after %s: see %s", b.data, b.waitFor, filepath.Join(b.data, "daemon.log"))
}

// spawnDaemon starts `durablebrowsers serve` for c as a process of its own: it is not a child that
// ends with the bridge (or with the client's window), and its log is a file in the data folder.
// daemonCommand is the command line of a daemon that runs in its data folder.
func daemonCommand(exe string, c common) (*exec.Cmd, error) {
	data, err := filepath.Abs(c.data)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "serve", "--data", data, "--port", strconv.Itoa(c.port))
	cmd.Dir = data
	return cmd, nil
}

func spawnDaemon(c common) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd, err := spawnDaemonFrom(exe, c)
	if err != nil {
		return err
	}
	return cmd.Process.Release()
}

func spawnDaemonFrom(exe string, c common) (*exec.Cmd, error) {
	cmd, err := daemonCommand(exe, c)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cmd.Dir, 0o700); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(filepath.Join(cmd.Dir, "daemon.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}
