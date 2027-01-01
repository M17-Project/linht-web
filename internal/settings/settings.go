// Package settings shows and changes settings.yaml of the radio.
package settings

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"linht-web/internal/web"
)

// Store is the settings file.
type Store struct {
	Path  string
	TxCal []string // tx_cal.yaml: the radio's own, then the default
	mu    sync.Mutex
}

// Entry is a setting for the page.
type Entry struct {
	Path    string `json:"path"`
	Type    string `json:"type"`
	Value   string `json:"value"`
	Comment string `json:"comment,omitempty"`
	Known   bool   `json:"known"`
	Missing bool   `json:"missing,omitempty"` // not in the file: the default, added when changed
}

// Get returns the value of a setting, "" if there is none.
func (s *Store) Get(path string) string {
	data, err := os.ReadFile(s.Path)
	if err != nil {
		return ""
	}
	list, err := parse(data)
	if err != nil {
		return ""
	}
	if e := find(list, path); e != nil {
		return e.value()
	}
	return ""
}

func (s *Store) read() ([]byte, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, web.Errorf(http.StatusNotFound, "There is no settings file %s", s.Path)
	}
	return data, err
}

func (s *Store) list() (any, error) {
	data, err := s.read()
	if err != nil {
		return nil, err
	}
	list, err := parse(data)
	if err != nil {
		return nil, web.Errorf(http.StatusUnprocessableEntity, "The settings file is damaged: %v", err)
	}
	entries := []Entry{}
	for _, e := range list {
		f := byPath[e.path]
		entries = append(entries, Entry{e.path, kind(&e, f), e.value(), e.node.LineComment, f != nil, false})
	}
	for _, f := range Fields {
		if f.Default != "" && find(list, f.Path) == nil {
			entries = append(entries, Entry{f.Path, f.Type, defaultOf(&f, list), "", true, true})
		}
	}
	return struct {
		File     string   `json:"file"`
		Sections []string `json:"sections"`
		Fields   []Field  `json:"fields"`
		Entries  []Entry  `json:"entries"`
	}{s.Path, Sections, Fields, entries}, nil
}

// Set changes one setting that had the value old (the default when the
// file does not have it yet), as the page does: for the other apps.
func (s *Store) Set(path, old, value string) error {
	return s.save([]Change{{path, old, value}})
}

// save makes the changes. The page and the radio may both have changed the
// file: a setting that no longer has the value the page has shown is not
// overwritten.
func (s *Store) save(changes []Change) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for try := 0; ; try++ {
		data, err := s.read()
		if err != nil {
			return err
		}
		out, conflicts, invalid, err := apply(data, changes)
		switch {
		case err != nil:
			return web.Errorf(http.StatusUnprocessableEntity, "Not saved: %v", err)
		case len(conflicts) > 0:
			return &web.Err{Code: http.StatusConflict, Msg: "Not saved: the radio has changed the same settings", Data: conflicts}
		case len(invalid) > 0:
			return &web.Err{Code: http.StatusUnprocessableEntity, Msg: "Not saved: some values are not allowed", Data: invalid}
		case bytes.Equal(out, data):
			return nil
		}
		done, err := s.write(data, out)
		if done || err != nil {
			return err
		}
		if try == 5 {
			return web.Errorf(http.StatusConflict, "Not saved: the settings file changes all the time")
		}
	}
}

// write replaces the file at once, never leaving half of it. It does nothing
// and returns false if the file is not the old one any more.
func (s *Store) write(old, data []byte) (bool, error) {
	path, err := filepath.EvalSymlinks(s.Path)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".settings.yaml.web-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name()) // gone already if all went well
	defer f.Close()
	if err := f.Chmod(info.Mode().Perm()); err != nil {
		return false, err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
		if err := f.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return false, err
		}
	}
	if _, err := f.Write(data); err != nil {
		return false, err
	}
	if err := f.Sync(); err != nil {
		return false, err
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, old) {
		return false, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return false, err
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		dir.Sync()
		dir.Close()
	}
	return true, nil
}

// Routes adds the HTTP API.
func (s *Store) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.list()
	}))
	mux.HandleFunc("GET /api/settings/txcal", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.txCal()
	}))
	mux.HandleFunc("PATCH /api/settings", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			Changes []Change `json:"changes"`
		}
		if err := web.Decode(w, r, &req); err != nil {
			return nil, err
		}
		return nil, s.save(req.Changes)
	}))
}
