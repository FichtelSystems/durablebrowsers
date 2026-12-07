package tools

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// A pack is data, never code: a file of packs/ in the form of a saved workflow, each step a tool call as an
// agent makes it, run by the same runner as a saved one, held to the same rules (the caller's tool set, the
// address and approval rules, a secret filled by its name).

const PackFormat = "durablebrowsers-pack"

const (
	maxPackWorkflows = 20
	maxPackTitle     = 80
	maxPackAbout     = 300
)

//go:embed packs/*.json
var packFiles embed.FS

type Pack struct {
	Format string `json:"format" doc:"durablebrowsers-pack"`
	// ID names the pack: small letters, digits and '-'.
	ID string `json:"id" doc:"the pack's name: small letters, digits and '-'"`
	// Version moves on with each change of its workflows.
	Version int    `json:"version" doc:"moves on with every change of its workflows"`
	Title   string `json:"title"`
	About   string `json:"about"`
	// Site is the one site its workflows act on, as WorkflowSite writes it.
	Site      string         `json:"site" doc:"the host its workflows act on: en.wikipedia.org"`
	Workflows []PackWorkflow `json:"workflows"`
}

type PackWorkflow struct {
	Name   string          `json:"name"`
	About  string          `json:"about,omitempty"`
	Params []WorkflowParam `json:"params"`
	Steps  []WorkflowStep  `json:"steps"`
}

var packID = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

func ValidPackID(id string) bool { return packID.MatchString(id) }

func CheckPack(p Pack) error {
	switch {
	case p.Format != PackFormat:
		return invalid("format", "%s", PackFormat)
	case !ValidPackID(p.ID):
		return invalid("id", "1 to 40 small letters, digits or '-', starting and ending with a letter or digit")
	case p.Version < 1:
		return invalid("version", "a whole number from 1")
	case p.Title == "" || utf8.RuneCountInString(p.Title) > maxPackTitle || strings.ContainsAny(p.Title, "\r\n"):
		return invalid("title", "one line of 1 to %d characters", maxPackTitle)
	case utf8.RuneCountInString(p.About) > maxPackAbout || strings.ContainsAny(p.About, "\r\n"):
		return invalid("about", "one line of at most %d characters", maxPackAbout)
	case len(p.Workflows) == 0 || len(p.Workflows) > maxPackWorkflows:
		return invalid("workflows", "1 to %d workflows", maxPackWorkflows)
	}
	if err := ValidSite(p.Site); err != nil {
		return err
	}
	names := map[string]bool{}
	for i, w := range p.Workflows {
		f := fmt.Sprintf("workflows.%d", i)
		if err := ValidWorkflowName(w.Name); err != nil {
			return invalid(f+".name", "%s", err.(*WorkflowInvalid).Want)
		}
		if names[strings.ToLower(w.Name)] {
			return invalid(f+".name", "%q is there twice", w.Name)
		}
		names[strings.ToLower(w.Name)] = true
		if utf8.RuneCountInString(w.About) > maxParamAbout || strings.ContainsAny(w.About, "\r\n") {
			return invalid(f+".about", "one line of at most %d characters", maxParamAbout)
		}
		if err := CheckWorkflow(w.Params, w.Steps); err != nil {
			inv := err.(*WorkflowInvalid)
			return invalid(f+"."+inv.Field, "%s", inv.Want)
		}
		for j, st := range w.Steps {
			sf := fmt.Sprintf("%s.steps.%d", f, j)
			switch {
			case st.Secret != "":
				return invalid(sf+".secret", "a pack names no secret: take a parameter of kind secret")
			case st.Tool == "browser_navigate" && st.Value != "" && WorkflowSite(st.Value) != p.Site:
				return invalid(sf+".value", "an address on %s, the pack's site", p.Site)
			case st.Expect != nil && st.Expect.URL != "" && WorkflowSite(st.Expect.URL) != p.Site:
				return invalid(sf+".expect.url", "an address on %s, the pack's site", p.Site)
			}
		}
	}
	return nil
}

// readPacks reads and checks the packs of fsys, by id.
func readPacks(fsys fs.FS) ([]Pack, error) {
	files, err := fs.Glob(fsys, "packs/*.json")
	if err != nil {
		return nil, err
	}
	var out []Pack
	for _, name := range files {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		var p Pack
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if err := CheckPack(p); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if name != "packs/"+p.ID+".json" {
			return nil, fmt.Errorf("%s: the file of pack %q is packs/%s.json", name, p.ID, p.ID)
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Pack) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

var shipped, shippedErr = readPacks(packFiles)

func ShippedPacks() ([]Pack, error) { return shipped, shippedErr }

func (r *Registry) Packs() []Pack { return r.packs }

func (r *Registry) Pack(id string) (Pack, bool) {
	i := slices.IndexFunc(r.packs, func(p Pack) bool { return p.ID == id })
	if i < 0 {
		return Pack{}, false
	}
	return r.packs[i], true
}

func (r *Registry) packsOn(workspaceID, site string) ([]Pack, error) {
	if len(r.packs) == 0 {
		return nil, nil
	}
	off, err := r.store.PacksOff(workspaceID)
	if err != nil {
		return nil, err
	}
	var out []Pack
	for _, p := range r.packs {
		if !off[p.ID] && (site == "" || p.Site == site) {
			out = append(out, p)
		}
	}
	return out, nil
}
