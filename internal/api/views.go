package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/web"
)

// settingEmbedOrigins is the daemon's setting of the origins whose pages may frame the embedded
// picture and open a live socket with a view token.
const settingEmbedOrigins = "embedOrigins"

const maxEmbedOrigins = 20

// The query member that carries a view token: `t` in the embed page's address, `view` on the live
// socket.
const (
	embedToken = "t"
	viewToken  = "view"
)

// embedderKey marks a request that the guard let through from another origin because it is a live
// socket with a view token: only that token may open it.
type embedderKey struct{}

func (s *Server) clock() host.Clock {
	if s.Clock != nil {
		return s.Clock
	}
	return host.SystemClock()
}

type viewJSON struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	KeyID     string `json:"keyId"`
	LoginID   string `json:"loginId"`
	CreatedAt int64  `json:"createdAt"`
	EndsAt    int64  `json:"endsAt"`
}

func viewOut(v store.ViewToken) viewJSON {
	return viewJSON{ID: v.ID, SessionID: v.SessionID, KeyID: v.KeyID, LoginID: v.LoginID, CreatedAt: v.CreatedAt, EndsAt: v.EndsAt}
}

// madeViewJSON is a new view link, its token shown this once.
type madeViewJSON struct {
	View  viewJSON `json:"view"`
	Token string   `json:"token"`
	Embed string   `json:"embed,omitempty" doc:"the embed page's address with the token, on the page's origin of this start of the daemon. The link ends at the daemon's next start, as this address does: make a new one then. Not on an address beyond loopback, where no page is served"`
}

type viewsJSON struct {
	Views []viewJSON `json:"views"`
}

type viewIn struct {
	For json.RawMessage `json:"for"`
}

// createView makes a view token of a session, for whoever may work on it: the owner, a key of its
// workspace, the app that manages that workspace.
func (s *Server) createView(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in viewIn
	if r.ContentLength != 0 && !body(w, r, &in) {
		return
	}
	life := keys.ViewLife
	if len(in.For) > 0 && string(in.For) != "null" {
		var d settings.Duration
		if err := json.Unmarshal(in.For, &d); err != nil || time.Duration(d) < keys.ViewMinLife || time.Duration(d) > keys.ViewMaxLife {
			failField(w, "for", "a time from "+settings.Duration(keys.ViewMinLife).String()+" to "+settings.Duration(keys.ViewMaxLife).String()+", as \"30m\"")
			return
		}
		life = time.Duration(d)
	}
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	v, value, err := keys.MintView(s.Store, x.ID, caller(r).key.ID, caller(r).login, life, s.clock().Now())
	if errors.Is(err, store.ErrSessionClosed) {
		fail(w, http.StatusGone, "closed", "the session is closed: a view link shows a session that is not")
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	out := madeViewJSON{View: viewOut(v), Token: value}
	if !onRemote(r) {
		// The embed page is on the page's origin, of loopback: beyond it there is none to name.
		out.Embed = s.ownOrigin(r) + "/embed/" + url.PathEscape(x.ID) + "?" + embedToken + "=" + url.QueryEscape(value)
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) listViews(w http.ResponseWriter, r *http.Request) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	list, err := s.Store.ViewTokens(x.ID, s.clock().Now().UnixMilli())
	if err != nil {
		failWith(w, err)
		return
	}
	out := []viewJSON{}
	for _, v := range list {
		out = append(out, viewOut(v))
	}
	writeJSON(w, http.StatusOK, viewsJSON{Views: out})
}

func (s *Server) revokeView(w http.ResponseWriter, r *http.Request) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	id := r.PathValue("view")
	if c := caller(r); c.viewer() {
		if v, err := s.Store.ViewToken(id); err != nil || v.SessionID != x.ID || v.KeyID != c.key.ID {
			fail(w, http.StatusNotFound, "not_found", "no such view link")
			return
		}
	}
	if err := s.Store.RevokeViewToken(x.ID, id, s.clock().Now().UnixMilli()); err != nil {
		failWith(w, err)
		return
	}
	s.endViewSockets(id)
	w.WriteHeader(http.StatusNoContent)
}

// The token in its address is checked here, so that a link that ended says so at once, and it reaches
// no log: nothing here logs a request, and the page sends no Referer.
func (s *Server) embed(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	origins, err := s.embedOrigins()
	if err != nil {
		s.logError("read the embed origins", err)
		origins = nil
	}
	h.Set("Content-Security-Policy", web.EmbedPolicy(origins))
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	_, err = keys.CheckView(s.Store, r.URL.Query().Get(embedToken), r.PathValue("id"), s.clock().Now())
	switch {
	case errors.Is(err, keys.ErrInvalid):
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(embedEnded))
		return
	case err != nil:
		s.logError("check a view token", err)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(embedFailed))
		return
	}
	page := s.Embed
	if len(page) == 0 {
		page = []byte(embedEnded)
	}
	_, _ = w.Write(page)
}

