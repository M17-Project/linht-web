// Package contacts keeps the contacts of the user, and the list of RadioID.net
// with the DMR IDs of radio amateurs.
package contacts

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"linht-web/internal/store"
	"linht-web/internal/web"
)

// Two files, also for linht-menu: contacts.db is the user's, radioid.db is
// replaced as a whole by each new list.
//
// Who is ISSI 2321001? A person in contacts with this number, whose empty
// columns are filled from people in radioid.db with this id. If there is none,
// a person in contacts without a number but with the callsign that people has
// for it. If there is none either, people alone. The same goes for callsigns
// of M17. All TETRA networks are asked the same way.
const schema = `CREATE TABLE IF NOT EXISTS contacts (
  id       INTEGER PRIMARY KEY,
  kind     TEXT NOT NULL,              -- person or group
  number   INTEGER,                    -- person: DMR ID and TETRA ISSI, group: TETRA GSSI
  callsign TEXT,                       -- the address in M17
  name     TEXT,
  city     TEXT,
  country  TEXT,
  note     TEXT,
  rev      INTEGER NOT NULL DEFAULT 1  -- counts the changes
);
CREATE UNIQUE INDEX IF NOT EXISTS contacts_number ON contacts (kind, number);
CREATE UNIQUE INDEX IF NOT EXISTS contacts_callsign ON contacts (kind, callsign) WHERE number IS NULL;
CREATE TRIGGER IF NOT EXISTS contacts_rev AFTER UPDATE ON contacts WHEN new.rev = old.rev
BEGIN UPDATE contacts SET rev = old.rev + 1 WHERE id = old.id; END;`

const (
	maxNumber = 16777215 // 24 bits, in DMR and in TETRA
	maxCount  = 20000
	maxFile   = 8 << 20
	found     = 100 // people shown of a search
)

// address is what M17 can send as an address.
var address = regexp.MustCompile(`^[A-Z0-9@#][A-Z0-9 ./-]{0,8}$`)

// Contact is an entry of the user.
type Contact struct {
	ID       int64  `json:"id,omitempty"`
	Rev      int64  `json:"rev,omitempty"`
	Kind     string `json:"kind"`
	Number   int64  `json:"number"` // 0: none
	Callsign string `json:"callsign"`
	Name     string `json:"name"`
	City     string `json:"city"`
	Country  string `json:"country"`
	Note     string `json:"note"`

	RadioID *Person `json:"radioid,omitempty"` // what RadioID says about the same person
}

// Problem is a value that is not allowed.
type Problem struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

func (c *Contact) check() []Problem {
	var list []Problem
	wrong := func(path, format string, args ...any) {
		list = append(list, Problem{path, fmt.Sprintf(format, args...)})
	}
	for _, t := range []struct {
		path string
		s    *string
		max  int
	}{{"callsign", &c.Callsign, 9}, {"name", &c.Name, 40}, {"city", &c.City, 40}, {"country", &c.Country, 40}, {"note", &c.Note, 200}} {
		*t.s = store.Clean(*t.s)
		if utf8.RuneCountInString(*t.s) > t.max {
			wrong(t.path, "must not be longer than %d characters", t.max)
		} else if !utf8.ValidString(*t.s) || strings.ContainsFunc(*t.s, unicode.IsControl) {
			wrong(t.path, "control characters are not allowed")
		}
	}
	c.Callsign = strings.ToUpper(c.Callsign)
	if c.Kind != "person" && c.Kind != "group" {
		wrong("kind", "must be person or group")
	}
	if c.Number < 0 || c.Number > maxNumber {
		wrong("number", "must be from 1 to %d", maxNumber)
	}
	if c.Callsign != "" && list == nil && !address.MatchString(c.Callsign) {
		wrong("callsign", "can have letters, digits and - / .")
	}
	if c.Number == 0 && c.Callsign == "" {
		wrong("number", "or a callsign is needed")
	}
	return list
}

func (c *Contact) number() *int64 {
	if c.Number == 0 {
		return nil
	}
	return &c.Number
}

