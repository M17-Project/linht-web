// Package update installs a new system.
//
// A package of linht-build (.tar.gz), the image from it (.wic.zst) or the
// root file system archive of an image build (.tar.zst) is uploaded to the
// data partition. linht-update writes it into the system slot that is not
// running and restarts the radio. It runs in a unit of its own, because the
// new system replaces this server too, and tells its state in two files.
package update

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"linht-web/internal/files"
	"linht-web/internal/units"
	"linht-web/internal/web"
)

const (
	unit    = "linht-update.service"
	logTail = 64 << 10
)

var suffixes = []string{".tar.gz", ".wic.zst", ".tar.zst"}

// Updater is the system update.
type Updater struct {
	Dir     string
	Command string
	Busy    func() string // why an update cannot start now, "" if it can

	mu       sync.Mutex // an upload, a deletion or the start of an update
	slotOnce sync.Once
	slot     string
}

// Archive is the uploaded file.
type Archive struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"` // ms
}

func isArchive(name string) bool {
	for _, s := range suffixes {
		if strings.HasSuffix(name, s) && len(name) > len(s) && name[0] != '.' && name[0] != '-' {
			return true
		}
	}
	return false
}

// Version returns the version of the running system.
func Version() string {
	data, _ := os.ReadFile("/etc/os-release")
	values := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			values[k] = strings.Trim(v, `"'`)
		}
	}
	for _, k := range []string{"IMAGE_VERSION", "VERSION_ID", "VERSION"} {
		if values[k] != "" {
			return values[k]
		}
	}
	return "unknown"
}

// Slot returns the system slot that runs, A or B, or "" if there are none.
func (u *Updater) Slot() string {
	u.slotOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, u.Command, "--slot").Output(); err == nil {
			u.slot = strings.ToUpper(strings.TrimSpace(string(out)))
		}
	})
	return u.slot
}

// Running tells whether an update is being installed.
func (u *Updater) Running() bool { return len(units.Active(context.Background(), unit)) > 0 }

func (u *Updater) archive() *Archive {
	items, _ := os.ReadDir(u.Dir)
	for _, item := range items {
		if info, err := item.Info(); err == nil && isArchive(item.Name()) && info.Mode().IsRegular() {
			return &Archive{item.Name(), info.Size(), info.ModTime().UnixMilli()}
		}
	}
	return nil
}

// place returns the folder of the archives, or the nearest one that is there.
func (u *Updater) place() string {
	dir := u.Dir
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() || dir == "/" || dir == "." {
			return dir
		}
		dir = filepath.Dir(dir)
	}
}

func tail(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > logTail {
		f.Seek(-logTail, io.SeekEnd)
	}
	data, _ := io.ReadAll(io.LimitReader(f, logTail))
	return strings.ToValidUTF8(string(data), "")
}

func (u *Updater) status() any {
	st := struct {
		Version       string   `json:"version"`
		Slot          string   `json:"slot"`
		DataPartition bool     `json:"data_partition"` // the archives survive an update
		Free          uint64   `json:"free"`
		Archive       *Archive `json:"archive"`
		State         string   `json:"state"` // "", running, done or failed
		Message       string   `json:"message"`
		Log           string   `json:"log"`
	}{Version: Version(), Slot: u.Slot(), Free: files.Free(u.place()), Archive: u.archive(), Log: tail(filepath.Join(u.Dir, "update.log"))}

	var root, data syscall.Stat_t
	if syscall.Stat("/", &root) == nil && syscall.Stat(u.place(), &data) == nil {
		st.DataPartition = root.Dev != data.Dev
	}
	// linht-update writes "<state> <text>" at each step
	if data, err := os.ReadFile(filepath.Join(u.Dir, "status")); err == nil {
		st.State, st.Message, _ = strings.Cut(strings.TrimSpace(string(data)), " ")
	}
	if st.State == "running" && !u.Running() {
		// it may have ended between the two looks
		if data, err := os.ReadFile(filepath.Join(u.Dir, "status")); err == nil {
			st.State, st.Message, _ = strings.Cut(strings.TrimSpace(string(data)), " ")
		}
		if st.State == "running" {
			st.State, st.Message = "failed", "interrupted at: "+st.Message
		}
	}
	return st
}

