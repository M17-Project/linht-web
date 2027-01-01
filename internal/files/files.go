// Package files lets the page look at and change the files of the radio.
package files

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"linht-web/internal/web"
)

// Entry is a file or a folder.
type Entry struct {
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`            // also for a link to a folder
	Link     string `json:"link,omitempty"` // where a link goes
	Special  bool   `json:"special"`        // neither file nor folder
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"` // ms
	Mode     string `json:"mode"`
}

// fail gives errors of the file system the right status and short words.
func fail(err error) error {
	var p *fs.PathError
	var l *os.LinkError
	why := err
	path := ""
	if errors.As(err, &p) {
		path, why = p.Path+": ", p.Err
	} else if errors.As(err, &l) {
		path, why = l.New+": ", l.Err
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		code = http.StatusNotFound
	case errors.Is(err, fs.ErrExist), errors.Is(err, syscall.ENOTEMPTY):
		code = http.StatusConflict
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS), errors.Is(err, syscall.EBUSY):
		code = http.StatusForbidden
	case errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.EISDIR), errors.Is(err, syscall.ENAMETOOLONG),
		errors.Is(err, syscall.EINVAL):
		code = http.StatusBadRequest
	case errors.Is(err, syscall.ENOSPC):
		code = http.StatusInsufficientStorage
	}
	return web.Errorf(code, "%s%v", path, why)
}

// clean checks a path of a request.
func clean(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return "", web.Errorf(http.StatusBadRequest, "The path must start with /")
	}
	return filepath.Clean(path), nil
}

// Free returns the free bytes of the file system at path.
func Free(path string) uint64 {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0
	}
	return st.Bavail * uint64(st.Bsize)
}

func list(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := clean(r.URL.Query().Get("path"))
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, fail(err)
	}
	entries := make([]Entry, 0, len(items))
	for _, item := range items {
		info, err := item.Info()
		if err != nil {
			continue // gone meanwhile
		}
		e := Entry{Name: item.Name(), Dir: info.IsDir(), Size: info.Size(), Modified: info.ModTime().UnixMilli(), Mode: info.Mode().String()}
		if info.Mode()&fs.ModeSymlink != 0 {
			full := filepath.Join(dir, e.Name)
			e.Link, _ = os.Readlink(full)
			if to, err := os.Stat(full); err == nil {
				e.Dir, e.Size, e.Special = to.IsDir(), to.Size(), !to.IsDir() && !to.Mode().IsRegular()
			}
		} else {
			e.Special = !info.IsDir() && !info.Mode().IsRegular()
		}
		if e.Dir || e.Special {
			e.Size = 0
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		x, y := strings.ToLower(a.Name), strings.ToLower(b.Name)
		return x < y || x == y && a.Name < b.Name
	})
	return struct {
		Path    string  `json:"path"`
		Free    uint64  `json:"free"`
		Entries []Entry `json:"entries"`
	}{dir, Free(dir), entries}, nil
}

