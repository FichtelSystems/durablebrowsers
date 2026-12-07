package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
)

const (
	maxApprovalWait    = 40 * time.Second
	maxApprovalAddress = 200
	maxApprovalWhat    = 160
)

var defaultApprovalWait = 20 * time.Second

// errApproval is what a call that an approval rule held ends with, whichever way: refused, not answered in
// time, or the session ended.
var errApproval = errors.New("held by an approval rule")

type approvalError struct{ msg string }

func (e approvalError) Error() string { return e.msg }
func (e approvalError) Unwrap() error { return errApproval }

// approvalWait is how long a call waits for the owner.
func (k *call) approvalWait(ctx context.Context) time.Duration {
	wait := defaultApprovalWait
	var a struct {
		Timeout *float64 `json:"timeout"`
	}
	if json.Unmarshal(k.args, &a) == nil && a.Timeout != nil && *a.Timeout > 0 {
		wait = max(wait, time.Duration(*a.Timeout*float64(time.Second)))
	}
	wait = min(wait, maxApprovalWait)
	if k.batch == nil && !k.started.IsZero() {
		wait -= time.Since(k.started)
	}
	if dl, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(dl))
	}
	return max(wait, 0)
}

// approvalActing says whether a call acts, as a rule's "*" reads it: the steps of a replay, and the calls
// that write what a page is signed in with.
func approvalActing(tool string, args json.RawMessage) bool {
	if actingStep(tool, args) {
		return true
	}
	var a struct{ Action string }
	_ = json.Unmarshal(args, &a)
	switch tool {
	case "browser_cookies":
		return a.Action == "set" || a.Action == "clear"
	case "browser_state":
		return a.Action == "import"
	}
	return false
}

func shownAddress(raw string) string {
	raw = address.Bare(raw)
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		raw = u.Scheme + "://" + u.Host + u.Path
	}
	return cutRunes(raw, maxApprovalAddress)
}

// approvalTarget is a place a call acts on besides its page. address is made by the tool itself
// (Registry.address for a navigation: trimmed, a scheme added), so that a rule is matched on what the browser
// is sent and never on what was typed. wide marks a place that reaches several pages (a cookie's domain and
// path, an origin's storage); nav an address the call navigates to.
type approvalTarget struct {
	address   string
	wide, nav bool
}

// goesTo says the call navigates to an address the tool resolved.
func (k *call) goesTo(address string) {
	k.targets = append(k.targets, approvalTarget{address: address, nav: true})
}

// goesToReach says the call writes the storage of an origin.
func (k *call) goesToReach(origin string) {
	k.targets = append(k.targets, approvalTarget{address: origin + "/", wide: true})
}

func (k *call) reaches(domain, path string, subdomains bool) {
	if path == "" {
		path = "/"
	}
	host := strings.TrimPrefix(domain, ".")
	k.targets = append(k.targets, approvalTarget{address: "https://" + host + path, wide: true})
	if subdomains && strings.HasPrefix(domain, ".") {
		k.targets = append(k.targets, approvalTarget{address: "https://x." + host + path, wide: true})
	}
}

func (k *call) reachesSite(site string) {
	host := site
	if strings.Contains(site, "://") {
		if u, err := url.Parse(site); err == nil {
			host = u.Hostname()
		}
	}
	host = strings.TrimPrefix(host, ".")
	for h := host; h != ""; {
		k.targets = append(k.targets, approvalTarget{address: "https://" + h + "/", wide: true})
		_, rest, ok := strings.Cut(h, ".")
		if !ok || !strings.Contains(rest, ".") {
			break
		}
		h = rest
	}
	k.targets = append(k.targets, approvalTarget{address: "https://x." + host + "/", wide: true})
}

func nonASCIIHost(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return true
	}
	h := u.Host
	for i := 0; i < len(h); i++ {
		if h[i] >= 0x80 || h[i] == '%' {
			return true
		}
	}
	return false
}