// free locks the archive for a change.
func (u *Updater) free() (func(), error) {
	if !u.mu.TryLock() {
		return nil, web.Errorf(http.StatusConflict, "An upload is running")
	}
	if u.Running() {
		u.mu.Unlock()
		return nil, web.Errorf(http.StatusConflict, "An update is being installed")
	}
	return u.mu.Unlock, nil
}

func (u *Updater) upload(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	if !isArchive(name) || filepath.Base(name) != name {
		return web.Errorf(http.StatusBadRequest, "This is no LinHT package (.tar.gz), image (.wic.zst) or root file system archive (.tar.zst)")
	}
	if r.ContentLength == 0 {
		return web.Errorf(http.StatusBadRequest, "The file is empty")
	}
	unlock, err := u.free()
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.MkdirAll(u.Dir, 0o755); err != nil {
		return err
	}
	// one archive at a time, and nothing left of a broken upload
	items, _ := os.ReadDir(u.Dir)
	for _, item := range items {
		if n := item.Name(); isArchive(strings.TrimSuffix(n, ".part")) || strings.HasPrefix(n, ".upload-") && strings.HasSuffix(n, ".part") {
			os.Remove(filepath.Join(u.Dir, n))
		}
	}
	start := time.Now()
	if err := files.Save(filepath.Join(u.Dir, name), web.Body(w, r), r.ContentLength, 0o644); err != nil {
		return err
	}
	slog.Info("update uploaded", "name", name, "size", r.ContentLength, "took", time.Since(start).Round(time.Second))
	return nil
}

func (u *Updater) remove() error {
	unlock, err := u.free()
	if err != nil {
		return err
	}
	defer unlock()
	a := u.archive()
	if a == nil {
		return web.Errorf(http.StatusNotFound, "There is no uploaded file")
	}
	return os.Remove(filepath.Join(u.Dir, a.Name))
}

func (u *Updater) install(ctx context.Context) error {
	if u.Busy != nil {
		if why := u.Busy(); why != "" {
			return web.Errorf(http.StatusConflict, "%s", why)
		}
	}
	unlock, err := u.free()
	if err != nil {
		return err
	}
	defer unlock()
	a := u.archive()
	if a == nil {
		return web.Errorf(http.StatusBadRequest, "There is no uploaded file")
	}
	ctx = context.WithoutCancel(ctx)
	units.Ctl(ctx, "reset-failed", unit) // the name must be free
	// what the page sees until linht-update writes its own
	status := filepath.Join(u.Dir, "status")
	os.WriteFile(status, []byte("running Starting\n"), 0o644)
	os.Remove(filepath.Join(u.Dir, "update.log"))
	out, err := exec.CommandContext(ctx, "systemd-run", "--unit="+unit, "--collect", "--quiet",
		"--description=LinHT system update", u.Command, filepath.Join(u.Dir, a.Name)).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out) + " " + err.Error())
		os.WriteFile(status, []byte("failed "+strings.ReplaceAll(msg, "\n", " ")+"\n"), 0o644)
		return web.Errorf(http.StatusInternalServerError, "The update did not start: %s", msg)
	}
	slog.Info("update started", "file", a.Name)
	return nil
}

// Routes adds the HTTP API.
func (u *Updater) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/update", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return u.status(), nil
	}))
	mux.HandleFunc("PUT /api/update/file/{name}", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, u.upload(w, r)
	}))
	mux.HandleFunc("DELETE /api/update/file", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, u.remove()
	}))
	mux.HandleFunc("POST /api/update/install", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, u.install(r.Context())
	}))
}
