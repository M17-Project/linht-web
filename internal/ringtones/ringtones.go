// Package ringtones lists, plays, uploads and chooses the SMS tones of
// linht-menu (LinHT-utils/linht-menu/ring.c): six built in, and the files in
// /var/lib/linht/ringtones. The rules are those of the menu: RTTTL (.rtttl,
// .txt) or sound (.mp3, .ogg, .wav, up to 5 MB, the first 30 s are played),
// the name is the file's without its extension, and the menu shows 13 bytes
// of it. The chosen one is settings.sms.ringtone ("off" or a name), which
// the menu reads when it starts.
package ringtones

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"linht-web/internal/files"
	"linht-web/internal/settings"
	"linht-web/internal/web"
)

const (
	MaxBytes = 5 << 20 // of a sound file
	MaxName  = 13      // bytes of a name that the menu shows
	setting  = "settings.sms.ringtone"
	deflt    = "Morse SMS" // the menu's without the setting
)

// Builtin are the tunes of ring.c, in its order: an RTTTL text, or a path to
// a sound file of the image. Keep them the same as there.
var Builtin = []struct{ Name, Tune string }{
	{"Beep", "Beep:d=16,o=7,b=140:e,32p,e"},
	{"Morse SMS", "/usr/share/linht/sounds/sms.wav"},
	{"Morse 73", "73:d=16,o=6,b=190:8a.,p,8a.,p,a,p,a,p,a,8p.,a,p,a,p,a,p,8a.,p,8a."},
	{"Fur Elise", "Elise:d=8,o=6,b=130:e,d#,e,d#,e,b5,d,c,4a5"},
	{"William Tell", "Tell:d=8,o=6,b=150:16c,16c,c,16c,16c,c,16c,16c,f,g,a,16c,16c,c,16c,16c,f,16a,16a,g,e,c"},
	{"Badinerie", "Badinerie:d=8,o=6,b=115:b.,16d7,16b,f#.,16b,16f#,d.,16f#,16d,4b5"},
}

// Tones serves the tones.
type Tones struct {
	Dir   string // the own files
	Store *settings.Store
}

// Tone is one tone for the page.
type Tone struct {
	Name    string `json:"name"`
	Builtin bool   `json:"builtin"`
	Kind    string `json:"kind"` // rtttl or sound
	File    string `json:"file,omitempty"`
	Size    int64  `json:"size,omitempty"`
}

func kind(file string) string {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".rtttl", ".txt":
		return "rtttl"
	case ".mp3", ".ogg", ".wav":
		return "sound"
	}
	return ""
}

// nameOf is the name the menu gives a file, "" for one it does not take
func nameOf(file string) string {
	if kind(file) == "" || strings.HasPrefix(file, ".") {
		return ""
	}
	return strings.TrimSuffix(file, filepath.Ext(file))
}

// check tells what is wrong with a name for an own file
func (t *Tones) check(name, except string) error {
	switch {
	case name == "" || strings.ContainsAny(name, "/\\\x00") || strings.HasPrefix(name, "."):
		return web.Errorf(http.StatusBadRequest, "This name cannot be a file name")
	case len(name) > MaxName:
		return web.Errorf(http.StatusBadRequest, "The name may have at most %d characters (bytes), the radio shows no more", MaxName)
	case strings.EqualFold(name, "off"):
		return web.Errorf(http.StatusBadRequest, "\"off\" is the setting without a tone")
	}
	for _, b := range Builtin {
		if strings.EqualFold(b.Name, name) {
			return web.Errorf(http.StatusConflict, "%s is a built-in tone", b.Name)
		}
	}
	own, _ := t.own()
	for _, o := range own {
		if o.Name == name && o.File != except {
			return web.Errorf(http.StatusConflict, "There is a tone %s already (%s)", name, o.File)
		}
	}
	return nil
}