const (
	embedEnded  = `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>durablebrowsers</title><p>This view link has ended.</p>`
	embedFailed = `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>durablebrowsers</title><p>The daemon could not check this view link.</p>`
)

// viewSocketAuth lets a live socket open with a view token: the picture of the token's session, for as
// long as the token shows.
func (s *Server) viewSocketAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := keys.CheckView(s.Store, r.URL.Query().Get(viewToken), r.PathValue("id"), s.clock().Now())
		if errors.Is(err, keys.ErrInvalid) {
			fail(w, http.StatusUnauthorized, "unauthorized", "this view link has ended, or is of another session")
			return
		}
		if err != nil {
			s.logError("check a view token", err)
			fail(w, http.StatusInternalServerError, "failed", errCheck.Error())
			return
		}
		id := who{view: v}
		id.embedder, _ = r.Context().Value(embedderKey{}).(string)
		next(w, r.WithContext(context.WithValue(r.Context(), whoKey{}, id)))
	}
}

// viewSocket reports whether a request is what alone may come from an origin the owner allows to
// embed: a GET of the live socket of one session, its path exactly /api/v1/sessions/s_<id>/live as the
// daemon writes it (no encoded byte, no empty or dot segment, no other case), with one view token and
// nothing else: no Authorization, no ticket.
func viewSocket(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" || r.URL.RawPath != "" {
		return false
	}
	q := r.URL.Query()
	if len(q[viewToken]) != 1 || q.Get(viewToken) == "" || q.Has("ticket") {
		return false
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/sessions/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, "/live")
	return ok && sessionID(id)
}

func sessionID(id string) bool {
	rest, ok := strings.CutPrefix(id, "s_")
	if !ok || rest == "" {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if c := rest[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func (s *Server) embeds(o string) bool {
	list, err := s.embedOrigins()
	if err != nil {
		s.logError("read the embed origins", err)
		return false
	}
	return slices.Contains(list, o)
}

func (s *Server) embedOrigins() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.embedRead {
		return s.embedList, nil
	}
	raw, ok, err := s.Store.DaemonSetting(settingEmbedOrigins)
	if err != nil {
		return nil, err
	}
	var list []string
	if ok {
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			return nil, err
		}
	}
	s.embedList, s.embedRead = list, true
	return list, nil
}

type daemonPatch struct {
	EmbedOrigins []string        `json:"embedOrigins" doc:"origins whose pages may embed a view link; null: none"`
	UpdateCheck  *bool           `json:"updateCheck" doc:"whether the daemon asks once a day for a newer release; null: off"`
	WarmBrowser  *bool           `json:"warmBrowser" doc:"keep a shared browser ready, so a session without a profile opens without waiting for one to start; null: the default, true"`
	Page         json.RawMessage `json:"page" doc:"a merge patch of the page's settings: theme (dark, light), workspace (an id), layouts ({id: {kind, panes, focus, auto}}); null puts a member back, or all of it"`
}

func (s *Server) patchDaemon(w http.ResponseWriter, r *http.Request) {
	var in map[string]json.RawMessage
	if !body(w, r, &in) {
		return
	}
	for name := range in {
		if name != settingEmbedOrigins && name != settingUpdateCheck && name != settings.WarmBrowserName && name != settings.PageName {
			failField(w, name, "not a setting of the daemon")
			return
		}
	}
	check, setCheck := false, false
	if raw, ok := in[settingUpdateCheck]; ok {
		setCheck = true
		if string(raw) != "null" && json.Unmarshal(raw, &check) != nil {
			failField(w, settingUpdateCheck, "true or false")
			return
		}
	}
	warm, warmSet := settings.DefaultWarmBrowser, false
	if raw, ok := in[settings.WarmBrowserName]; ok {
		warmSet = true
		if string(raw) != "null" {
			if err := json.Unmarshal(raw, &warm); err != nil {
				failField(w, settings.WarmBrowserName, "true or false; null puts the default (true) back")
				return
			}
		}
	}
	pageValue, pageSet := "", false
	if raw, ok := in[settings.PageName]; ok {
		pageSet = true
		s.pageMu.Lock()
		defer s.pageMu.Unlock()
		old, set, err := s.Store.DaemonSetting(settings.PageName)
		if err != nil {
			failWith(w, err)
			return
		}
		if pageValue, err = settings.MergePage(old, set, raw); err != nil {
			field, msg, _ := strings.Cut(err.Error(), ": ")
			failField(w, field, msg)
			return
		}
	}
	if raw, ok := in[settingEmbedOrigins]; ok {
		var list []string
		if string(raw) != "null" {
			var given []string
			if err := json.Unmarshal(raw, &given); err != nil || len(given) > maxEmbedOrigins {
				failField(w, settingEmbedOrigins, "a list of at most "+strconv.Itoa(maxEmbedOrigins)+" origins")
				return
			}
			for i, o := range given {
				clean, ok := embedOrigin(o)
				if !ok {
					failField(w, settingEmbedOrigins+"."+strconv.Itoa(i), "an origin: http or https, a host and a port, as https://board.example:8443, and nothing else")
					return
				}
				if !slices.Contains(list, clean) {
					list = append(list, clean)
				}
			}
		}
		value := ""
		if len(list) > 0 {
			data, _ := json.Marshal(list)
			value = string(data)
		}
		s.mu.Lock()
		err := s.Store.SetDaemonSetting(settingEmbedOrigins, value)
		if err == nil {
			s.embedList, s.embedRead = list, true
			for holder, hs := range s.sockets {
				if !strings.HasPrefix(holder, "view:") {
					continue
				}
				for h := range hs {
					if h.origin != "" && !slices.Contains(list, h.origin) {
						h.end()
					}
				}
			}
		}
		s.mu.Unlock()
		if err != nil {
			failWith(w, err)
			return
		}
	}
	if setCheck {
		if err := s.setUpdateCheck(check); err != nil {
			failWith(w, err)
			return
		}
	}
	if pageSet {
		if err := s.Store.SetDaemonSetting(settings.PageName, pageValue); err != nil {
			failWith(w, err)
			return
		}
	}
	if warmSet {
		value := ""
		if string(in[settings.WarmBrowserName]) != "null" {
			value = strconv.FormatBool(warm)
		}
		s.warmMu.Lock()
		err := s.Store.SetDaemonSetting(settings.WarmBrowserName, value)
		if err == nil && s.Host != nil {
			s.Host.SetWarm(warm)
		}
		s.warmMu.Unlock()
		if err != nil {
			failWith(w, err)
			return
		}
	}
	s.daemon(w, r)
}

// An IPv6 address is refused: the host-source of CSP has no form for one, and a browser ignores it in
// frame-ancestors, so the owner would allow an origin that could never frame the page.
func embedOrigin(o string) (string, bool) {
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" || u.User != nil ||
		u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Host == "" {
		return "", false
	}
	name := strings.ToLower(u.Hostname())
	if name == "" {
		return "", false
	}
	if strings.ContainsAny(name, ":[]") {
		return "", false
	}
	labels := strings.Split(name, ".")
	if last := labels[len(labels)-1]; last != "" && strings.Trim(last, "0123456789") == "" {
		if ip := net.ParseIP(name); ip == nil || ip.To4() == nil || ip.String() != name {
			return "", false
		}
	} else {
		for _, part := range labels {
			if part == "" || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
				return "", false
			}
			for i := 0; i < len(part); i++ {
				c := part[i]
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
					return "", false
				}
			}
		}
	}
	out := u.Scheme + "://" + name
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return "", false
		}
		if !(u.Scheme == "http" && n == 80 || u.Scheme == "https" && n == 443) {
			out += ":" + p
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	return out, true
}

