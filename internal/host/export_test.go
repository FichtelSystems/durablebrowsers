package host

import (
	"os"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// ReadLight reads a light profile's file as the host does: its cookies and its sites. ok is false when
// it has none.
func ReadLight(h *Host, profileID string) (cookies []byte, sites []page.SiteData, ok bool, err error) {
	st, ok, err := h.readLight(profileID)
	return st.Cookies, st.siteData(), ok, err
}

func LookNow(h *Host) bool { return h.lookNow() }

func LightFile(h *Host, profileID string) string { return h.lightPath(profileID) }

const LightSaveEvery = lightSaveEvery

func SetForkCopied(f func(profileID string)) (undo func()) {
	forkCopied = f
	return func() { forkCopied = nil }
}

func SetMaxLightPlain(n int) (undo func()) {
	was := maxLightPlain
	maxLightPlain = n
	return func() { maxLightPlain = was }
}

func LightPrev(h *Host, profileID string) string {
	return h.profileDir(profileID) + string(os.PathSeparator) + lightPrev
}

func SetIdleChecked(f func()) (undo func()) {
	idleChecked = f
	return func() { idleChecked = nil }
}

func SetGoneSeen(f func()) (undo func()) {
	goneSeen = f
	return func() { goneSeen = nil }
}

func SetProfileWalked(f func(profileID string)) (undo func()) {
	profileWalked = f
	return func() { profileWalked = nil }
}

func SetCopying(f func(profileID string)) (undo func()) {
	copying = f
	return func() { copying = nil }
}

func SetOpenResolved(f func(sessionID string)) (undo func()) {
	openResolved = f
	return func() { openResolved = nil }
}

func (h *Host) SetRemoveAll(f func(path string) error) {
	if f == nil {
		f = os.RemoveAll
	}
	h.cfg.RemoveAll = f
}

func DataDir(h *Host) string { return h.cfg.DataDir }

func SetLineGranted(f func(sessionID string)) (undo func()) {
	lineGranted = f
	return func() { lineGranted = nil }
}