// own are the files of Dir that the menu takes, sorted by name as there
func (t *Tones) own() ([]Tone, error) {
	list, err := os.ReadDir(t.Dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Tone
	for _, e := range list {
		n := nameOf(e.Name())
		info, err := e.Info()
		if n == "" || err != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, Tone{Name: n, Kind: kind(e.Name()), File: e.Name(), Size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (t *Tones) chosen() string {
	if v := t.Store.Get(setting); v != "" {
		return v
	}
	return deflt
}

func (t *Tones) list(w http.ResponseWriter, r *http.Request) (any, error) {
	own, err := t.own()
	if err != nil {
		return nil, err
	}
	tones := []Tone{}
	for _, b := range Builtin {
		k := "rtttl"
		if strings.HasPrefix(b.Tune, "/") {
			k = "sound"
		}
		tones = append(tones, Tone{Name: b.Name, Builtin: true, Kind: k})
	}
	return map[string]any{"tones": append(tones, own...), "chosen": t.chosen(), "dir": t.Dir,
		"max_bytes": MaxBytes, "max_name": MaxName}, nil
}

// tune sends an RTTTL text as JSON, or the sound file itself
func (t *Tones) tune(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	for _, b := range Builtin {
		if b.Name == name {
			if strings.HasPrefix(b.Tune, "/") {
				serve(w, r, b.Tune)
			} else {
				web.Handle(func(http.ResponseWriter, *http.Request) (any, error) {
					return map[string]string{"rtttl": b.Tune}, nil
				})(w, r)
			}
			return
		}
	}
	own, _ := t.own()
	for _, o := range own {
		if o.Name != name {
			continue
		}
		path := filepath.Join(t.Dir, o.File)
		if o.Kind == "sound" {
			serve(w, r, path)
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			web.Fail(w, r, err)
			return
		}
		web.Handle(func(http.ResponseWriter, *http.Request) (any, error) {
			return map[string]string{"rtttl": strings.TrimSpace(string(data))}, nil
		})(w, r)
		return
	}
	web.Fail(w, r, web.Errorf(http.StatusNotFound, "There is no tone %s", name))
}

func serve(w http.ResponseWriter, r *http.Request, path string) {
	f, err := os.Open(path)
	if err != nil {
		web.Fail(w, r, web.Errorf(http.StatusNotFound, "The sound file is missing: %s", path))
		return
	}
	defer f.Close()
	types := map[string]string{".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".wav": "audio/wav"}
	w.Header().Set("Content-Type", types[strings.ToLower(filepath.Ext(path))])
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, f)
}

func (t *Tones) upload(w http.ResponseWriter, r *http.Request) (any, error) {
	file := filepath.Base(r.PathValue("file"))
	k := kind(file)
	if k == "" {
		return nil, web.Errorf(http.StatusBadRequest, "The radio plays .mp3, .ogg and .wav files, and RTTTL tunes as .rtttl or .txt")
	}
	if err := t.check(nameOf(file), ""); err != nil {
		return nil, err
	}
	if k == "sound" && r.ContentLength > MaxBytes {
		return nil, web.Errorf(http.StatusRequestEntityTooLarge, "A sound file may have at most 5 MB")
	}
	if k == "rtttl" && r.ContentLength > 4096 {
		return nil, web.Errorf(http.StatusRequestEntityTooLarge, "An RTTTL tune may have at most 4096 bytes")
	}
	if err := os.MkdirAll(t.Dir, 0o755); err != nil {
		return nil, err
	}
	limit := int64(MaxBytes)
	if k == "rtttl" {
		limit = 4096
	}
	body := io.LimitReader(web.Body(w, r), limit+1)
	path := filepath.Join(t.Dir, file)
	if err := files.Save(path, body, r.ContentLength, 0o644); err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && info.Size() > limit {
		os.Remove(path)
		return nil, web.Errorf(http.StatusRequestEntityTooLarge, "The file is too large for the radio")
	}
	return t.list(w, r)
}

// byName finds an own file by the name the page shows
func (t *Tones) byName(name string) (Tone, error) {
	own, err := t.own()
	if err != nil {
		return Tone{}, err
	}
	for _, o := range own {
		if o.Name == name {
			return o, nil
		}
	}
	return Tone{}, web.Errorf(http.StatusNotFound, "There is no own tone %s", name)
}

func (t *Tones) remove(w http.ResponseWriter, r *http.Request) (any, error) {
	o, err := t.byName(r.URL.Query().Get("name"))
	if err != nil {
		return nil, err
	}
	if err := os.Remove(filepath.Join(t.Dir, o.File)); err != nil {
		return nil, err
	}
	if t.chosen() == o.Name { // the menu would play nothing: as without the setting
		t.Store.Set(setting, o.Name, deflt)
	}
	return t.list(w, r)
}

func (t *Tones) rename(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
		To   string `json:"to"`
	}
	if err := web.Decode(w, r, &req); err != nil {
		return nil, err
	}
	o, err := t.byName(req.Name)
	if err != nil {
		return nil, err
	}
	to := strings.TrimSpace(req.To)
	if err := t.check(to, o.File); err != nil {
		return nil, err
	}
	file := to + filepath.Ext(o.File)
	if _, err := os.Lstat(filepath.Join(t.Dir, file)); err == nil {
		return nil, web.Errorf(http.StatusConflict, "%s is there already", file)
	}
	if err := os.Rename(filepath.Join(t.Dir, o.File), filepath.Join(t.Dir, file)); err != nil {
		return nil, err
	}
	if t.chosen() == o.Name {
		if err := t.Store.Set(setting, o.Name, to); err != nil {
			return nil, err
		}
	}
	return t.list(w, r)
}

func (t *Tones) choose(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := web.Decode(w, r, &req); err != nil {
		return nil, err
	}
	known := req.Name == "off"
	for _, b := range Builtin {
		known = known || b.Name == req.Name
	}
	if _, err := t.byName(req.Name); err == nil {
		known = true
	}
	if !known {
		return nil, web.Errorf(http.StatusNotFound, "There is no tone %s", req.Name)
	}
	if err := t.Store.Set(setting, t.chosen(), req.Name); err != nil {
		return nil, err
	}
	return t.list(w, r)
}

// Routes adds the API.
func (t *Tones) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ringtones", web.Handle(t.list))
	mux.HandleFunc("GET /api/ringtones/tune", t.tune)
	mux.HandleFunc("PUT /api/ringtones/file/{file}", web.Handle(t.upload))
	mux.HandleFunc("DELETE /api/ringtones/file", web.Handle(t.remove))
	mux.HandleFunc("POST /api/ringtones/rename", web.Handle(t.rename))
	mux.HandleFunc("PUT /api/ringtones/chosen", web.Handle(t.choose))
}
