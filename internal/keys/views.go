package keys

import (
	"errors"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const ViewPrefix = "dbv_"

const (
	ViewLife    = time.Hour
	ViewMinLife = time.Minute
	ViewMaxLife = 24 * time.Hour
)

const keepEndedViews = 24 * time.Hour

func MintView(st *store.Store, sessionID, keyID, loginID string, life time.Duration, now time.Time) (store.ViewToken, string, error) {
	life = min(max(life, ViewMinLife), ViewMaxLife)
	s, hash, err := secret()
	if err != nil {
		return store.ViewToken{}, "", err
	}
	at := now.UnixMilli()
	if err := st.PruneViewTokens(at - keepEndedViews.Milliseconds()); err != nil {
		return store.ViewToken{}, "", err
	}
	v := store.ViewToken{ID: store.NewID("v_", 8), SessionID: sessionID, KeyID: keyID, LoginID: loginID, Hash: hash, CreatedAt: at, EndsAt: at + life.Milliseconds()}
	if err := st.CreateViewToken(v); err != nil {
		return store.ViewToken{}, "", err
	}
	return v, ViewPrefix + strings.TrimPrefix(v.ID, "v_") + "_" + s, nil
}

func IsView(sent string) bool { return strings.HasPrefix(sent, ViewPrefix) }

func CheckView(st *store.Store, sent, sessionID string, now time.Time) (store.ViewToken, error) {
	id, secret, ok := split(sent, ViewPrefix)
	if !ok {
		return store.ViewToken{}, ErrInvalid
	}
	v, err := st.ViewToken("v_" + id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.ViewToken{}, ErrInvalid
		}
		return store.ViewToken{}, err
	}
	if !same(secret, v.Hash) {
		return store.ViewToken{}, ErrInvalid
	}
	return v, stillShows(st, v, sessionID, now)
}

func RecheckView(st *store.Store, id, sessionID string, now time.Time) error {
	v, err := st.ViewToken(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrInvalid
		}
		return err
	}
	return stillShows(st, v, sessionID, now)
}

func stillShows(st *store.Store, v store.ViewToken, sessionID string, now time.Time) error {
	if v.SessionID != sessionID || !v.Valid(now.UnixMilli()) {
		return ErrInvalid
	}
	x, err := st.Session(v.SessionID)
	if errors.Is(err, store.ErrNotFound) || err == nil && x.State == store.StateClosed {
		return ErrInvalid
	}
	if err != nil {
		return err
	}
	if v.KeyID != "" {
		k, err := st.Key(v.KeyID)
		if errors.Is(err, store.ErrNotFound) || err == nil && !k.Valid(now.UnixMilli()) {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
	}
	if v.LoginID != "" {
		l, err := st.Login(v.LoginID)
		if errors.Is(err, store.ErrNotFound) || err == nil && !l.Valid(now.UnixMilli()) {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
	}
	return nil
}
