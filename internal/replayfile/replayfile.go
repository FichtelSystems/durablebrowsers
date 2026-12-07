// what the owner exports from one data folder and imports into another.
package replayfile

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// A version is only raised for a change an older daemon would misread.
const (
	Format  = "durablebrowsers-replay"
	Version = 1
)

const (
	MaxFile        = 512 << 20 // the file's size
	MaxTotal       = 1 << 30   // the sum of what its entries expand to
	MaxJSON        = 16 << 20  // replay.json
	MaxPicture     = 8 << 20   // one picture
	MaxPixels      = 8_000_000 // a picture's width times its height
	MaxSteps       = 10000
	MaxPictures    = 20000 // far below 65535: a file never needs ZIP64
	MaxElements    = 64    // per step
	MaxClip        = 1200  // frames per step, what recording `everything` keeps
	MaxTotalPixels = 6_000_000_000
	maxScans       = 4
	maxNameRunes   = 80
	maxAddress     = 4096
	maxLine        = 600
	entryBytes     = 128
	JSONName       = "replay.json"
	PicturesDir    = "pictures/"
)

var (
	maxFile        int64 = MaxFile
	maxTotalPixels int64 = MaxTotalPixels
)

var PictureName = regexp.MustCompile(`^[0-9]{4,9}-(b|a|c[0-9]{3,4})\.jpg$`)

var (
	refForm  = regexp.MustCompile(`^[a-z0-9]{0,12}e[0-9]{1,9}$`)
	tabForm  = regexp.MustCompile(`^t[0-9]{1,3}$`)
	lineForm = regexp.MustCompile(`^([a-z][a-z0-9-]{0,39})( "(?:[^"\\\n]|\\.)*")?((?: \[[^\]\n]*\])*) \[ref=([a-z0-9]{0,12}e[0-9]{1,9})\]$`)
	attrForm = regexp.MustCompile(`\[([^\]\n]*)\]`)
	roleForm = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	attrSet  = regexp.MustCompile(`^(level=[0-9]{1,2}|(checked|pressed)(=[a-z]{1,10})?|expanded|collapsed|selected|disabled|required|focused|invalid|ref=[a-z0-9]{0,12}e[0-9]{1,9})$`)
)

type Step struct {
	N         int            `json:"n"`
	Tool      string         `json:"tool"`
	Args      string         `json:"args"`
	Tab       string         `json:"tab"`
	Elements  []page.Element `json:"elements"`
	URLBefore string         `json:"urlBefore"`
	URLAfter  string         `json:"urlAfter"`
	At        int64          `json:"at"`
	Millis    int64          `json:"millis"`
	Failed    bool           `json:"failed"`
	Width     int            `json:"width"`
	Height    int            `json:"height"`
	Before    string         `json:"before"`
	After     string         `json:"after"`
	Clip      int            `json:"clip"`
	Held      string         `json:"held"`
}

type Meta struct {
	Format     string `json:"format"`
	Version    int    `json:"version"`
	Name       string `json:"name"`
	StartedAt  int64  `json:"startedAt"`
	LastAt     int64  `json:"lastAt"`
	ExportedAt int64  `json:"exportedAt"`
	Steps      []Step `json:"steps"`
}

func ClipName(n, frame int) string { return fmt.Sprintf("%04d-c%03d.jpg", n, frame) }

var ErrTooLarge = errors.New("beyond the limits of a replay file")

type Invalid struct{ Why string }

func (e *Invalid) Error() string { return e.Why }

func invalid(format string, a ...any) error { return &Invalid{fmt.Sprintf(format, a...)} }

func (s Step) pictureNames() []string {
	var out []string
	for _, n := range []string{s.Before, s.After} {
		if n != "" {
			out = append(out, n)
		}
	}
	for i := 1; i <= s.Clip; i++ {
		out = append(out, ClipName(s.N, i))
	}
	return out
}

func okTime(now int64) func(int64) bool {
	return func(t int64) bool { return t >= 946_684_800_000 && t <= now+86_400_000 }
}

// What it cannot mend is left for checkStep to refuse.
func (s *Step) fit() {
	if len(s.Elements) > MaxElements {
		s.Elements = s.Elements[:MaxElements]
	}
	els := make([]page.Element, 0, len(s.Elements))
	for _, e := range s.Elements {
		if checkElement(e) != nil {
			e.Line = ""
		}
		if checkElement(e) != nil {
			e.Locator = nil
		}
		if checkElement(e) != nil {
			e.Box = nil
		}
		if checkElement(e) != nil {
			continue
		}
		els = append(els, e)
	}
	s.Elements = els
	for _, u := range []*string{&s.URLBefore, &s.URLAfter} {
		if !keptAddress(*u) {
			*u = ""
		}
	}
}

