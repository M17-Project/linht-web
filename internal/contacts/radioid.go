package contacts

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"linht-web/internal/store"
	"linht-web/internal/web"
)

const peopleSchema = `CREATE TABLE IF NOT EXISTS people (
  id       INTEGER PRIMARY KEY,        -- DMR ID
  callsign TEXT,
  name     TEXT,
  city     TEXT,
  state    TEXT,
  country  TEXT
);
CREATE INDEX IF NOT EXISTS people_callsign ON people (callsign COLLATE NOCASE);
CREATE TABLE IF NOT EXISTS info (count INTEGER, made INTEGER);   -- one row, made in ms`

const maxList = 200 << 20

// Person is an entry of RadioID.
type Person struct {
	ID       int64  `json:"id"`
	Callsign string `json:"callsign"`
	Name     string `json:"name"`
	City     string `json:"city"`
	State    string `json:"state"`
	Country  string `json:"country"`

	Own int64 `json:"own,omitempty"` // the contact of the user for this person
}

const person = `SELECT id, coalesce(callsign, '') callsign, coalesce(name, '') name, coalesce(city, '') city,
  coalesce(state, '') state, coalesce(country, '') country FROM people `

// Info is about the list as a whole.
type Info struct {
	Count int64  `json:"count"`           // 0: there is no list
	Made  int64  `json:"made"`            // ms, the date of the file
	Error string `json:"error,omitempty"` // the file cannot be read
}

func (b *Book) info(ctx context.Context) (Info, error) {
	var rows []struct {
		Count int64
		Made  int64
	}
	if err := b.people.Read(ctx, &rows, "SELECT count, made FROM info"); err != nil || len(rows) == 0 {
		return Info{}, err
	}
	return Info{Count: rows[0].Count, Made: rows[0].Made}, nil
}

// match finds the entries of RadioID that belong to contacts.
func (b *Book) match(ctx context.Context, list []Contact) error {
	numbers, calls := []int64{0}, []string{"''"}
	for _, c := range list {
		if c.Kind != "person" {
			continue
		}
		if c.Number != 0 {
			numbers = append(numbers, c.Number)
		} else {
			calls = append(calls, store.SQL("?", c.Callsign))
		}
	}
	var people []Person
	if err := b.people.Read(ctx, &people, store.SQL(person+"WHERE id IN (?) UNION ", numbers)+
		person+"WHERE callsign COLLATE NOCASE IN ("+strings.Join(calls, ",")+") ORDER BY 1 DESC"); err != nil {
		return err
	}
	byID, byCall := map[int64]*Person{}, map[string]*Person{}
	for i := range people { // of several with the same callsign the lowest number stays
		byID[people[i].ID] = &people[i]
		byCall[strings.ToUpper(people[i].Callsign)] = &people[i]
	}
	for i, c := range list {
		if c.Kind != "person" {
		} else if c.Number != 0 {
			list[i].RadioID = byID[c.Number]
		} else {
			list[i].RadioID = byCall[c.Callsign]
		}
	}
	return nil
}

// Callsigns are those of DMR IDs: the own contacts first, then RadioID.
// IDs that neither knows are not there.
func (b *Book) Callsigns(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var people []Person
	if err := b.people.Read(ctx, &people, store.SQL(person+"WHERE id IN (?)", ids)); err != nil {
		return nil, err
	}
	for _, p := range people {
		if p.Callsign != "" {
			out[p.ID] = strings.ToUpper(p.Callsign)
		}
	}
	var own []struct {
		Number   int64  `json:"number"`
		Callsign string `json:"callsign"`
	}
	if err := b.own.Read(ctx, &own, store.SQL("SELECT number, callsign FROM contacts WHERE kind = 'person' AND callsign IS NOT NULL AND number IN (?)", ids)); err != nil {
		return nil, err
	}
	for _, c := range own {
		out[c.Number] = strings.ToUpper(c.Callsign)
	}
	return out, nil
}

