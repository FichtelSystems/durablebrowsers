package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// secretTool types a secret the owner stored.
var secretTool = Tool{
	Name:  "browser_fill_secret",
	Title: "Fill a secret",
	Description: "Type a secret the owner stored (a password; with code: true its current one-time code) into a text field, by the secret's name. " +
		"You never see the value. Only on the secret's sites.",
	Schema: json.RawMessage(`{"type": "object", "required": ["ref", "secret"], "properties": {
		` + refArg + `,
		"secret": {"type": "string", "description": "The secret's name."},
		"code": {"type": "boolean", "description": "Type its current one-time code instead."},
		` + sessionArg + `}}`),
	Full: true,
	run:  fillSecret,
}

func init() { base = append(base, secretTool) }

func fillSecret(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Secret, Session string
		Code                 bool
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	box := k.r.Secrets
	if box == nil {
		return nil, errors.New("this daemon keeps no secrets")
	}
	if !secrets.ValidName(a.Secret) {
		return nil, errors.New("secret is not a secret's name: the owner lists them with durablebrowsers secret ls")
	}
	ws := k.c.WorkspaceID
	inf, err := box.Find(ws, a.Secret)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("no secret %s in this workspace: the owner stores one with durablebrowsers secret set (%w)", a.Secret, err)
	}
	if err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, withRef("browser_fill_secret", a.Ref), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		// The page's address first, so that a page of another site never makes the secret be unsealed; the field's
		// own frame is checked in the page, in the turn that types.
		addr, err := p.SiteAddress(ctx)
		if err != nil {
			return "", err
		}
		if why := secrets.Refused(inf.Sites, addr); why != "" {
			return "", refusal{"the secret was not filled: " + why + " (its sites: " + strings.Join(inf.Sites, ", ") + ")"}
		}
		give := func(ctx context.Context, f page.SecretField) (string, bool, error) {
			text, row, err := box.Text(ctx, ws, inf.Name, a.Code)
			if err != nil {
				return "", false, err
			}
			kind := row.Kind
			if a.Code {
				kind = page.SecretCode
			}
			why := secrets.Refused(row.Sites, addr)
			if why == "" {
				why = secrets.Refused(row.Sites, f.Origin)
			}
			if why == "" {
				why = page.FieldTakes(kind, f)
			}
			if why != "" {
				return "", false, &page.SecretRefused{Why: why}
			}
			return text, a.Code, nil
		}
		desc, err := p.FillSecret(ctx, a.Ref, give)
		var refused *page.SecretRefused
		if errors.As(err, &refused) {
			return "", refusal{refused.Error()}
		}
		var unsure *page.FillUnsure
		if errors.As(err, &unsure) {
			box.Used(ws, inf.Name) // it may have been typed: it counts as a fill
			return "", err
		}
		if err != nil {
			return "", err
		}
		box.Used(ws, inf.Name)
		note := "filled secret " + inf.Name + " into " + desc
		if a.Code {
			note = "filled the one-time code of " + inf.Name + " into " + desc
		}
		return acted(ctx, p, out, note, false)
	})
}

// scrubbed is an error whose words had a secret in them, with that taken out: it is still the error it was
// for errors.Is and errors.As.
type scrubbed struct {
	msg string
	err error
}

func (e scrubbed) Error() string { return e.msg }
func (e scrubbed) Unwrap() error { return e.err }

// scrubErr takes the values a session's tabs were given by a fill of a secret out of an error's words.
func scrubErr(p *page.Page, err error) error {
	if err == nil {
		return nil
	}
	if msg := p.Scrub(err.Error()); msg != err.Error() {
		return scrubbed{msg, err}
	}
	return err
}
