package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// secretInput is where `secret set` reads a value or a seed: the standard input, a terminal or a pipe.
var secretInput io.Reader = os.Stdin

// secretInfo is a secret as web/API.md lists it: never its value.
type secretInfo struct {
	Name      string   `json:"name"`
	Sites     []string `json:"sites"`
	Kind      string   `json:"kind"`
	HasValue  bool     `json:"hasValue"`
	HasCode   bool     `json:"hasCode"`
	CreatedAt int64    `json:"createdAt"`
	UpdatedAt int64    `json:"updatedAt"`
	UsedAt    int64    `json:"usedAt"`
	Uses      int      `json:"uses"`
}

type sitesFlag []string

func (s *sitesFlag) String() string { return strings.Join(*s, ",") }
func (s *sitesFlag) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			*s = append(*s, p)
		}
	}
	return nil
}

// secretCommand is `secret set|ls|rm`, by name within --workspace.
func secretCommand(args []string, out io.Writer) error {
	const usage = "usage: durablebrowsers secret set NAME [--site PATTERN]... [--text|--password] [--code] [--clear] | ls | rm NAME  [--workspace default] [--data DIR] [--json]\n" +
		"  set reads the value (with --code the seed of one-time codes: base32 or an otpauth:// address) from the standard input,\n" +
		"  or asks for it without echo on a terminal; nothing typed keeps what the secret has. --clear takes the value (or the code) away."
	c := newCLI("secret")
	ws := c.fs.String("workspace", "default", "the workspace's name or id")
	var sites sitesFlag
	c.fs.Var(&sites, "site", "set: a host pattern the secret may be filled on (example.com, *.example.com, example.com:8443); again for more")
	code := c.fs.Bool("code", false, "set: read a seed of one-time codes instead of the value")
	clearIt := c.fs.Bool("clear", false, "set: take the value (or with --code the seed) away")
	asText := c.fs.Bool("text", false, "set: the value goes into a text or an e-mail field (a username), not only a password field")
	asPassword := c.fs.Bool("password", false, "set: the value goes only into a password field (the default for a new secret)")
	words, err := c.parse(args)
	if err != nil || len(words) == 0 {
		return errors.New(usage)
	}
	base := "/api/v1/workspaces/" + url.PathEscape(*ws) + "/secrets"
	switch words[0] {
	case "ls":
		if len(words) != 1 {
			return errors.New(usage)
		}
		var list struct {
			Secrets []secretInfo `json:"secrets"`
			Sealing string       `json:"sealing"`
		}
		if err := ownerCall(c.common, http.MethodGet, base, nil, &list); err != nil {
			return err
		}
		if list.Secrets == nil {
			list.Secrets = []secretInfo{}
		}
		if c.json {
			return show(out, list.Secrets)
		}
		rows := [][]string{}
		for _, x := range list.Secrets {
			rows = append(rows, []string{x.Name, x.Kind, strings.Join(x.Sites, ","), yes(x.HasValue), yes(x.HasCode), fmt.Sprint(x.Uses), when(x.UsedAt)})
		}
		table(out, "NAME\tKIND\tSITES\tVALUE\tCODE\tUSES\tLAST USED", rows)
		return nil
	case "rm":
		if len(words) != 2 {
			return errors.New(usage)
		}
		if err := ownerCall(c.common, http.MethodDelete, base+"/"+url.PathEscape(words[1]), nil, nil); err != nil {
			return err
		}
		if c.json {
			return show(out, map[string]string{"name": words[1], "state": "deleted"})
		}
		fmt.Fprintf(out, "%s deleted\n", words[1])
		return nil
	case "set":
		if len(words) != 2 {
			return errors.New(usage)
		}
		body := map[string]any{}
		switch {
		case *asText && *asPassword:
			return errors.New("--text or --password, not both")
		case *asText:
			body["kind"] = "text"
		case *asPassword:
			body["kind"] = "password"
		}
		if len(sites) > 0 {
			body["sites"] = []string(sites)
		}
		field, what := "value", "the value"
		if *code {
			field, what = "code", "the seed of one-time codes (base32 or otpauth://)"
		}
		if *clearIt {
			body[field] = ""
		} else {
			text, err := readSecret(secretInput, "the secret "+words[1]+": "+what+" (nothing keeps it): ")
			if err != nil {
				return err
			}
			if text != "" {
				body[field] = text
			}
		}
		if len(body) == 0 {
			return errors.New("nothing to change: give --site, type a value, or --clear")
		}
		var res struct {
			Secret  secretInfo `json:"secret"`
			Created bool       `json:"created"`
		}
		err := ownerCall(c.common, http.MethodPut, base+"/"+url.PathEscape(words[1]), body, &res)
		clear(body)
		if err != nil {
			return err
		}
		if c.json {
			return show(out, res)
		}
		did := "changed"
		if res.Created {
			did = "made"
		}
		fmt.Fprintf(out, "%s %s: %s, sites %s, value %s, code %s\n", res.Secret.Name, did, res.Secret.Kind, strings.Join(res.Secret.Sites, ","), yes(res.Secret.HasValue), yes(res.Secret.HasCode))
		return nil
	}
	return errors.New(usage)
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// maxSecretInput is the most `secret set` reads.
const maxSecretInput = 64 << 10

// readSecret reads one secret: on a terminal it asks on the standard error and reads a line without
// echo; from a pipe it reads the first line.
func readSecret(in io.Reader, prompt string) (string, error) {
	if f, ok := in.(*os.File); ok {
		if line, isTerm, err := readNoEcho(f, prompt); isTerm {
			return line, err
		}
	}
	r := bufio.NewReaderSize(io.LimitReader(in, maxSecretInput), 4096)
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("the secret could not be read from the standard input: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}
