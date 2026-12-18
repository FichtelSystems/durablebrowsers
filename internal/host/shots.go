package host

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A picture a tool answered with is kept in its session's folder (sessions/<id>/pictures), so that its id gives
// it back later, to whoever may see the session. The folder goes with the session: a picture never outlives it.

const (
	MaxShots      = 50
	MaxShotBytes  = 8 << 20
	maxShotsBytes = 64 << 20
	ShotAge       = 24 * time.Hour
)

var ErrNoShot = errors.New("no such picture: a session keeps its last 50 for a day, and they end with it")

// ShotID is a picture's id: its session's and its number in the session, s_7fk2mq-p4.
func ShotID(sessionID string, n int) string { return sessionID + "-p" + strconv.Itoa(n) }

func parseShotID(id string) (sessionID string, n int, ok bool) {
	i := strings.LastIndex(id, "-p")
	if i <= 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(id[i+2:])
	if err != nil || n <= 0 || strconv.Itoa(n) != id[i+2:] {
		return "", 0, false
	}
	return id[:i], n, true
}

func (h *Host) shotsDir(sessionID string) string {
	return filepath.Join(h.cfg.DataDir, "sessions", sessionID, "pictures")
}

type shotFile struct {
	n    int
	size int64
	at   time.Time
}

// shotFiles are the pictures kept of a session, the oldest first.
func shotFiles(dir string) []shotFile {
	entries, _ := os.ReadDir(dir)
	var out []shotFile
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".jpg")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(name)
		info, ierr := e.Info()
		if err != nil || ierr != nil {
			continue
		}
		out = append(out, shotFile{n: n, size: info.Size(), at: info.ModTime()})
	}
	slices.SortFunc(out, func(a, b shotFile) int { return a.n - b.n })
	return out
}

// KeepShot keeps a picture of a session and answers its id. Only while the session has its runtime, and
// under h.mu: a close takes the runtime under that lock before it removes the session's folder.
func (h *Host) KeepShot(scope Scope, sessionID string, jpeg []byte) (string, error) {
	if err := h.reach(scope, sessionID); err != nil {
		return "", err
	}
	if len(jpeg) == 0 {
		return "", errors.New("an empty picture is not kept")
	}
	if len(jpeg) > MaxShotBytes {
		return "", errors.New("the picture is over 8 MB and was not kept")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.live[sessionID] == nil {
		return "", ErrNoSession
	}
	dir := h.shotsDir(sessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// The number goes on from the last one given, also when every picture before was dropped: an id never
	// names a second picture.
	last, _ := os.ReadFile(filepath.Join(dir, "last"))
	n, _ := strconv.Atoi(strings.TrimSpace(string(last)))
	n++
	if err := os.WriteFile(filepath.Join(dir, "last"), []byte(strconv.Itoa(n)), 0o600); err != nil {
		return "", err
	}
	path := filepath.Join(dir, strconv.Itoa(n)+".jpg")
	if err := os.WriteFile(path+".tmp", jpeg, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		_ = os.Remove(path + ".tmp")
		return "", err
	}
	h.pruneShots(dir)
	return ShotID(sessionID, n), nil
}

// pruneShots drops what is past the age, then the oldest until the count and the bytes fit.
func (h *Host) pruneShots(dir string) {
	files := shotFiles(dir)
	var total int64
	for _, f := range files {
		total += f.size
	}
	// A file's time is the system's, so the age is too.
	now := time.Now()
	for len(files) > 0 && (len(files) > MaxShots || total > maxShotsBytes || now.Sub(files[0].at) > ShotAge) {
		_ = os.Remove(filepath.Join(dir, strconv.Itoa(files[0].n)+".jpg"))
		total -= files[0].size
		files = files[1:]
	}
}

// Shot is a kept picture, if the scope reaches its session; ErrNoShot otherwise, as for one that is gone.
func (h *Host) Shot(scope Scope, id string) (jpeg []byte, sessionID string, taken time.Time, err error) {
	sessionID, n, ok := parseShotID(id)
	if !ok {
		return nil, "", time.Time{}, ErrNoShot
	}
	if _, err := h.Session(scope, sessionID); err != nil {
		if errors.Is(err, ErrNoSession) {
			err = ErrNoShot
		}
		return nil, "", time.Time{}, err
	}
	path := filepath.Join(h.shotsDir(sessionID), strconv.Itoa(n)+".jpg")
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) > ShotAge {
		return nil, "", time.Time{}, ErrNoShot
	}
	if jpeg, err = os.ReadFile(path); err != nil {
		return nil, "", time.Time{}, ErrNoShot
	}
	return jpeg, sessionID, info.ModTime(), nil
}
