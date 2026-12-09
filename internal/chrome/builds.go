package chrome

import (
	"archive/zip"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Chrome for Testing builds (#72): `durablebrowsers browsers install` puts each one into the data folder,
// <data>/browsers/<version>/, and a profile that pins a version runs on its build. The functions here take
// that folder of builds, BuildsDir of the data folder. A build never updates
// itself: it has no updater, and the folder is never written again once it is in place.

// BuildsFolder is the folder of a data folder that holds the builds.
const BuildsFolder = "browsers"

// IndexURL is where Chrome for Testing says which versions there are and where each is downloaded.
const IndexURL = "https://googlechromelabs.github.io/chrome-for-testing/"

// What a download and its archive may take at most: a build is about 210 MB packed and 500 MB unpacked (157, win64).
const (
	maxIndex    = 64 << 20
	maxArchive  = 1 << 30
	maxUnpacked = 4 << 30
	maxFiles    = 20000
)

// A folder that starts with this is no build: an install that is still going or was cut, or a build on its
// way out.
const (
	partPrefix = ".part-"
	gonePrefix = ".gone-"
)

var (
	ErrNoBuild    = errors.New("chrome: that Chrome for Testing build is not installed")
	ErrNoPlatform = errors.New("chrome: Chrome for Testing has no build for this system")
	ErrNoVersion  = errors.New("chrome: no such version")
	// ErrFetch is a list or an archive that did not come from Chrome for Testing as it should.
	ErrFetch       = errors.New("chrome: fetch")
	ErrUnknownWant = errors.New(`chrome: not a version of Chrome for Testing: give "stable", "beta", "dev", "canary", a milestone ("131") or a version ("131.0.6778.85")`)
)

type Build struct {
	Version string
	// Dir is <data>/browsers/<version>, Path the binary in it.
	Dir, Path string
}

// Platform is the name Chrome for Testing gives this system's builds, "" for a system it has none for
// that runs here (macOS builds hold links that are not unpacked).
func Platform() string { return platformOf(runtime.GOOS, runtime.GOARCH) }

func platformOf(goos, goarch string) string {
	switch goos + "/" + goarch {
	case "windows/amd64":
		return "win64"
	case "windows/386":
		return "win32"
	case "linux/amd64":
		return "linux64"
	case "linux/arm64":
		return "linux-arm64"
	}
	return ""
}

// Binary is the browser's path inside a build's folder, as the archive of the platform holds it.
func Binary(platform string) string {
	name := "chrome"
	if strings.HasPrefix(platform, "win") {
		name = "chrome.exe"
	}
	return filepath.Join("chrome-"+platform, name)
}

func BuildsDir(data string) string { return filepath.Join(data, BuildsFolder) }

// IsVersion reports whether s is four numbers with dots between them, as Chrome writes its version.
func IsVersion(s string) bool { return isVersion(s) }

// FindBuild is the build of a version in a folder of builds; ErrNoBuild when it is not there whole.
func FindBuild(dir, version string) (Build, error) {
	if !isVersion(version) {
		return Build{}, fmt.Errorf("%w: %q is no version", ErrNoBuild, version)
	}
	p := Platform()
	if p == "" {
		return Build{}, ErrNoPlatform
	}
	b := Build{Version: version, Dir: filepath.Join(dir, version)}
	b.Path = filepath.Join(b.Dir, Binary(p))
	if fi, err := os.Stat(b.Path); err != nil || !fi.Mode().IsRegular() {
		return Build{}, fmt.Errorf("%w: %s", ErrNoBuild, version)
	}
	return b, nil
}

// Builds are the builds in a folder of builds, the newest first.
func Builds(dir string) ([]Build, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Build
	for _, e := range entries {
		if !e.IsDir() || !isVersion(e.Name()) {
			continue
		}
		if b, err := FindBuild(dir, e.Name()); err == nil {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b Build) int {
		switch {
		case Newer(a.Version, b.Version):
			return -1
		case Newer(b.Version, a.Version):
			return 1
		}
		return 0
	})
	return out, nil
}

// Size is what a build takes on disk, its files added up.
func (b Build) Size() int64 {
	var n int64
	_ = filepath.WalkDir(b.Dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// Index is where versions are looked up and builds downloaded from.
type Index struct {
	// Base is IndexURL when empty.
	Base   string
	Client *http.Client
}

type downloads struct {
	Chrome []struct {
		Platform string `json:"platform"`
		URL      string `json:"url"`
	} `json:"chrome"`
}

type release struct {
	Version   string    `json:"version"`
	Downloads downloads `json:"downloads"`
}

func (ix Index) base() string {
	if ix.Base == "" {
		return IndexURL
	}
	return strings.TrimSuffix(ix.Base, "/") + "/"
}

func (ix Index) client() *http.Client {
	if ix.Client == nil {
		return http.DefaultClient
	}
	return ix.Client
}

func (ix Index) get(ctx context.Context, name string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ix.base()+name, nil)
	if err != nil {
		return err
	}
	res, err := ix.client().Do(req)
	if err != nil {
		return fmt.Errorf("%w: ask Chrome for Testing which versions there are: %w", ErrFetch, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: ask Chrome for Testing which versions there are: %s answered %s", ErrFetch, name, res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxIndex)).Decode(out); err != nil {
		return fmt.Errorf("%w: read %s: %w", ErrFetch, name, err)
	}
	return nil
}

// Resolve says which version a want is and where its build for this system is downloaded from. A want is
// "stable" (or ""), "beta", "dev", "canary", a milestone ("131") or a version ("131.0.6778.85").
func (ix Index) Resolve(ctx context.Context, want string) (version, from string, err error) {
	p := Platform()
	if p == "" {
		return "", "", ErrNoPlatform
	}
	return ix.resolve(ctx, want, p)
}

func (ix Index) resolve(ctx context.Context, want, platform string) (version, from string, err error) {
	want = strings.ToLower(strings.TrimSpace(want))
	var r release
	switch {
	case want == "" || want == "stable" || want == "beta" || want == "dev" || want == "canary":
		if want == "" {
			want = "stable"
		}
		var all struct {
			Channels map[string]release `json:"channels"`
		}
		if err := ix.get(ctx, "last-known-good-versions-with-downloads.json", &all); err != nil {
			return "", "", err
		}
		var ok bool
		if r, ok = all.Channels[strings.ToUpper(want[:1])+want[1:]]; !ok {
			return "", "", fmt.Errorf("%w: Chrome for Testing names no %s version now", ErrNoVersion, want)
		}
	case isMilestone(want):
		var all struct {
			Milestones map[string]release `json:"milestones"`
		}
		if err := ix.get(ctx, "latest-versions-per-milestone-with-downloads.json", &all); err != nil {
			return "", "", err
		}
		var ok bool
		if r, ok = all.Milestones[want]; !ok {
			return "", "", fmt.Errorf("%w: Chrome for Testing has no build of milestone %s", ErrNoVersion, want)
		}
	case isVersion(want):
		var all struct {
			Versions []release `json:"versions"`
		}
		if err := ix.get(ctx, "known-good-versions-with-downloads.json", &all); err != nil {
			return "", "", err
		}
		i := slices.IndexFunc(all.Versions, func(r release) bool { return r.Version == want })
		if i < 0 {
			return "", "", fmt.Errorf("%w: Chrome for Testing has no version %s", ErrNoVersion, want)
		}
		r = all.Versions[i]
	default:
		return "", "", ErrUnknownWant
	}
	if !isVersion(r.Version) {
		return "", "", fmt.Errorf("chrome: Chrome for Testing names %q as a version", r.Version)
	}
	for _, d := range r.Downloads.Chrome {
		if d.Platform != platform {
			continue
		}
		if err := ix.checkFrom(d.URL); err != nil {
			return "", "", err
		}
		return r.Version, d.URL, nil
	}
	return "", "", fmt.Errorf("%w: Chrome for Testing %s has no build for %s", ErrNoVersion, r.Version, platform)
}

func isMilestone(s string) bool {
	return s != "" && len(s) <= 4 && strings.TrimLeft(s, "0123456789") == "" && s[0] != '0'
}

// checkFrom takes a download only over https, or from the index's own server (a test's).
func (ix Index) checkFrom(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("chrome: Chrome for Testing names %q as a download", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if b, err := url.Parse(ix.base()); err == nil && u.Scheme == b.Scheme && u.Host == b.Host {
		return nil
	}
	return fmt.Errorf("chrome: Chrome for Testing names %q as a download, which is not https", raw)
}

// InstallBuild puts the build a want names (as Resolve takes it) into a folder of builds and answers it, with
// fresh false when that version was there already. The archive is checked against the length and MD5
// the server sends, and unpacked into a folder of its own that becomes the build in one rename: a build
// is whole or not there.
func InstallBuild(ctx context.Context, ix Index, dir, want string) (b Build, fresh bool, err error) {
	version, from, err := ix.Resolve(ctx, want)
	if err != nil {
		return Build{}, false, err
	}
	if b, err := FindBuild(dir, version); err == nil {
		return b, false, nil
	}
	return install(ctx, ix, dir, version, from, Platform())
}

func install(ctx context.Context, ix Index, root, version, from, platform string) (Build, bool, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return Build{}, false, err
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	part := filepath.Join(root, partPrefix+hex.EncodeToString(id))
	defer os.RemoveAll(part)
	defer os.Remove(part + ".zip")
	if err := download(ctx, ix.client(), from, part+".zip"); err != nil {
		return Build{}, false, err
	}
	// Chrome's sandbox must read the files: given on the folder before they are made, so each inherits it.
	if err := os.Mkdir(part, 0o700); err != nil {
		return Build{}, false, err
	}
	if err := openToSandbox(part); err != nil {
		return Build{}, false, err
	}
	if err := unpack(part+".zip", part); err != nil {
		return Build{}, false, fmt.Errorf("chrome: unpack Chrome for Testing %s: %w", version, err)
	}
	if fi, err := os.Stat(filepath.Join(part, Binary(platform))); err != nil || !fi.Mode().IsRegular() {
		return Build{}, false, fmt.Errorf("chrome: the archive of Chrome for Testing %s holds no %s", version, filepath.ToSlash(Binary(platform)))
	}
	dir := filepath.Join(root, version)
	if err := os.Rename(part, dir); err != nil {
		// Another install of the same version came first: its build is the one.
		if b, ferr := findBuildOn(root, version, platform); ferr == nil {
			return b, false, nil
		}
		return Build{}, false, fmt.Errorf("chrome: put Chrome for Testing %s in place: %w", version, err)
	}
	b, err := findBuildOn(root, version, platform)
	return b, err == nil, err
}

func findBuildOn(root, version, platform string) (Build, error) {
	b := Build{Version: version, Dir: filepath.Join(root, version)}
	b.Path = filepath.Join(b.Dir, Binary(platform))
	if fi, err := os.Stat(b.Path); err != nil || !fi.Mode().IsRegular() {
		return Build{}, fmt.Errorf("%w: %s", ErrNoBuild, version)
	}
	return b, nil
}

func download(ctx context.Context, client *http.Client, from, to string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: download %s: %w", ErrFetch, from, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: download %s: %s", ErrFetch, from, res.Status)
	}
	if res.ContentLength > maxArchive {
		return fmt.Errorf("%w: download %s: %d bytes is more than an archive of a build may be", ErrFetch, from, res.ContentLength)
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	sum := md5.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(res.Body, maxArchive+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return fmt.Errorf("%w: download %s: %w", ErrFetch, from, err)
	case n > maxArchive:
		return fmt.Errorf("%w: download %s: more than an archive of a build may be", ErrFetch, from)
	case res.ContentLength >= 0 && n != res.ContentLength:
		return fmt.Errorf("%w: download %s: %d of %d bytes came", ErrFetch, from, n, res.ContentLength)
	}
	if want, ok := goodMD5(res.Header); ok && !strings.EqualFold(want, hex.EncodeToString(sum.Sum(nil))) {
		return fmt.Errorf("%w: download %s: the archive is not the one the server has (MD5)", ErrFetch, from)
	}
	return nil
}

// goodMD5 is the MD5 Google's storage sends for an object ("x-goog-hash: md5=<base64>"), as hex.
func goodMD5(h http.Header) (string, bool) {
	for _, v := range h.Values("X-Goog-Hash") {
		for part := range strings.SplitSeq(v, ",") {
			if b64, ok := strings.CutPrefix(strings.TrimSpace(part), "md5="); ok {
				if raw, err := base64.StdEncoding.DecodeString(b64); err == nil && len(raw) == md5.Size {
					return hex.EncodeToString(raw), true
				}
			}
		}
	}
	return "", false
}

// unpack writes an archive's files under dir. A name that would leave dir, a link and anything but a file
// or a folder are refused, and so is an archive that unpacks to more than a build may be.
func unpack(archive, dir string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()
	if len(r.File) > maxFiles {
		return fmt.Errorf("%d files are more than a build has", len(r.File))
	}
	var total uint64
	for _, f := range r.File {
		total += f.UncompressedSize64
	}
	if total > maxUnpacked {
		return fmt.Errorf("%d bytes unpacked are more than a build may be", total)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var written uint64
	for _, f := range r.File {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "" || strings.Contains(name, `\`) || !filepath.IsLocal(filepath.FromSlash(name)) || path.Clean(name) != name {
			return fmt.Errorf("the archive names %q, which is no path inside it", f.Name)
		}
		to := filepath.Join(dir, filepath.FromSlash(name))
		mode := f.Mode()
		switch {
		case mode.IsDir():
			if err := os.MkdirAll(to, 0o700); err != nil {
				return err
			}
			continue
		case !mode.IsRegular():
			return fmt.Errorf("the archive holds %q, which is no file (%s)", f.Name, mode.Type())
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		n, err := unpackFile(f, to, maxUnpacked-written)
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		written += n
	}
	return nil
}

func unpackFile(f *zip.File, to string, left uint64) (uint64, error) {
	src, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer src.Close()
	perm := os.FileMode(0o600)
	if f.Mode()&0o111 != 0 {
		perm = 0o700
	}
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(dst, io.LimitReader(src, int64(left)+1))
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil && uint64(n) > left {
		err = errors.New("more bytes than the archive said")
	}
	return uint64(n), err
}

// RemoveBuild takes a build out of its folder. It is renamed first, so that no browser starts on it
// any more, and refused while a browser runs on it (Windows keeps a folder whose program runs from being
// renamed; elsewhere the caller makes sure nothing runs on it).
func RemoveBuild(dir, version string) error {
	b, err := FindBuild(dir, version)
	if err != nil {
		return err
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	gone := filepath.Join(dir, gonePrefix+hex.EncodeToString(id))
	if err := os.Rename(b.Dir, gone); err != nil {
		return fmt.Errorf("chrome: Chrome for Testing %s is in use: %w", version, err)
	}
	if err := os.RemoveAll(gone); err != nil {
		return fmt.Errorf("chrome: Chrome for Testing %s is out of use, its files are not all gone yet (they go at the next start): %w", version, err)
	}
	return nil
}

// SweepBuilds removes what an install that was cut or a removal that could not finish left in the data
// folder. Only for a time no install runs: a daemon's start.
func SweepBuilds(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), partPrefix) || strings.HasPrefix(e.Name(), gonePrefix) {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}
