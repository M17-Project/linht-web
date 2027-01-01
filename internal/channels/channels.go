// Package channels keeps the channel memories of the radio.
package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"linht-web/internal/settings"
	"linht-web/internal/store"
	"linht-web/internal/web"
)

// The file channels.db is also there for linht-menu: it may read and change it
// at any time.
//
// Selecting a channel copies its values into the settings of its mode. Extra
// is a JSON object with values of the mode: the keys of each mode are in
// Modes below, they have the names, the units and the limits of settings.yaml.
// A key that is not there leaves the setting as it is. Keys that are not
// known here are kept.
const schema = `CREATE TABLE IF NOT EXISTS channels (
  id      INTEGER PRIMARY KEY,
  pos     INTEGER NOT NULL,            -- the order of the list
  grp     TEXT,                        -- group, NULL: none
  name    TEXT NOT NULL,
  mode    TEXT NOT NULL,               -- as in menu-state: fm am usb lsb m17 dmo tetra rade
  rx_freq INTEGER NOT NULL,            -- Hz
  tx_freq INTEGER,                     -- Hz, NULL: the same, 0: the channel only receives
  extra   TEXT NOT NULL DEFAULT '{}',
  rev     INTEGER NOT NULL DEFAULT 1   -- counts the changes, but not those of pos
);
CREATE TRIGGER IF NOT EXISTS channels_rev AFTER UPDATE OF grp, name, mode, rx_freq, tx_freq, extra ON channels WHEN new.rev = old.rev
BEGIN UPDATE channels SET rev = old.rev + 1 WHERE id = old.id; END;`

const (
	maxName  = 20 // what fits on the display
	maxCount = 5000
	minFreq  = 356_000_000 // the receiver of the radio (the SX1255 PLL locks down to 356 MHz)
	maxFreq  = 511_999_969 // the top of the SX1255 frequency register (2^24 - 1) * 32 MHz / 2^20
)

// Mode is a radio mode of linht-menu that can have channels.
type Mode struct {
	Key    string           `json:"key"`
	Label  string           `json:"label"`
	RxOnly bool             `json:"rx_only,omitempty"`
	Fields []settings.Field `json:"fields"`
}

// Modes in the order of the menu. DAPNET has one frequency and no channels.
// RS41 (radiosondes), FT8 (FT8, FT4 and WSPR), APRS and the signalling of
// DMR, YSF, D-STAR, NXDN and dPMR only receive.
// Encryption is not part of a channel: the menu asks before it is switched on.
var Modes = func() []Mode {
	f := settings.For
	low, high := f("low_cut", "settings.ssb.low_cut"), f("high_cut", "settings.ssb.high_cut")
	ssb := f("tx_power", "settings.ssb.tx_power")
	mcc, mnc, gssi := f("mcc", "tetra.mcc"), f("mnc", "tetra.mnc"), f("gssi", "tetra.gssi")
	tetra := f("tx_power", "tetra.tx_power")
	tfargan := f("fargan", "tetra.fargan")
	// noise reduction, as in the settings: each kind of mode its own
	nr := func(kind string) settings.Field {
		n := f("nr", "settings.noise_reduction.nr_"+kind)
		n.Label = "Noise reduction" // in the settings the label is the mode
		return n
	}
	return []Mode{
		{"fm", "FM", false, []settings.Field{f("bw", "settings.fm.bw"), f("squelch", "settings.fm.squelch"),
			f("rx_tone", "settings.fm.rx_tone"), f("tx_tone", "settings.fm.tx_tone"), f("tx_power", "settings.fm.tx_power"), nr("fm")}},
		{"am", "AM", true, []settings.Field{low, high, nr("ssb")}},
		{"usb", "USB", false, []settings.Field{low, high, ssb, nr("ssb")}},
		{"lsb", "LSB", false, []settings.Field{low, high, ssb, nr("ssb")}},
		{"m17", "M17", false, []settings.Field{f("dst", "channels.vfo_0.extra.dst"), f("can", "channels.vfo_0.extra.can"),
			f("meta", "channels.vfo_0.extra.meta"), f("tx_power", "settings.m17.tx_power"), nr("m17"), f("fargan", "settings.m17.fargan")}},
		{"dmo", "TETRA DMO", false, []settings.Field{mcc, mnc, gssi, tetra, nr("tetra"), tfargan}},
		{"tetra", "TETRA TMO", false, []settings.Field{mcc, mnc, f("colour_code", "tetra.colour_code"), gssi,
			f("timeslot", "tetra.timeslot"), tetra, nr("tetra"), tfargan}},
		{"rade", "RADE2", false, []settings.Field{ssb, nr("rade")}},
		{"rs41", "RS41", true, []settings.Field{}},
		{"ft8", "FT8", true, []settings.Field{{Path: "sub", Label: "Submode", Type: "choice",
			Options: []settings.Option{{Value: "ft8", Label: "FT8"}, {Value: "ft4", Label: "FT4"}, {Value: "wspr", Label: "WSPR"}}}}},
		{"aprs", "APRS", true, []settings.Field{}},
		{"dmr", "DMR", true, []settings.Field{}},
		{"ysf", "YSF", true, []settings.Field{}},
		{"dstar", "D-STAR", true, []settings.Field{}},
		{"nxdn", "NXDN", true, []settings.Field{}},
		{"dpmr", "dPMR", true, []settings.Field{}},
	}
}()

