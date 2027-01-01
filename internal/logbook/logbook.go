// Package logbook shows the LOG of linht-menu: what the radio heard and
// sent, one row each. linht-menu writes it (linht-menu/log.c), this lists
// rows, deletes them and exports them as CSV (all of them) or ADIF (the
// amateur contacts among them).
package logbook

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"linht-web/internal/store"
	"linht-web/internal/web"
)

// The table of linht-menu/log.c, the same statements: either may make it.
const schema = `CREATE TABLE IF NOT EXISTS log (id INTEGER PRIMARY KEY, ts INTEGER NOT NULL, dur INTEGER NOT NULL DEFAULT 0, mode TEXT NOT NULL, freq INTEGER, dir TEXT NOT NULL, src TEXT, dst TEXT, text TEXT, lat REAL, lon REAL, can INTEGER, kind TEXT, via TEXT, cell TEXT, chan TEXT, bad REAL);
CREATE INDEX IF NOT EXISTS log_ts ON log (ts);`

const page = 100 // rows of one request

// Row is one entry. Times are Unix seconds, the frequency is in Hz.
type Row struct {
	ID   int64    `json:"id"`
	TS   int64    `json:"ts"`
	Dur  int64    `json:"dur"`
	Mode string   `json:"mode"`
	Freq int64    `json:"freq"`
	Dir  string   `json:"dir"` // rx or tx
	Src  string   `json:"src"`
	Dst  string   `json:"dst"`
	Text string   `json:"text"`
	Lat  *float64 `json:"lat"`
	Lon  *float64 `json:"lon"`
	CAN  *int64   `json:"can"`
	Kind string   `json:"kind"`
	Via  string   `json:"via"`
	Cell string   `json:"cell"`
	Chan string   `json:"chan"`
	Bad  *float64 `json:"bad"` // % of bad voice frames
}

// Log is the file of linht-menu. Callsign is the own one, for ADIF, Calls
// those of DMR IDs (Contacts and RadioID).
type Log struct {
	db       store.DB
	Callsign func() string
	Calls    func(ctx context.Context, ids []int64) (map[int64]string, error)
}

func New(path string) *Log { return &Log{db: store.DB{Path: path, Schema: schema}} }

// filter is what the list is narrowed to: a mode, words, a time span.
type filter struct {
	mode, q  string
	from, to int64 // Unix seconds, 0: open
}

func parse(r *http.Request) (filter, error) {
	v := r.URL.Query()
	f := filter{mode: v.Get("mode"), q: strings.TrimSpace(v.Get("q"))}
	for _, t := range []struct {
		name string
		to   *int64
	}{{"from", &f.from}, {"to", &f.to}} {
		if s := v.Get(t.name); s != "" {
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil || n < 0 {
				return f, web.Errorf(http.StatusBadRequest, "This is no time: %s", s)
			}
			*t.to = n
		}
	}
	if len(f.q) > 100 {
		return f, web.Errorf(http.StatusBadRequest, "The search is too long")
	}
	return f, nil
}

// where is the condition of a filter, every word somewhere in the row
func (f filter) where() string {
	c := []string{"1"}
	if f.mode != "" {
		c = append(c, store.SQL("mode = ?", f.mode))
	}
	if f.from > 0 {
		c = append(c, store.SQL("ts >= ?", f.from))
	}
	if f.to > 0 {
		c = append(c, store.SQL("ts < ?", f.to))
	}
	for _, w := range strings.Fields(f.q) {
		c = append(c, store.SQL("instr(lower(coalesce(src,'') || ' ' || coalesce(dst,'') || ' ' || coalesce(text,'') || ' ' || "+
			"coalesce(kind,'') || ' ' || coalesce(via,'') || ' ' || coalesce(cell,'') || ' ' || coalesce(chan,'') || ' ' || mode), lower(?)) > 0", w))
	}
	return strings.Join(c, " AND ")
}

