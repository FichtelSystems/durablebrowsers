// Package settings is a workspace's settings.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/devices"
)

type Workspace struct {
	Limits       Limits    `json:"limits"`
	Retention    Retention `json:"retention"`
	RecycleAfter Duration  `json:"recycleAfter"`
	Device       string    `json:"device"`
	Motion       string    `json:"motion"`
	Light        Light     `json:"light"`
	Recording    string    `json:"recording"`
	// AllowSchemes are the schemes of Refusable a session may open besides http and https.
	AllowSchemes []string    `json:"allowSchemes"`
	Devices      []OwnDevice `json:"devices"`
	// The daemon's data folder is never one of them.
	UploadFolders []string       `json:"uploadFolders"`
	Permissions   []string       `json:"permissions"`
	Webhooks      Webhooks       `json:"webhooks"`
	Addresses     Addresses      `json:"addresses"`
	Approvals     []ApprovalRule `json:"approvals"`
}

type Addresses struct {
	AllowedHosts []string `json:"allowedHosts"`
	// BlockedHosts are hosts a session never reaches.
	BlockedHosts []string `json:"blockedHosts"`
	// It never allows the daemon's own address nor a cloud's metadata address, and with it on the allowed list still holds.
	AllowPrivate bool `json:"allowPrivate"`
}

type Webhooks struct {
	// Never to the daemon itself.
	AllowPrivate bool `json:"allowPrivate"`
}

