package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

var ErrNoPicture = errors.New("the session has no picture yet")

const maxPicture = 2 << 20

func (h *Host) picturePath(id string) string {
	return filepath.Join(h.cfg.DataDir, "sessions", id, "last.jpg")
}

// A picture that is too large is not kept. A picture taken without the session's turn (asked for while
// it is live) is written only while the session still has its runtime, and under h.mu: a close takes
// the runtime under that lock before it removes the folder, so it can never find the file written
// after its RemoveAll.
func (h *Host) keepPicture(id string, jpeg []byte, onlyLive bool) {
	if len(jpeg) == 0 || len(jpeg) > maxPicture {
		return
	}
	if onlyLive {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.live[id] == nil {
			return
		}
	}
	path := h.picturePath(id)
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, jpeg, 0o600) != nil {
		return
	}
	if os.Rename(tmp, path) != nil {
		_ = os.Remove(tmp)
	}
}

// A page that may show a secret gives none, and the older one stays.
func (h *Host) shoot(id string, p *page.Page, onlyLive bool) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), infoWait)
	defer cancel()
	b, err := p.Screenshot(ctx, false)
	if err != nil || len(b) == 0 {
		return nil, false
	}
	h.keepPicture(id, b, onlyLive)
	return b, true
}

func (h *Host) Picture(scope Scope, sessionID string) ([]byte, error) {
	x, err := h.Session(scope, sessionID)
	if err != nil {
		return nil, err
	}
	if t, err := h.tabsOf(x.ID); err == nil {
		if b, ok := h.shoot(x.ID, t.Selected(), true); ok {
			return b, nil
		}
	}
	b, err := os.ReadFile(h.picturePath(x.ID))
	if err != nil {
		return nil, ErrNoPicture
	}
	return b, nil
}
