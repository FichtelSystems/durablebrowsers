package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const gcUsage = "usage: durablebrowsers gc [--dry-run]  [--data DIR] [--json]"

var gcClient = &http.Client{
	Timeout:       2 * time.Minute,
	Transport:     &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type janitorAct struct {
	Rule        string `json:"rule"`
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId"`
	ProfileID   string `json:"profileId"`
	Text        string `json:"text"`
}

func gcCommand(args []string, out io.Writer) error {
	c := newCLI("gc")
	dry := c.fs.Bool("dry-run", false, "print what the next run would do, and change nothing")
	words, err := c.parse(args)
	if err != nil || len(words) != 0 {
		return errors.New(gcUsage)
	}
	method, path := http.MethodPost, "/api/v1/janitor/run"
	if *dry {
		method, path = http.MethodGet, "/api/v1/janitor/plan"
	}
	var res struct {
		Acts []janitorAct `json:"acts"`
	}
	err = ownerCallWith(gcClient, c.common, method, path, nil, &res)
	if errors.Is(err, errCallTimeout) && !*dry {
		return fmt.Errorf("the janitor's run did not end within %s: it may still be going on (a purge waits up to 30 s for each folder a browser still holds); `durablebrowsers gc --dry-run` shows what is left", gcClient.Timeout)
	}
	if err != nil {
		return err
	}
	if res.Acts == nil {
		res.Acts = []janitorAct{}
	}
	if c.json {
		return show(out, res)
	}
	switch {
	case len(res.Acts) == 0 && *dry:
		fmt.Fprintln(out, "The next run has nothing to do.")
		return nil
	case len(res.Acts) == 0:
		fmt.Fprintln(out, "The janitor ran: nothing to do.")
		return nil
	case *dry:
		fmt.Fprintf(out, "The next run would take %s (nothing was changed):\n", actCount(len(res.Acts)))
	default:
		fmt.Fprintf(out, "The janitor ran: %s.\n", actCount(len(res.Acts)))
	}
	rows := make([][]string, 0, len(res.Acts))
	for _, a := range res.Acts {
		rows = append(rows, []string{a.Rule, a.WorkspaceID, a.Text})
	}
	table(out, "RULE\tWORKSPACE\tWHAT", rows)
	return nil
}

func actCount(n int) string {
	if n == 1 {
		return "1 act"
	}
	return fmt.Sprintf("%d acts", n)
}