func download(w http.ResponseWriter, r *http.Request) {
	path, err := clean(r.URL.Query().Get("path"))
	if err != nil {
		web.Fail(w, r, err)
		return
	}
	// non-blocking: opening a pipe must not hang
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		web.Fail(w, r, fail(err))
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		web.Fail(w, r, fail(err))
		return
	}
	if !info.Mode().IsRegular() {
		web.Fail(w, r, web.Errorf(http.StatusBadRequest, "%s is not a file", path))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()}))
	if info.Size() == 0 { // files in /proc and /sys have a content but no size
		io.Copy(w, f)
		return
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// Save stores a stream as a file. It is written next to its place under
// another name first: an upload that breaks off leaves nothing behind and
// does not harm a file that is already there.
func Save(path string, body io.Reader, size int64, mode fs.FileMode) (err error) {
	dir := filepath.Dir(path)
	if size > 0 && uint64(size) > Free(dir) {
		return web.Errorf(http.StatusInsufficientStorage, "There is not enough free space")
	}
	f, err := os.CreateTemp(dir, ".upload-*.part")
	if err != nil {
		return fail(err)
	}
	defer os.Remove(f.Name()) // gone already if all went well
	defer f.Close()
	n, err := io.Copy(f, body)
	if err != nil {
		var p *fs.PathError
		if errors.As(err, &p) {
			return fail(err)
		}
		return web.Errorf(http.StatusBadRequest, "The upload broke off after %d bytes", n)
	}
	if size >= 0 && n != size {
		return web.Errorf(http.StatusBadRequest, "The upload is incomplete: %d of %d bytes", n, size)
	}
	if err := errors.Join(f.Chmod(mode), f.Sync()); err != nil {
		return fail(err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fail(err)
	}
	return nil
}

func upload(w http.ResponseWriter, r *http.Request) (any, error) {
	path, err := clean(r.URL.Query().Get("path"))
	if err != nil {
		return nil, err
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 { // the file it stands for
			if path, err = filepath.EvalSymlinks(path); err != nil {
				return nil, fail(err)
			}
			if info, err = os.Stat(path); err != nil {
				return nil, fail(err)
			}
		}
		if !info.Mode().IsRegular() {
			return nil, web.Errorf(http.StatusBadRequest, "%s is not a file", path)
		}
		if r.URL.Query().Get("overwrite") != "1" {
			return nil, web.Errorf(http.StatusConflict, "%s is already there", path)
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fail(err)
	}
	return nil, Save(path, web.Body(w, r), r.ContentLength, mode)
}

// guarded tells why a path must not be deleted or renamed: without the
// folders at the top, or what is mounted, the radio does not start again.
func guarded(path string) error {
	if filepath.Dir(path) == "/" {
		if info, err := os.Lstat(path); path == "/" || err == nil && (info.IsDir() || info.Mode()&fs.ModeSymlink != 0) {
			return web.Errorf(http.StatusForbidden, "%s is part of the system", path)
		}
	}
	var here, above syscall.Stat_t
	if syscall.Lstat(path, &here) == nil && syscall.Lstat(filepath.Dir(path), &above) == nil && here.Dev != above.Dev {
		return web.Errorf(http.StatusForbidden, "%s is a mounted file system", path)
	}
	return nil
}

func remove(w http.ResponseWriter, r *http.Request) (any, error) {
	path, err := clean(r.URL.Query().Get("path"))
	if err != nil {
		return nil, err
	}
	if err := guarded(path); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(path); err != nil {
		return nil, fail(err)
	}
	if all, _ := strconv.ParseBool(r.URL.Query().Get("recursive")); all {
		err = os.RemoveAll(path)
	} else {
		err = os.Remove(path)
	}
	if err != nil {
		return nil, fail(err)
	}
	return nil, nil
}

func mkdir(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := web.Decode(w, r, &req); err != nil {
		return nil, err
	}
	path, err := clean(req.Path)
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		return nil, fail(err)
	}
	return nil, nil
}

func rename(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := web.Decode(w, r, &req); err != nil {
		return nil, err
	}
	from, err := clean(req.From)
	if err != nil {
		return nil, err
	}
	to, err := clean(req.To)
	if err != nil {
		return nil, err
	}
	if err := guarded(from); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(to); err == nil {
		return nil, web.Errorf(http.StatusConflict, "%s is already there", to)
	}
	if err := os.Rename(from, to); err != nil {
		return nil, fail(err)
	}
	return nil, nil
}

// Routes adds the HTTP API.
func Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/files", web.Handle(list))
	mux.HandleFunc("DELETE /api/files", web.Handle(remove))
	mux.HandleFunc("GET /api/files/content", download)
	mux.HandleFunc("PUT /api/files/content", web.Handle(upload))
	mux.HandleFunc("POST /api/files/folder", web.Handle(mkdir))
	mux.HandleFunc("POST /api/files/rename", web.Handle(rename))
}
