package host

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func (h *Host) downloadsOf(ctx context.Context, x *store.Session, rt *runtime) {
	dir := filepath.Join(h.cfg.DataDir, "sessions", x.ID, "downloads", store.NewID("", 8))
	if err := rt.tabs.EnableDownloads(ctx, dir); err != nil {
		if !ended(ctx) {
			h.cfg.Log.Error("give the browser its folder for downloads", "session", x.ID, "err", err)
		}
		_ = os.RemoveAll(dir)
		return
	}
	rt.downloads = dir
}

func (h *Host) dropDownloads(rt *runtime) {
	if rt.downloads == "" {
		return
	}
	go func() {
		deadline := time.Now().Add(h.cfg.RemoveWait)
		for os.RemoveAll(rt.downloads) != nil && time.Now().Before(deadline) {
			time.Sleep(removeEvery)
		}
		_ = os.Remove(filepath.Dir(rt.downloads))
	}()
}

// dropHeld removes a folder if there is one, with the retry in the background when it is held.
func (h *Host) dropHeld(dir string) {
	if _, err := os.Stat(dir); err != nil {
		return
	}
	if h.cfg.RemoveAll(dir) != nil {
		go h.removeHeld(dir)
	}
}

func (h *Host) permitted(ctx context.Context, x *store.Session, rt *runtime) {
	set := settings.Default()
	if ws, err := h.cfg.Store.Workspace(x.WorkspaceID); err == nil {
		set, _ = settings.Effective(ws.Settings)
	}
	key := strings.Join(set.Permissions, ",")
	if rt.permSet && rt.permKey == key {
		return
	}
	if err := page.SetPermissions(ctx, rt.browser.CDP(), rt.contextID, set.Permissions); err != nil {
		if !ended(ctx) {
			h.cfg.Log.Error("give the browser its permissions", "session", x.ID, "err", err)
		}
		return
	}
	rt.permSet, rt.permKey = true, key
}