// Book is the contacts and the list of RadioID.
type Book struct {
	own    store.DB
	people store.DB
	list   sync.Mutex // a new list is being written
}

// New returns the contacts in a folder.
func New(dir string) *Book {
	return &Book{own: store.DB{Path: dir + "/contacts.db", Schema: schema},
		people: store.DB{Path: dir + "/radioid.db", Schema: peopleSchema}}
}

func (b *Book) all(ctx context.Context) ([]Contact, error) {
	list := []Contact{}
	return list, b.own.Read(ctx, &list, `SELECT id, rev, kind, coalesce(number, 0) number, coalesce(callsign, '') callsign, coalesce(name, '') name,
  coalesce(city, '') city, coalesce(country, '') country, coalesce(note, '') note FROM contacts
  ORDER BY kind DESC, coalesce(callsign, name, '') COLLATE NOCASE, number`)
}

func (b *Book) overview(ctx context.Context) (any, error) {
	list, err := b.all(ctx)
	if err != nil {
		return nil, err
	}
	info, err := b.info(ctx)
	if err == nil {
		err = b.match(ctx, list)
	}
	if err != nil { // the own contacts are there without it
		slog.Error("the list of RadioID cannot be read", "error", err)
		info = Info{Error: "The list on the radio is damaged. Get a new one"}
	}
	return struct {
		Contacts []Contact `json:"contacts"`
		RadioID  Info      `json:"radioid"`
	}{list, info}, nil
}

type row struct {
	ID  int64 `json:"id"`
	Rev int64 `json:"rev"`
}

// save makes a contact, or changes the one with the number c.ID.
func (b *Book) save(ctx context.Context, c Contact) (any, error) {
	if list := c.check(); list != nil {
		return nil, &web.Err{Code: http.StatusUnprocessableEntity, Msg: "Not saved: some values are not allowed", Data: list}
	}
	sql := store.SQL("INSERT INTO contacts (kind, number, callsign, name, city, country, note) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id, rev",
		c.Kind, c.number(), c.Callsign, c.Name, c.City, c.Country, c.Note)
	if c.ID != 0 {
		sql = store.SQL(`UPDATE contacts SET kind = ?, number = ?, callsign = ?, name = ?, city = ?, country = ?, note = ?, rev = rev + 1
  WHERE id = ? AND rev = ? RETURNING id, rev`, c.Kind, c.number(), c.Callsign, c.Name, c.City, c.Country, c.Note, c.ID, c.Rev)
	}
	var rows []row
	switch err := b.own.Write(ctx, &rows, sql); {
	case store.Exists(err):
		path, what := "number", "number"
		if c.Number == 0 {
			path, what = "callsign", "callsign"
		}
		return nil, &web.Err{Code: http.StatusUnprocessableEntity, Msg: "Not saved: there is a contact with this " + what + " already",
			Data: []Problem{{path, "is in your contacts already"}}}
	case err != nil:
		return nil, err
	case len(rows) == 0:
		return nil, web.Errorf(http.StatusConflict, "Not saved: the contact was changed or deleted meanwhile")
	}
	return rows[0], nil
}

var columns = []string{"kind", "number", "callsign", "name", "city", "country", "note"}

