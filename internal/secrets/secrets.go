// Package secrets keeps a workspace's secrets for logins.
package secrets

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The limits of what a secret holds.
const (
	MaxSites = 20
	MaxValue = 4096
	MinValue = 4
)

// nameForm is a secret's name.
var nameForm = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,59}$`)

var (
	ErrNoValue = errors.New("this secret holds no value to type, only a seed of one-time codes: use code: true")
	ErrNoCode  = errors.New("this secret holds no seed of one-time codes: the owner adds one with durablebrowsers secret set NAME --code")
)

// Invalid is a field of a change that is not right, in words that never repeat its value.
type Invalid struct{ Field, Want string }

func (e *Invalid) Error() string { return e.Field + ": " + e.Want }

// payload is what the sealed bytes hold.
type payload struct {
	Value string `json:"v,omitempty"`
	Seed  []byte `json:"s,omitempty"`
}

// Info is a secret as a list shows it.
type Info struct {
	Name      string   `json:"name"`
	Sites     []string `json:"sites"`
	Kind      string   `json:"kind"`
	HasValue  bool     `json:"hasValue"`
	HasCode   bool     `json:"hasCode"`
	CreatedAt int64    `json:"createdAt"`
	UpdatedAt int64    `json:"updatedAt"`
	UsedAt    int64    `json:"usedAt"`
	Uses      int      `json:"uses"`
}

func info(x store.Secret) Info {
	sites := x.Sites
	if sites == nil {
		sites = []string{}
	}
	return Info{Name: x.Name, Sites: sites, Kind: x.Kind, HasValue: x.HasValue, HasCode: x.HasCode, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, UsedAt: x.UsedAt, Uses: x.Uses}
}

// Box is the secrets of every workspace, in the store, sealed by a Sealer.
type Box struct {
	st    *store.Store
	seal  Sealer
	Now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
}

// New is the box of a store's secrets.
func New(st *store.Store, s Sealer) *Box {
	return &Box{st: st, seal: s, Now: time.Now, sleep: sleepCtx}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (b *Box) Sealing() string { return b.seal.Name() }

// bind ties sealed bytes to one secret's row.
func bind(id string) []byte { return []byte("durablebrowsers secret\x00" + id) }

// Change is what a set changes.
type Change struct {
	Sites *[]string
	Value *string
	Seed  *string
	// Kind is "password" (the default for a new secret) or "text".
	Kind *string
}

// The kinds of a secret's value.
const (
	KindPassword = "password"
	KindText     = "text"
)

// ValidName reports whether a name is one a secret may have.
func ValidName(name string) bool { return nameForm.MatchString(name) }

// Set makes a secret or changes one, and says which it did.
func (b *Box) Set(workspaceID, name string, c Change) (Info, bool, error) {
	if !ValidName(name) {
		return Info{}, false, &Invalid{"name", "1 to 60 letters, digits, '.', '_' or '-', starting with a letter or digit"}
	}
	var sites []string
	if c.Sites != nil {
		var err error
		if sites, err = Sites(*c.Sites); err != nil {
			return Info{}, false, err
		}
	}
	if c.Value != nil {
		if err := checkValue(*c.Value); err != nil {
			return Info{}, false, err
		}
	}
	if c.Kind != nil && *c.Kind != KindPassword && *c.Kind != KindText {
		return Info{}, false, &Invalid{"kind", `"password" (a password field only) or "text" (a text or an e-mail field, for a username)`}
	}
	var seed []byte
	if c.Seed != nil && *c.Seed != "" {
		var err error
		if seed, err = parseSeed(*c.Seed); err != nil {
			return Info{}, false, &Invalid{"code", err.Error()}
		}
	}
	old, err := b.st.Secret(workspaceID, name)
	created := errors.Is(err, store.ErrNotFound)
	if err != nil && !created {
		return Info{}, false, err
	}
	var p payload
	if created {
		if c.Sites == nil {
			return Info{}, false, &Invalid{"sites", "a new secret needs the sites it may be filled on"}
		}
		old = store.Secret{ID: store.NewID("x_", 8), WorkspaceID: workspaceID, Name: name, Kind: KindPassword}
	} else {
		if p, err = b.open(old); err != nil {
			if c.Value == nil && c.Seed == nil {
				return Info{}, false, fmt.Errorf("the secret %s could not be unsealed here (sealed by another user, machine or key): give it a new value, or delete it first with durablebrowsers secret rm %s", name, name)
			}
			p = payload{}
		}
		if c.Sites == nil {
			sites = old.Sites
		}
	}
	if c.Kind != nil {
		old.Kind = *c.Kind
	}
	if c.Value != nil {
		p.Value = *c.Value
	}
	if c.Seed != nil {
		p.Seed = seed
	}
	if p.Value == "" && len(p.Seed) == 0 {
		return Info{}, false, &Invalid{"value", "a secret holds a value, a seed of one-time codes or both"}
	}
	plain, err := json.Marshal(p)
	if err != nil {
		return Info{}, false, err
	}
	sealed, err := b.seal.Seal(plain, bind(old.ID))
	clear(plain)
	if err != nil {
		return Info{}, false, fmt.Errorf("the secret could not be sealed: %w", err)
	}
	old.Sites, old.Seal, old.Sealed, old.HasValue, old.HasCode = sites, b.seal.Name(), sealed, p.Value != "", len(p.Seed) > 0
	var x store.Secret
	if created {
		x, err = b.st.CreateSecret(old)
	} else {
		x, err = b.st.UpdateSecret(old)
	}
	if err != nil {
		return Info{}, false, err
	}
	return info(x), created, nil
}

// Its words never repeat it.
func checkValue(v string) error {
	if v == "" {
		return nil // takes the value away
	}
	if utf8.RuneCountInString(v) < MinValue {
		return &Invalid{"value", fmt.Sprintf("at least %d characters", MinValue)}
	}
	if len(v) > MaxValue {
		return &Invalid{"value", fmt.Sprintf("at most %d bytes", MaxValue)}
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return &Invalid{"value", "no control characters (a line break, a tab): a secret is typed into one field"}
		}
	}
	return nil
}

func Sites(list []string) ([]string, error) {
	if len(list) == 0 || len(list) > MaxSites {
		return nil, &Invalid{"sites", fmt.Sprintf("1 to %d host patterns: \"example.com\", \"*.example.com\", \"example.com:8443\"", MaxSites)}
	}
	out := []string{}
	for i, s := range list {
		p, why := settings.ParseHostPattern(s)
		if why != "" {
			return nil, &Invalid{fmt.Sprintf("sites[%d]", i), why}
		}
		n := p.String()
		dup := false
		for _, o := range out {
			dup = dup || o == n
		}
		if !dup {
			out = append(out, n)
		}
	}
	return out, nil
}

// List is a workspace's secrets, by name.
func (b *Box) List(workspaceID string) ([]Info, error) {
	list, err := b.st.Secrets(workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]Info, len(list))
	for i, x := range list {
		out[i] = info(x)
	}
	return out, nil
}

// Find is one secret of a workspace, without its value.
func (b *Box) Find(workspaceID, name string) (Info, error) {
	x, err := b.st.Secret(workspaceID, name)
	if err != nil {
		return Info{}, err
	}
	return info(x), nil
}

// Delete deletes a workspace's secret.
func (b *Box) Delete(workspaceID, name string) error { return b.st.DeleteSecret(workspaceID, name) }

func (b *Box) open(x store.Secret) (payload, error) {
	if x.Seal != b.seal.Name() {
		return payload{}, errOpen
	}
	plain, err := b.seal.Open(x.Sealed, bind(x.ID))
	if err != nil {
		return payload{}, errOpen
	}
	var p payload
	err = json.Unmarshal(plain, &p)
	clear(plain)
	if err != nil {
		return payload{}, errOpen
	}
	return p, nil
}

// Text is what a fill of a secret types, and the secret it came from, read from one row.
func (b *Box) Text(ctx context.Context, workspaceID, name string, code bool) (string, Info, error) {
	x, err := b.st.Secret(workspaceID, name)
	if err != nil {
		return "", Info{}, err
	}
	p, err := b.open(x)
	if err != nil {
		return "", Info{}, err
	}
	var text string
	switch {
	case code && len(p.Seed) == 0:
		return "", Info{}, ErrNoCode
	case code:
		now := b.Now()
		if l := left(now); l < 2*time.Second {
			if err := b.sleep(ctx, l); err != nil {
				return "", Info{}, err
			}
			now = now.Add(l)
		}
		text = totpCode(p.Seed, now)
	case p.Value == "":
		return "", Info{}, ErrNoValue
	default:
		text = p.Value
	}
	return text, info(x), nil
}

// A secret that does not unseal here is passed by.
func (b *Box) Holds(workspaceID string, texts []string) (bool, error) {
	var want [][]byte
	for _, t := range texts {
		if t != "" {
			want = append(want, []byte(t))
		}
	}
	if len(want) == 0 {
		return false, nil
	}
	list, err := b.st.Secrets(workspaceID)
	if err != nil {
		return false, err
	}
	found := false
	for _, x := range list {
		p, err := b.open(x)
		if err != nil {
			continue
		}
		v := []byte(p.Value)
		for _, w := range want {
			if len(v) > 0 && subtle.ConstantTimeCompare(v, w) == 1 {
				found = true
			}
		}
		clear(v)
	}
	return found, nil
}

// A text secret (a user name) may be named in a note.
func (b *Box) Mentions(workspaceID, text string) (bool, error) {
	if text == "" {
		return false, nil
	}
	list, err := b.st.Secrets(workspaceID)
	if err != nil {
		return false, err
	}
	found := false
	for _, x := range list {
		if x.Kind != KindPassword {
			continue
		}
		p, err := b.open(x)
		if err != nil {
			continue
		}
		v := []byte(p.Value)
		if len(v) > 0 && bytes.Contains([]byte(text), v) {
			found = true
		}
		clear(v)
	}
	return found, nil
}

// Used counts a fill of a secret that went into a field.
func (b *Box) Used(workspaceID, name string) {
	if x, err := b.st.Secret(workspaceID, name); err == nil {
		_ = b.st.UseSecret(x.ID)
	}
}

const (
	whyScheme   = "a secret is filled only on https, or on http of this machine"
	whyNotSite  = "this page's site is not one of the secret's sites"
	whyUnread   = "the page's address could not be read"
	whyNoOrigin = "the field's frame has no origin a secret may go to (a sandboxed frame or a data: address)"
)

func Refused(sites []string, addr string) string {
	if addr == "" || addr == "null" {
		return whyNoOrigin
	}
	u, err := url.Parse(address.Bare(addr))
	if err != nil || u.Hostname() == "" {
		return whyUnread
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	switch strings.ToLower(u.Scheme) {
	case "https":
		if port == "" {
			port = "443"
		}
	case "http":
		if !thisMachine(host) {
			return whyScheme
		}
		if port == "" {
			port = "80"
		}
	default:
		return whyScheme
	}
	for _, s := range sites {
		if p, why := settings.ParseHostPattern(s); why == "" && p.Match(host, port) {
			return ""
		}
	}
	return whyNotSite
}

func thisMachine(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}
