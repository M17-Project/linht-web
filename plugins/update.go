package plugins

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
)

// UpdatePlugin puts a new system on the radio: a package of linht-build
// (.tar.gz), only the image from it (.wic.zst), or the root file system
// archive of an image build (.rootfs.tar.zst) is uploaded to the data
// partition, and linht-update (meta-linht-software) installs it and reboots.
// The radio has two system partitions, slot A and B: the update is written
// into the one that is not running, and the radio then starts that one. The script
// does the work and survives a restart of this server, which it replaces:
// it runs in a systemd unit of its own. This plugin stores the archive,
// starts the script and shows its state and log, which the script writes
// into the same folder.
type UpdatePlugin struct {
	dir     string // archive, update.log and status
	command string // linht-update
	upload  sync.Mutex
}

const (
	updateUnit    = "linht-update.service"
	updateLogTail = 64 * 1024
)

// what linht-update takes: a package of linht-build, the image that is in
// it, or the root file system archive of an image build
var updateSuffixes = []string{".tar.gz", ".wic.zst", ".tar.zst"}

// updateArchiveName tells whether name is that of such a file
func updateArchiveName(name string) bool {
	for _, suffix := range updateSuffixes {
		if strings.HasSuffix(name, suffix) && len(name) > len(suffix) {
			return true
		}
	}
	return false
}

// updateFiles returns the files in dir with such a name, parts of
// interrupted uploads too if wanted
func updateFiles(dir string, parts bool) []string {
	var files []string
	for _, suffix := range updateSuffixes {
		matches, _ := filepath.Glob(filepath.Join(dir, "*"+suffix))
		files = append(files, matches...)
		if parts {
			matches, _ = filepath.Glob(filepath.Join(dir, "*"+suffix+".part"))
			files = append(files, matches...)
		}
	}
	return files
}

// Name returns the plugin identifier
func (p *UpdatePlugin) Name() string {
	return "update"
}

// Shutdown performs cleanup
func (p *UpdatePlugin) Shutdown() error {
	return nil
}

// RegisterRoutes adds the plugin's HTTP routes
func (p *UpdatePlugin) RegisterRoutes(app *fiber.App) {
	api := app.Group("/api/update")

	api.Get("/", p.status)
	api.Put("/upload", p.uploadArchive)
	api.Delete("/file", p.deleteArchive)
	api.Post("/install", p.install)
}

type updateArchive struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

type updateStatus struct {
	Version       string         `json:"version"`        // of the running system
	Slot          string         `json:"slot"`           // it runs from: "A", "B", or "" on a unit without slots
	DataPartition bool           `json:"data_partition"` // /home is a partition of its own
	FreeBytes     uint64         `json:"free_bytes"`     // where the archive is stored
	Archive       *updateArchive `json:"archive"`
	State         string         `json:"state"` // "", running, done or failed
	Message       string         `json:"message"`
	Log           string         `json:"log"`
}

// osReleaseVersion reads the LinHT version of the running system
func osReleaseVersion() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return "unknown"
	}
	defer f.Close()

	values := map[string]string{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		key, value, found := strings.Cut(scanner.Text(), "=")
		if found {
			values[key] = strings.Trim(value, `"'`)
		}
	}
	for _, key := range []string{"IMAGE_VERSION", "VERSION_ID", "VERSION"} {
		if values[key] != "" {
			return values[key]
		}
	}
	return "unknown"
}

// slot asks linht-update which system partition is running
func (p *UpdatePlugin) slot() string {
	out, err := exec.Command(p.command, "--slot").Output()
	if err != nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(string(out)))
}

// onOwnPartition tells whether path is on another file system than /
func onOwnPartition(path string) bool {
	var root, other syscall.Stat_t
	if syscall.Stat("/", &root) != nil || syscall.Stat(path, &other) != nil {
		return false
	}
	return root.Dev != other.Dev
}