func mode(key string) *Mode {
	for i := range Modes {
		if Modes[i].Key == key {
			return &Modes[i]
		}
	}
	return nil
}

// Channel is a channel as the page sees it.
type Channel struct {
	ID    int64             `json:"id,omitempty"`
	Rev   int64             `json:"rev,omitempty"`
	Group string            `json:"group"`
	Name  string            `json:"name"`
	Mode  string            `json:"mode"`
	Rx    int64             `json:"rx_freq"`
	Tx    *int64            `json:"tx_freq"`
	Extra map[string]string `json:"extra"`
}

// Problem is a value that is not allowed.
type Problem struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// check puts a channel in order and tells what is wrong with it.
func (c *Channel) check() []Problem {
	var list []Problem
	wrong := func(path, format string, args ...any) {
		list = append(list, Problem{path, fmt.Sprintf(format, args...)})
	}
	text := func(path string, s *string) {
		*s = store.Clean(*s)
		if utf8.RuneCountInString(*s) > maxName {
			wrong(path, "must not be longer than %d characters", maxName)
		}
		if !utf8.ValidString(*s) || strings.ContainsFunc(*s, unicode.IsControl) {
			wrong(path, "control characters are not allowed")
		}
	}
	text("group", &c.Group)
	text("name", &c.Name)
	if c.Name == "" {
		wrong("name", "is needed")
	}
	if c.Rx < minFreq || c.Rx > maxFreq {
		wrong("rx_freq", "must be from 356 to 512 MHz")
	}
	if c.Tx != nil && *c.Tx == c.Rx {
		c.Tx = nil
	}
	if c.Tx != nil && *c.Tx != 0 && (*c.Tx < minFreq || *c.Tx > maxFreq) {
		wrong("tx_freq", "must be from 356 to 512 MHz")
	}
	m := mode(c.Mode)
	if m == nil {
		wrong("mode", "is not a mode of the radio")
		return list
	}
	if m.RxOnly {
		c.Tx = nil
	}
	extra := map[string]string{}
	for _, f := range m.Fields {
		v := strings.TrimSpace(c.Extra[f.Path])
		if v == "" {
			continue
		}
		if f.Path == "dst" {
			v = strings.ToUpper(v)
		}
		if why := f.Check(v); why != "" {
			wrong(f.Path, "%s", why)
		}
		extra[f.Path] = v
	}
	if low, high := number(extra["low_cut"]), number(extra["high_cut"]); low > 0 && high > 0 && high < low+200 {
		wrong("high_cut", "must be at least 200 Hz above the lower edge")
	}
	c.Extra = extra
	return list
}