// viewHolder is what the sockets of a view token are counted under: its maker (a key, a login, or the
// owner's token) and its id, so that a revoke of either ends them.
func viewHolder(v store.ViewToken) string {
	maker := v.KeyID
	if maker == "" {
		maker = v.LoginID
	}
	if maker == "" {
		maker = "owner"
	}
	return "view:" + maker + ":" + v.ID
}

// holdView counts a socket of a view token until release is called: ended closes when the token is
// revoked or reaches its end, or the key that made it is revoked, the login that made it ends, or
// origin (the embedding origin it came from, "" for none) is taken off the owner's list.
func (s *Server) holdView(v store.ViewToken, origin string) (ended <-chan struct{}, release func(), err error) {
	h := &held{ended: make(chan struct{}), origin: origin, viewEnds: v.EndsAt}
	release = s.count(viewHolder(v), h)
	c := s.clock()
	if err := keys.RecheckView(s.Store, v.ID, v.SessionID, c.Now()); err != nil {
		release()
		if errors.Is(err, keys.ErrInvalid) {
			return nil, nil, errLoginEnded
		}
		return nil, nil, err
	}
	if origin != "" && !s.embeds(origin) {
		release()
		return nil, nil, errLoginEnded
	}
	// It ends with the token, or with the key that made it when that key's end comes first (retimeKey
	// moves it when the key's end changes).
	until := v.EndsAt
	if v.KeyID != "" {
		s.keyTimes.Lock()
		defer s.keyTimes.Unlock()
		k, err := s.Store.Key(v.KeyID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			release()
			return nil, nil, err
		}
		if err != nil || !k.Valid(c.Now().UnixMilli()) {
			release()
			return nil, nil, errLoginEnded
		}
		until = earliest(until, k.ExpiresAt)
	}
	s.mu.Lock()
	s.arm(h, until)
	s.mu.Unlock()
	return h.ended, release, nil
}

// endViewSockets ends every socket opened with a view token.
func (s *Server) endViewSockets(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for holder, hs := range s.sockets {
		if strings.HasPrefix(holder, "view:") && strings.HasSuffix(holder, ":"+id) {
			for h := range hs {
				h.end()
			}
		}
	}
}