// existingDir returns path or its nearest folder that exists
func existingDir(path string) string {
	for {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

func freeBytes(path string) uint64 {
	var fs syscall.Statfs_t
	if syscall.Statfs(existingDir(path), &fs) != nil {
		return 0
	}
	return fs.Bavail * uint64(fs.Bsize)
}

// archive returns the uploaded archive, nil if there is none
func (p *UpdatePlugin) archive() *updateArchive {
	for _, path := range updateFiles(p.dir, false) {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return &updateArchive{Name: info.Name(), Size: info.Size(), Modified: info.ModTime()}
		}
	}
	return nil
}

// running tells whether linht-update is at work
func (p *UpdatePlugin) running() bool {
	return exec.Command("systemctl", "is-active", "--quiet", updateUnit).Run() == nil
}

// tail returns the end of a file
func tail(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > max {
		f.Seek(-max, io.SeekEnd)
	}
	data, _ := io.ReadAll(f)
	return string(data)
}

// status handles GET /api/update
func (p *UpdatePlugin) status(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")

	st := updateStatus{
		Version:       osReleaseVersion(),
		Slot:          p.slot(),
		DataPartition: onOwnPartition(existingDir(p.dir)),
		FreeBytes:     freeBytes(p.dir),
		Archive:       p.archive(),
		Log:           tail(filepath.Join(p.dir, "update.log"), updateLogTail),
	}

	// linht-update writes "<state> <text>" when it gets to a new step
	if data, err := os.ReadFile(filepath.Join(p.dir, "status")); err == nil {
		st.State, st.Message, _ = strings.Cut(strings.TrimSpace(string(data)), " ")
	}
	if st.State == "running" && !p.running() {
		st.State = "failed"
		st.Message = "the update was interrupted at: " + st.Message
	}

	return SendSuccess(c, st, "")
}

// uploadArchive handles PUT /api/update/upload?name=<file name>. The body is
// the archive itself and is written to the data partition as it arrives: it
// has up to a GB, more than should go through the memory of the radio
func (p *UpdatePlugin) uploadArchive(c *fiber.Ctx) error {
	name := filepath.Base(c.Query("name"))
	if !updateArchiveName(name) {
		return SendErrorMessage(c, 400, "Not a LinHT package (.tar.gz), image (.wic.zst) or root file system archive (.tar.zst)")
	}
	if !p.upload.TryLock() {
		return SendErrorMessage(c, 409, "Another upload is running")
	}
	defer p.upload.Unlock()
	if p.running() {
		return SendErrorMessage(c, 409, "An update is being installed")
	}

	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return SendError(c, 500, err)
	}
	size := int64(c.Request().Header.ContentLength())
	if size > 0 && uint64(size) > freeBytes(p.dir) {
		return SendErrorMessage(c, 507, "Not enough free space for the archive")
	}

	// one archive at a time
	for _, path := range updateFiles(p.dir, true) {
		os.Remove(path)
	}

	dest := filepath.Join(p.dir, name)
	part := dest + ".part"
	f, err := os.Create(part)
	if err != nil {
		return SendError(c, 500, err)
	}
	start := time.Now()
	var written int64
	if stream := c.Context().RequestBodyStream(); stream != nil {
		written, err = io.Copy(f, stream)
	} else {
		var n int
		n, err = f.Write(c.Body())
		written = int64(n)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && size > 0 && written != size {
		err = fmt.Errorf("the upload is incomplete: %d of %d bytes", written, size)
	}
	if err == nil && written == 0 {
		err = errors.New("the upload is empty")
	}
	if err == nil {
		err = os.Rename(part, dest)
	}
	if err != nil {
		os.Remove(part)
		slog.Error("Update upload failed", "name", name, "error", err)
		return SendError(c, 500, err)
	}

	slog.Info("Update archive uploaded", "name", name, "size", written, "duration", time.Since(start))
	return SendSuccess(c, nil, "Archive uploaded")
}

// deleteArchive handles DELETE /api/update/file
func (p *UpdatePlugin) deleteArchive(c *fiber.Ctx) error {
	if p.running() {
		return SendErrorMessage(c, 409, "An update is being installed")
	}
	archive := p.archive()
	if archive == nil {
		return SendErrorMessage(c, 404, "No archive uploaded")
	}
	if err := os.Remove(filepath.Join(p.dir, archive.Name)); err != nil {
		return SendError(c, 500, err)
	}
	return SendSuccess(c, nil, "Archive deleted")
}

// install handles POST /api/update/install: starts linht-update with the
// uploaded archive. The script reboots the radio when it is done
func (p *UpdatePlugin) install(c *fiber.Ctx) error {
	archive := p.archive()
	if archive == nil {
		return SendErrorMessage(c, 400, "No archive uploaded")
	}
	if p.running() {
		return SendErrorMessage(c, 409, "An update is being installed")
	}

	// a unit left from a failed run would refuse the name
	exec.Command("systemctl", "reset-failed", updateUnit).Run()
	// so the page shows the new run at once, the script writes these again
	os.WriteFile(filepath.Join(p.dir, "status"), []byte("running Starting\n"), 0o644)
	os.Remove(filepath.Join(p.dir, "update.log"))

	out, err := exec.Command("systemd-run", "--unit="+updateUnit, "--collect", "--quiet",
		"--description=LinHT system update",
		p.command, filepath.Join(p.dir, archive.Name)).CombinedOutput()
	if err != nil {
		msg := fmt.Sprintf("the update was not started: %s (%v)", strings.TrimSpace(string(out)), err)
		os.WriteFile(filepath.Join(p.dir, "status"), []byte("failed "+msg+"\n"), 0o644)
		return SendErrorMessage(c, 500, msg)
	}

	slog.Info("Update started", "archive", archive.Name)
	return SendSuccess(c, nil, "Update started")
}

// Register the plugin
func init() {
	Register("update", func(config interface{}) (Plugin, error) {
		p := &UpdatePlugin{
			dir:     "/home/.linht-update",
			command: "/usr/sbin/linht-update",
		}
		if configMap, ok := config.(map[string]interface{}); ok {
			if dir, _ := configMap["dir"].(string); dir != "" {
				p.dir = dir
			}
			if command, _ := configMap["command"].(string); command != "" {
				p.command = command
			}
		}
		return p, nil
	})
}
