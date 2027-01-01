package channels

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"linht-web/internal/store"
	"linht-web/internal/web"
)

// Two kinds of CSV files: our own with all modes and values, and that of
// CHIRP, which many programs and repeater lists know, for FM, AM and SSB.

const maxFile = 8 << 20

// extras returns the names of the values of all modes.
func extras() []string {
	var list []string
	seen := map[string]bool{}
	for _, m := range Modes {
		for _, f := range m.Fields {
			if !seen[f.Path] {
				seen[f.Path] = true
				list = append(list, f.Path)
			}
		}
	}
	return list
}

func mhz(hz int64) string { return strconv.FormatFloat(float64(hz)/1e6, 'f', -1, 64) }

func hz(s string) (int64, error) {
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || math.IsNaN(v) || math.Abs(v) > 1e6 {
		return 0, fmt.Errorf("%q is not a frequency in MHz", s)
	}
	return int64(math.Round(v * 1e6)), nil
}

func (l *List) export(w http.ResponseWriter, r *http.Request) {
	list, err := l.all(r.Context())
	if err != nil {
		web.Fail(w, r, err)
		return
	}
	name, lines := "linht-channels.csv", own(list)
	if r.URL.Query().Get("format") == "chirp" {
		name, lines = "linht-channels-chirp.csv", chirp(list)
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	csv.NewWriter(w).WriteAll(lines)
}

func own(list []Channel) [][]string {
	names := extras()
	lines := [][]string{append([]string{"group", "name", "mode", "rx_mhz", "tx_mhz"}, names...)}
	for _, c := range list {
		tx := ""
		if c.Tx != nil {
			tx = mhz(*c.Tx) // 0: only receives
		}
		line := []string{c.Group, c.Name, c.Mode, mhz(c.Rx), tx}
		for _, k := range names {
			line = append(line, c.Extra[k])
		}
		lines = append(lines, line)
	}
	return lines
}

func ownLine(t *store.Table) (Channel, error) {
	c := Channel{Group: t.Get("group"), Name: t.Get("name"), Mode: strings.ToLower(t.Get("mode")), Extra: map[string]string{}}
	var err error
	if c.Rx, err = hz(t.Get("rx_mhz")); err != nil {
		return c, err
	}
	if tx := t.Get("tx_mhz"); tx != "" {
		v, err := hz(tx)
		if err != nil {
			return c, err
		}
		c.Tx = &v
	}
	m := mode(c.Mode)
	if m == nil {
		return c, fmt.Errorf("mode %q is not a mode of the radio", c.Mode)
	}
	for _, f := range m.Fields {
		v := t.Get(f.Path)
		if f.Type != "text" { // as a spreadsheet writes 12.5
			v = strings.Replace(v, ",", ".", 1)
		}
		c.Extra[f.Path] = v
	}
	return c, nil
}

var chirpNames = []string{"Location", "Name", "Frequency", "Duplex", "Offset", "Tone", "rToneFreq", "cToneFreq", "DtcsCode",
	"DtcsPolarity", "RxDtcsCode", "CrossMode", "Mode", "TStep", "Skip", "Power", "Comment", "URCALL", "RPT1CALL", "RPT2CALL", "DVCODE"}

// split takes D023N apart. ok is false for CTCSS tones.
func split(tone string) (code, polarity string, ok bool) {
	if len(tone) != 5 || tone[0] != 'D' {
		return "", "", false
	}
	if tone[4] == 'I' {
		return tone[1:4], "R", true
	}
	return tone[1:4], "N", true
}

func chirp(list []Channel) [][]string {
	lines := [][]string{chirpNames}
	for _, c := range list {
		v := map[string]string{"Location": strconv.Itoa(len(lines)), "Name": c.Name, "Frequency": strconv.FormatFloat(float64(c.Rx)/1e6, 'f', 6, 64),
			"Offset": "0.000000", "rToneFreq": "88.5", "cToneFreq": "88.5", "DtcsCode": "023", "DtcsPolarity": "NN", "RxDtcsCode": "023",
			"CrossMode": "Tone->Tone", "TStep": "12.50", "Comment": c.Group}
		switch c.Mode {
		case "fm":
			v["Mode"] = "FM"
			if c.Extra["bw"] != "25" {
				v["Mode"] = "NFM"
			}
		case "am", "usb", "lsb":
			v["Mode"] = strings.ToUpper(c.Mode)
		default:
			continue
		}
		if c.Tx != nil {
			d := *c.Tx - c.Rx
			v["Offset"] = strconv.FormatFloat(math.Abs(float64(d))/1e6, 'f', 6, 64)
			switch {
			case *c.Tx == 0:
				v["Duplex"], v["Offset"] = "off", "0.000000"
			case d < 0:
				v["Duplex"] = "-"
			default:
				v["Duplex"] = "+"
			}
		}
		if p := c.Extra["tx_power"]; p != "" {
			v["Power"] = p + "W"
		}
		rx, tx := c.Extra["rx_tone"], c.Extra["tx_tone"]
		if rx == "off" {
			rx = ""
		}
		if tx == "off" {
			tx = ""
		}
		kind := func(tone, column, codes string, at int) string {
			if tone == "" {
				return ""
			}
			if code, polarity, ok := split(tone); ok {
				v[codes] = code
				pair := []byte(v["DtcsPolarity"])
				pair[at] = polarity[0]
				v["DtcsPolarity"] = string(pair)
				return "DTCS"
			}
			v[column] = tone
			return "Tone"
		}
		from, to := kind(tx, "rToneFreq", "DtcsCode", 0), kind(rx, "cToneFreq", "RxDtcsCode", 1)
		switch {
		case from == "" && to == "":
		case from == "Tone" && to == "":
			v["Tone"] = "Tone"
		case from == "Tone" && tx == rx:
			v["Tone"] = "TSQL"
		case from == "DTCS" && to == "DTCS" && v["DtcsCode"] == v["RxDtcsCode"]:
			v["Tone"] = "DTCS"
		default:
			v["Tone"], v["CrossMode"] = "Cross", from+"->"+to
		}
		line := make([]string, len(chirpNames))
		for i, name := range chirpNames {
			line[i] = v[name]
		}
		lines = append(lines, line)
	}
	return lines
}

func chirpLine(t *store.Table) (Channel, error) {
	c := Channel{Name: t.Get("Name"), Extra: map[string]string{}}
	if c.Name == "" {
		c.Name = "CH " + t.Get("Location")
	}
	switch m := strings.ToUpper(t.Get("Mode")); m {
	case "FM", "":
		c.Mode, c.Extra["bw"] = "fm", "25"
	case "NFM":
		c.Mode, c.Extra["bw"] = "fm", "12.5"
	case "AM", "USB", "LSB":
		c.Mode = strings.ToLower(m)
	default:
		return c, fmt.Errorf("mode %s is not possible", m)
	}
	var err error
	if c.Rx, err = hz(t.Get("Frequency")); err != nil {
		return c, err
	}
	duplex := strings.ToLower(t.Get("Duplex"))
	if duplex != "" && duplex != "off" {
		offset, err := hz(t.Get("Offset"))
		if err != nil {
			return c, err
		}
		tx := offset // split: the offset is the frequency
		switch duplex {
		case "+":
			tx = c.Rx + offset
		case "-":
			tx = c.Rx - offset
		case "split":
		default:
			return c, fmt.Errorf("duplex %q is not known", duplex)
		}
		c.Tx = &tx
	} else if duplex == "off" {
		c.Tx = new(int64)
	}
	if c.Mode != "fm" {
		return c, nil
	}

	get := func(column, other string) string {
		if v := t.Get(column); v != "" {
			return v
		}
		return other
	}
	ctcss := func(column string) string {
		v, err := strconv.ParseFloat(strings.Replace(get(column, "88.5"), ",", ".", 1), 64)
		if err != nil {
			return "?" // check refuses it
		}
		return strconv.FormatFloat(v, 'f', 1, 64)
	}
	dcs := func(column string, at int) string {
		code := get(column, get("DtcsCode", "023"))
		for len(code) < 3 {
			code = "0" + code
		}
		if polarity := get("DtcsPolarity", "NN"); len(polarity) > at && polarity[at] == 'R' {
			return "D" + code + "I"
		}
		return "D" + code + "N"
	}
	rx, tx := "off", "off"
	switch kind := t.Get("Tone"); kind {
	case "":
	case "Tone":
		tx = ctcss("rToneFreq")
	case "TSQL":
		tx = ctcss("cToneFreq")
		rx = tx
	case "DTCS":
		// the same code both ways, RxDtcsCode is only for Cross
		tx, rx = dcs("DtcsCode", 0), dcs("DtcsCode", 1)
	case "Cross":
		from, to, ok := strings.Cut(t.Get("CrossMode"), "->")
		if !ok {
			return c, fmt.Errorf("cross mode %q is not known", t.Get("CrossMode"))
		}
		switch from {
		case "Tone":
			tx = ctcss("rToneFreq")
		case "DTCS":
			tx = dcs("DtcsCode", 0)
		}
		switch to {
		case "Tone":
			rx = ctcss("cToneFreq")
		case "DTCS":
			rx = dcs("RxDtcsCode", 1)
		}
	default:
		return c, fmt.Errorf("tone %s is not possible", kind)
	}
	c.Extra["rx_tone"], c.Extra["tx_tone"] = rx, tx
	return c, nil
}

// Skipped is a line of a file that is no channel for this radio.
type Skipped struct {
	Line int    `json:"line"`
	Name string `json:"name"`
	Why  string `json:"why"`
}

// importCSV reads a file. mode=check only tells what is in it, add puts the
// channels behind the others and replace puts them in their place.
func (l *List) importCSV(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	how := q.Get("mode")
	if how != "check" && how != "add" && how != "replace" {
		return nil, web.Errorf(http.StatusBadRequest, "mode must be check, add or replace")
	}
	text, err := store.Text(web.Body(w, r), maxFile)
	if err != nil {
		return nil, err
	}
	t, err := store.NewTable(strings.NewReader(text))
	if err != nil {
		return nil, err
	}
	result := struct {
		Format   string    `json:"format"`
		Channels int       `json:"channels"`
		Skipped  []Skipped `json:"skipped"`
	}{Format: "linht", Skipped: []Skipped{}}
	line := ownLine
	switch {
	case t.Has("name", "mode", "rx_mhz"):
	case t.Has("Name", "Frequency", "Duplex", "Mode"):
		result.Format, line = "chirp", chirpLine
	default:
		return nil, web.Errorf(http.StatusUnprocessableEntity, "This is no channel list of LinHT or CHIRP")
	}
	var sql strings.Builder
	if how == "replace" {
		sql.WriteString("DELETE FROM channels;\n")
	}
	for {
		if err := t.Next(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		if t.Get("name") == "" && t.Get("rx_mhz") == "" && t.Get("Frequency") == "" {
			continue // an empty line
		}
		c, err := line(t)
		if err == nil {
			if c.Group == "" {
				c.Group = q.Get("group")
			}
			if name := []rune(store.Clean(c.Name)); len(name) > maxName {
				c.Name = string(name[:maxName])
			}
			if list := c.check(); list != nil {
				err = fmt.Errorf("%s %s", list[0].Path, list[0].Error)
			}
		}
		if err != nil {
			result.Skipped = append(result.Skipped, Skipped{t.Line, c.Name, err.Error()})
			continue
		}
		if result.Channels++; result.Channels > maxCount {
			return nil, web.Errorf(http.StatusUnprocessableEntity, "The file has more than %d channels", maxCount)
		}
		sql.WriteString(c.insert(end) + ";\n")
	}
	if how == "check" {
		return result, nil
	}
	if result.Channels == 0 {
		return nil, web.Errorf(http.StatusUnprocessableEntity, "No channel in the file is possible on this radio")
	}
	return result, l.db.Write(context.WithoutCancel(r.Context()), nil, sql.String())
}
