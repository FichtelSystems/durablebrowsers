package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// What the activity log keeps of a call is structure and nothing a page or a caller wrote: the tool, which
// arguments it was given (a value only for the few that are a ref, a mode or a name), the page's origin after
// the call or a reason from a closed set, the answer's size and the time.

const masked = "••••"

const (
	ReasonRefused  = "refused"   // an address the daemon does not open
	ReasonTimedOut = "timed out" // a call or a page that did not answer
	ReasonNotFound = "not found" // a session or a browser that is not there
	ReasonBusy     = "busy"      // no browser free to use
	ReasonInUse    = "in use"    // the session is used by another
	ReasonEnded    = "ended"     // the session closed or slept, or the call was cancelled
	ReasonFailed   = "failed"    // anything else
)

// ErrRefused marks an address the daemon will not open: a scheme it does not serve, something that is not an
// address, or its own address.
var ErrRefused = errors.New("address refused")

// refusal is an error the caller reads in words, which also is ErrRefused.
type refusal struct{ msg string }

func (e refusal) Error() string        { return e.msg }
func (e refusal) Is(target error) bool { return target == ErrRefused }

// failReason is the reason of the closed set for an error.
func failReason(err error) string {
	var inUse *host.InUseError
	switch {
	case err == nil:
		return ReasonFailed
	case errors.Is(err, ErrRefused):
		return ReasonRefused
	case errors.Is(err, context.DeadlineExceeded):
		return ReasonTimedOut
	case errors.Is(err, store.ErrNotFound), errors.Is(err, host.ErrNoBrowser):
		return ReasonNotFound
	case errors.Is(err, host.ErrBusy), errors.Is(err, host.ErrOwnerControl):
		return ReasonBusy
	case errors.As(err, &inUse):
		return ReasonInUse
	case errors.Is(err, host.ErrClosed), errors.Is(err, host.ErrNotLive), errors.Is(err, host.ErrInterrupted), errors.Is(err, context.Canceled):
		return ReasonEnded
	}
	return ReasonFailed
}

// origin reduces an address to scheme://host[:port].
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme == "" || u.Hostname() == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + u.Host
}

var label = regexp.MustCompile(`^[A-Za-z0-9 _.-]{1,80}$`)

var shown = map[string]*regexp.Regexp{
	"ref":     regexp.MustCompile(`^(t[0-9]{1,4})?e[0-9]{1,9}$`),
	"session": regexp.MustCompile(`^s_[a-z0-9]{1,16}$`),
	"mode":    regexp.MustCompile(`^(interactive|full)$`),
	"action":  regexp.MustCompile(`^(get|set|clear|export|import|list|open|select|close|show|run|save)$`),
	"tab":     regexp.MustCompile(`^t[0-9]{1,3}$`),
	"level":   regexp.MustCompile(`^(debug|log|info|warn|error)$`),
	"profile": label, "name": label, "device": label,
}

const maxArg = 80

// Only the listed keys show a value; devices show as a count, an address as its origin, or `url=?`; every
// other key, of any type, shows by its name as `key=••••`.
func argsSummary(args json.RawMessage) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, key := range keys {
		raw := m[key]
		var s string
		isString := json.Unmarshal(raw, &s) == nil
		switch re, listed := shown[key]; {
		case key == "url":
			if !isString {
				parts = append(parts, "url=?")
				continue
			}
			if !strings.Contains(s, "://") {
				name, _, _ := strings.Cut(s, "/")
				if at := strings.LastIndex(name, "@"); at >= 0 {
					name = name[at+1:]
				}
				s = defaultScheme(strings.SplitN(name, ":", 2)[0]) + s
			}
			if o := origin(s); o != "" {
				parts = append(parts, "url="+o)
			} else {
				parts = append(parts, "url=?")
			}
		case key == "devices":
			var devs []json.RawMessage
			if json.Unmarshal(raw, &devs) == nil {
				parts = append(parts, "devices="+strconv.Itoa(len(devs)))
			} else {
				parts = append(parts, "devices="+masked)
			}
		case listed && isString && s != "" && re.MatchString(s):
			parts = append(parts, key+"="+clip(s, maxArg))
		case listed && isString && s == "":
			// Empty says nothing.
		default:
			parts = append(parts, key+"="+masked)
		}
	}
	return strings.Join(parts, " ")
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func callEvent(c Caller, by store.Actor, name string, args json.RawMessage, res *Result, err error, session string, millis int64) store.Event {
	text := ""
	switch {
	case res.IsError:
		text = failReason(err)
	case res.Address != "":
		text = origin(res.Address)
	case res.Image != nil || len(res.Images) > 0:
		text = "picture"
	}
	return store.Event{
		WorkspaceID: c.WorkspaceID, SessionID: session, Kind: store.EventCall, Actor: c.String(),
		KeyID: c.KeyID, Client: c.Client, ProjectID: by.ProjectID, Agent: by.Agent,
		Tool: name, Args: argsSummary(args), Text: text, Millis: millis,
		Size: answerSize(res), Failed: res.IsError,
	}
}

// answerSize is what an answer weighs: its text and its pictures.
func answerSize(res *Result) int64 {
	n := len(res.Text) + len(res.Image)
	for _, img := range res.Images {
		n += len(img)
	}
	return int64(n)
}
