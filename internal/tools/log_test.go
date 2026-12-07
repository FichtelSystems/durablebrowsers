package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// leaks are what no stored event may hold, whatever the input was.
var leaks = []string{"hunter2", "token=abc", "jsessionid", "1A2B", "pa/ss", "pa?ss", "pa#ss", "sig=x", "typed-by-hand"}

// hostile are addresses that try to get a secret into the log: in a login with a character an address is cut
// at, in a query, in a path parameter.
var hostile = []string{
	`https://dw:pa/ss@shop.test/`,
	`https://dw:pa?ss@x.test`,
	`https://dw:pa#ss@x.test`,
	`dw:hunter2@shop.test`,
	`shop.test/reset?token=abc&sig=x:y`,
	`https://shop.test/login;jsessionid=1A2B`,
	`https://shop.test:hunter2/`,
	`https://hunter2@/`,
	`javascript:hunter2`,
	"https://dw:hunter2@shop.test/\n",
}

func TestEventHoldsNoSecretOfAnAddress(t *testing.T) {
	r := &Registry{}
	for _, in := range hostile {
		// As an argument.
		args, _ := json.Marshal(map[string]any{"url": in, "ref": in, "text": "typed-by-hand", "mode": in, "name": in})
		// As a page's address after a call.
		ev := callEvent(Caller{}, store.Actor{}, "browser_navigate", args, &Result{Text: "x\n" + in, Address: in}, nil, "s_a", 1)
		_, err := r.address("", in)
		failed := callEvent(Caller{}, store.Actor{}, "browser_navigate", args, &Result{Text: fmt.Sprint(err), IsError: true}, err, "s_a", 1)
		echo := callEvent(Caller{}, store.Actor{}, "browser_click", args, &Result{Text: in, IsError: true}, errors.New(in), "s_a", 1)
		for _, e := range []store.Event{ev, failed, echo} {
			all := strings.Join([]string{e.Text, e.Args, e.Tool, e.Actor, e.Rule}, "\n")
			for _, secret := range leaks {
				if strings.Contains(all, secret) {
					t.Errorf("input %q: the event holds %q: %+v", in, secret, e)
				}
			}
		}
		if !echo.Failed || echo.Text != ReasonFailed {
			t.Errorf("an error that echoes input: %+v", echo)
		}
		if strings.ContainsAny(ev.Text+ev.Args, "\n\r") {
			t.Errorf("input %q: a line break in the event: %+v", in, ev)
		}
	}
}

// A title that repeats what an earlier call typed is not in the line of a later call: the line is the page's
// origin, never its title.
func TestEventHoldsNoTitleOrPath(t *testing.T) {
	later := callEvent(Caller{}, store.Actor{}, "browser_snapshot", json.RawMessage(`{}`),
		&Result{Text: "s_a · Welcome typed-by-hand · https://shop.test:8443/account/typed-by-hand?token=abc\nbody", Address: "https://shop.test:8443/account/typed-by-hand?token=abc"}, nil, "s_a", 1)
	if later.Text != "https://shop.test:8443" || later.Args != "" {
		t.Errorf("the later call: %+v", later)
	}
	if e := callEvent(Caller{}, store.Actor{}, "browser_screenshot", json.RawMessage(`{}`), &Result{Text: "t", Image: []byte{1}}, nil, "s_a", 1); e.Text != "picture" {
		t.Errorf("a picture: %+v", e)
	}
	// Nothing parses to nothing.
	for _, in := range []string{"", "about:blank", "shop.test/x", "https://:80/", "https://shop.test:bad/", "%zz", "https://dw:pa?ss@x.test"} {
		if e := callEvent(Caller{}, store.Actor{}, "browser_snapshot", nil, &Result{Text: "t", Address: in}, nil, "s_a", 1); e.Text != "" {
			t.Errorf("address %q is stored as %q", in, e.Text)
		}
	}
}

