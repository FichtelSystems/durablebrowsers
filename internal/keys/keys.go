// Package keys makes and checks API keys, the owner's logins and the owner's token.
package keys

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const Prefix = "dbk_"

const LoginLife = 30 * 24 * time.Hour

const keepEnded = 30 * 24 * time.Hour

const (
	MadeByPage   = "page"
	MadeByWindow = "window"
)

var ErrInvalid = errors.New("invalid key")

const touchEvery = time.Minute

func secret() (string, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	s := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(s))
	return s, sum[:], nil
}

// split takes "<prefix><id>_<secret>" apart.
func split(sent, prefix string) (id, secret string, ok bool) {
	rest, ok := strings.CutPrefix(sent, prefix)
	if !ok {
		return "", "", false
	}
	id, secret, ok = strings.Cut(rest, "_")
	return id, secret, ok && id != "" && secret != ""
}

// IDOf is the id of the key a client sends, without checking it.
func IDOf(sent string) (string, bool) {
	id, _, ok := split(strings.TrimSpace(sent), Prefix)
	if !ok {
		return "", false
	}
	return "k_" + id, true
}

func same(secret string, hash []byte) bool {
	sum := sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare(sum[:], hash) == 1
}

// The returned secret is the whole key as the client sends it.
func Mint(st *store.Store, workspaceID, name, tools string) (store.Key, string, error) {
	return mint(store.Key{Kind: store.KeyWorkspace, WorkspaceID: workspaceID, Name: name, Tools: tools}, st.CreateKey)
}

func MintManaged(st *store.Store, app, workspaceID, name, tools string) (store.Key, string, error) {
	return mint(store.Key{Kind: store.KeyWorkspace, WorkspaceID: workspaceID, Name: name, Tools: tools},
		func(k store.Key) error { return st.CreateManagedKey(k, app) })
}

func MintApp(st *store.Store, name, limits, tools string) (store.Key, string, error) {
	return MintAppKey(st, store.Key{Name: name, Limits: limits, Tools: tools})
}

func MintAppKey(st *store.Store, k store.Key) (store.Key, string, error) {
	k.Kind, k.WorkspaceID, k.Role = store.KeyApp, "", store.RoleControl
	return mint(k, st.CreateKey)
}

func MintKey(st *store.Store, app string, k store.Key) (store.Key, string, error) {
	k.Kind = store.KeyWorkspace
	if app == "" {
		return mint(k, st.CreateKey)
	}
	return mint(k, func(k store.Key) error { return st.CreateManagedKey(k, app) })
}

// How long the secret a rotation replaced keeps working.
const (
	RotateGrace    = time.Hour
	RotateMaxGrace = 7 * 24 * time.Hour
)

// Rotate gives a key a new secret.
func Rotate(st *store.Store, id string, grace time.Duration, now time.Time) (store.Key, string, error) {
	s, hash, err := secret()
	if err != nil {
		return store.Key{}, "", err
	}
	until := int64(0)
	if grace = min(grace, RotateMaxGrace); grace > 0 {
		until = now.Add(grace).UnixMilli()
	}
	k, err := st.RotateKey(id, hash, until)
	if err != nil {
		return store.Key{}, "", err
	}
	return k, Prefix + strings.TrimPrefix(k.ID, "k_") + "_" + s, nil
}

func mint(k store.Key, create func(store.Key) error) (store.Key, string, error) {
	s, hash, err := secret()
	if err != nil {
		return store.Key{}, "", err
	}
	k.ID, k.Hash, k.CreatedAt = store.NewID("k_", 8), hash, store.Now()
	if k.Limits == "" {
		k.Limits = "{}"
	}
	if k.Role == "" {
		k.Role = store.RoleControl
	}
	if err := create(k); err != nil {
		return store.Key{}, "", err
	}
	return k, Prefix + strings.TrimPrefix(k.ID, "k_") + "_" + s, nil
}

func Check(st *store.Store, sent string) (store.Key, error) {
	c, err := CheckAt(st, sent, time.Now())
	return c.Key, err
}

// Checked is a key a client sent and which of its secrets it was.
type Checked struct {
	Key    store.Key
	Secret []byte
}

func CheckAt(st *store.Store, sent string, now time.Time) (Checked, error) {
	id, secret, ok := split(sent, Prefix)
	if !ok {
		return Checked{}, ErrInvalid
	}
	k, err := st.Key("k_" + id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Checked{}, ErrInvalid
		}
		return Checked{}, err
	}
	at := now.UnixMilli()
	if k.PrevHash != nil && at >= k.PrevUntil {
		// The secret a rotation kept is over its grace.
		if err := st.ForgetPrevSecret(k.ID, k.PrevUntil); err != nil {
			return Checked{}, err
		}
		k.PrevHash, k.PrevUntil = nil, 0
	}
	var used []byte
	switch {
	case !k.Valid(at):
		return Checked{}, ErrInvalid
	case same(secret, k.Hash):
		used = k.Hash
	case k.PrevHash != nil && same(secret, k.PrevHash):
		used = k.PrevHash
	default:
		return Checked{}, ErrInvalid
	}
	_ = st.TouchKey(k.ID, store.Now())
	return Checked{Key: k, Secret: used}, nil
}

func Accepts(k store.Key, secret []byte, now time.Time) (until int64, ok bool) {
	at := now.UnixMilli()
	if !k.Valid(at) || len(secret) == 0 {
		return 0, false
	}
	until = k.ExpiresAt
	switch {
	case subtle.ConstantTimeCompare(secret, k.Hash) == 1:
	case k.PrevHash != nil && at < k.PrevUntil && subtle.ConstantTimeCompare(secret, k.PrevHash) == 1:
		if until == 0 || k.PrevUntil < until {
			until = k.PrevUntil
		}
	default:
		return 0, false
	}
	return until, true
}

type Owner struct {
	token string
	made  bool
}

func LoadOwner(dir string) (*Owner, error) {
	path := filepath.Join(dir, "owner.token")
	data, err := os.ReadFile(path)
	if err == nil && len(strings.TrimSpace(string(data))) >= 32 {
		return &Owner{token: strings.TrimSpace(string(data))}, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(raw)
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("owner token: %w", err)
	}
	return &Owner{token: token, made: true}, nil
}

// Made reports whether LoadOwner made the token, because there was none.
func (o *Owner) Made() bool { return o.made }

func (o *Owner) Token() string { return o.token }

const proofDomain = "durablebrowsers health proof v1\x00"

func ValidChallenge(c string) bool {
	if len(c) < 32 || len(c) > 128 {
		return false
	}
	for i := 0; i < len(c); i++ {
		ch := c[i]
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}

// HMAC-SHA256 under the token of proofDomain and the challenge, never of the bare challenge.
func Prove(token, challenge string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte(proofDomain + challenge))
	return hex.EncodeToString(m.Sum(nil))
}

func (o *Owner) Prove(challenge string) string { return Prove(o.token, challenge) }

func (o *Owner) IsToken(sent string) bool {
	return subtle.ConstantTimeCompare([]byte(sent), []byte(o.token)) == 1
}
