package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
)

const maxUpload = MaxUpload

const MaxUpload = 20 << 20

const MaxBody = maxUpload*4/3 + 2<<20

func upload(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Session string
		Paths        []string
		Files        []struct{ Name, Data string }
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if len(a.Paths)+len(a.Files) == 0 {
		return nil, fmt.Errorf("no files: give paths or files")
	}
	if len(a.Paths)+len(a.Files) > page.MaxItems {
		return nil, fmt.Errorf("at most %d files go in one call", page.MaxItems)
	}
	var files []page.File
	left := int64(maxUpload)
	tooBig := fmt.Errorf("the files are more than %d MB together: at most that goes in one call", maxUpload>>20)
	for _, f := range a.Files {
		data, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return nil, fmt.Errorf("the data of file %q is not base64", page.FileName(f.Name))
		}
		if left -= int64(len(data)); left < 0 {
			return nil, tooBig
		}
		files = append(files, page.File{Name: f.Name, Data: data})
	}
	for _, raw := range a.Paths {
		f, err := k.r.uploadFile(k.c.WorkspaceID, raw, left)
		if err != nil {
			return nil, err
		}
		left -= int64(len(f.Data))
		files = append(files, f)
	}
	if a.Ref == "" {
		return k.on(ctx, a.Session, false, "browser_upload", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
			names, err := p.UploadChooser(ctx, files)
			if err != nil {
				return "", err
			}
			return acted(ctx, p, out, "answered the file chooser with "+strings.Join(names, ", "), false)
		})
	}
	return k.on(ctx, a.Session, false, withRef("browser_upload", a.Ref), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		desc, names, err := p.Upload(ctx, a.Ref, files)
		if err != nil {
			return "", err
		}
		return acted(ctx, p, out, fmt.Sprintf("gave %s %s", desc, strings.Join(names, ", ")), false)
	})
}

// Anything else a caller sent as a ref is text, which the record never holds.
func withRef(tool, ref string) string {
	if shown["ref"].MatchString(ref) {
		return tool + " " + ref
	}
	return tool
}

const (
	noFolders    = "this workspace allows no upload by path: its setting uploadFolders names no folder. Send the file's bytes in files instead"
	notAbsolute  = "a path to upload must be absolute"
	networkPath  = "a network path is refused: the daemon reads only this machine's files"
	notReadable  = "a path to upload is not a file the daemon can read"
	inDataFolder = "a path to upload is in the daemon's data folder, which holds its keys and profiles: refused"
	notInFolder  = "a path to upload is in no folder of the workspace's uploadFolders setting"
	tooLarge     = "a file to upload is larger than what is left of this call's 20 MB"
)

// A path a page chose never gets here: the tool takes only what the caller sends.
func (r *Registry) uploadFile(workspaceID, raw string, left int64) (page.File, error) {
	var set settings.Workspace
	if r.store != nil {
		if ws, err := r.store.Workspace(workspaceID); err == nil {
			set, _ = settings.Effective(ws.Settings)
		}
	}
	switch {
	case len(set.UploadFolders) == 0:
		return page.File{}, refusal{noFolders}
	case strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "//"):
		return page.File{}, refusal{networkPath}
	case !filepath.IsAbs(raw):
		return page.File{}, refusal{notAbsolute}
	}
	if at, err := os.Stat(filepath.Clean(raw)); err != nil || !at.Mode().IsRegular() {
		return page.File{}, refusal{notReadable}
	}
	f, err := os.Open(filepath.Clean(raw))
	if err != nil {
		return page.File{}, refusal{notReadable}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return page.File{}, refusal{notReadable}
	}
	real, err := finalPath(f)
	switch {
	case err == errNetwork:
		return page.File{}, refusal{networkPath}
	case err != nil:
		return page.File{}, refusal{notReadable}
	}
	if at, err := os.Stat(real); err != nil || !os.SameFile(info, at) {
		return page.File{}, refusal{notReadable}
	}
	if r.host != nil && r.host.DataDir() != "" {
		// A data folder that cannot be told is no folder to compare with: the upload is refused rather than let
		// through.
		if data, err := realDir(r.host.DataDir()); err != nil || within(real, data) {
			return page.File{}, refusal{inDataFolder}
		}
	}
	allowed := false
	for _, dir := range set.UploadFolders {
		if d, err := realDir(dir); err == nil && within(real, d) {
			allowed = true
			break
		}
	}
	if !allowed {
		return page.File{}, refusal{notInFolder}
	}
	if info.Size() > left {
		return page.File{}, refusal{tooLarge}
	}
	data, err := io.ReadAll(io.LimitReader(f, left+1))
	if err != nil {
		return page.File{}, refusal{notReadable}
	}
	if int64(len(data)) > left {
		return page.File{}, refusal{tooLarge}
	}
	return page.File{Name: filepath.Base(real), Data: data}, nil
}

// realDir is a folder's path after every link and junction in it.
func realDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	d, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	defer d.Close()
	return finalPath(d)
}

// within reports whether path is dir or in it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