func number(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// patch is what changes in the column extra: the values of the mode, and null
// for the other known keys, which removes them.
func (c *Channel) patch() string {
	values := map[string]any{}
	for _, m := range Modes {
		for _, f := range m.Fields {
			if _, there := values[f.Path]; !there {
				values[f.Path] = nil
			}
			v, ok := c.Extra[f.Path]
			if !ok || m.Key != c.Mode {
				continue
			}
			values[f.Path] = v
			if n, err := strconv.ParseFloat(v, 64); err == nil && numeric(f) {
				values[f.Path] = n
			}
		}
	}
	data, _ := json.Marshal(values)
	return string(data)
}

// numeric tells whether all values of a field are numbers.
func numeric(f settings.Field) bool {
	for _, o := range f.Options {
		if _, err := strconv.ParseFloat(o.Value, 64); err != nil {
			return false
		}
	}
	return f.Type != "text"
}

// List is the list of channels.
type List struct{ db store.DB }

// New returns the list in a file.
func New(path string) *List { return &List{store.DB{Path: path, Schema: schema}} }

func (l *List) all(ctx context.Context) ([]Channel, error) {
	var rows []struct {
		ID    int64   `json:"id"`
		Rev   int64   `json:"rev"`
		Grp   *string `json:"grp"`
		Name  string  `json:"name"`
		Mode  string  `json:"mode"`
		Rx    int64   `json:"rx_freq"`
		Tx    *int64  `json:"tx_freq"`
		Extra string  `json:"extra"`
	}
	if err := l.db.Read(ctx, &rows, "SELECT id, rev, grp, name, mode, rx_freq, tx_freq, extra FROM channels ORDER BY pos, id"); err != nil {
		return nil, err
	}
	list := make([]Channel, 0, len(rows))
	for _, r := range rows {
		c := Channel{ID: r.ID, Rev: r.Rev, Name: r.Name, Mode: r.Mode, Rx: r.Rx, Tx: r.Tx, Extra: map[string]string{}}
		if r.Grp != nil {
			c.Group = *r.Grp
		}
		var extra map[string]json.RawMessage
		json.Unmarshal([]byte(r.Extra), &extra) // a damaged one is shown as empty
		if m := mode(r.Mode); m != nil {
			for _, f := range m.Fields {
				raw := strings.TrimSpace(string(extra[f.Path]))
				if raw == "" || raw == "null" {
					continue
				}
				if raw[0] == '"' {
					json.Unmarshal([]byte(raw), &raw)
				}
				c.Extra[f.Path] = raw
			}
		}
		list = append(list, c)
	}
	return list, nil
}

const end = "(SELECT coalesce(max(pos), 0) + 1 FROM channels)"

func (c *Channel) insert(pos string) string {
	return store.SQL("INSERT INTO channels (pos, grp, name, mode, rx_freq, tx_freq, extra) VALUES ("+pos+", ?, ?, ?, ?, ?, json_patch('{}', ?))",
		c.Group, c.Name, c.Mode, c.Rx, c.Tx, c.patch())
}

func invalid(list []Problem) error {
	return &web.Err{Code: http.StatusUnprocessableEntity, Msg: "Not saved: some values are not allowed", Data: list}
}

type row struct {
	ID  int64 `json:"id"`
	Rev int64 `json:"rev"`
}

// add makes a channel, at the end or behind another one.
func (l *List) add(ctx context.Context, c Channel, after int64) (any, error) {
	if list := c.check(); list != nil {
		return nil, invalid(list)
	}
	pos, sql := end, ""
	if after != 0 {
		pos = store.SQL("coalesce((SELECT pos + 1 FROM channels WHERE id = ?), "+end+")", after)
		sql = store.SQL("UPDATE channels SET pos = pos + 1 WHERE pos > (SELECT pos FROM channels WHERE id = ?);\n", after)
	}
	var rows []row
	if err := l.db.Write(ctx, &rows, sql+c.insert(pos)+" RETURNING id, rev"); err != nil {
		return nil, err
	}
	return rows[0], nil
}

// change saves a channel if nobody else has changed it since the page read it.
func (l *List) change(ctx context.Context, c Channel) (any, error) {
	if list := c.check(); list != nil {
		return nil, invalid(list)
	}
	var rows []row
	if err := l.db.Write(ctx, &rows, store.SQL(`UPDATE channels SET grp = ?, name = ?, mode = ?, rx_freq = ?, tx_freq = ?,
  extra = json_patch(CASE WHEN json_valid(extra) THEN extra ELSE '{}' END, ?), rev = rev + 1
  WHERE id = ? AND rev = ? RETURNING id, rev`, c.Group, c.Name, c.Mode, c.Rx, c.Tx, c.patch(), c.ID, c.Rev)); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, web.Errorf(http.StatusConflict, "Not saved: the channel was changed or deleted meanwhile")
	}
	return rows[0], nil
}