func keptAddress(u string) bool {
	return u == "" || (len(u) <= maxAddress && utf8.ValidString(u) && !strings.ContainsAny(u, "\n\r\x00") && tools.CheckStepAddress(u))
}

func (m *Meta) head(now int64) error {
	switch {
	case m.Format != Format:
		return invalid("replay.json is not a replay of durablebrowsers (format %q)", clipText(m.Format, 40))
	case m.Version > Version:
		return invalid("the file is of version %d, newer than this daemon reads (%d): update the daemon", m.Version, Version)
	case m.Version < 1:
		return invalid("the file has no version")
	case len(m.Steps) == 0:
		return invalid("the replay has no steps")
	case len(m.Steps) > MaxSteps:
		return fmt.Errorf("%d steps, at most %d: %w", len(m.Steps), MaxSteps, ErrTooLarge)
	}
	if err := ValidName(m.Name); err != nil {
		return err
	}
	ok := okTime(now)
	if !ok(m.StartedAt) || !ok(m.LastAt) || m.LastAt < m.StartedAt {
		return invalid("the replay's times are not times (startedAt, lastAt)")
	}
	return nil
}

type jpegChecked struct{ pixels int64 }

func checkJPEG(data []byte) (jpegChecked, error) {
	if err := scanMarkers(data); err != nil {
		return jpegChecked{}, err
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width*cfg.Height > MaxPixels {
		return jpegChecked{}, invalid("not a JPEG of a size a replay has")
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		return jpegChecked{}, invalid("not a whole JPEG")
	}
	return jpegChecked{pixels: int64(cfg.Width) * int64(cfg.Height)}, nil
}

func scanMarkers(b []byte) error {
	bad := func(why string) error { return invalid("not a baseline JPEG: %s", why) }
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return bad("no start")
	}
	i, scans := 2, 0
	for i+1 < len(b) {
		if b[i] != 0xFF {
			return bad("a segment is not where it should be")
		}
		m := b[i+1]
		switch {
		case m == 0xFF: // fill
			i++
			continue
		case m == 0xD9: // end
			return nil
		case m == 0x01 || (m >= 0xD0 && m <= 0xD8): // no length
			i += 2
			continue
		}
		if i+3 >= len(b) {
			return bad("cut short")
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return bad("a segment is cut short")
		}
		switch {
		case m == 0xC0 || m == 0xC1:
		case m >= 0xC2 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC:
			return bad("a frame that is not baseline")
		case m == 0xDA:
			if scans++; scans > maxScans {
				return bad("more scans than a replay's pictures have")
			}
			j := i + 2 + n
			for j+1 < len(b) && !(b[j] == 0xFF && b[j+1] != 0x00 && !(b[j+1] >= 0xD0 && b[j+1] <= 0xD7)) {
				j++
			}
			i = j
			continue
		}
		i += 2 + n
	}
	return bad("no end")
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func Write(w io.Writer, meta Meta, pictures fs.FS, now int64) error {
	meta.Format, meta.Version, meta.ExportedAt = Format, Version, now
	meta.Steps = append([]Step(nil), meta.Steps...)
	if err := meta.head(now); err != nil {
		return err
	}
	size := map[string]int64{}
	var pixels int64
	have := func(name string) bool {
		if _, ok := size[name]; ok {
			return true
		}
		if !PictureName.MatchString(name) {
			return false
		}
		fi, err := fs.Stat(pictures, name)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > MaxPicture {
			return false
		}
		data, err := fs.ReadFile(pictures, name)
		if err != nil {
			return false
		}
		c, err := checkJPEG(data)
		if err != nil {
			return false
		}
		size[name] = int64(len(data))
		pixels += c.pixels
		return true
	}
	var total int64
	var order []string
	seen := map[string]bool{}
	use := func(name string) {
		if !seen[name] {
			seen[name] = true
			order = append(order, name)
			total += size[name]
		}
	}
	ok := okTime(now)
	for i := range meta.Steps {
		s := &meta.Steps[i]
		if s.Before != "" && !have(s.Before) {
			s.Before = ""
		}
		if s.After != "" && !have(s.After) {
			s.After = ""
		}
		frames := 0
		for frames < s.Clip && frames < MaxClip && have(ClipName(s.N, frames+1)) {
			frames++
		}
		s.Clip = frames
		s.fit()
		if err := checkStep(s, fmt.Sprintf("step %d", i+1), ok); err != nil {
			return err
		}
		if i > 0 && s.N <= meta.Steps[i-1].N || s.N > 999_999 {
			return invalid("step %d: its number %d is not above the step before's", i+1, s.N)
		}
		for _, name := range s.pictureNames() {
			use(name)
		}
	}
	var doc bytes.Buffer
	if err := json.NewEncoder(&doc).Encode(meta); err != nil {
		return err
	}
	if doc.Len() > MaxJSON {
		return fmt.Errorf("replay.json would be %d MB, at most %d MB: %w", doc.Len()>>20, MaxJSON>>20, ErrTooLarge)
	}
	entries := int64(len(order) + 1)
	if entries > MaxPictures+1 || total+int64(doc.Len())+entries*(2*entryBytes) > maxFile || total+int64(doc.Len()) > MaxTotal || pixels > maxTotalPixels {
		return fmt.Errorf("%d pictures, %d MB, %d million pixels: at most %d pictures, %d MB of file and %d million pixels: %w",
			len(order), total>>20, pixels/1_000_000, MaxPictures, maxFile>>20, maxTotalPixels/1_000_000, ErrTooLarge)
	}
	cw := &countWriter{w: w}
	zw := zip.NewWriter(cw)
	j, err := zw.Create(JSONName)
	if err != nil {
		return err
	}
	if _, err := j.Write(doc.Bytes()); err != nil {
		return err
	}
	for _, name := range order {
		e, err := zw.CreateHeader(&zip.FileHeader{Name: PicturesDir + name, Method: zip.Store})
		if err != nil {
			return err
		}
		f, err := pictures.Open(name)
		if err != nil {
			return err
		}
		_, err = io.Copy(e, io.LimitReader(f, size[name]))
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if cw.n > maxFile {
		return fmt.Errorf("the file came to %d MB, at most %d MB: %w", cw.n>>20, maxFile>>20, ErrTooLarge)
	}
	return nil
}

type Archive struct {
	Meta  Meta
	Bytes int64
	files map[string]*zip.File
	sizes map[string]int64
}

func entryCount(ra io.ReaderAt, size int64) (int, error) {
	n := min(size, 22+65535)
	tail := make([]byte, n)
	if _, err := ra.ReadAt(tail, size-n); err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	i := bytes.LastIndex(tail, []byte("PK\x05\x06"))
	if i < 0 || len(tail)-i < 22 {
		return 0, invalid("not a ZIP archive")
	}
	rec := tail[i:]
	disk, cdDisk := binary.LittleEndian.Uint16(rec[4:]), binary.LittleEndian.Uint16(rec[6:])
	here, total := binary.LittleEndian.Uint16(rec[8:]), binary.LittleEndian.Uint16(rec[10:])
	cdSize, cdOffset := binary.LittleEndian.Uint32(rec[12:]), binary.LittleEndian.Uint32(rec[16:])
	comment := int(binary.LittleEndian.Uint16(rec[20:]))
	switch {
	case total == 0xFFFF || cdSize == 0xFFFFFFFF || cdOffset == 0xFFFFFFFF:
		return 0, invalid("a replay file never needs ZIP64")
	case disk != 0 || cdDisk != 0 || here != total:
		return 0, invalid("a replay file is one archive on one disk")
	case 22+comment != len(rec):
		return 0, invalid("the end of the archive is not where it should be")
	case int64(cdOffset)+int64(cdSize) != size-int64(len(rec)):
		return 0, invalid("the archive's directory is not right before its end")
	case int64(cdSize) > (MaxPictures+1)*entryBytes:
		return 0, fmt.Errorf("the archive's directory is %d KB, at most %d KB: %w", cdSize>>10, (MaxPictures+1)*entryBytes>>10, ErrTooLarge)
	}
	return int(total), nil
}

func Open(ctx context.Context, ra io.ReaderAt, size int64, now int64) (*Archive, error) {
	if size > maxFile {
		return nil, fmt.Errorf("%d MB, at most %d MB: %w", size>>20, maxFile>>20, ErrTooLarge)
	}
	if size < 22 {
		return nil, invalid("not a ZIP archive")
	}
	count, err := entryCount(ra, size)
	if err != nil {
		return nil, err
	}
	if count > MaxPictures+1 {
		return nil, fmt.Errorf("%d entries, at most %d: %w", count, MaxPictures+1, ErrTooLarge)
	}
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return nil, invalid("not a ZIP archive")
	}
	if len(zr.File) != count {
		return nil, invalid("the archive has %d entries and says it has %d", len(zr.File), count)
	}
	a := &Archive{files: map[string]*zip.File{}, sizes: map[string]int64{}}
	var meta *zip.File
	var declared uint64
	for _, f := range zr.File {
		switch {
		case f.Flags&1 != 0:
			return nil, invalid("an entry is encrypted")
		case f.Method != zip.Store && f.Method != zip.Deflate:
			return nil, invalid("an entry is compressed in a way a replay file does not use")
		case !f.Mode().IsRegular():
			return nil, invalid("an entry is not a plain file")
		}
		declared += f.UncompressedSize64
		if declared > MaxTotal {
			return nil, fmt.Errorf("the entries expand to more than %d MB: %w", MaxTotal>>20, ErrTooLarge)
		}
		switch name, pic := strings.CutPrefix(f.Name, PicturesDir); {
		case f.Name == JSONName:
			if meta != nil {
				return nil, invalid("replay.json is in the file twice")
			}
			meta = f
		case pic && PictureName.MatchString(name):
			if a.files[name] != nil {
				return nil, invalid("picture %s is in the file twice", name)
			}
			if f.UncompressedSize64 == 0 || f.UncompressedSize64 > MaxPicture {
				return nil, fmt.Errorf("picture %s is empty or beyond %d MB: %w", name, MaxPicture>>20, ErrTooLarge)
			}
			a.files[name] = f
		default:
			return nil, invalid("the file has an entry that is neither replay.json nor a picture of the replay: %q", clipText(f.Name, 60))
		}
	}
	if meta == nil {
		return nil, invalid("the file has no replay.json")
	}
	raw, err := readLimited(meta, MaxJSON)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a.Meta); err != nil {
		return nil, invalid("replay.json is not a replay: %v", err)
	}
	if dec.More() {
		return nil, invalid("replay.json has more than the replay")
	}
	if err := a.checkMeta(now); err != nil {
		return nil, err
	}
	if err := a.checkPictures(ctx); err != nil {
		return nil, err
	}
	return a, nil
}

