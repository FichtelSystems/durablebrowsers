package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
)

const sessionArg = `"session": {"type": "string", "description": "Default: your current one."}`

// Every tool that reaches a page takes it (Registry.Call); the others are not given the tokens for it.
const waitArg = `"wait": {"type": "integer", "minimum": 0, "maximum": 45, "description": "Seconds to wait for a free browser, under your client's timeout. Default 20."}`

const openDeviceArg = `"device": {"type": "string", "description": "A device's size, by part of its name: iphone 15, ipad, desktop."}`

var base = []Tool{
	{
		Name:   "browser_open",
		Hidden: []string{"fork", "viewport"},
		Title:  "Open a browser",
		Description: "Your current browser session, or a new one deleted when it closes. Other tools open one: " +
			"call this for a profile (logins kept), a name, or to take over a session.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"profile": {"type": "string", "description": "Created when new."},
			"name": {"type": "string", "description": "Same name, same session."},
			"session": {"type": "string", "description": "Id of a session to take over."},
			"url": {"type": "string"},
			` + waitArg + `,
			"motion": {"enum": ["page", "reduced", "off"]},
			"light": {"description": "Leave out {images, media, fonts: true, block: [hosts]}"},
			` + openDeviceArg + `}}`),
		run: open,
	},
	{
		Name: "browser_navigate",
		// Pictures at times after the navigation began (early.go): a tester's, not shown for the budget.
		Hidden:      []string{"frames"},
		Title:       "Go to an address",
		Description: "Open an address and read the page. Answers with a snapshot: a line an element, [ref=eN] on what can be clicked or typed into.",
		Schema: json.RawMessage(`{"type": "object", "required": ["url"], "properties": {
			"url": {"type": "string", "description": "https:// is assumed."},
			` + sessionArg + `}}`),
		run: navigate,
	},
	{
		Name:        "browser_snapshot",
		Title:       "Read the page",
		Description: "The page as text with refs, frames included. Actions already answer with what changed: call this to read it all again or page on.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"mode": {"enum": ["full", "interactive"], "description": "full (default): text too. interactive: what can be operated, headings and landmarks."},
			"ref": {"type": "string", "description": "Only this element and what it holds, like a frame."},
			"offset": {"type": "integer", "description": "First line, when a snapshot said more follow."},
			"maxChars": {"type": "integer", "description": "Default 20000."},
			` + sessionArg + `}}`),
		ReadOnly: true,
		run:      snapshot,
	},
	{
		Name:        "browser_click",
		Title:       "Click",
		Description: "Click a ref, or x, y px into it. Answers with what changed, or the new page.",
		Schema: json.RawMessage(`{"type": "object", "required": ["ref"], "properties": {
			"ref": {"type": "string", "description": "From a snapshot, like e12."},
			"x": {"type": "number"}, "y": {"type": "number"},
			"button": {"enum": ["left", "right", "middle"]},
			"double": {"type": "boolean"},
			"modifiers": {"type": "array", "items": {"enum": ["Alt", "Control", "Meta", "Shift"]}},
			` + sessionArg + `}}`),
		run: click,
	},
	{
		Name:        "browser_type",
		Title:       "Type",
		Description: "Type text into the element with that ref. Answers with what changed on the page.",
		Schema: json.RawMessage(`{"type": "object", "required": ["ref", "text"], "properties": {
			"ref": {"type": "string", "description": "From a snapshot, like e12."},
			"text": {"type": "string"},
			"clear": {"type": "boolean", "description": "Replace what it holds."},
			"submit": {"type": "boolean", "description": "Press Enter afterwards."},
			` + sessionArg + `}}`),
		run: typeText,
	},
	{
		Name:        "browser_screenshot",
		Hidden:      []string{"clip"},
		Title:       "Take a picture",
		Description: "A picture of the page, for layout or images; act with browser_snapshot.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"fullPage": {"type": "boolean"},
			"ref": {"type": "string"},
			"id": {"type": "string"},
			"devices": {"type": "array", "maxItems": 6, "items": {"type": "string"}, "description": "One picture a device: [\"desktop\", \"iphone 15\"]."},
			` + sessionArg + `}}`),
		ReadOnly: true,
		run:      screenshot,
	},
	{
		Name:        "browser_viewport",
		Title:       "Change the page's size",
		Description: "Make the page a device's size or any size, for you and the owner alike. Without arguments it says the current size.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			` + deviceArgs + `,
			` + sessionArg + `}}`),
		run: viewport,
	},
	{
		Name:        "browser_close",
		Title:       "Close the browser",
		Description: "End the session. With keep, a session with a profile sleeps instead: open the profile to wake it. Its logins stay either way.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"keep": {"type": "boolean", "description": "Sleep instead of closing."},
			` + sessionArg + `}}`),
		run: closeSession,
	},
}

func writeSnapshot(out *strings.Builder, s page.Snapshot, o page.SnapshotOptions) {
	out.WriteString(s.Text)
	if s.More > 0 {
		fmt.Fprintf(out, "… %d more lines: browser_snapshot {\"offset\": %d", s.More, s.Next)
		if o.Mode != "" && o.Mode != page.ModeFull {
			fmt.Fprintf(out, ", \"mode\": %q", o.Mode)
		}
		if o.Ref != "" {
			fmt.Fprintf(out, ", \"ref\": %q", o.Ref)
		}
		if o.MaxChars != 0 {
			fmt.Fprintf(out, ", \"maxChars\": %d", o.MaxChars)
		}
		out.WriteString("}\n")
	}
}

func open(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Profile, Name, Session, URL, Motion string
		Light                               json.RawMessage
		Fork                                bool
		sizeArgs
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	var light settings.LightSet
	if len(a.Light) > 0 && string(a.Light) != "null" {
		var err error
		if light, err = settings.ParseLightSet(a.Light); err != nil {
			return nil, err
		}
	}
	// A device that fits several is answered before anything is opened.
	v, vname, answer, err := k.r.size(k.c, a.sizeArgs)
	if answer != nil || err != nil {
		return answer, err
	}
	address := ""
	if a.URL != "" {
		var err error
		if address, err = k.r.address(k.c.WorkspaceID, a.URL); err != nil {
			return nil, err
		}
		k.goesTo(address)
	}
	if a.Motion != "" {
		if err := page.CheckMotion(a.Motion); err != nil {
			return nil, err
		}
	}
	x, err := k.r.host.Open(ctx, host.OpenRequest{
		WorkspaceID: k.c.WorkspaceID, KeyID: k.c.KeyID, Client: k.c.Client, Agent: k.by.Agent, ProjectID: k.by.ProjectID,
		Session: a.Session, Name: a.Name, Profile: a.Profile, Fork: a.Fork,
	})
	if err != nil {
		return nil, err
	}
	// The session's own motion: its page gets it with the call below.
	if a.Motion != "" {
		if err := k.r.host.SetMotion(k.scope(), x.ID, a.Motion); err != nil {
			return nil, err
		}
	}
	if light.Set() {
		if err := k.r.host.SetLight(k.scope(), x.ID, light); err != nil {
			return nil, err
		}
	}
	kept := "no profile: its data is deleted when it closes"
	switch {
	case x.ProfileID != "":
		if p, err := k.r.store.Profile(x.ProfileID); err == nil {
			kept = fmt.Sprintf("profile %q: its logins are kept", p.Name)
		}
	case x.ForkOf != "":
		if p, err := k.r.store.Profile(x.ForkOf); err == nil {
			kept = fmt.Sprintf("a fork of profile %q: a copy of its logins, deleted when it closes; nothing goes back", p.Name)
		}
	}
	if a.Motion != "" {
		kept += " · motion " + a.Motion
	}
	if light.Set() {
		kept += " · light"
	}
	var notes []string
	if x.New {
		notes = append(notes, "new browser")
	}
	if !x.From.Zero() {
		notes = append(notes, "taken over from "+k.describe(x.From))
	}
	if x.Woke {
		notes = append(notes, woke(x.Slept, x.Unkept))
	}
	if x.Recycled != "" {
		notes = append(notes, x.Recycled)
	}
	if !x.Other.Zero() {
		notes = append(notes, k.alsoUsed(x.Other, x.Ago))
	}
	return k.on(ctx, x.ID, false, "browser_open", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		// The size first, so that the page loads at it.
		if v != nil {
			note, err := resize(ctx, p, *v, vname)
			if err != nil {
				return "", err
			}
			kept += " · " + note
		}
		if address == "" {
			return kept, nil
		}
		note, err := p.Navigate(ctx, address)
		if err != nil {
			return "", err
		}
		s, err := p.Snapshot(ctx, page.SnapshotOptions{})
		if err != nil {
			return "", err
		}
		writeSnapshot(out, s, page.SnapshotOptions{})
		if note != "" {
			kept += " · " + note
		}
		return kept, nil
	}, notes...)
}

func navigate(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		URL, Session string
		Frames       []int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	address, err := k.r.address(k.c.WorkspaceID, a.URL)
	if err != nil {
		return nil, err
	}
	if a.Frames != nil {
		if k.batch != nil {
			return nil, errors.New("frames are pictures, which a batch does not take: call browser_navigate on its own")
		}
		return k.navigateFrames(ctx, a.Session, address, a.Frames)
	}
	k.goesTo(address)
	return k.on(ctx, a.Session, true, "browser_navigate", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		note, err := p.Navigate(ctx, address)
		if err != nil {
			return "", err
		}
		s, err := p.Snapshot(ctx, page.SnapshotOptions{})
		if err != nil {
			return "", err
		}
		writeSnapshot(out, s, page.SnapshotOptions{})
		return note, nil
	})
}

func snapshot(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session, Mode, Ref string
		Offset, MaxChars   int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	o := page.SnapshotOptions{Mode: a.Mode, Ref: a.Ref, Offset: a.Offset, MaxChars: a.MaxChars}
	return k.on(ctx, a.Session, false, "browser_snapshot", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		s, err := p.Snapshot(ctx, o)
		if err != nil {
			return "", err
		}
		writeSnapshot(out, s, o)
		return "", nil
	})
}

func click(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Session, Button string
		Double               bool
		Modifiers            []string
		X, Y                 *float64
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	at, err := pointOf(a.X, a.Y)
	if err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, withRef("browser_click", a.Ref), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		desc, navigated, err := p.ClickWith(ctx, a.Ref, page.ClickOptions{Button: a.Button, Double: a.Double, Modifiers: a.Modifiers, At: at})
		if err != nil {
			return "", err
		}
		desc += atPoint(at)
		verb := "clicked "
		switch {
		case a.Double && a.Button != "" && a.Button != "left":
			verb = a.Button + "-double-clicked "
		case a.Double:
			verb = "double-clicked "
		case a.Button != "" && a.Button != "left":
			verb = a.Button + "-clicked "
		}
		note := verb + desc
		if len(a.Modifiers) > 0 {
			note += " with " + strings.Join(a.Modifiers, "+")
		}
		return acted(ctx, p, out, note, navigated)
	})
}

// typedMasked ends the note of a typing into a password field.
const typedMasked = " (a password: its value is masked from now on)"

func typeText(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Text, Session string
		Clear, Submit      bool
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, withRef("browser_type", a.Ref), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		desc, navigated, masked, err := p.TypeMasking(ctx, a.Ref, a.Text, a.Clear, a.Submit)
		if err != nil {
			return "", err
		}
		note := "typed into " + desc
		if a.Submit {
			note += " and pressed Enter"
		}
		if masked {
			note += typedMasked
		}
		return acted(ctx, p, out, note, navigated)
	})
}

// acted writes what an action changed and returns the note for the head line.
func acted(ctx context.Context, p *page.Page, out *strings.Builder, note string, navigated bool) (string, error) {
	if inBatch(ctx) {
		// What changed is told once, at the end of the batch.
		if navigated {
			note += " (navigated)"
		}
		return note, nil
	}
	changes, err := p.Changes(ctx)
	if err != nil {
		return "", err
	}
	writeSnapshot(out, changes, page.SnapshotOptions{})
	if navigated {
		note += " (navigated)"
	}
	return note, nil
}

func screenshot(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session, Ref, ID string
		FullPage         bool
		Devices          []string
		Clip             *page.Clip
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	switch {
	case a.ID != "":
		if a.Ref != "" || a.Clip != nil || a.FullPage || len(a.Devices) > 0 {
			return nil, errors.New("id takes no other argument: it gives back a picture as it was taken")
		}
		return k.givenShot(a.ID)
	case a.Ref != "" && (a.Clip != nil || a.FullPage || len(a.Devices) > 0):
		return nil, errors.New("ref is a picture of its element alone: it takes no clip, fullPage or devices")
	case a.Clip != nil && len(a.Devices) > 0:
		return nil, errors.New("clip takes no devices")
	}
	var looks []page.Look
	if len(a.Devices) > 0 {
		var answer *Result
		var err error
		if looks, answer, err = k.r.looks(k.c, a.Devices); answer != nil || err != nil {
			return answer, err
		}
	}
	var jpeg []byte
	res, err := k.on(ctx, a.Session, false, "browser_screenshot", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		var err error
		switch {
		case a.Ref != "":
			var desc string
			jpeg, desc, err = p.ElementShot(ctx, a.Ref)
			return desc, err
		case a.Clip != nil:
			jpeg, err = p.ClipShot(ctx, *a.Clip, a.FullPage)
			return "", err
		case looks == nil:
			jpeg, err = p.Screenshot(ctx, a.FullPage)
			return "", err
		}
		if jpeg, err = p.Looks(ctx, looks, a.FullPage); err != nil {
			return "", err
		}
		for _, l := range looks {
			fmt.Fprintf(out, "- %s\n", l.Label)
		}
		return fmt.Sprintf("%d sizes, the page is back at %dx%d", len(looks), p.Viewport().Width, p.Viewport().Height), nil
	})
	if err != nil {
		return nil, err
	}
	res.Image = jpeg
	res.Text += k.keepShot(jpeg)
	return res, nil
}

// keepShot keeps a picture the call answers with and says its id, for browser_screenshot {"id"} or the REST
// route to give it back; nothing when it could not be kept.
func (k *call) keepShot(jpeg []byte) string {
	id, err := k.r.host.KeepShot(k.scope(), k.session, jpeg)
	if err != nil {
		return ""
	}
	return "picture id " + id + "\n"
}

func (k *call) givenShot(id string) (*Result, error) {
	jpeg, sessionID, taken, err := k.r.host.Shot(k.scope(), id)
	if err != nil {
		return nil, err
	}
	k.session = sessionID
	return &Result{Text: fmt.Sprintf("picture id %s · taken %s ago\n", id, ago(time.Since(taken))), Image: jpeg}, nil
}

func closeSession(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session string
		Keep    bool
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	x, err := k.r.host.Use(ctx, host.UseRequest{WorkspaceID: k.c.WorkspaceID, By: k.by, Session: a.Session})
	if err != nil {
		return nil, err
	}
	k.session = x.ID
	k.r.host.Release(k.c.WorkspaceID, k.by, x.ID)
	if err := k.r.host.CloseBy(k.scope(), x.ID, a.Keep, "closed by "+k.c.String(), k.by); err != nil {
		return nil, err
	}
	if !a.Keep {
		k.r.arrivals.forget(x.ID)
	}
	text := x.ID + " · closed"
	if x.ProfileID != "" {
		name := ""
		if p, err := k.r.store.Profile(x.ProfileID); err == nil {
			name = p.Name
		}
		if a.Keep {
			text = fmt.Sprintf(`%s · sleeping: browser_open {"profile": %q} wakes it`, x.ID, name)
		} else {
			text += fmt.Sprintf(` · profile %q keeps its logins`, name)
		}
	}
	return &Result{Text: text + "\n"}, nil
}