// order puts the channels in the order of their numbers.
func (l *List) order(ctx context.Context, ids []int64) error {
	list, err := l.all(ctx)
	if err != nil {
		return err
	}
	there := map[int64]bool{}
	for _, c := range list {
		there[c.ID] = true
	}
	var b strings.Builder
	for i, id := range ids {
		if !there[id] {
			return web.Errorf(http.StatusConflict, "The list has changed meanwhile")
		}
		delete(there, id)
		b.WriteString(store.SQL("UPDATE channels SET pos = ? WHERE id = ? AND pos <> ?;\n", i+1, id, i+1))
	}
	if len(there) > 0 {
		return web.Errorf(http.StatusConflict, "The list has changed meanwhile")
	}
	return l.db.Write(ctx, nil, b.String())
}

// Routes adds the HTTP API.
func (l *List) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/channels", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		list, err := l.all(r.Context())
		return struct {
			Modes    []Mode    `json:"modes"`
			Channels []Channel `json:"channels"`
		}{Modes, list}, err
	}))
	mux.HandleFunc("POST /api/channels", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			Channel Channel `json:"channel"`
			After   int64   `json:"after"`
		}
		if err := web.Decode(w, r, &req); err != nil {
			return nil, err
		}
		return l.add(r.Context(), req.Channel, req.After)
	}))
	mux.HandleFunc("PUT /api/channels/{id}", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var c Channel
		if err := web.Decode(w, r, &c); err != nil {
			return nil, err
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			return nil, web.Errorf(http.StatusBadRequest, "This is no number of a channel")
		}
		c.ID = id
		return l.change(r.Context(), c)
	}))
	// changes to several channels
	several := func(f func(ctx context.Context, ids []int64, group string) error) http.HandlerFunc {
		return web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
			var req struct {
				IDs   []int64 `json:"ids"`
				Group string  `json:"group"`
			}
			if err := web.Decode(w, r, &req); err != nil {
				return nil, err
			}
			if len(req.IDs) == 0 {
				return nil, web.Errorf(http.StatusBadRequest, "No channel is named")
			}
			return nil, f(r.Context(), req.IDs, req.Group)
		})
	}
	mux.HandleFunc("PUT /api/channels/order", several(func(ctx context.Context, ids []int64, _ string) error {
		return l.order(ctx, ids)
	}))
	mux.HandleFunc("PUT /api/channels/group", several(func(ctx context.Context, ids []int64, group string) error {
		c := Channel{Name: "x", Group: group, Mode: "fm", Rx: minFreq}
		if list := c.check(); list != nil {
			return web.Errorf(http.StatusUnprocessableEntity, "The name of the group %s", list[0].Error)
		}
		return l.db.Write(ctx, nil, store.SQL("UPDATE channels SET grp = ? WHERE id IN (?)", c.Group, ids))
	}))
	mux.HandleFunc("DELETE /api/channels", several(func(ctx context.Context, ids []int64, _ string) error {
		return l.db.Write(ctx, nil, store.SQL("DELETE FROM channels WHERE id IN (?)", ids))
	}))
	mux.HandleFunc("GET /api/channels/export", l.export)
	mux.HandleFunc("POST /api/channels/import", web.Handle(l.importCSV))
}
