package store

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// MaxSites is how many sites CookieSites names.
const MaxSites = 100

// cookieQueryWait bounds the read of a cookie file.
const cookieQueryWait = 5 * time.Second

// CookieSites names the sites that hold cookies in a Chrome cookie file (`Default/Network/Cookies` of a profile folder).
func CookieSites(file string) ([]string, error) {
	if _, err := os.Stat(file); os.IsNotExist(err) {
		return []string{}, nil
	}
	slash := filepath.ToSlash(file)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash // a drive letter: file:///C:/…
	}
	u := &url.URL{Scheme: "file", Path: slash, RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), cookieQueryWait)
	defer cancel()
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT host_key FROM cookies`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	sites := []string{}
	for rows.Next() {
		var host string
		if err := rows.Scan(&host); err != nil {
			return nil, err
		}
		host = strings.TrimPrefix(host, ".")
		if host != "" && !seen[host] {
			seen[host] = true
			sites = append(sites, host)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(sites)
	if len(sites) > MaxSites {
		sites = sites[:MaxSites]
	}
	return sites, nil
}
