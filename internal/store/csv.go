package store

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"linht-web/internal/web"
)

// Table is a CSV file with the names of its columns.
type Table struct {
	columns map[string]int
	reader  *csv.Reader
	record  []string
	Line    int
}

// Text reads a CSV file as spreadsheets and programs write it: with or
// without a byte order mark, in UTF-8 or in Windows' own code.
func Text(r io.Reader, max int64) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return "", web.Errorf(http.StatusBadRequest, "The upload broke off")
	}
	if int64(len(data)) > max {
		return "", web.Errorf(http.StatusRequestEntityTooLarge, "The file is too large")
	}
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	if utf8.Valid(data) {
		return string(data), nil
	}
	runes := make([]rune, len(data))
	for i, b := range data {
		runes[i] = rune(b)
	}
	return string(runes), nil
}

// NewTable starts to read a CSV file. The columns may be separated by commas,
// semicolons or tabs, their names are not case sensitive.
func NewTable(r io.Reader) (*Table, error) {
	first := make([]byte, 0, 256)
	one := make([]byte, 1)
	for len(first) < 4096 && !bytes.HasSuffix(first, []byte("\n")) {
		n, err := r.Read(one)
		first = append(first, one[:n]...)
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
	}
	comma := ','
	for _, c := range ";\t" {
		if bytes.Count(first, []byte(string(c))) > bytes.Count(first, []byte(string(comma))) {
			comma = c
		}
	}
	t := &Table{columns: map[string]int{}, reader: csv.NewReader(io.MultiReader(bytes.NewReader(first), r))}
	t.reader.Comma = comma
	t.reader.FieldsPerRecord = -1
	t.reader.LazyQuotes = true
	t.reader.ReuseRecord = true
	names, err := t.reader.Read()
	if err != nil {
		return nil, web.Errorf(http.StatusUnprocessableEntity, "This is no CSV file")
	}
	for i, name := range names {
		name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))
		if _, there := t.columns[name]; !there {
			t.columns[name] = i
		}
	}
	return t, nil
}

// Has tells whether there are all of these columns.
func (t *Table) Has(names ...string) bool {
	for _, name := range names {
		if _, ok := t.columns[strings.ToLower(name)]; !ok {
			return false
		}
	}
	return true
}

// Next reads the next line, it returns io.EOF after the last one.
func (t *Table) Next() error {
	record, err := t.reader.Read()
	var wrong *csv.ParseError
	if errors.As(err, &wrong) {
		return web.Errorf(http.StatusUnprocessableEntity, "Line %d of the file is damaged", wrong.Line)
	}
	if err != nil {
		return err
	}
	t.record = record
	t.Line, _ = t.reader.FieldPos(0)
	return nil
}

// Get returns a value of the line, "" if the column is not there.
func (t *Table) Get(name string) string {
	i, ok := t.columns[strings.ToLower(name)]
	if !ok || i >= len(t.record) {
		return ""
	}
	return strings.TrimSpace(t.record[i])
}

// Clean makes one line of a text and removes spaces that nobody sees.
func Clean(s string) string { return strings.Join(strings.Fields(s), " ") }