func (b *Book) export(w http.ResponseWriter, r *http.Request) {
	list, err := b.all(r.Context())
	if err != nil {
		web.Fail(w, r, err)
		return
	}
	lines := [][]string{columns}
	for _, c := range list {
		number := ""
		if c.Number != 0 {
			number = strconv.FormatInt(c.Number, 10)
		}
		lines = append(lines, []string{c.Kind, number, c.Callsign, c.Name, c.City, c.Country, c.Note})
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="linht-contacts.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	csv.NewWriter(w).WriteAll(lines)
}

// importCSV adds the contacts of a file. One with the same number, or without
// a number and with the same callsign, takes the place of the old one.
func (b *Book) importCSV(w http.ResponseWriter, r *http.Request) (any, error) {
	text, err := store.Text(web.Body(w, r), maxFile)
	if err != nil {
		return nil, err
	}
	t, err := store.NewTable(strings.NewReader(text))
	if err != nil {
		return nil, err
	}
	if !t.Has("kind", "number", "callsign") {
		return nil, web.Errorf(http.StatusUnprocessableEntity, "This is no contact list of LinHT. It needs the columns %s", strings.Join(columns, ", "))
	}
	type skipped struct {
		Line int    `json:"line"`
		Name string `json:"name"`
		Why  string `json:"why"`
	}
	result := struct {
		Contacts int       `json:"contacts"`
		Skipped  []skipped `json:"skipped"`
	}{Skipped: []skipped{}}
	var sql strings.Builder
	for {
		if err := t.Next(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		c := Contact{Kind: strings.ToLower(t.Get("kind")), Callsign: t.Get("callsign"), Name: t.Get("name"),
			City: t.Get("city"), Country: t.Get("country"), Note: t.Get("note")}
		why := ""
		if n := t.Get("number"); n != "" {
			if c.Number, err = strconv.ParseInt(n, 10, 64); err != nil {
				why = "number is not a number"
			}
		}
		if list := c.check(); why == "" && list != nil {
			why = list[0].Path + " " + list[0].Error
		}
		if why != "" {
			if c.Kind != "" || c.Number != 0 || c.Callsign != "" {
				result.Skipped = append(result.Skipped, skipped{t.Line, c.Callsign + " " + c.Name, why})
			}
			continue
		}
		if result.Contacts++; result.Contacts > maxCount {
			return nil, web.Errorf(http.StatusUnprocessableEntity, "The file has more than %d contacts", maxCount)
		}
		key := "(kind, number)"
		if c.Number == 0 {
			key = "(kind, callsign) WHERE number IS NULL"
		}
		sql.WriteString(store.SQL(`INSERT INTO contacts (kind, number, callsign, name, city, country, note) VALUES (?, ?, ?, ?, ?, ?, ?)
  ON CONFLICT `+key+` DO UPDATE SET callsign = excluded.callsign, name = excluded.name, city = excluded.city, country = excluded.country, note = excluded.note;
`, c.Kind, c.number(), c.Callsign, c.Name, c.City, c.Country, c.Note))
	}
	if result.Contacts == 0 {
		return nil, web.Errorf(http.StatusUnprocessableEntity, "There are no contacts in the file")
	}
	return result, b.own.Write(r.Context(), nil, sql.String())
}

// Routes adds the HTTP API.
func (b *Book) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/contacts", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return b.overview(r.Context())
	}))
	save := web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var c Contact
		if err := web.Decode(w, r, &c); err != nil {
			return nil, err
		}
		c.ID = 0
		if id := r.PathValue("id"); id != "" {
			var err error
			if c.ID, err = strconv.ParseInt(id, 10, 64); err != nil || c.ID == 0 {
				return nil, web.Errorf(http.StatusBadRequest, "This is no number of a contact")
			}
		}
		return b.save(r.Context(), c)
	})
	mux.HandleFunc("POST /api/contacts", save)
	mux.HandleFunc("PUT /api/contacts/{id}", save)
	mux.HandleFunc("DELETE /api/contacts/{id}", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			return nil, web.Errorf(http.StatusBadRequest, "This is no number of a contact")
		}
		return nil, b.own.Write(r.Context(), nil, store.SQL("DELETE FROM contacts WHERE id = ?", id))
	}))
	mux.HandleFunc("GET /api/contacts/export", b.export)
	mux.HandleFunc("POST /api/contacts/import", web.Handle(b.importCSV))

	mux.HandleFunc("GET /api/radioid", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return b.search(r.Context(), r.URL.Query().Get("q"))
	}))
	mux.HandleFunc("PUT /api/radioid", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		made := time.Now() // the page knows the date of the file, and this clock may be wrong
		if ms, err := strconv.ParseInt(r.URL.Query().Get("made"), 10, 64); err == nil {
			made = time.UnixMilli(ms)
		}
		return b.replace(r.Context(), web.Body(w, r), made)
	}))
}