func clipText(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func readLimited(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, invalid("an entry cannot be read")
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	switch {
	case int64(len(data)) > limit:
		return nil, fmt.Errorf("%s is beyond %d MB: %w", clipText(f.Name, 60), limit>>20, ErrTooLarge)
	case err != nil:
		return nil, invalid("%s is damaged", clipText(f.Name, 60))
	case uint64(len(data)) != f.UncompressedSize64:
		return nil, invalid("%s is not the size it says", clipText(f.Name, 60))
	}
	return data, nil
}

func ValidName(name string) error {
	switch {
	case !utf8.ValidString(name):
		return invalid("the name is not text")
	case utf8.RuneCountInString(name) > maxNameRunes:
		return invalid("the name is at most %d characters", maxNameRunes)
	case strings.TrimSpace(name) != name:
		return invalid("the name has a space at its start or end")
	}
	for _, r := range name {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return invalid("the name has a character that does not print")
		}
	}
	return nil
}

func (a *Archive) checkMeta(now int64) error {
	m := &a.Meta
	if err := m.head(now); err != nil {
		return err
	}
	ok := okTime(now)
	last := 0
	used := map[string]bool{}
	for i := range m.Steps {
		s := &m.Steps[i]
		at := fmt.Sprintf("step %d", i+1)
		if s.N <= last || s.N > 999_999 {
			return invalid("%s: its number %d is not above the step before's", at, s.N)
		}
		last = s.N
		if err := checkStep(s, at, ok); err != nil {
			return err
		}
		for _, name := range s.pictureNames() {
			if a.files[name] == nil {
				return invalid("%s: picture %s is not in the file", at, name)
			}
			used[name] = true
		}
	}
	for name := range a.files {
		if !used[name] {
			return invalid("picture %s is in the file and no step names it", name)
		}
	}
	return nil
}