const columns = "id, ts, dur, mode, coalesce(freq, 0) AS freq, dir, coalesce(src,'') AS src, coalesce(dst,'') AS dst, " +
	"coalesce(text,'') AS text, lat, lon, can, coalesce(kind,'') AS kind, coalesce(via,'') AS via, coalesce(cell,'') AS cell, " +
	"coalesce(chan,'') AS chan, bad"

func (l *Log) rows(ctx context.Context, f filter, limit, offset int) ([]Row, error) {
	var rows []Row
	q := "SELECT " + columns + " FROM log WHERE " + f.where() + " ORDER BY ts DESC, id DESC"
	if limit > 0 {
		q += store.SQL(" LIMIT ? OFFSET ?", limit, offset)
	}
	return rows, l.db.Read(ctx, &rows, q)
}

func (l *Log) list(r *http.Request) (any, error) {
	f, err := parse(r)
	if err != nil {
		return nil, err
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	rows, err := l.rows(r.Context(), f, page, offset)
	if err != nil {
		return nil, err
	}
	var count []struct {
		N int64 `json:"n"`
	}
	var modes []struct {
		Mode string `json:"mode"`
	}
	if err := l.db.Read(r.Context(), &count, "SELECT count(*) AS n FROM log WHERE "+f.where()); err != nil {
		return nil, err
	}
	if err := l.db.Read(r.Context(), &modes, "SELECT DISTINCT mode FROM log ORDER BY mode"); err != nil {
		return nil, err
	}
	total := int64(0)
	if len(count) > 0 {
		total = count[0].N
	}
	names := []string{}
	for _, m := range modes {
		names = append(names, m.Mode)
	}
	if rows == nil {
		rows = []Row{}
	}
	return map[string]any{"rows": rows, "total": total, "more": int64(offset+len(rows)) < total, "modes": names}, nil
}

// remove deletes one row, or all rows of a filter
func (l *Log) remove(r *http.Request) (any, error) {
	if id := r.PathValue("id"); id != "" {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= 0 {
			return nil, web.Errorf(http.StatusBadRequest, "This is no number of a log entry")
		}
		return nil, l.db.Write(r.Context(), nil, store.SQL("DELETE FROM log WHERE id = ?", n))
	}
	f, err := parse(r)
	if err != nil {
		return nil, err
	}
	var n []struct {
		N int64 `json:"n"`
	}
	if err := l.db.Write(r.Context(), &n, "DELETE FROM log WHERE "+f.where()+";\nSELECT changes() AS n"); err != nil {
		return nil, err
	}
	deleted := int64(0)
	if len(n) > 0 {
		deleted = n[0].N
	}
	return map[string]any{"deleted": deleted}, nil
}

func (l *Log) export(w http.ResponseWriter, r *http.Request) {
	f, err := parse(r)
	if err != nil {
		web.Fail(w, r, err)
		return
	}
	format := r.URL.Query().Get("format")
	if format != "csv" && format != "adif" {
		web.Fail(w, r, web.Errorf(http.StatusBadRequest, "The format is csv or adif"))
		return
	}
	rows, err := l.rows(r.Context(), f, 0, 0)
	if err != nil {
		web.Fail(w, r, err)
		return
	}
	// oldest first, as a log is read
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	w.Header().Set("Cache-Control", "no-store")
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="linht-log.csv"`)
		CSV(w, rows)
		return
	}
	own := ""
	if l.Callsign != nil {
		own = l.Callsign()
	}
	// the callsigns of the DMR IDs
	ids := []int64{}
	for _, r := range rows {
		if n, err := strconv.ParseInt(r.Src, 10, 64); r.Mode == "DMR" && err == nil {
			ids = append(ids, n)
		}
	}
	calls := map[int64]string{}
	if l.Calls != nil && len(ids) > 0 {
		if c, err := l.Calls(r.Context(), ids); err == nil {
			calls = c
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="linht-log.adi"`)
	ADIF(w, rows, own, calls, time.Now())
}