func TestArgsSummaryShowsOnlyWhatIsListed(t *testing.T) {
	for in, want := range map[string]string{
		`{"ref":"e1","text":"s3cret","clear":true,"submit":true,"session":"s_abcdef"}`: "clear=•••• ref=e1 session=s_abcdef submit=•••• text=••••",
		`{"url":"https://dw:tok@shop.test:8443/a?t=tok#tok"}`:                          "url=https://shop.test:8443",
		`{"url":"shop.test/a?t=tok"}`:                                                  "url=https://shop.test",
		`{"url":"localhost:3000/x"}`:                                                   "url=http://localhost:3000",
		`{"url":"192.168.1.5:8080/x"}`:                                                 "url=http://192.168.1.5:8080",
		`{"url":"dw:hunter2@shop.test"}`:                                               "url=https://shop.test",
		`{"url":"https://dw:pa/ss@shop.test/"}`:                                        "url=?",
		`{"url":"https://dw:pa?ss@x.test"}`:                                            "url=?",
		`{"url":"https://dw:pa#ss@x.test"}`:                                            "url=?",
		`{"url":5}`:                                                                    "url=?",
		`{"viewport":{"width":390,"height":844},"fullPage":true,"offset":3}`:           "fullPage=•••• offset=•••• viewport=••••",
		`{"profile":"gitlab","mode":"full","devices":["a","b"],"device":"iphone"}`:     "device=iphone devices=2 mode=full profile=gitlab",
		`{"ref":"hunter2","mode":"hunter2","session":"hunter2"}`:                       "mode=•••• ref=•••• session=••••",
		`{"password":"tok","fill":["tok"],"x":{"y":"tok"}}`:                            "fill=•••• password=•••• x=••••",
		`not json`: "",
	} {
		got := argsSummary(json.RawMessage(in))
		if got != want {
			t.Errorf("argsSummary(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestFailureReasonsAreAClosedSet(t *testing.T) {
	wrapped := func(err error) error { return fmt.Errorf("s_a · %w", err) }
	for want, errs := range map[string][]error{
		ReasonRefused:  {refusal{"x"}, wrapped(refusal{"x"})},
		ReasonTimedOut: {context.DeadlineExceeded, wrapped(context.DeadlineExceeded)},
		ReasonNotFound: {store.ErrNotFound, host.ErrNoBrowser},
		ReasonBusy:     {host.ErrBusy, wrapped(host.ErrBusy)},
		ReasonInUse:    {&host.InUseError{}},
		ReasonEnded:    {host.ErrClosed, host.ErrNotLive, host.ErrInterrupted, context.Canceled},
		ReasonFailed:   {errors.New("hunter2"), nil},
	} {
		for _, err := range errs {
			if got := failReason(err); got != want {
				t.Errorf("failReason(%v) = %q, want %q", err, got, want)
			}
		}
	}
}

// What the caller is told when an address is refused is the rule's own words, a closed set that never repeats
// what was typed: the real texts, for what comes before a colon.
func TestRefusalTextNamesOnlyAPlainScheme(t *testing.T) {
	r := &Registry{}
	for in, want := range map[string]string{
		"shop.test/reset?token=abc&sig=x:y": badScheme,
		"?token=abc:":                       badScheme,
		"a b:":                              badScheme,
		"file:///c:/x":                      refusable["file"],
		"javascript:alert(1)":               badScheme,
		"a/b://x":                           badScheme,
		"http://":                           "url is not an address",
	} {
		_, err := r.address("", in)
		if err == nil || err.Error() != want || !errors.Is(err, ErrRefused) {
			t.Errorf("address(%q) = %v, want %q", in, err, want)
		}
	}
}

func TestRemoteKeepsNoLoginWithAnyCharacter(t *testing.T) {
	for _, in := range []string{
		"https://dw:pa/ss@git.test:bad/team/x.git",
		"https://dw:pa?ss@git.test:bad/team/x.git",
		"https://dw:pa#ss@git.test:bad/team/x.git",
		"dw:pa/ss@git.test/team/x.git",
		"dw:pa?ss@git.test/team/x.git",
		"dw:pa#ss@git.test/team/x.git",
	} {
		got := Remote(in)
		if strings.Contains(got, "pa") && !strings.Contains(got, "team") || strings.ContainsAny(got, "@?#") || strings.Contains(got, "ss") && !strings.Contains(got, "git.test") {
			t.Errorf("Remote(%q) = %q", in, got)
		}
		if !strings.HasPrefix(got, "git.test") && !strings.HasPrefix(got, "https://git.test") {
			t.Errorf("Remote(%q) = %q keeps more than the host", in, got)
		}
		for _, secret := range []string{"pa/ss", "pa?ss", "pa#ss", "dw:"} {
			if strings.Contains(got, secret) {
				t.Errorf("Remote(%q) = %q keeps %q", in, got, secret)
			}
		}
	}
}