func checkStep(s *Step, at string, ok func(int64) bool) error {
	if !tools.ReplayTool(s.Tool) {
		return invalid("%s: %q is not a tool whose calls a replay keeps", at, clipText(s.Tool, 40))
	}
	if !tools.CheckStepArgs(s.Tool, s.Args) {
		return invalid("%s: its arguments are not in the masked form recording keeps (typed text is never in a replay)", at)
	}
	if s.Tab != "" && !tabForm.MatchString(s.Tab) {
		return invalid("%s: tab %q is not a tab", at, clipText(s.Tab, 20))
	}
	if !ok(s.At) || s.Millis < 0 || s.Millis > 86_400_000 {
		return invalid("%s: its times are not times", at)
	}
	if s.Width < 0 || s.Width > 20000 || s.Height < 0 || s.Height > 20000 {
		return invalid("%s: its page size is not a size", at)
	}
	if s.Clip < 0 || s.Clip > MaxClip {
		return invalid("%s: a clip of %d frames, at most %d", at, s.Clip, MaxClip)
	}
	if s.Held != "" && s.Held != tools.HeldWhy {
		return invalid("%s: held says %q, which recording never says", at, clipText(s.Held, 60))
	}
	for field, name := range map[string]string{"before": s.Before, "after": s.After} {
		if name != "" && !PictureName.MatchString(name) {
			return invalid("%s: %s is %q, not the name of a picture", at, field, clipText(name, 40))
		}
	}
	for field, u := range map[string]string{"urlBefore": s.URLBefore, "urlAfter": s.URLAfter} {
		// Recomputing it must change nothing.
		if !keptAddress(u) {
			return invalid("%s: %s is not an address as recording keeps it (no login, no query values, at most %d bytes)", at, field, maxAddress)
		}
	}
	if len(s.Elements) > MaxElements {
		return invalid("%s: %d elements, at most %d", at, len(s.Elements), MaxElements)
	}
	for i, e := range s.Elements {
		if err := checkElement(e); err != nil {
			return invalid("%s: element %d: %v", at, i+1, err)
		}
	}
	return nil
}

