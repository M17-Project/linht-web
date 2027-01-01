package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func needSQLite(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is not installed")
	}
}

// sql runs statements as another program on the radio does.
func (s *server) sql(file, text string) string {
	s.t.Helper()
	out, err := exec.Command("sqlite3", "-batch", "-cmd", ".timeout 4000", filepath.Join(s.fake, "data", file), text).CombinedOutput()
	if err != nil {
		s.t.Fatalf("%s: %v: %s", text, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (s *server) names() string {
	var names []string
	for _, c := range s.want(200, "GET", "/api/channels", nil)["channels"].([]any) {
		names = append(names, c.(m)["name"].(string))
	}
	return strings.Join(names, " ")
}

func TestChannels(t *testing.T) {
	t.Parallel()
	needSQLite(t)
	s := start(t, "")
	if s.names() != "" {
		t.Error("there are channels at first")
	}
	channel := func(name string, more m) m {
		c := m{"name": name, "group": "", "mode": "fm", "rx_freq": 438_950_000, "tx_freq": nil, "extra": m{}}
		for k, v := range more {
			c[k] = v
		}
		return c
	}
	add := func(c m, after any) m { return s.want(200, "POST", "/api/channels", m{"channel": c, "after": after}) }
	a := add(channel("A'; DROP; --?", m{"tx_freq": 431_350_000, "group": "Wien Ü", "extra": m{"tx_tone": "162.2", "bw": "12.5", "tx_power": "5"}}), 0)
	c := add(channel("C", m{"mode": "m17", "extra": m{"dst": "oe1abc", "can": "0"}}), 0)
	b := add(channel("B", nil), a["id"])
	if s.names() != "A'; DROP; --? B C" {
		t.Fatal("names are", s.names())
	}
	// what linht-menu reads
	if got := s.sql("channels.db", "SELECT grp, mode, rx_freq, tx_freq, extra, json_extract(extra, '$.tx_power') + 1 FROM channels WHERE pos = 1"); got != `Wien Ü|fm|438950000|431350000|{"bw":12.5,"tx_power":5,"tx_tone":"162.2"}|6` {
		t.Error("the row is", got)
	}
	if got := s.sql("channels.db", "SELECT extra, tx_freq IS NULL FROM channels WHERE name = 'C'"); got != `{"can":0,"dst":"OE1ABC"}|1` {
		t.Error("the row is", got)
	}

	problems := s.want(422, "POST", "/api/channels", m{"channel": channel("", m{"rx_freq": 1, "extra": m{"squelch": "10"}})})["data"].([]any)
	if len(problems) != 3 {
		t.Error("problems are", problems)
	}
	s.want(400, "POST", "/api/channels", m{"channel": m{"nome": "x"}})

	// a change of the menu is not overwritten, and its own keys stay
	id := func(v m) string { return fmt.Sprint(v["id"]) }
	s.sql("channels.db", "UPDATE channels SET extra = json_set(extra, '$.of_menu', 7) WHERE id = "+id(c))
	s.want(409, "PUT", "/api/channels/"+id(c), channel("C", m{"rev": c["rev"], "mode": "m17"}))
	c = s.want(200, "PUT", "/api/channels/"+id(c), channel("C2", m{"rev": 2, "mode": "tetra", "extra": m{"gssi": "1000"}}))
	if got := s.sql("channels.db", "SELECT extra, rev FROM channels WHERE id = "+id(c)); got != `{"gssi":1000,"of_menu":7}|3` && got != `{"of_menu":7,"gssi":1000}|3` {
		t.Error("the row is", got)
	}

	// the order does not disturb who edits a channel
	s.want(200, "PUT", "/api/channels/order", m{"ids": []any{c["id"], a["id"], b["id"]}})
	s.want(409, "PUT", "/api/channels/order", m{"ids": []any{c["id"], a["id"]}})
	s.want(409, "PUT", "/api/channels/order", m{"ids": []any{c["id"], a["id"], a["id"]}})
	s.want(200, "PUT", "/api/channels/"+id(b), channel("B2", m{"rev": b["rev"]}))
	if s.names() != "C2 A'; DROP; --? B2" {
		t.Error("names are", s.names())
	}
	s.want(200, "PUT", "/api/channels/group", m{"ids": []any{a["id"], b["id"]}, "group": " Two  words "})
	s.want(422, "PUT", "/api/channels/group", m{"ids": []any{a["id"]}, "group": strings.Repeat("x", 21)})
	if got := s.sql("channels.db", "SELECT count(*) FROM channels WHERE grp = 'Two words'"); got != "2" {
		t.Error("in the group are", got)
	}
	s.want(400, "DELETE", "/api/channels", m{"ids": []any{}})
	s.want(200, "DELETE", "/api/channels", m{"ids": []any{a["id"]}})
	if s.names() != "C2 B2" {
		t.Error("names are", s.names())
	}

	// files
	resp, err := http.Get(s.base + "/api/channels/export")
	if err != nil {
		t.Fatal(err)
	}
	file, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	more := string(file) + ",VHF,fm,145.5\n,Bad,p25,433.5\n"
	r := s.want(200, "POST", "/api/channels/import?mode=check", more)
	if r["channels"] != 2.0 || len(r["skipped"].([]any)) != 2 || r["format"] != "linht" || s.names() != "C2 B2" {
		t.Error("check says", r)
	}
	s.want(200, "POST", "/api/channels/import?mode=add&group=New", more)
	if s.names() != "C2 B2 C2 B2" {
		t.Error("names are", s.names())
	}
	s.want(422, "POST", "/api/channels/import?mode=replace", "name,mode,rx_mhz\nVHF,fm,145.5\n")
	s.want(422, "POST", "/api/channels/import?mode=replace", "a,b\n1,2\n")
	s.want(200, "POST", "/api/channels/import?mode=replace", "Location,Name,Frequency,Duplex,Offset,Tone,Mode\n1,Only,433.5,,0,,FM\n")
	if s.names() != "Only" {
		t.Error("names are", s.names())
	}
}

// nobody in it is real: the list of RadioID must not be passed on
const radioid = `RADIO_ID,CALLSIGN,FIRST_NAME,LAST_NAME,CITY,STATE,COUNTRY
2321001,OE1ABC,Anna,,Wien ,Vienna,Austria
2321002,OE1ABC,Anna,,Wien,Vienna,Austria
2323007,OE3XYZ,"Bernd ""B""",,St. Pölten,Lower Austria,Austria
9990001,ZZ9ABC,Hans?,,Town,State,Nowhere
99999999,TOOBIG,X,,,,
bad,LINE,X,,,,
`

func TestContacts(t *testing.T) {
	needSQLite(t)
	s := start(t, "")

	if r := s.want(200, "GET", "/api/contacts", nil); len(r["contacts"].([]any)) != 0 || r["radioid"].(m)["count"] != 0.0 {
		t.Error("at first there is", r)
	}
	if r := s.want(200, "GET", "/api/radioid?q=OE1", nil); len(r["people"].([]any)) != 0 {
		t.Error("without a list there is", r)
	}
	if r := s.want(200, "PUT", "/api/radioid?made=1798347720000", radioid); r["count"] != 4.0 || r["made"] != 1798347720000.0 {
		t.Error("the list is", r)
	}

	search := func(q string) string {
		var out []string
		for _, p := range s.want(200, "GET", "/api/radioid?q="+strings.NewReplacer(" ", "+", "?", "%3F", "%", "%25").Replace(q), nil)["people"].([]any) {
			p := p.(m)
			own := ""
			if p["own"] != nil {
				own = "*"
			}
			out = append(out, fmt.Sprint(p["id"], own))
		}
		return strings.Join(out, " ")
	}
	for q, want := range map[string]string{
		"oe1abc": "2.321001e+06 2.321002e+06", "232": "2.321001e+06 2.321002e+06 2.323007e+06", "bernd austria": "2.323007e+06",
		"pölten": "2.323007e+06", "hans?": "9.990001e+06", "%": "", "'": "", "nobody": "", "": "",
	} {
		if got := search(q); got != want {
			t.Errorf("%q finds %q, not %q", q, got, want)
		}
	}

	// the own contacts go before RadioID
	contact := func(more m) m {
		c := m{"kind": "person", "number": 0, "callsign": "", "name": "", "city": "", "country": "", "note": ""}
		for k, v := range more {
			c[k] = v
		}
		return c
	}
	a := s.want(200, "POST", "/api/contacts", contact(m{"number": 2321002, "name": "Anni"}))
	s.want(200, "POST", "/api/contacts", contact(m{"callsign": "oe3xyz", "note": "it's ?"}))
	s.want(200, "POST", "/api/contacts", contact(m{"kind": "group", "number": 2321002, "callsign": "@ALL", "name": "Group"}))
	s.want(422, "POST", "/api/contacts", contact(m{"number": 2321002}))
	s.want(422, "POST", "/api/contacts", contact(m{"callsign": "OE3XYZ"}))
	s.want(422, "POST", "/api/contacts", contact(m{"name": "nothing else"}))
	s.want(422, "POST", "/api/contacts", contact(m{"number": 16777216}))
	s.want(422, "POST", "/api/contacts", contact(m{"callsign": "ÖE1ABC"}))
	if got := search("Austria"); got != "2.321001e+06 2.321002e+06* 2.323007e+06*" {
		t.Error("the marks are", got)
	}
	matches := map[string]string{}
	for _, c := range s.want(200, "GET", "/api/contacts", nil)["contacts"].([]any) {
		c := c.(m)
		data, _ := json.Marshal(c["radioid"])
		matches[fmt.Sprint(c["kind"], c["name"], c["callsign"], c["note"])] = string(data)
	}
	if !strings.Contains(matches["personAnni"], `"callsign":"OE1ABC"`) || !strings.Contains(matches["personOE3XYZit's ?"], `"id":2323007`) || matches["groupGroup@ALL"] != "null" {
		t.Error("the matches are", matches)
	}
	s.want(200, "PUT", fmt.Sprintf("/api/contacts/%v", a["id"]), contact(m{"number": 2321002, "name": "Anne", "rev": a["rev"]}))
	s.want(409, "PUT", fmt.Sprintf("/api/contacts/%v", a["id"]), contact(m{"number": 2321002, "name": "Old", "rev": a["rev"]}))

	// a list that does not arrive as a whole changes nothing
	db := filepath.Join(s.fake, "data", "radioid.db")
	os.Chmod(db, 0o600)
	conn, err := net.Dial("tcp", strings.TrimPrefix(s.base, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "PUT /api/radioid HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\nContent-Length: 100000\r\n\r\n%s", conn.RemoteAddr(), s.base, radioid)
	conn.(*net.TCPConn).CloseWrite()
	answer, _ := io.ReadAll(conn)
	conn.Close()
	if !strings.Contains(string(answer), "The list is incomplete") {
		t.Errorf("half a list is answered with %q", answer)
	}
	s.want(422, "PUT", "/api/radioid", "a,b\n1,2\n")
	s.want(422, "PUT", "/api/radioid", strings.SplitAfter(radioid, "\n")[0])
	if n := s.sql("radioid.db", "SELECT count(*) FROM people"); n != "4" {
		t.Error("people left:", n)
	}
	if _, err := os.Stat(db + ".new"); !os.IsNotExist(err) {
		t.Error("the unfinished list is there")
	}
	if r := s.want(200, "PUT", "/api/radioid?made=1000", strings.Join(strings.SplitAfter(radioid, "\n")[:2], "")); r["count"] != 1.0 || r["made"] != 1000.0 {
		t.Error("the uploaded list is", r)
	}
	// the own contacts are there whatever happens to the list
	if err := os.WriteFile(db, []byte(strings.Repeat("no database ", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := s.want(200, "GET", "/api/contacts", nil); len(r["contacts"].([]any)) != 3 || r["radioid"].(m)["error"] == nil {
		t.Error("with a damaged list there is", r)
	}
	s.want(200, "PUT", "/api/radioid", radioid)

	resp, err := http.Get(s.base + "/api/contacts/export")
	if err != nil {
		t.Fatal(err)
	}
	file, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	s.want(200, "DELETE", fmt.Sprintf("/api/contacts/%v", a["id"]), nil)
	r := s.want(200, "POST", "/api/contacts/import", strings.Replace(string(file), "Group", "Everybody", 1)+"person,x,,,,,\n")
	if r["contacts"] != 3.0 || len(r["skipped"].([]any)) != 1 {
		t.Error("the import says", r)
	}
	if got := s.sql("contacts.db", "SELECT group_concat(name, ' ') FROM (SELECT name FROM contacts WHERE name IS NOT NULL ORDER BY name)"); got != "Anne Everybody" {
		t.Error("names are", got)
	}
}

func TestLog(t *testing.T) {
	t.Parallel()
	needSQLite(t)
	s := start(t, "")
	if got := s.want(200, "GET", "/api/log", nil); got["total"] != 0.0 || len(got["rows"].([]any)) != 0 {
		t.Fatal("a log at first:", got)
	}
	// the table as linht-menu (log.c) makes it, rows as it writes them
	os.MkdirAll(filepath.Join(s.fake, "data"), 0o755)
	s.sql("log.db", `CREATE TABLE IF NOT EXISTS log (id INTEGER PRIMARY KEY, ts INTEGER NOT NULL, dur INTEGER NOT NULL DEFAULT 0, mode TEXT NOT NULL, freq INTEGER, dir TEXT NOT NULL, src TEXT, dst TEXT, text TEXT, lat REAL, lon REAL, can INTEGER, kind TEXT, via TEXT, cell TEXT, chan TEXT, bad REAL);
CREATE INDEX IF NOT EXISTS log_ts ON log (ts);
INSERT INTO log (ts, dur, mode, freq, dir, src, dst, text, lat, lon, can, kind, via) VALUES (1800000000, 7, 'M17', 433475000, 'rx', 'L1GMA', 'ALL', 'it''s me', 52.1, 21.0, 3, 'voice', 'N0CALL B4LLS');
INSERT INTO log (ts, dur, mode, freq, dir, src, dst, text, kind, cell, bad) VALUES (1800000100, 3, 'TETRA TMO', 433625000, 'rx', '1001', '9', '', 'group encrypted', '901-99 cc 7 la 77', 12.5);
INSERT INTO log (ts, mode, freq, dir, src, dst, text) VALUES (1800000200, 'APRS', 437825000, 'rx', 'L1GMA-9', '', 'mobile');
INSERT INTO log (ts, mode, freq, dir, src, dst, text) VALUES (1800000300, 'FT8', 432174000, 'rx', '', '', 'L1NHT B4LLS JO92  -12 dB 1500 Hz');`)

	got := s.want(200, "GET", "/api/log", nil)
	rows := got["rows"].([]any)
	if got["total"] != 4.0 || len(rows) != 4 || got["more"] != false || fmt.Sprint(got["modes"]) != "[APRS FT8 M17 TETRA TMO]" {
		t.Fatal("the log is", got)
	}
	if r := rows[0].(m); r["mode"] != "FT8" || r["lat"] != nil || r["can"] != nil {
		t.Error("newest first, NULL as null:", r)
	}
	if r := rows[3].(m); r["src"] != "L1GMA" || r["can"] != 3.0 || r["via"] != "N0CALL B4LLS" || r["lat"] != 52.1 || r["dur"] != 7.0 {
		t.Error("the M17 row is", r)
	}
	if r := rows[2].(m); r["cell"] != "901-99 cc 7 la 77" || r["bad"] != 12.5 {
		t.Error("the TETRA row is", r)
	}
	count := func(q string) any { return s.want(200, "GET", "/api/log"+q, nil)["total"] }
	if count("?mode=M17") != 1.0 || count("?q=l1gma") != 2.0 || count("?q=it%27s+me") != 1.0 || count("?from=1800000150") != 2.0 ||
		count("?from=1800000050&to=1800000250") != 2.0 || count("?q=encrypted") != 1.0 {
		t.Error("the filters do not find what they should")
	}
	s.want(400, "GET", "/api/log?from=yesterday", nil)

	text := func(path string) string {
		resp, err := http.Get(s.base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, data)
		}
		return string(data)
	}
	if csv := text("/api/log/export?format=csv"); strings.Count(csv, "\n") != 5 || !strings.HasPrefix(strings.SplitN(csv, "\n", 3)[1], "2027-01-15T08:00:00Z,7,M17,") {
		t.Error("the CSV is", csv)
	}
	// the M17 call and the FT8 reply to the own callsign (L1NHT in the settings)
	if adif := text("/api/log/export?format=adif"); strings.Count(adif, "<EOR>") != 2 || !strings.Contains(adif, "<CALL:5>B4LLS") ||
		!strings.Contains(adif, "<STATION_CALLSIGN:5>L1NHT") {
		t.Error("the ADIF is", adif)
	}
	s.want(400, "GET", "/api/log/export?format=xml", nil)

	// one row, then the rows of a filter, then all
	s.want(200, "DELETE", "/api/log/"+fmt.Sprint(rows[0].(m)["id"]), nil)
	if s.sql("log.db", "SELECT count(*) FROM log") != "3" {
		t.Error("the row is not deleted")
	}
	if got := s.want(200, "DELETE", "/api/log?mode=APRS", nil); got["deleted"] != 1.0 {
		t.Error("deleted", got)
	}
	s.want(400, "DELETE", "/api/log/x", nil)
	if got := s.want(200, "DELETE", "/api/log", nil); got["deleted"] != 2.0 || s.sql("log.db", "SELECT count(*) FROM log") != "0" {
		t.Error("the log is not empty", got)
	}
	// linht-menu still writes to it
	s.sql("log.db", "INSERT INTO log (ts, mode, dir) VALUES (1, 'FM', 'rx')")
	if count("") != 1.0 {
		t.Error("the menu's row is not there")
	}
}