// CSV writes every row, with all its columns
func CSV(w io.Writer, rows []Row) error {
	c := csv.NewWriter(w)
	c.Write([]string{"time_utc", "duration_s", "mode", "frequency_hz", "direction", "from", "to", "text", "latitude", "longitude",
		"can", "type", "via", "cell", "channel", "bad_frames_percent"})
	num := func(v *float64, digits int) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', digits, 64)
	}
	for _, r := range rows {
		can := ""
		if r.CAN != nil {
			can = strconv.FormatInt(*r.CAN, 10)
		}
		freq := ""
		if r.Freq > 0 {
			freq = strconv.FormatInt(r.Freq, 10)
		}
		c.Write([]string{time.Unix(r.TS, 0).UTC().Format(time.RFC3339), strconv.FormatInt(r.Dur, 10), r.Mode, freq, r.Dir,
			r.Src, r.Dst, r.Text, num(r.Lat, 5), num(r.Lon, 5), can, r.Kind, r.Via, r.Cell, r.Chan, num(r.Bad, 1)})
	}
	c.Flush()
	return c.Error()
}

// a callsign of the amateur service, with a prefix or suffix: not a TETRA
// number, a group or "CQ"
var callsign = regexp.MustCompile(`^([A-Z0-9]{1,4}/)?[A-Z0-9]{1,3}[0-9][A-Z0-9]{0,3}[A-Z](/[A-Z0-9]{1,4})?(-[0-9]{1,2})?$`)

// an FT8 or FT4 decode as log.c writes it: the message, the SNR, the audio frequency
var decode = regexp.MustCompile(`^(\S+) (\S+)(?: (\S+))?  ([+-]\d+) dB`)

var grid = regexp.MustCompile(`^[A-R]{2}[0-9]{2}([a-x]{2})?$`)

// contact is the ADIF record of a row, or nil when it is no amateur contact
// (TETRA, DAPNET, RS41, APRS, dPMR, NXDN, DMR IDs whose callsign is not
// known, a squelch without a callsign, an own transmission with no other
// station)
func contact(r Row, own string, calls map[int64]string) map[string]string {
	if r.Dir != "rx" {
		return nil
	}
	rec := map[string]string{}
	switch r.Mode {
	case "M17":
		call := strings.ToUpper(strings.TrimSpace(r.Src))
		if !callsign.MatchString(call) {
			return nil
		}
		rec["CALL"] = call
		rec["MODE"], rec["SUBMODE"] = "DIGITALVOICE", "M17"
		if r.Text != "" {
			rec["COMMENT"] = r.Text
		}
		if r.Lat != nil && r.Lon != nil {
			rec["LAT"], rec["LON"] = location(*r.Lat, 'N', 'S'), location(*r.Lon, 'E', 'W')
		}
	case "DMR":
		// a DMR ID: its callsign from Contacts or RadioID, else the talker
		// alias if it is one (its first word)
		id, err := strconv.ParseInt(r.Src, 10, 64)
		call := calls[id]
		if call == "" {
			call = strings.ToUpper(strings.SplitN(strings.TrimSpace(r.Text), " ", 2)[0])
		}
		if err != nil || !callsign.MatchString(call) || !strings.HasPrefix(r.Kind, "group") && !strings.HasPrefix(r.Kind, "private") {
			return nil
		}
		rec["CALL"] = call
		rec["MODE"], rec["SUBMODE"] = "DIGITALVOICE", "DMR"
		dst := "TG " + r.Dst
		if strings.HasPrefix(r.Kind, "private") {
			dst = "to " + r.Dst
		}
		rec["COMMENT"] = strings.TrimSpace(fmt.Sprintf("DMR ID %s %s %s %s", r.Src, r.Chan, dst, r.Text))
	case "YSF", "D-STAR":
		// D-STAR: the 4 characters after the slash are a note, not a part of the callsign
		call, note, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(r.Src)), "/")
		if !callsign.MatchString(call) {
			return nil
		}
		rec["CALL"] = call
		rec["MODE"], rec["SUBMODE"] = "DIGITALVOICE", map[string]string{"YSF": "C4FM", "D-STAR": "DSTAR"}[r.Mode]
		if c := strings.TrimSpace(strings.Join([]string{note, r.Text}, " ")); c != "" {
			rec["COMMENT"] = c
		}
	case "FT8", "FT4":
		// a message to the own callsign: the other station is the second word
		m := decode.FindStringSubmatch(r.Text)
		if m == nil || own == "" || !strings.EqualFold(m[1], own) || !callsign.MatchString(m[2]) {
			return nil
		}
		rec["CALL"] = m[2]
		if r.Mode == "FT8" {
			rec["MODE"] = "FT8"
		} else {
			rec["MODE"], rec["SUBMODE"] = "MFSK", "FT4"
		}
		rec["RST_RCVD"] = m[4]
		if grid.MatchString(m[3]) {
			rec["GRIDSQUARE"] = m[3]
		}
	default:
		return nil
	}
	start := time.Unix(r.TS, 0).UTC()
	rec["QSO_DATE"], rec["TIME_ON"] = start.Format("20060102"), start.Format("150405")
	if r.Dur > 0 {
		end := start.Add(time.Duration(r.Dur) * time.Second)
		rec["QSO_DATE_OFF"], rec["TIME_OFF"] = end.Format("20060102"), end.Format("150405")
	}
	if r.Freq > 0 {
		rec["FREQ"] = strconv.FormatFloat(float64(r.Freq)/1e6, 'f', 6, 64)
		if r.Freq >= 420_000_000 && r.Freq <= 450_000_000 {
			rec["BAND"] = "70cm"
		}
	}
	if own != "" {
		rec["STATION_CALLSIGN"] = strings.ToUpper(own)
	}
	return rec
}