func checkElement(e page.Element) error {
	if !refForm.MatchString(e.Ref) {
		return errors.New("its ref is not a ref")
	}
	if e.Line != "" {
		if len(e.Line) > maxLine || !utf8.ValidString(e.Line) {
			return errors.New("its line is not a snapshot line")
		}
		m := lineForm.FindStringSubmatch(e.Line)
		if m == nil || !roleForm.MatchString(m[1]) {
			return errors.New("its line is not a snapshot line")
		}
		for _, attr := range attrForm.FindAllStringSubmatch(m[3], -1) {
			if !attrSet.MatchString(attr[1]) || strings.HasPrefix(attr[1], "ref=") {
				return errors.New("its line has an attribute a snapshot does not give")
			}
		}
		if m[4] != e.Ref {
			return errors.New("its line names another ref than the element's")
		}
	}
	if l := e.Locator; l != nil {
		if err := l.Check(); err != nil {
			return err
		}
		bad := func(s string) bool { return len(s) > 400 || !utf8.ValidString(s) || strings.ContainsAny(s, "\n\r\x00") }
		switch {
		case !roleForm.MatchString(l.Role) || bad(l.Name) || l.Of > 100000 || len(l.Frames) > 16:
			return errors.New("its locator is not one")
		case l.Near != nil && (!roleForm.MatchString(l.Near.Role) || bad(l.Near.Name)):
			return errors.New("its locator's landmark is not one")
		}
		for _, f := range l.Frames {
			if bad(f.Name) || f.Nth > 100000 {
				return errors.New("its locator's frame is not one")
			}
		}
	}
	if b := e.Box; b != nil {
		for _, v := range []float64{b.X, b.Y, b.Width, b.Height} {
			if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e7 {
				return errors.New("its box is not a box")
			}
		}
		if b.Width < 0 || b.Height < 0 {
			return errors.New("its box is not a box")
		}
	}
	return nil
}

func (a *Archive) checkPictures(ctx context.Context) error {
	var total, pixels int64
	for name, f := range a.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := readLimited(f, MaxPicture)
		if err != nil {
			return err
		}
		total += int64(len(data))
		if total > MaxTotal {
			return fmt.Errorf("the pictures are beyond %d MB: %w", MaxTotal>>20, ErrTooLarge)
		}
		c, err := checkJPEG(data)
		if err != nil {
			return invalid("picture %s: %v", name, err)
		}
		if pixels += c.pixels; pixels > maxTotalPixels {
			return fmt.Errorf("the pictures are beyond %d million pixels: %w", maxTotalPixels/1_000_000, ErrTooLarge)
		}
		a.sizes[name] = int64(len(data))
	}
	a.Bytes = total
	return nil
}

func (a *Archive) Extract(dir string) (err error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	for name, f := range a.files {
		if filepath.Base(name) != name || !PictureName.MatchString(name) {
			return invalid("picture %q has no name a folder takes", clipText(name, 40))
		}
		data, err := readLimited(f, MaxPicture)
		if err != nil {
			return err
		}
		if int64(len(data)) != a.sizes[name] {
			return invalid("picture %s changed while it was read", name)
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, werr := out.Write(data)
		if cerr := out.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return werr
		}
	}
	return nil
}