func like(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// search finds people by the start of the number or the callsign, or by words
// of the name and the place.
func (b *Book) search(ctx context.Context, q string) (any, error) {
	result := struct {
		People []Person `json:"people"`
		More   bool     `json:"more"`
	}{People: []Person{}}
	words := strings.Fields(q)
	if len(words) == 0 {
		return result, nil
	}
	if len(words) > 6 || len(q) > 100 {
		return nil, web.Errorf(http.StatusBadRequest, "The search is too long")
	}
	where, order := []string{}, "id"
	if _, err := strconv.ParseUint(q, 10, 32); err == nil {
		where = append(where, store.SQL("CAST(id AS TEXT) LIKE ?", q+"%"))
	} else {
		for _, w := range words {
			start, part := like(w)+"%", "%"+like(w)+"%"
			where = append(where, store.SQL(`(callsign LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\' OR city LIKE ? ESCAPE '\' OR country LIKE ? ESCAPE '\')`,
				start, part, part, start))
		}
		order = store.SQL(`callsign LIKE ? ESCAPE '\' DESC, callsign, id`, like(words[0])+"%")
	}
	sql := person + "WHERE " + strings.Join(where, " AND ") + " ORDER BY " + order + " LIMIT " + strconv.Itoa(found+1)
	if err := b.people.Read(ctx, &result.People, sql); err != nil {
		return nil, err
	}
	if len(result.People) > found {
		result.People, result.More = result.People[:found], true
	}
	own, err := b.all(ctx)
	if err != nil {
		return nil, err
	}
	byNumber, byCall := map[int64]int64{}, map[string]int64{}
	for _, c := range own {
		if c.Kind == "person" && c.Number != 0 {
			byNumber[c.Number] = c.ID
		} else if c.Kind == "person" {
			byCall[c.Callsign] = c.ID
		}
	}
	for i := range result.People {
		p := &result.People[i]
		if p.Own = byNumber[p.ID]; p.Own == 0 {
			p.Own = byCall[strings.ToUpper(p.Callsign)]
		}
	}
	return result, nil
}

// replace makes the database from user.csv of RadioID. The user downloads the
// file: its policy asks for an agreement before a program does that.
func (b *Book) replace(ctx context.Context, body io.Reader, made time.Time) (any, error) {
	if !b.list.TryLock() {
		return nil, web.Errorf(http.StatusConflict, "A list is being written already")
	}
	defer b.list.Unlock()
	start := time.Now()
	limited := &io.LimitedReader{R: body, N: maxList}
	t, err := store.NewTable(bufio.NewReaderSize(limited, 64<<10))
	if err != nil {
		return nil, err
	}
	if !t.Has("RADIO_ID", "CALLSIGN", "FIRST_NAME", "COUNTRY") {
		return nil, web.Errorf(http.StatusUnprocessableEntity, "This is not user.csv of RadioID.net")
	}
	var count int64
	err = b.people.Replace(ctx, func(out io.Writer) error {
		w := bufio.NewWriterSize(out, 256<<10)
		const together = 200 // rows of one statement
		for {
			err := t.Next()
			if errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return err
			}
			id, err := strconv.ParseInt(t.Get("RADIO_ID"), 10, 64)
			if err != nil || id <= 0 || id > maxNumber {
				continue
			}
			switch count % together {
			case 0:
				if count > 0 {
					w.WriteString(";\n")
				}
				w.WriteString("INSERT OR REPLACE INTO people VALUES ")
			default:
				w.WriteByte(',')
			}
			text := func(name string) string { return store.Clean(strings.ToValidUTF8(t.Get(name), "")) }
			if _, err := w.WriteString(store.SQL("(?,?,?,?,?,?)", id, strings.ToUpper(text("CALLSIGN")), store.Clean(text("FIRST_NAME")+" "+text("LAST_NAME")),
				text("CITY"), text("STATE"), text("COUNTRY"))); err != nil {
				return err
			}
			count++
		}
		if limited.N <= 0 {
			return web.Errorf(http.StatusRequestEntityTooLarge, "The file is too large")
		}
		if count == 0 {
			return web.Errorf(http.StatusUnprocessableEntity, "There is nobody in the list")
		}
		w.WriteString(store.SQL(";\nINSERT INTO info SELECT count(*), ? FROM people;\n", made.UnixMilli()))
		return w.Flush()
	})
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, web.Errorf(http.StatusBadRequest, "The list is incomplete, the old one stays")
		}
		return nil, err
	}
	slog.Info("RadioID list written", "people", count, "took", time.Since(start).Round(time.Millisecond))
	return b.info(ctx)
}