// location is the ADIF form: N052 06.000
func location(v float64, pos, neg byte) string {
	h := pos
	if v < 0 {
		h, v = neg, -v
	}
	d := math.Floor(v)
	return fmt.Sprintf("%c%03.0f %06.3f", h, d, (v-d)*60)
}

var adifOrder = []string{"CALL", "QSO_DATE", "TIME_ON", "QSO_DATE_OFF", "TIME_OFF", "BAND", "FREQ", "MODE", "SUBMODE",
	"RST_RCVD", "GRIDSQUARE", "LAT", "LON", "STATION_CALLSIGN", "COMMENT"}

// ADIF writes the amateur contacts of the rows (ADIF 3.1), calls: the
// callsigns of DMR IDs
func ADIF(w io.Writer, rows []Row, own string, calls map[int64]string, now time.Time) (int, error) {
	var b strings.Builder
	field := func(name, v string) { fmt.Fprintf(&b, "<%s:%d>%s ", name, len(v), v) }
	b.WriteString("LinHT log, the amateur contacts\n")
	field("ADIF_VER", "3.1.4")
	field("PROGRAMID", "LinHT")
	field("CREATED_TIMESTAMP", now.UTC().Format("20060102 150405"))
	b.WriteString("<EOH>\n")
	n := 0
	for _, r := range rows {
		rec := contact(r, own, calls)
		if rec == nil {
			continue
		}
		for _, k := range adifOrder {
			if v, ok := rec[k]; ok {
				field(k, v)
			}
		}
		b.WriteString("<EOR>\n")
		n++
	}
	_, err := io.WriteString(w, b.String())
	return n, err
}

func (l *Log) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/log", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) { return l.list(r) }))
	mux.HandleFunc("GET /api/log/export", l.export)
	mux.HandleFunc("DELETE /api/log/{id}", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) { return l.remove(r) }))
	mux.HandleFunc("DELETE /api/log", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) { return l.remove(r) }))
}
