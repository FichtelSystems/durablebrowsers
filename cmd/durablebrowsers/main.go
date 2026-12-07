// Command durablebrowsers is the one binary: the daemon and the commands that talk to it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/connect"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
	"github.com/FichtelSystems/durablebrowsers/internal/web"
	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

var Version = "0.1.0"

var usage = `durablebrowsers ` + Version + `: browsers for your agents, kept alive and in view

  durablebrowsers serve [--data DIR] [--port N] [--max-live N] [--memory-budget SIZE] [--allow-origin URL]
  durablebrowsers open [--print]            the page, signed in as the owner
  durablebrowsers window [--with-tray]      the page in a window of its own, signed in; starts the
                                            daemon when none runs (--with-tray: the tray too, as the
                                            Start menu's entry does); without WebView2 as open does
  durablebrowsers mcp [--client LABEL] [--key-file FILE]
                                            MCP on stdio for a client without HTTP; the key is in
                                            DURABLEBROWSERS_KEY or DURABLEBROWSERS_KEY_FILE;
                                            starts the daemon when none runs
  durablebrowsers stop                      stop the daemon; sessions with a profile sleep
  durablebrowsers start                     start the daemon as a process of its own, unless one runs
  durablebrowsers tray                      the icon in the notification area (Windows): starts the
                                            daemon unless one runs; open, pause all, quit
  durablebrowsers install [--dir DIR]       this binary (and durablebrowsersw.exe beside it) to your
                                            folder, on your PATH, in the Start menu, started at logon;
                                            per user, no administrator rights
  durablebrowsers uninstall [--remove-data] undo install; stops no daemon, keeps the data folder
  durablebrowsers update [--target PATH] [--wait 60s] NEW
                                            the installed binary (or PATH) becomes NEW: the daemon
                                            stops (sessions with a profile sleep), the binaries are
                                            swapped, the new daemon starts; the old binary and the
                                            database come back when it does not answer
  durablebrowsers connect                   where Claude Code can be set up (Windows, each WSL distro)
                                            and what each has
  durablebrowsers connect claude [--wsl DISTRO] [--workspace W] [--tools core|full|NAMES] [--no-skill] [--replace]
                                            set Claude Code up there: a key in a file, the line of
                                            durablebrowsers, the skill, then a check
  durablebrowsers connect check|remove [--wsl DISTRO]
  durablebrowsers connect line [--wsl DISTRO] [--workspace W]
                                            a key in a file and the one line to run there by hand
  durablebrowsers key create --name NAME [--workspace default] [--client LABEL]
                             [--role control|view] [--expires 30d|DATE] [--default-profile NAME]
                             [--key-file PATH]
  durablebrowsers key ls                    the keys with role and end, never a secret
  durablebrowsers key expires ID 30d|DATE|never
  durablebrowsers key rotate ID [--grace 1h] a new secret; the old one works for the grace (0s to 7d)
  durablebrowsers key revoke ID             the key stops working
  durablebrowsers log export [--workspace W] [--session ID] [--since 7d] [--until DATE] [--out FILE]
                                            the activity log as JSON lines, oldest first
  durablebrowsers app-info [--json]         what an app that starts agents needs: binary, version,
                                            daemon address (or none), the /mcp form, the data folder;
                                            no secret, starts no daemon
  durablebrowsers app-key create --name NAME [--max-workspaces N --max-sessions N --max-live N]
                                 [--key-file PATH]
  durablebrowsers app-key ls                an app's key makes and manages workspaces of its own
  durablebrowsers app-key revoke ID         its workspaces stay with you
  durablebrowsers session ls [--workspace W]
  durablebrowsers session open [--workspace W] [--profile P] [--name N] [--url U]
  durablebrowsers session close ID          close it
  durablebrowsers session hibernate ID      a session with a profile sleeps until its next call
  durablebrowsers profile ls [--trashed] [--workspace W]
  durablebrowsers profile rm NAME [--purge] to the trash; --purge deletes one in the trash for good
  durablebrowsers profile restore NAME      out of the trash
  durablebrowsers profile rename OLD NEW
  durablebrowsers workspace ls
  durablebrowsers workspace create NAME
  durablebrowsers workspace rm NAME|ID      closes its sessions, revokes its keys, trashes its profiles
  durablebrowsers warm [on|off|default]     the warm browser: a shared browser kept ready, so a session
                                            without a profile opens without waiting for one (on by default)
  durablebrowsers secret set NAME [--site PATTERN]... [--text] [--code] [--clear]
                                            a secret for logins, sealed for this user: the value (or with
                                            --code a seed of one-time codes) is read from the standard
                                            input or asked without echo, never an argument
  durablebrowsers secret ls                 names, sites and use; never a value
  durablebrowsers secret rm NAME            (secret takes --workspace W)
                                            (the commands above take --data, --json; --json prints
                                            what the daemon said, a key's secret once)
  durablebrowsers logins                    the owner's logins: where the page is signed in
  durablebrowsers logins end ID | --all     end one login, or every one
  durablebrowsers gc [--dry-run]            run the retention rules now; --dry-run prints what the
                                            next run would do and changes nothing
  durablebrowsers doctor                    the browser, the data folder, the port and /mcp, each with
                                            what to do when it is wrong
  durablebrowsers bench [--sessions 30]     measure this machine against the budgets (docs/budgets.md), on a daemon
                                            of its own (a temporary data folder, any port) with real
                                            Chrome; prints a table, fails when a row is over
  durablebrowsers version

--data (default ~/.durablebrowsers) says which daemon: every command but serve finds it by the
address the daemon wrote into that folder, and sends the owner's token only to a daemon that
proves it holds the folder's token. --port is what serve asks for (default 4330; 0 is any).`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if os.Args[1] != "window" {
		forgetWebView2()
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "open":
		err = open(os.Args[2:])
	case "window":
		err = window(os.Args[2:])
	case "mcp":
		err = mcpCommand(os.Args[2:])
	case "stop":
		err = stopDaemon(os.Args[2:])
	case "start":
		err = startCommand(os.Args[2:])
	case "tray":
		err = trayCommand(os.Args[2:])
	case "update":
		err = updateCommand(os.Args[2:], os.Stdout)
	case "install":
		err = installCommand(os.Args[2:])
	case "uninstall":
		err = uninstallCommand(os.Args[2:])
	case "key":
		err = keyCommand(os.Args[2:], os.Stdout)
	case "connect":
		err = connectCommand(os.Args[2:], os.Stdout)
	case "session":
		err = sessionCommand(os.Args[2:], os.Stdout)
	case "profile":
		err = profileCommand(os.Args[2:], os.Stdout)
	case "app-key":
		err = appKeyCommand(os.Args[2:], os.Stdout)
	case "app-info":
		err = appInfoCommand(os.Args[2:], os.Stdout)
	case "workspace":
		err = workspaceCommand(os.Args[2:], os.Stdout)
	case "warm":
		err = warmCommand(os.Args[2:], os.Stdout)
	case "secret":
		err = secretCommand(os.Args[2:], os.Stdout)
	case "log":
		err = logCommand(os.Args[2:], os.Stdout)
	case "logins":
		err = logins(os.Args[2:], os.Stdout)
	case "gc":
		err = gcCommand(os.Args[2:], os.Stdout)
	case "doctor":
		err = doctor(os.Args[2:])
	case "bench":
		err = benchCommand(os.Args[2:], os.Stdout)
	case "version", "--version":
		fmt.Println(Version)
	case "help", "--help", "-h":
		fmt.Println(usage)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "durablebrowsers:", err)
		os.Exit(1)
	}
}

