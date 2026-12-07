package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	settingUpdateCheck = "updateCheck"

	// releaseURL is the newest release of the public GitHub repository.
	releaseURL = "https://api.github.com/repos/FichtelSystems/durablebrowsers/releases/latest"
	// releasePage is where a release's page is, once the tag is added.
	releasePage = "https://github.com/FichtelSystems/durablebrowsers/releases/tag/"

	updateFirstDelay = 30 * time.Second
	updateEvery      = 24 * time.Hour
	updateTimeout    = 15 * time.Second
	updateMaxBody    = 1 << 20
)

type latestJSON struct {
	Version   string `json:"version" doc:"the newer release, without its v: 1.4.0"`
	URL       string `json:"url" doc:"the release's page"`
	CheckedAt int64  `json:"checkedAt" doc:"when it was asked, unix milliseconds"`
}

type updateState struct {
	latest *latestJSON
	// The hooks of a test: the address asked, the first delay, the interval.
	url          string
	delay, every time.Duration
	wake         chan struct{}
}

// updateOn reports whether the owner turned the check on.
func (s *Server) updateOn() (bool, error) {
	v, ok, err := s.Store.DaemonSetting(settingUpdateCheck)
	return ok && v == "1", err
}

func (s *Server) newerRelease() *latestJSON {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.update.latest == nil {
		return nil
	}
	l := *s.update.latest
	return &l
}

// Off forgets what was found.
func (s *Server) setUpdateCheck(on bool) error {
	value := ""
	if on {
		value = "1"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	was, err := s.updateOn()
	if err != nil {
		return err
	}
	if err := s.Store.SetDaemonSetting(settingUpdateCheck, value); err != nil {
		return err
	}
	if !on {
		s.update.latest = nil
	}
	// Only a change from off to on asks at once.
	if on && !was && s.update.wake != nil {
		select {
		case s.update.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (s *Server) watchUpdates(ctx context.Context) {
	s.mu.Lock()
	wake, delay, every := s.update.wake, s.update.delay, s.update.every
	s.mu.Unlock()
	if delay == 0 {
		delay = updateFirstDelay
	}
	if every == 0 {
		every = updateEvery
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			// A wake that came with it is the same ask.
			select {
			case <-wake:
			default:
			}
		case <-wake:
			timer.Stop()
		}
		if on, err := s.updateOn(); err != nil {
			s.logError("read the update check setting", err)
		} else if on {
			s.checkUpdate(ctx)
		}
		timer.Reset(every)
	}
}

func (s *Server) checkUpdate(ctx context.Context) {
	s.mu.Lock()
	addr := s.update.url
	s.mu.Unlock()
	if addr == "" {
		addr = releaseURL
	}
	tag, page, err := fetchRelease(ctx, addr, s.Version)
	if err != nil {
		if ctx.Err() == nil && s.Log != nil {
			s.Log.Warn("the check for a newer release failed", "err", err)
		}
		return
	}
	// The setting may have been turned off while the answer was on its way.
	if on, err := s.updateOn(); err != nil || !on {
		return
	}
	var found *latestJSON
	if newer(tag, s.Version) {
		found = &latestJSON{Version: tag, URL: page, CheckedAt: time.Now().UnixMilli()}
	}
	s.mu.Lock()
	s.update.latest = found
	s.mu.Unlock()
	if found != nil && s.Log != nil {
		s.Log.Info("a newer release is out", "version", tag)
	}
}

func fetchRelease(ctx context.Context, addr, version string) (tag, page string, err error) {
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "durablebrowsers/"+version)
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}, CheckRedirect: onlyGitHubAPI}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", errors.New("the release address did not answer")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("the release address answered %d", resp.StatusCode)
	}
	var out struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, updateMaxBody)).Decode(&out); err != nil {
		return "", "", errors.New("the release answer is not JSON")
	}
	if out.Draft || out.Prerelease {
		return "", "", errors.New("the newest release is a draft or a prerelease")
	}
	tag, isTag := strings.CutPrefix(out.Tag, "v")
	if _, ok := parseVersion(tag); !isTag || !ok || strings.Contains(tag, "-") {
		return "", "", errors.New("the release has no vX.Y.Z tag")
	}
	// The page is built from the constant repository and the checked tag; the answer's own html_url is never
	// shown.
	return tag, releasePage + "v" + tag, nil
}

// onlyGitHubAPI lets a redirect go on only to https on api.github.com, as the release address itself is; the
// fake server of a test never redirects.
func onlyGitHubAPI(req *http.Request, via []*http.Request) error {
	if len(via) >= 3 || req.URL.Scheme != "https" || req.URL.Host != "api.github.com" {
		return http.ErrUseLastResponse
	}
	return nil
}

// parseVersion reads X.Y.Z, with an optional -suffix, after an optional v.
func parseVersion(v string) (n [3]int, ok bool) {
	v = strings.TrimPrefix(v, "v")
	core, _, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return n, false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 || p != strconv.Itoa(x) {
			return n, false
		}
		n[i] = x
	}
	return n, true
}

// A have that is not a version (dev, empty) is never behind.
func newer(release, have string) bool {
	r, ok := parseVersion(release)
	if !ok {
		return false
	}
	h, ok := parseVersion(have)
	if !ok {
		return false
	}
	if r != h {
		for i := range r {
			if r[i] != h[i] {
				return r[i] > h[i]
			}
		}
	}
	return strings.Contains(strings.TrimPrefix(have, "v"), "-")
}