type OwnDevice struct {
	Name      string  `json:"name"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Scale     float64 `json:"scale,omitempty"`
	Touch     bool    `json:"touch,omitempty"`
	UserAgent string  `json:"userAgent,omitempty"`
}

func (w Workspace) OwnDevices() []devices.Device {
	out := make([]devices.Device, 0, len(w.Devices))
	for _, d := range w.Devices {
		out = append(out, devices.Device{Name: d.Name, Kind: devices.Own, Width: d.Width, Height: d.Height, Scale: d.Scale, Touch: d.Touch, Mobile: d.Touch, UserAgent: d.UserAgent})
	}
	return out
}

// Refusable are the schemes a session opens only where its workspace allows them.
var Refusable = []string{"file", "chrome", "devtools"}

// Allows reports whether a session of the workspace may open addresses of a scheme of Refusable.
func (w Workspace) Allows(scheme string) bool {
	for _, s := range w.AllowSchemes {
		if strings.EqualFold(s, scheme) {
			return true
		}
	}
	return false
}

func (w Workspace) StartDevice() devices.Device {
	if d := devices.Find(w.Device, w.OwnDevices()...).Device; d != nil {
		return *d
	}
	return devices.Default
}

type Limits struct {
	MaxSessions int `json:"maxSessions"`
	MaxLive     int `json:"maxLive"`
	// EvictAfterIdle is how long a session must be idle before it may be put to sleep to make room for another.
	EvictAfterIdle   Duration `json:"evictAfterIdle"`
	CurrentFor       Duration `json:"currentFor"`
	MemoryBudget     Size     `json:"memoryBudget"`
	MaxSessionMemory Size     `json:"maxSessionMemory"`
}

type Retention struct {
	IdleHibernate      Duration `json:"idleHibernate"`
	HibernatedClose    Duration `json:"hibernatedClose"`
	ClosedDelete       Duration `json:"closedDelete"`
	ProfileUnusedTrash Duration `json:"profileUnusedTrash"`
	TrashPurge         Duration `json:"trashPurge"`
	DownloadsDelete    Duration `json:"downloadsDelete"`
	ReplayDelete       Duration `json:"replayDelete"`
	ProfileCacheTrim   Size     `json:"profileCacheTrim"`
	DiskQuota          Size     `json:"diskQuota"`
}

const (
	MotionPage    = "page"
	MotionReduced = "reduced"
	MotionOff     = "off"
)

// OwnerOnly are the settings only the owner may change, by their path in a patch.
var OwnerOnly = []string{"allowSchemes", "retention.diskQuota", "uploadFolders", "permissions", "webhooks.allowPrivate",
	"addresses.allowedHosts", "addresses.blockedHosts", "addresses.allowPrivate", "approvals"}

func OwnerOnlyIn(patch json.RawMessage, stored string) string {
	var p, s map[string]json.RawMessage
	_ = json.Unmarshal([]byte(stored), &s)
	if isNull(patch) {
		p = s
	} else if json.Unmarshal(patch, &p) != nil {
		return ""
	}
	for _, path := range OwnerOnly {
		if touches(p, s, strings.Split(path, ".")) {
			return "settings." + path
		}
	}
	return ""
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

func touches(patch, stored map[string]json.RawMessage, path []string) bool {
	v, ok := patch[path[0]]
	if !ok {
		return false
	}
	if len(path) == 1 {
		return true
	}
	var sub map[string]json.RawMessage
	_ = json.Unmarshal(stored[path[0]], &sub)
	if isNull(v) {
		return touches(sub, sub, path[1:]) // reset: whatever is stored below
	}
	var next map[string]json.RawMessage
	if json.Unmarshal(v, &next) != nil {
		return false
	}
	return touches(next, sub, path[1:])
}

const day = 24 * time.Hour

func Default() Workspace {
	return Workspace{
		Limits: Limits{
			EvictAfterIdle: Duration(2 * time.Minute),
			CurrentFor:     Duration(30 * time.Minute),
		},
		Retention: Retention{
			IdleHibernate:    Duration(10 * time.Minute),
			HibernatedClose:  Duration(7 * day),
			ClosedDelete:     Duration(30 * day),
			TrashPurge:       Duration(7 * day),
			DownloadsDelete:  Duration(7 * day),
			ReplayDelete:     Duration(14 * day),
			ProfileCacheTrim: 500 * MB,
		},
		RecycleAfter:  Duration(12 * time.Hour),
		Device:        "desktop",
		Motion:        MotionPage,
		Light:         Light{Block: []string{}},
		Recording:     RecordingStills,
		AllowSchemes:  []string{},
		Devices:       []OwnDevice{},
		UploadFolders: []string{},
		Permissions:   []string{},
		Addresses:     Addresses{AllowedHosts: []string{}, BlockedHosts: []string{}, AllowPrivate: true},
		Approvals:     []ApprovalRule{},
	}
}

type Error struct {
	Field string // "limits.maxLive"
	Want  string // "a whole number from 0 to 1000"
}

func (e *Error) Error() string { return e.Field + ": " + e.Want }

// A stored setting that this binary does not take (one a later rule refuses, one that went away) is its default.
func Effective(stored string) (Workspace, error) {
	w := Default()
	if strings.TrimSpace(stored) == "" {
		return w, nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stored), &raw); err != nil {
		return w, fmt.Errorf("settings: the stored settings are not an object: %w", err)
	}
	_ = apply(reflect.ValueOf(&w).Elem(), raw, "", lenient)
	if devices.Find(w.Device, w.OwnDevices()...).Device == nil {
		w.Device = Default().Device
	}
	return w, nil
}

// A wrong patch is an *Error and changes nothing.
func Patch(stored string, patch []byte) (next string, w Workspace, err error) {
	set := map[string]any{}
	if strings.TrimSpace(stored) != "" {
		if err := decode([]byte(stored), &set); err != nil {
			return "", Workspace{}, fmt.Errorf("settings: the stored settings are not an object: %w", err)
		}
	}
	var change any
	if err := decode(patch, &change); err != nil {
		return "", Workspace{}, &Error{Field: "settings", Want: "an object"}
	}
	switch c := change.(type) {
	case nil:
		set = map[string]any{}
	case map[string]any:
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(patch, &raw); err != nil {
			return "", Workspace{}, &Error{Field: "settings", Want: "an object"}
		}
		scratch := Default()
		if err := apply(reflect.ValueOf(&scratch).Elem(), raw, "", patching); err != nil {
			return "", Workspace{}, err
		}
		merge(set, c)
	default:
		return "", Workspace{}, &Error{Field: "settings", Want: "an object"}
	}
	data, err := json.Marshal(set)
	if err != nil {
		return "", Workspace{}, err
	}
	if w, err = Effective(string(data)); err != nil {
		return "", Workspace{}, err
	}
	members, _ := change.(map[string]any)
	_, device := members["device"]
	_, own := members["devices"]
	var named struct {
		Device *string `json:"device"`
	}
	_ = json.Unmarshal(data, &named)
	if (device || own) && named.Device != nil && devices.Find(*named.Device, w.OwnDevices()...).Device == nil {
		return "", Workspace{}, &Error{Field: "device", Want: `one device of the catalogue or of "devices", by its name: "desktop", "iphone 15", "acer extensa 15 1920x1080"`}
	}
	return string(data), w, nil
}

func decode(data []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(into); err != nil {
		return err
	}
	if d.More() {
		return errors.New("more than one value")
	}
	return nil
}

func merge(dst, patch map[string]any) {
	for k, v := range patch {
		switch pv := v.(type) {
		case nil:
			delete(dst, k)
		case map[string]any:
			sub, ok := dst[k].(map[string]any)
			if !ok {
				sub = map[string]any{}
			}
			merge(sub, pv)
			if len(sub) == 0 {
				delete(dst, k)
			} else {
				dst[k] = sub
			}
		default:
			dst[k] = v
		}
	}
}

type mode int

const (
	patching mode = iota
	lenient
)

func apply(dst reflect.Value, raw map[string]json.RawMessage, path string, m mode) error {
	names := make([]string, 0, len(raw))
	for k := range raw {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		field := k
		if path != "" {
			field = path + "." + k
		}
		v, ok := member(dst, k)
		var err error
		switch {
		case !ok:
			err = &Error{Field: field, Want: "no such setting"}
		case m == patching && string(bytes.TrimSpace(raw[k])) == "null":
		case v.Kind() == reflect.Struct:
			var sub map[string]json.RawMessage
			if json.Unmarshal(raw[k], &sub) != nil || sub == nil {
				err = &Error{Field: field, Want: "an object"}
			} else {
				err = apply(v, sub, field, m)
			}
		default:
			err = leaf(v, raw[k], field, m)
		}
		if err != nil && m != lenient {
			return err
		}
	}
	return nil
}

func member(v reflect.Value, name string) (reflect.Value, bool) {
	t := v.Type()
	for i := range t.NumField() {
		if tag, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ","); tag == name {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

var (
	durationType = reflect.TypeFor[Duration]()
	sizeType     = reflect.TypeFor[Size]()
)

func leaf(v reflect.Value, raw json.RawMessage, field string, m mode) error {
	switch {
	case v.Type() == durationType:
		var d Duration
		if err := json.Unmarshal(raw, &d); err != nil {
			return &Error{Field: field, Want: `a time such as "90s", "10m", "12h", "7d", or "never"`}
		}
		v.Set(reflect.ValueOf(d))
	case v.Type() == sizeType:
		var s Size
		if err := json.Unmarshal(raw, &s); err != nil {
			return &Error{Field: field, Want: `a size such as "500MB", "2GB", or "none"`}
		}
		v.Set(reflect.ValueOf(s))
	case v.Kind() == reflect.Bool:
		var b bool
		if json.Unmarshal(raw, &b) != nil || string(bytes.TrimSpace(raw)) == "null" {
			return &Error{Field: field, Want: "true or false"}
		}
		v.SetBool(b)
	case v.Kind() == reflect.Int:
		var value any
		want := &Error{Field: field, Want: "a whole number from 0 to 1000"}
		if decode(raw, &value) != nil {
			return want
		}
		n, ok := value.(json.Number)
		if !ok {
			return want
		}
		i, err := strconv.Atoi(n.String())
		if err != nil || i < 0 || i > 1000 {
			return want
		}
		v.SetInt(int64(i))
	case field == "motion":
		var s string
		if json.Unmarshal(raw, &s) != nil || !validMotion(s) {
			return &Error{Field: field, Want: `"page", "reduced" or "off"`}
		}
		v.SetString(s)
	case field == "recording":
		var s string
		if json.Unmarshal(raw, &s) != nil || !validRecording(s) {
			return &Error{Field: field, Want: `"stills", "clips" or "everything"`}
		}
		v.SetString(s)
	case v.Kind() == reflect.String:
		var s string
		if json.Unmarshal(raw, &s) != nil || strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > 60 {
			return &Error{Field: field, Want: "a name of 1 to 60 characters"}
		}
		v.SetString(strings.TrimSpace(s))
	case field == "uploadFolders":
		list, err := uploadFolders(raw, field, m)
		if err != nil {
			return err
		}
		v.Set(reflect.ValueOf(list))
	case field == "permissions":
		list, err := permissionList(raw, field, m)
		if err != nil {
			return err
		}
		v.Set(reflect.ValueOf(list))
	case field == "addresses.allowedHosts" || field == "addresses.blockedHosts" || field == "light.block":
		list, err := hostList(raw, field, m)
		if err != nil {
			return err
		}
		v.Set(reflect.ValueOf(list))
	case v.Type() == reflect.TypeFor[[]ApprovalRule]():
		list, err := approvalRules(raw, field, m)
		if err != nil {
			return err
		}
		v.Set(reflect.ValueOf(list))
	case v.Type() == reflect.TypeFor[[]OwnDevice]():
		list, err := ownDevices(raw, field)
		if err != nil {
			return err
		}
		v.Set(reflect.ValueOf(list))
	case v.Kind() == reflect.Slice:
		var list []string
		want := &Error{Field: field, Want: `a list of the schemes "file", "chrome" and "devtools", such as ["file"], in small letters, without "://"`}
		if json.Unmarshal(raw, &list) != nil || list == nil {
			return want
		}
		kept := []string{}
		for _, s := range list {
			switch {
			case slices.Contains(Refusable, s) && !slices.Contains(kept, s):
				kept = append(kept, s)
			case m != lenient:
				return want
			}
		}
		v.Set(reflect.ValueOf(kept))
	default:
		return &Error{Field: field, Want: "no such setting"}
	}
	return nil
}

var Permissions = []string{"camera", "microphone", "geolocation", "notifications", "clipboard", "midi", "sensors"}

func permissionList(raw json.RawMessage, field string, m mode) ([]string, error) {
	want := &Error{Field: field, Want: `a list of "` + strings.Join(Permissions, `", "`) + `", such as ["geolocation"]`}
	var list []string
	if json.Unmarshal(raw, &list) != nil || list == nil {
		return nil, want
	}
	given := map[string]bool{}
	for _, name := range list {
		switch {
		case slices.Contains(Permissions, name):
			given[name] = true
		case m != lenient:
			return nil, want
		}
	}
	kept := []string{}
	for _, name := range Permissions {
		if given[name] {
			kept = append(kept, name)
		}
	}
	return kept, nil
}

const maxUploadFolders = 20

// A network path is refused.
func uploadFolders(raw json.RawMessage, field string, m mode) ([]string, error) {
	want := &Error{Field: field, Want: fmt.Sprintf(`a list of at most %d absolute folders of this machine, such as ["C:\\Users\\me\\uploads"]`, maxUploadFolders)}
	var list []string
	if json.Unmarshal(raw, &list) != nil || list == nil || len(list) > maxUploadFolders {
		return nil, want
	}
	kept := []string{}
	for _, dir := range list {
		dir = strings.TrimSpace(dir)
		ok := dir != "" && !strings.HasPrefix(dir, `\\`) && !strings.HasPrefix(dir, "//") &&
			filepath.IsAbs(dir) && utf8.RuneCountInString(dir) <= 400 && !strings.ContainsFunc(dir, unicode.IsControl)
		clean := filepath.Clean(dir)
		switch {
		case ok && !slices.Contains(kept, clean):
			kept = append(kept, clean)
		case !ok && m != lenient:
			return nil, want
		}
	}
	return kept, nil
}

func ownDevices(raw json.RawMessage, field string) ([]OwnDevice, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var list []OwnDevice
	if d.Decode(&list) != nil || list == nil || len(list) > 50 {
		return nil, &Error{Field: field, Want: `a list of at most 50 devices such as [{"name": "kiosk", "width": 1080, "height": 1920, "scale": 1, "touch": true}]`}
	}
	seen := map[string]bool{}
	for i, dev := range list {
		at := fmt.Sprintf("%s[%d]", field, i)
		name := devices.Key(dev.Name)
		switch {
		case name == "" || utf8.RuneCountInString(dev.Name) > 60:
			return nil, &Error{Field: at + ".name", Want: "a name of 1 to 60 characters, with a letter or a digit"}
		case seen[name]:
			return nil, &Error{Field: at + ".name", Want: "a name no other device of the list has"}
		case strings.ContainsFunc(dev.UserAgent, unicode.IsControl):
			return nil, &Error{Field: at + ".userAgent", Want: "one line of text"}
		case devices.Validate(devices.Device{Width: dev.Width, Height: dev.Height, Scale: dev.Scale}) != "":
			return nil, &Error{Field: at, Want: devices.Validate(devices.Device{Width: dev.Width, Height: dev.Height, Scale: dev.Scale})}
		case len(dev.UserAgent) > 500:
			return nil, &Error{Field: at + ".userAgent", Want: "at most 500 characters"}
		}
		seen[name] = true
		list[i].Name = strings.TrimSpace(dev.Name)
		if list[i].Scale == 0 {
			list[i].Scale = 1
		}
	}
	return list, nil
}

type Duration time.Duration

var durationText = regexp.MustCompile(`^([1-9][0-9]{0,5})(s|m|h|d)$`)

// MarshalJSON writes "never" or the largest whole unit.
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.String())
}

func (d Duration) String() string {
	t := time.Duration(d)
	switch {
	case t <= 0:
		return "never"
	case t%day == 0:
		return fmt.Sprintf("%dd", t/day)
	case t%time.Hour == 0:
		return fmt.Sprintf("%dh", t/time.Hour)
	case t%time.Minute == 0:
		return fmt.Sprintf("%dm", t/time.Minute)
	}
	return fmt.Sprintf("%ds", (t+time.Second-1)/time.Second)
}

// UnmarshalJSON reads "never" or a whole number with s, m, h or d.
func (d *Duration) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if s == "never" {
		*d = 0
		return nil
	}
	m := durationText.FindStringSubmatch(s)
	if m == nil {
		return fmt.Errorf("not a time: %q", s)
	}
	n, _ := strconv.Atoi(m[1])
	unit := map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": day}[m[2]]
	if t := time.Duration(n) * unit; t <= 10*365*day {
		*d = Duration(t)
		return nil
	}
	return fmt.Errorf("longer than ten years: %q", s)
}

// Never reports whether the rule never acts.
func (d Duration) Never() bool { return d <= 0 }

type Size int64

const (
	KB Size = 1 << (10 * (iota + 1))
	MB
	GB
	TB
)

var sizeText = regexp.MustCompile(`^([1-9][0-9]{0,5})(KB|MB|GB|TB)$`)

func (s Size) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.String())
}

func (s Size) String() string {
	if s <= 0 {
		return "none"
	}
	for _, u := range []struct {
		size Size
		name string
	}{{TB, "TB"}, {GB, "GB"}, {MB, "MB"}} {
		if s%u.size == 0 {
			return fmt.Sprintf("%d%s", s/u.size, u.name)
		}
	}
	return fmt.Sprintf("%dKB", (s+KB-1)/KB)
}

func (s *Size) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	if text == "none" {
		*s = 0
		return nil
	}
	m := sizeText.FindStringSubmatch(text)
	if m == nil {
		return fmt.Errorf("not a size: %q", text)
	}
	n, _ := strconv.Atoi(m[1])
	*s = Size(n) * map[string]Size{"KB": KB, "MB": MB, "GB": GB, "TB": TB}[m[2]]
	return nil
}

func (s Size) None() bool { return s <= 0 }

func ParseSize(text string) (Size, error) {
	var s Size
	data, _ := json.Marshal(text)
	err := s.UnmarshalJSON(data)
	return s, err
}

type Profile struct {
	Device string   `json:"device"`
	Motion string   `json:"motion"`
	Light  LightSet `json:"light"`
	// Browser is the version of the Chrome for Testing build the profile runs on, "" for the installed
	// Chrome (#72). Only a full profile pins one: a light one runs in the shared browser.
	Browser string `json:"browser"`
}

func EffectiveProfile(stored string, ws Workspace) Profile {
	var p Profile
	if strings.TrimSpace(stored) != "" {
		_ = json.Unmarshal([]byte(stored), &p)
	}
	if p.Device != "" && devices.Find(p.Device, ws.OwnDevices()...).Device == nil {
		p.Device = ""
	}
	if !validMotion(p.Motion) {
		p.Motion = ""
	}
	if !chrome.IsVersion(p.Browser) {
		p.Browser = ""
	}
	return p
}

const (
	RecordingStills     = "stills"
	RecordingClips      = "clips"
	RecordingEverything = "everything"
)

func validRecording(r string) bool {
	return r == RecordingStills || r == RecordingClips || r == RecordingEverything
}

func validMotion(m string) bool { return m == MotionPage || m == MotionReduced || m == MotionOff }

func MotionOf(session string, p Profile, ws Workspace) string {
	for _, m := range []string{session, p.Motion, ws.Motion} {
		if validMotion(m) {
			return m
		}
	}
	return MotionPage
}

func (p Profile) StartDevice(ws Workspace) (devices.Device, bool) {
	if p.Device == "" {
		return devices.Device{}, false
	}
	if d := devices.Find(p.Device, ws.OwnDevices()...).Device; d != nil {
		return *d, true
	}
	return devices.Device{}, false
}

func PatchProfile(stored string, patch []byte, ws Workspace) (next string, p Profile, err error) {
	var change any
	if err := decode(patch, &change); err != nil {
		return "", Profile{}, &Error{Field: "settings", Want: "an object"}
	}
	set := map[string]any{}
	switch c := change.(type) {
	case nil:
	case map[string]any:
		if strings.TrimSpace(stored) != "" {
			if err := decode([]byte(stored), &set); err != nil {
				return "", Profile{}, fmt.Errorf("settings: the stored settings are not an object: %w", err)
			}
		}
		for member, v := range c {
			if member == "motion" {
				m, ok := v.(string)
				switch {
				case v == nil:
					delete(set, member)
				case !ok || !validMotion(m):
					return "", Profile{}, &Error{Field: "motion", Want: `"page", "reduced" or "off", or null for the workspace's`}
				default:
					set[member] = m
				}
				continue
			}
			if member == "light" {
				if v == nil {
					delete(set, member)
					continue
				}
				raw, _ := json.Marshal(v)
				ls, err := parseLightSet(raw, "light")
				if err != nil {
					return "", Profile{}, err
				}
				if ls.Set() {
					set[member] = json.RawMessage(ls.Marshal())
				} else {
					delete(set, member)
				}
				continue
			}
			if member == "browser" {
				version, ok := v.(string)
				switch {
				case v == nil:
					delete(set, member)
				case !ok || !chrome.IsVersion(version):
					return "", Profile{}, &Error{Field: "browser", Want: `the version of a Chrome for Testing build ("131.0.6778.85"), or null for the installed Chrome`}
				default:
					set[member] = version
				}
				continue
			}
			if member != "device" {
				return "", Profile{}, &Error{Field: member, Want: `no such setting: a profile has "device", "motion", "light" and "browser"`}
			}
			name, ok := v.(string)
			if v != nil && !ok {
				return "", Profile{}, &Error{Field: "device", Want: "a device name, or null for the workspace's"}
			}
			if v == nil {
				delete(set, member)
				continue
			}
			found := devices.Find(name, ws.OwnDevices()...).Device
			if found == nil {
				return "", Profile{}, &Error{Field: "device", Want: `one device of the catalogue or of the workspace's "devices", by its name: "desktop", "iphone 15", "acer extensa 15 1920x1080"`}
			}
			set[member] = found.Name // the device's own name, whatever the query was
		}
	default:
		return "", Profile{}, &Error{Field: "settings", Want: "an object"}
	}
	data, err := json.Marshal(set)
	if err != nil {
		return "", Profile{}, err
	}
	return string(data), EffectiveProfile(string(data), ws), nil
}