// A new owner.token means the old one was deleted, to sign every page out: every login ends.
func startSignIn(st *store.Store, owner *keys.Owner, data string, log *slog.Logger) error {
	// A new owner token ends every login, the window's too.
	end := keys.EndLoginsAtStart
	if owner.Made() {
		end = func(st *store.Store) ([]string, error) { return st.RevokeAllLogins() }
	}
	ended, err := end(st)
	if err != nil {
		if owner.Made() {
			// Without the logins ended, the new token must not stay: the next start would find it and keep every
			// old login.
			_ = os.Remove(filepath.Join(data, "owner.token"))
			return fmt.Errorf("a new owner token, but the old logins could not be ended: %w", err)
		}
		return fmt.Errorf("the logins of the pages could not be ended at the start: %w", err)
	}
	if len(ended) > 0 {
		log.Info("the daemon started: the logins of the pages in browsers ended; `durablebrowsers open` signs a page in again", "logins", len(ended))
	}
	if err := os.Remove(filepath.Join(data, api.OpenPage)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

type common struct {
	data string
	port int
}

func (c *common) add(fs *flag.FlagSet) {
	home, _ := os.UserHomeDir()
	fs.StringVar(&c.data, "data", filepath.Join(home, ".durablebrowsers"), "the data folder")
	fs.IntVar(&c.port, "port", 4330, "the daemon's port on 127.0.0.1")
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	var c common
	c.add(fs)
	maxLive := fs.Int("max-live", host.DefaultMaxLive, "how many sessions may have a browser at once")
	memBudget := fs.String("memory-budget", "", "what the browsers may hold in all, such as 8GB; above it idle sessions sleep (default: half of the machine's memory)")
	allow := fs.String("allow-origin", "", "another origin whose page may call, for the page's development server")
	_ = fs.Parse(args)

	var budget uint64
	if *memBudget != "" {
		size, err := settings.ParseSize(*memBudget)
		if err != nil || size.None() {
			return fmt.Errorf("--memory-budget %q: a size such as 8GB", *memBudget)
		}
		budget = uint64(size)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	var err error
	if c.data, err = filepath.Abs(c.data); err != nil {
		return err
	}
	if err := os.MkdirAll(c.data, 0o700); err != nil {
		return err
	}
	// Readable by this user alone, also outside the user's profile; on Windows a mode means nothing, so
	// this is an access list.
	if err := winapp.RestrictDir(c.data); err != nil {
		return fmt.Errorf("the data folder %s cannot be closed to other users: %w", c.data, err)
	}
	release, err := lockData(c.data)
	if err != nil {
		return err
	}
	defer release()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(c.port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("%s is taken: is durablebrowsers running already? (%w)", addr, err)
	}
	defer ln.Close()
	addr = ln.Addr().String()

	if err := chrome.KillChildrenOnExit(); err != nil {
		log.Warn("browsers may outlive a daemon that is killed", "err", err)
	}
	st, err := store.Open(filepath.Join(c.data, "durablebrowsers.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	st.OnLateError(func(err error) { log.Error("save call", "err", err) })
	owner, err := keys.LoadOwner(c.data)
	if err != nil {
		return err
	}
	if err := startSignIn(st, owner, c.data, log); err != nil {
		return err
	}
	madeWorkspace := false
	if all, err := st.Workspaces(); err != nil {
		return err
	} else if len(all) == 0 {
		if _, err := st.CreateWorkspace("default", ""); err != nil {
			return err
		}
		madeWorkspace = true
	}
	if all, err := st.Keys(); err != nil {
		return err
	} else if len(all) == 0 {
		fmt.Fprint(os.Stderr, firstStart("http://"+addr, c.data, madeWorkspace))
	}

	srv := &api.Server{Store: st, Owner: owner, Page: web.Handler(), Embed: web.EmbedPage(), Version: Version, Log: log, DataDir: c.data}
	if exe, err := os.Executable(); err == nil {
		home, _ := os.UserHomeDir()
		srv.Connect = connect.New(connect.Config{System: connect.OS(), Windows: runtime.GOOS == "windows", Exe: exe,
			DataDir: c.data, DefaultDataDir: filepath.Join(home, ".durablebrowsers")})
	}
	srv.Browser = func() (string, string) {
		p, err := chrome.Find()
		if err != nil {
			return "", ""
		}
		return p, chromeVersion(p)
	}
	if *allow != "" {
		srv.AllowOrigins = []string{*allow}
	}
	h, err := host.New(host.Config{Store: st, DataDir: c.data, MaxLive: *maxLive, MemoryBudget: budget, OnChange: srv.Changed, Log: log})
	if err != nil {
		return err
	}
	warmRaw, warmSet, err := st.DaemonSetting(settings.WarmBrowserName)
	if err != nil {
		return err
	}
	h.SetWarm(settings.WarmBrowser(warmRaw, warmSet))
	h.StartJanitor()
	h.StartMemory()
	reg := tools.New(h, st)
	reg.OnChange = srv.Changed
	reg.Self = []string{addr}
	// Secrets for logins, sealed for this user (DPAPI on Windows, a file key in the data folder
	// elsewhere).
	sealer, err := secrets.NewSealer(c.data)
	if err != nil {
		return err
	}
	reg.Secrets = secrets.New(st, sealer)
	srv.Secrets = reg.Secrets
	reg.Probes = srv.ToolProbes()
	srv.Host, srv.Tools, srv.MCP = h, reg, mcpserver.New(reg, st, Version)

	server := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv.Quit = stop
	ran := srv.Start(ctx)
	defer func() { stop(); <-ran }()
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(ln) }()
	// Commands find this daemon by the file, and prove it by the token.
	if err := writeAddr(c.data, addr); err != nil {
		return fmt.Errorf("the address could not be written to the data folder: %w", err)
	}
	defer removeAddr(c.data, addr)
	log.Info("durablebrowsers serves", "address", "http://"+addr, "data", c.data, "version", Version)
	h.StartWarm()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	log.Info("stopping: sessions with a profile sleep and wake on their next call")
	h.Shutdown()
	end, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(end)
	return nil
}

func stopDaemon(args []string) error {
	fs := flag.NewFlagSet("stop", flag.ExitOnError)
	var c common
	c.add(fs)
	_ = fs.Parse(args)
	return stopAt(c)
}

func stopAt(c common) error {
	base, err := findDaemon(c)
	if err != nil {
		return err
	}
	if err := ownerCall(c, http.MethodPost, "/api/v1/quit", nil, nil); err != nil {
		return err
	}
	addr := strings.TrimPrefix(base, "http://")
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return nil
		}
		conn.Close()
	}
	return errors.New("the daemon was asked to stop and still answers after 45 s")
}
