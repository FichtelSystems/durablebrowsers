package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/tools"
	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

// restrictKeyFile closes a key file to the user alone; a test swaps it for a recorder.
var restrictKeyFile = winapp.RestrictFile

type cli struct {
	common
	json bool
	fs   *flag.FlagSet
}

func newCLI(name string) *cli {
	c := &cli{fs: flag.NewFlagSet(name, flag.ContinueOnError)}
	c.fs.SetOutput(io.Discard)
	c.add(c.fs)
	c.fs.BoolVar(&c.json, "json", false, "print JSON instead of a table")
	return c
}

func (c *cli) parse(args []string) ([]string, error) {
	var words []string
	for {
		if err := c.fs.Parse(args); err != nil {
			return nil, err
		}
		if c.fs.NArg() == 0 {
			return words, nil
		}
		words = append(words, c.fs.Arg(0))
		args = c.fs.Args()[1:]
	}
}

func show(out io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

func table(out io.Writer, header string, rows [][]string) {
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, header)
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	tw.Flush()
}

func when(ms int64) string {
	if ms == 0 {
		return "never"
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04")
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// They hold every member, so that --json shows what the daemon said.
type (
	workspace struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		CreatedAt int64  `json:"createdAt"`
		ManagedBy *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"managedBy"`
	}
	appLimits struct {
		MaxWorkspaces int `json:"maxWorkspaces"`
		MaxSessions   int `json:"maxSessions"`
		MaxLive       int `json:"maxLive"`
	}
	apiKey struct {
		ID          string          `json:"id"`
		Kind        string          `json:"kind"`
		WorkspaceID string          `json:"workspaceId"`
		Name        string          `json:"name"`
		CreatedAt   int64           `json:"createdAt"`
		LastUsedAt  int64           `json:"lastUsedAt"`
		Limits      *appLimits      `json:"limits"`
		Tools       json.RawMessage `json:"tools"`
		// Role is "control" or "view"; ExpiresAt its end, 0 for none; OldSecretUntil the end of the secret its
		// last rotation kept.
		Role           string `json:"role"`
		ExpiresAt      int64  `json:"expiresAt"`
		CDP            bool   `json:"cdp"`
		OldSecretUntil int64  `json:"oldSecretUntil"`
		DefaultProfile string `json:"defaultProfile"`
	}
	session struct {
		ID          string          `json:"id"`
		WorkspaceID string          `json:"workspaceId"`
		Name        string          `json:"name"`
		Profile     string          `json:"profile"`
		Kind        string          `json:"kind"`
		State       string          `json:"state"`
		Reason      string          `json:"reason"`
		Client      string          `json:"client"`
		KeyID       string          `json:"keyId"`
		Project     json.RawMessage `json:"project"`
		Agent       string          `json:"agent"`
		URL         string          `json:"url"`
		Title       string          `json:"title"`
		CreatedAt   int64           `json:"createdAt"`
		LastUsedAt  int64           `json:"lastUsedAt"`
		LastAction  string          `json:"lastAction"`
	}
	state struct {
		Workspaces []workspace `json:"workspaces"`
		Sessions   []session   `json:"sessions"`
		Keys       []apiKey    `json:"keys"`
	}
)

func (s state) workspaceName(id string) string {
	for _, w := range s.Workspaces {
		if w.ID == id {
			return w.Name
		}
	}
	return id
}

func (s state) workspaceID(ref string) (string, error) {
	for _, w := range s.Workspaces {
		if w.ID == ref || w.Name == ref {
			return w.ID, nil
		}
	}
	return "", fmt.Errorf("no workspace %q: `durablebrowsers workspace ls` lists them", ref)
}

func (c *cli) state() (state, error) {
	var s state
	err := ownerCall(c.common, http.MethodGet, "/api/v1/state", nil, &s)
	return s, err
}

func (c *cli) sessions(workspaceID string) ([]session, error) {
	base := "/api/v1/sessions"
	if workspaceID != "" {
		base = "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/sessions"
	}
	out := []session{}
	cursor := ""
	for {
		var page struct {
			Sessions []session `json:"sessions"`
			Next     string    `json:"next"`
		}
		if err := ownerCall(c.common, http.MethodGet, base+"?limit=200&cursor="+url.QueryEscape(cursor), nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Sessions...)
		if page.Next == "" {
			return out, nil
		}
		cursor = page.Next
	}
}

func sessionRows(s state, list []session) [][]string {
	rows := make([][]string, 0, len(list))
	for _, x := range list {
		rows = append(rows, []string{x.ID, s.workspaceName(x.WorkspaceID), dash(x.Name), dash(x.Profile), x.State, dash(x.Client), dash(x.URL), when(x.LastUsedAt)})
	}
	return rows
}

const sessionHeader = "ID\tWORKSPACE\tNAME\tPROFILE\tSTATE\tCLIENT\tURL\tLAST USED"

func sessionCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers session ls [--workspace W] | open [--workspace W] [--profile P] [--name N] [--url U] | close ID | hibernate ID  [--data DIR] [--json]"
	c := newCLI("session")
	ws := c.fs.String("workspace", "", "ls: only this workspace; open: where to open (default \"default\")")
	profile := c.fs.String("profile", "", "open: the profile, kept across opens")
	name := c.fs.String("name", "", "open: the session's name")
	addr := c.fs.String("url", "", "open: the address to open")
	words, err := c.parse(args)
	if err != nil || len(words) == 0 {
		return errors.New(usage)
	}
	switch words[0] {
	case "ls":
		if len(words) != 1 {
			return errors.New(usage)
		}
		s, err := c.state()
		if err != nil {
			return err
		}
		id := ""
		if *ws != "" {
			if id, err = s.workspaceID(*ws); err != nil {
				return err
			}
		}
		list, err := c.sessions(id)
		if err != nil {
			return err
		}
		if c.json {
			return show(out, list)
		}
		table(out, sessionHeader, sessionRows(s, list))
		return nil
	case "open":
		if len(words) != 1 {
			return errors.New(usage)
		}
		target := *ws
		if target == "" {
			target = "default"
		}
		body := map[string]string{"profile": *profile, "name": *name, "url": *addr}
		var made session
		if err := ownerCall(c.common, http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(target)+"/sessions", body, &made); err != nil {
			return err
		}
		if c.json {
			return show(out, made)
		}
		table(out, sessionHeader, sessionRows(state{Workspaces: []workspace{{ID: made.WorkspaceID, Name: target}}}, []session{made}))
		return nil
	case "close", "hibernate":
		if len(words) != 2 {
			return errors.New(usage)
		}
		id, keep := words[1], words[0] == "hibernate"
		path := "/api/v1/sessions/" + url.PathEscape(id)
		if keep {
			path += "?keep=1"
		}
		if err := ownerCall(c.common, http.MethodDelete, path, nil, nil); err != nil {
			return err
		}
		result := "closed"
		if keep {
			all, err := c.sessions("")
			if err != nil {
				return err
			}
			for _, x := range all {
				if x.ID == id {
					result = x.State
				}
			}
		}
		if c.json {
			return show(out, map[string]string{"id": id, "state": result})
		}
		fmt.Fprintf(out, "%s %s\n", id, result)
		return nil
	}
	return errors.New(usage)
}

type profile struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Mode        string          `json:"mode"`
	CreatedAt   int64           `json:"createdAt"`
	LastUsedAt  int64           `json:"lastUsedAt"`
	TrashedAt   int64           `json:"trashedAt"`
	Settings    json.RawMessage `json:"settings"`
	HeldBy      *struct {
		Session    string `json:"session"`
		Client     string `json:"client"`
		Agent      string `json:"agent"`
		LastUsedAt int64  `json:"lastUsedAt"`
	} `json:"heldBy"`
}

func (c *cli) profiles(ws string, trashed bool) ([]profile, error) {
	path := "/api/v1/workspaces/" + url.PathEscape(ws) + "/profiles"
	if trashed {
		path += "?trashed=1"
	}
	var out struct {
		Profiles []profile `json:"profiles"`
	}
	if err := ownerCall(c.common, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Profiles == nil {
		out.Profiles = []profile{}
	}
	return out.Profiles, nil
}

func find(list []profile, name string) (profile, bool) {
	var best profile
	found := false
	for _, p := range list {
		if p.Name == name && (!found || p.TrashedAt > best.TrashedAt) {
			best, found = p, true
		}
	}
	return best, found
}

func profileRows(list []profile) [][]string {
	rows := [][]string{}
	for _, p := range list {
		held := "-"
		if p.HeldBy != nil {
			held = p.HeldBy.Session
		}
		rows = append(rows, []string{p.ID, p.Name, held, when(p.LastUsedAt), when(p.TrashedAt)})
	}
	return rows
}

const profileHeader = "ID\tNAME\tHELD BY\tLAST USED\tTRASHED"

func profileCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers profile ls [--trashed] | rm NAME [--purge] | restore NAME | rename OLD NEW  [--workspace default] [--data DIR] [--json]"
	c := newCLI("profile")
	ws := c.fs.String("workspace", "default", "the workspace's name or id")
	trashed := c.fs.Bool("trashed", false, "ls: the trash instead")
	purge := c.fs.Bool("purge", false, "rm: delete a profile that is in the trash for good")
	words, err := c.parse(args)
	if err != nil || len(words) == 0 {
		return errors.New(usage)
	}
	missing := func(name string, inTrash bool) error {
		if inTrash {
			return fmt.Errorf("no profile %q in the trash of workspace %s: `durablebrowsers profile ls --trashed` lists it", name, *ws)
		}
		return fmt.Errorf("no profile %q in workspace %s: `durablebrowsers profile ls` lists them", name, *ws)
	}
	switch words[0] {
	case "ls":
		if len(words) != 1 {
			return errors.New(usage)
		}
		list, err := c.profiles(*ws, *trashed)
		if err != nil {
			return err
		}
		if c.json {
			return show(out, list)
		}
		table(out, profileHeader, profileRows(list))
		return nil
	case "rm":
		if len(words) != 2 {
			return errors.New(usage)
		}
		list, err := c.profiles(*ws, *purge)
		if err != nil {
			return err
		}
		p, ok := find(list, words[1])
		if !ok {
			return missing(words[1], *purge)
		}
		path := "/api/v1/profiles/" + url.PathEscape(p.ID)
		result := "trashed"
		if *purge {
			path += "?purge=1"
			result = "purged"
		}
		if err := ownerCall(c.common, http.MethodDelete, path, nil, nil); err != nil {
			return err
		}
		if c.json {
			return show(out, map[string]string{"id": p.ID, "name": p.Name, "state": result})
		}
		fmt.Fprintf(out, "%s %s %s\n", p.ID, p.Name, result)
		return nil
	case "restore", "rename":
		want := 2
		if words[0] == "rename" {
			want = 3
		}
		if len(words) != want {
			return errors.New(usage)
		}
		restore := words[0] == "restore"
		list, err := c.profiles(*ws, restore)
		if err != nil {
			return err
		}
		p, ok := find(list, words[1])
		if !ok {
			return missing(words[1], restore)
		}
		var made profile
		if restore {
			err = ownerCall(c.common, http.MethodPost, "/api/v1/profiles/"+url.PathEscape(p.ID)+"/restore", nil, &made)
		} else {
			err = ownerCall(c.common, http.MethodPatch, "/api/v1/profiles/"+url.PathEscape(p.ID), map[string]string{"name": words[2]}, &made)
		}
		if err != nil {
			return err
		}
		if c.json {
			return show(out, made)
		}
		table(out, profileHeader, profileRows([]profile{made}))
		return nil
	}
	return errors.New(usage)
}

func toolsArg(s string) any {
	s = strings.TrimSpace(s)
	if s == tools.SetCore || s == tools.SetFull {
		return s
	}
	names := []string{}
	for _, n := range strings.Split(s, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	return names
}

func setText(raw json.RawMessage) string {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return dash(name)
	}
	var names []string
	if json.Unmarshal(raw, &names) == nil {
		return strings.Join(names, ",")
	}
	return "-"
}

func whenArg(s string, now time.Time, ago bool) (int64, error) {
	s = strings.TrimSpace(s)
	if n, unit := len(s), ""; n > 1 {
		unit = s[n-1:]
		scale := map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[unit]
		var count int64
		if _, err := fmt.Sscanf(s[:n-1], "%d", &count); err == nil && scale > 0 && count > 0 && fmt.Sprint(count) == s[:n-1] {
			d := time.Duration(count) * scale
			if ago {
				d = -d
			}
			return now.Add(d).UnixMilli(), nil
		}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.UnixMilli(), nil
		}
	}
	return 0, fmt.Errorf("%q is no time: write 30d, 12h, 2027-01-31, \"2027-01-31 18:00\" or an RFC 3339 time", s)
}

func keyRows(s state, list []apiKey) [][]string {
	rows := [][]string{}
	for _, k := range list {
		ends := "never"
		if k.ExpiresAt != 0 {
			ends = when(k.ExpiresAt)
		}
		if k.OldSecretUntil > time.Now().UnixMilli() {
			ends += " (old secret until " + when(k.OldSecretUntil) + ")"
		}
		set := setText(k.Tools)
		if k.Role == "view" {
			set = "-"
		}
		rows = append(rows, []string{k.ID, k.Name, s.workspaceName(k.WorkspaceID), dash(k.Role), set, ends, when(k.CreatedAt), when(k.LastUsedAt)})
	}
	return rows
}

// keyFile is a new file that is to hold a key's secret, made before the key is.
type keyFile struct {
	f    *os.File
	path string
}

// newKeyFile makes the file at path, new and for the user only: mode 0600, and on Windows, where a
// mode means nothing, an access list with the user alone (winapp.RestrictFile). "" is no file.
func newKeyFile(path string) (*keyFile, string, error) {
	if path == "" {
		return nil, "", nil
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, "", fmt.Errorf("the key file is not made: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, "", fmt.Errorf("the key file is not made: %w", err)
	}
	if err := restrictKeyFile(path); err != nil {
		f.Close()
		os.Remove(path)
		return nil, "", fmt.Errorf("the key file is not made: its access could not be closed to other users: %w", err)
	}
	return &keyFile{f: f, path: path}, path, nil
}

func (k *keyFile) discard() {
	if k != nil {
		k.f.Close()
		os.Remove(k.path)
	}
}

// write puts the secret in the file; revoke names the command that revokes the key when that fails.
func (k *keyFile) write(secret, id, revoke string) error {
	_, err := k.f.WriteString(secret + "\n")
	if cerr := k.f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("key %s was made but %s could not be written (revoke it with `%s %s`): %w", id, k.path, revoke, id, err)
	}
	return nil
}

func keyCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers key create --name NAME [--workspace default] [--client LABEL] [--tools core|full|NAME,NAME] [--role control|view] [--expires 30d|DATE] [--cdp] [--default-profile NAME] [--key-file PATH] | ls | tools ID core|full|NAME,NAME | expires ID 30d|DATE|never | cdp ID on|off | rotate ID [--grace 1h] | revoke ID  [--data DIR] [--json]"
	c := newCLI("key")
	name := c.fs.String("name", "", "create: what the key is for")
	ws := c.fs.String("workspace", "default", "create: the workspace's name or id")
	client := c.fs.String("client", "claude-code", "create: the label the client calls itself in the log and the app")
	set := c.fs.String("tools", "", "create: the tools its client gets: core (the default), full, or tool names separated by commas")
	role := c.fs.String("role", "", "create: control (the default) or view: a view key reads the state, the log and the pictures and calls no tool")
	expires := c.fs.String("expires", "", "create: when the key stops working: 30d, 12h, a date or an RFC 3339 time; none by default")
	keyFile := c.fs.String("key-file", "", "create: write the key to this new file (mode 0600) instead of printing it")
	grace := c.fs.String("grace", "", "rotate: how long the old secret keeps working: 1h by default, 0s to 7d")
	door := c.fs.Bool("cdp", false, "create: the key may open the CDP door of its sessions (Playwright, Puppeteer); off by default")
	defProfile := c.fs.String("default-profile", "", "create: the profile a session of the key gets when it names none (it has no ephemeral sessions)")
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
			return errors.New("a key needs --name")
		}
		base, err := findDaemon(c.common)
		if err != nil {
			return err
		}
		var made struct {
			Key    apiKey `json:"key"`
			Secret string `json:"secret"`
		}
		in := map[string]any{"name": *name}
		if *set != "" {
			in["tools"] = toolsArg(*set)
		}
		if *role != "" {
			in["role"] = *role
		}
		if *door {
			in["cdp"] = true
		}
		if *expires != "" {
			at, err := whenArg(*expires, time.Now(), false)
			if err != nil {
				return err
			}
			in["expiresAt"] = at
		}
		if *defProfile != "" {
			in["defaultProfile"] = *defProfile
		}
		// The file is made first, new, so that a key is never made that nobody holds.
		file, path, err := newKeyFile(*keyFile)
		if err != nil {
			return err
		}
		if err := ownerCall(c.common, http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(*ws)+"/keys", in, &made); err != nil {
			file.discard()
			return err
		}
		if file != nil {
			if err := file.write(made.Secret, made.Key.ID, "key revoke"); err != nil {
				return err
			}
			made.Secret = ""
		}
		if c.json {
			// The one place the secret is shown, by the call that made it (or the file's).
			return show(out, made)
		}
		if made.Key.Role == "view" {
			if file != nil {
				fmt.Fprintf(out, "The key is in %s. A view key reads the state, the log and the pictures on REST and calls no tool.\n", path)
				return nil
			}
			fmt.Fprintf(out, "%s\n\nShown once. A view key reads the state, the log and the pictures on REST and calls no tool.\n", made.Secret)
			return nil
		}
		label := tools.Label(*client)
		if label == "" {
			label = "claude-code"
		}
		if file != nil {
			fmt.Fprintf(out, "The key is in %s (shown nowhere else). Paste one of these into the client (label %s):\n\n%s%s", path, label, pasteLines(base, "", label, path), connectHint)
			return nil
		}
		fmt.Fprintf(out, "%s\n\nShown once. Paste one of these into the client (label %s):\n\n%s%s", made.Secret, label, pasteLines(base, made.Secret, label, ""), connectHint)
		return nil
	case "expires":
		if len(words) != 3 {
			return errors.New(usage)
		}
		var at any
		if words[2] != "never" {
			n, err := whenArg(words[2], time.Now(), false)
			if err != nil {
				return err
			}
			at = n
		}
		var changed apiKey
		if err := ownerCall(c.common, http.MethodPatch, "/api/v1/keys/"+url.PathEscape(words[1]), map[string]any{"expiresAt": at}, &changed); err != nil {
			return err
		}
		if c.json {
			return show(out, changed)
		}
		ends := "never"
		if changed.ExpiresAt != 0 {
			ends = when(changed.ExpiresAt)
		}
		fmt.Fprintf(out, "%s expires: %s\n", changed.ID, ends)
		return nil
	case "cdp":
		if len(words) != 3 || (words[2] != "on" && words[2] != "off") {
			return errors.New(usage)
		}
		var changed apiKey
		if err := ownerCall(c.common, http.MethodPatch, "/api/v1/keys/"+url.PathEscape(words[1]), map[string]any{"cdp": words[2] == "on"}, &changed); err != nil {
			return err
		}
		if c.json {
			return show(out, changed)
		}
		state := "may not open the CDP door (its open doors closed)"
		if changed.CDP {
			state = "may open the CDP door of its sessions"
		}
		fmt.Fprintf(out, "%s %s\n", changed.ID, state)
		return nil
	case "rotate":
		if len(words) != 2 {
			return errors.New(usage)
		}
		in := map[string]any{}
		if *grace != "" {
			in["grace"] = *grace
		}
		var rotated struct {
			Key    apiKey `json:"key"`
			Secret string `json:"secret"`
		}
		if err := ownerCall(c.common, http.MethodPost, "/api/v1/keys/"+url.PathEscape(words[1])+"/rotate", in, &rotated); err != nil {
			return err
		}
		if c.json {
			// The one place the new secret is shown, by the call that made it.
			return show(out, rotated)
		}
		old := "the old secret has stopped working"
		if rotated.Key.OldSecretUntil != 0 {
			old = "the old secret works until " + when(rotated.Key.OldSecretUntil)
		}
		fmt.Fprintf(out, "%s\n\nShown once: the new secret of %s; %s.\n", rotated.Secret, rotated.Key.ID, old)
		return nil
	case "ls":
		if len(words) != 1 {
			return errors.New(usage)
		}
		s, err := c.state()
		if err != nil {
			return err
		}
		if s.Keys == nil {
			s.Keys = []apiKey{}
		}
		if c.json {
			return show(out, s.Keys)
		}
		table(out, "ID\tNAME\tWORKSPACE\tROLE\tTOOLS\tEXPIRES\tCREATED\tLAST USED", keyRows(s, s.Keys))
		return nil
	case "tools":
		if len(words) != 3 {
			return errors.New(usage)
		}
		var changed apiKey
		if err := ownerCall(c.common, http.MethodPatch, "/api/v1/keys/"+url.PathEscape(words[1]), map[string]any{"tools": toolsArg(words[2])}, &changed); err != nil {
			return err
		}
		if c.json {
			return show(out, changed)
		}
		fmt.Fprintf(out, "%s tools: %s\n", changed.ID, setText(changed.Tools))
		return nil
	case "revoke":
		if len(words) != 2 {
			return errors.New(usage)
		}
		if err := ownerCall(c.common, http.MethodDelete, "/api/v1/keys/"+url.PathEscape(words[1]), nil, nil); err != nil {
			return err
		}
		if c.json {
			return show(out, map[string]any{"id": words[1], "revoked": true})
		}
		fmt.Fprintf(out, "%s revoked\n", words[1])
		return nil
	}
	return errors.New(usage)
}

func logCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers log export [--workspace W] [--session ID] [--since 7d|DATE] [--until DATE] [--out FILE]  [--data DIR]"
	c := newCLI("log")
	ws := c.fs.String("workspace", "", "only this workspace (name or id)")
	session := c.fs.String("session", "", "only this session")
	since := c.fs.String("since", "", "from this time: 7d (ago), a date or an RFC 3339 time")
	until := c.fs.String("until", "", "up to this time, not included: 1d (ago), a date or an RFC 3339 time")
	file := c.fs.String("out", "", "the file to write; the standard output without it")
	words, err := c.parse(args)
	if err != nil || len(words) != 1 || words[0] != "export" {
		return errors.New(usage)
	}
	q := url.Values{}
	if *ws != "" {
		q.Set("workspace", *ws)
	}
	if *session != "" {
		q.Set("session", *session)
	}
	now := time.Now()
	for name, v := range map[string]string{"since": *since, "until": *until} {
		if v == "" {
			continue
		}
		at, err := whenArg(v, now, true)
		if err != nil {
			return err
		}
		q.Set(name, fmt.Sprint(at))
	}
	path := "/api/v1/events/export"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	tail := &lastLine{}
	var f *os.File
	open := streamTo(func() (io.Writer, error) {
		if *file == "" {
			return io.MultiWriter(out, tail), nil
		}
		var err error
		if f, err = os.OpenFile(*file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err != nil {
			return nil, err
		}
		return io.MultiWriter(f, tail), nil
	})
	client := &http.Client{Transport: callClient.Transport, CheckRedirect: callClient.CheckRedirect}
	err = ownerCallWith(client, c.common, http.MethodGet, path, nil, open)
	if f != nil {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return err
	}
	if err := tail.cut(); err != nil {
		return err
	}
	if *file != "" {
		fmt.Fprintf(out, "the log is in %s\n", *file)
	}
	return nil
}

type lastLine struct{ buf []byte }

func (l *lastLine) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	if keep := 64 << 10; len(l.buf) > keep {
		l.buf = l.buf[len(l.buf)-keep:]
	}
	return len(p), nil
}

func (l *lastLine) cut() error {
	var last struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(l.line(), &last) == nil && last.Error != nil {
		return fmt.Errorf("the export is cut: %s", last.Error.Message)
	}
	return nil
}

func (l *lastLine) line() []byte {
	b := bytes.TrimRight(l.buf, "\r\n")
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		b = b[i+1:]
	}
	return b
}

func workspaceCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers workspace ls | create NAME | rm NAME|ID  [--data DIR] [--json]"
	c := newCLI("workspace")
	words, err := c.parse(args)
	if err != nil || len(words) == 0 {
		return errors.New(usage)
	}
	rows := func(list []workspace) [][]string {
		r := [][]string{}
		for _, w := range list {
			r = append(r, []string{w.ID, w.Name, when(w.CreatedAt)})
		}
		return r
	}
	const header = "ID\tNAME\tCREATED"
	switch words[0] {
	case "ls":
		if len(words) != 1 {
			return errors.New(usage)
		}
		s, err := c.state()
		if err != nil {
			return err
		}
		if s.Workspaces == nil {
			s.Workspaces = []workspace{}
		}
		if c.json {
			return show(out, s.Workspaces)
		}
		table(out, header, rows(s.Workspaces))
		return nil
	case "create":
		if len(words) != 2 {
			return errors.New(usage)
		}
		var made workspace
		if err := ownerCall(c.common, http.MethodPost, "/api/v1/workspaces", map[string]string{"name": words[1]}, &made); err != nil {
			return err
		}
		if c.json {
			return show(out, made)
		}
		table(out, header, rows([]workspace{made}))
		return nil
	case "rm":
		if len(words) != 2 {
			return errors.New(usage)
		}
		if err := ownerCall(c.common, http.MethodDelete, "/api/v1/workspaces/"+url.PathEscape(words[1]), nil, nil); err != nil {
			return err
		}
		if c.json {
			return show(out, map[string]any{"workspace": words[1], "removed": true})
		}
		fmt.Fprintf(out, "workspace %s removed\n", words[1])
		return nil
	}
	return errors.New(usage)
}

func warmCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers warm [on | off | default]  [--data DIR] [--json]"
	c := newCLI("warm")
	words, err := c.parse(args)
	if err != nil || len(words) > 1 {
		return errors.New(usage)
	}
	var info struct {
		WarmBrowser bool `json:"warmBrowser"`
	}
	if len(words) == 0 {
		err = ownerCall(c.common, http.MethodGet, "/api/v1/daemon", nil, &info)
	} else {
		var value any
		switch words[0] {
		case "on":
			value = true
		case "off":
			value = false
		case "default":
		default:
			return errors.New(usage)
		}
		err = ownerCall(c.common, http.MethodPatch, "/api/v1/daemon", map[string]any{"warmBrowser": value}, &info)
	}
	if err != nil {
		return err
	}
	if c.json {
		return show(out, info)
	}
	if info.WarmBrowser {
		fmt.Fprintln(out, "warm browser: on (a shared browser is kept ready; a session without a profile opens in it)")
	} else {
		fmt.Fprintln(out, "warm browser: off (no browser runs that no session uses; the first session after a quiet time waits for one)")
	}
	return nil
}