func (k *call) approvalWhat(ctx context.Context, p *page.Page, targets []approvalTarget) string {
	var parts []string
	reach := 0
	for _, t := range targets {
		if t.nav {
			s := "goes to " + shownAddress(t.address)
			if u, err := url.Parse(t.address); err == nil && u.RawQuery != "" {
				s += " (with a query)"
			}
			parts = append(parts, s)
		} else if reach < 3 {
			reach++
			parts = append(parts, "reaches "+shownAddress(t.address))
		}
	}
	rctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	for i, ref := range stepRefs(k.args) {
		if i == 2 {
			break
		}
		if e, err := p.Element(rctx, ref); err == nil && e.Line != "" {
			parts = append(parts, e.Line)
		}
	}
	return cutRunes(p.Scrub(strings.Join(parts, "; ")), maxApprovalWhat)
}

func (k *call) approve(ctx context.Context, sessionID string, p *page.Page, action string) error {
	// What the tool said it is about to reach is for this call only.
	targets := k.targets
	k.targets = nil
	if k.r.store == nil || k.c.WorkspaceID == "" {
		return nil
	}
	ws, err := k.r.store.Workspace(k.c.WorkspaceID)
	if err != nil {
		return approvalError{"the workspace's approval rules could not be read. Nothing was done"}
	}
	set, err := settings.Effective(ws.Settings)
	if err != nil {
		return approvalError{"the workspace's approval rules could not be read. Nothing was done"}
	}
	if len(set.Approvals) == 0 {
		return nil
	}
	tool, _, _ := strings.Cut(action, " ")
	rctx, cancel := context.WithTimeout(ctx, readTime)
	// The page's own address, unscrubbed: a secret that was filled and is a part of a host would otherwise turn
	// it into another one.
	current, err := p.SiteAddress(rctx)
	cancel()
	if err != nil {
		return approvalError{"the page's address could not be read, so the approval rules cannot be checked. Nothing was done"}
	}
	for _, t := range targets {
		if nonASCIIHost(t.address) {
			return approvalError{"write the host in ASCII (punycode, xn--…): approval rules match hosts as the browser sends them, and the browser maps other letters by rules the daemon does not have. Nothing was done"}
		}
	}
	acting := approvalActing(k.tool, k.args)
	rule, held := set.ApprovalFor(tool, acting, current)
	for _, t := range targets {
		if held {
			break
		}
		if t.wide {
			rule, held = set.ApprovalForReach(tool, acting, t.address)
		} else {
			rule, held = set.ApprovalFor(tool, acting, t.address)
		}
	}
	if !held {
		return nil
	}
	ictx, icancel := context.WithTimeout(ctx, readTime)
	shown, _, err := p.Info(ictx)
	icancel()
	if err != nil {
		shown = ""
	}
	wait := k.approvalWait(ctx)
	d, err := k.r.host.RequestApproval(ctx, k.scope(), sessionID,
		host.Approval{Tool: tool, Address: shownAddress(shown), Rule: rule.Pattern, What: k.approvalWhat(ctx, p, targets)}, k.by, wait)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	what := tool + " on " + shownAddress(shown)
	switch d.How {
	case host.ApprovalApproved:
		rctx, cancel := context.WithTimeout(ctx, readTime)
		now, err := p.SiteAddress(rctx)
		cancel()
		if err != nil || now != current {
			return approvalError{"the page changed while the call waited for approval. Nothing was done: call again to ask again"}
		}
		return nil
	case host.ApprovalRefused:
		why := "no reason given"
		if d.Reason != "" {
			why = "the owner's reason: " + d.Reason
		}
		return approvalError{fmt.Sprintf("the owner refused this call (%s; %s). Nothing was done: do not try it again unless the owner says to", what, why)}
	case host.ApprovalClosed:
		return approvalError{"the session ended while the call waited for the owner's approval. Nothing was done"}
	}
	return approvalError{fmt.Sprintf("this call waits for the owner's approval (rule %s) and the owner did not answer in %d s. Nothing was done: call again to ask again", rule.Pattern, int(wait.Round(time.Second).Seconds()))}
}
