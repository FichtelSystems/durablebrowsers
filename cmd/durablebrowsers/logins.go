package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"text/tabwriter"
	"time"
)

const loginsUsage = "usage: durablebrowsers logins [end ID | end --all]"

// logins lists the owner's logins, or ends one or every one, over the owner's token like the other
// commands.
func logins(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("logins", flag.ExitOnError)
	var c common
	c.add(fs)
	all := fs.Bool("all", false, "with end: end every login")
	words, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	switch {
	case len(words) == 0 && !*all:
		return listLogins(c, stdout)
	case len(words) == 2 && words[0] == "end" && !*all:
		if err := ownerCall(c, http.MethodDelete, "/api/v1/owner/logins/"+url.PathEscape(words[1]), nil, nil); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Login %s ended: a page signed in with it is signed out.\n", words[1])
		return nil
	case len(words) == 1 && words[0] == "end" && *all:
		var out struct {
			Ended int `json:"ended"`
		}
		if err := ownerCall(c, http.MethodDelete, "/api/v1/owner/logins", nil, &out); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%d logins ended: every page is signed out. `durablebrowsers open` signs one in again.\n", out.Ended)
		return nil
	}
	return errors.New(loginsUsage)
}

func listLogins(c common, stdout io.Writer) error {
	var out struct {
		Logins []struct {
			ID         string `json:"id"`
			MadeBy     string `json:"madeBy"`
			CreatedAt  int64  `json:"createdAt"`
			LastUsedAt int64  `json:"lastUsedAt"`
			EndsAt     int64  `json:"endsAt"`
		} `json:"logins"`
	}
	if err := ownerCall(c, http.MethodGet, "/api/v1/owner/logins", nil, &out); err != nil {
		return err
	}
	if len(out.Logins) == 0 {
		fmt.Fprintln(stdout, "No login: no page is signed in.")
		return nil
	}
	day := func(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15:04") }
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tMADE BY\tMADE\tLAST USED\tENDS")
	for _, l := range out.Logins {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", l.ID, l.MadeBy, day(l.CreatedAt), day(l.LastUsedAt), day(l.EndsAt))
	}
	return tw.Flush()
}

func parseAnywhere(fs *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return words, nil
		}
		words = append(words, args[0])
		args = args[1:]
	}
}
