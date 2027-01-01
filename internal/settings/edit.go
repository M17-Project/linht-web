package settings

import (
	"bytes"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// The radio's menu edits single lines of settings.yaml, and people read it
// with its comments. So this does the same: a value is replaced where it
// stands, the rest of the file stays byte for byte.

// entry is a value in the file.
type entry struct {
	path string
	key  *yaml.Node // nil in a list
	node *yaml.Node
}

// value is the text the page sees and sends back.
func (e entry) value() string {
	if e.node.Tag == "!!null" {
		return ""
	}
	return e.node.Value
}

// parse returns all single values of the file in its order.
func parse(data []byte) ([]entry, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var list []entry
	seen := map[string]bool{}
	var walk func(prefix string, key, n *yaml.Node)
	walk = func(prefix string, key, n *yaml.Node) {
		join := func(k string) string {
			if prefix == "" {
				return k
			}
			return prefix + "." + k
		}
		switch n.Kind {
		case yaml.DocumentNode:
			for _, c := range n.Content {
				walk(prefix, nil, c)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				walk(join(n.Content[i].Value), n.Content[i], n.Content[i+1])
			}
		case yaml.SequenceNode:
			for i, c := range n.Content {
				walk(join(strconv.Itoa(i)), nil, c)
			}
		case yaml.ScalarNode:
			// of a key that is there twice the menu takes the first
			if !seen[prefix] {
				seen[prefix] = true
				list = append(list, entry{prefix, key, n})
			}
		}
	}
	walk("", nil, &doc)
	return list, nil
}

func find(list []entry, path string) *entry {
	for i := range list {
		if list[i].path == path {
			return &list[i]
		}
	}
	return nil
}

// lineStart returns the offset of a line, counted from 1.
func lineStart(data []byte, line int) int {
	off := 0
	for ; line > 1; line-- {
		i := bytes.IndexByte(data[off:], '\n')
		if i < 0 {
			return len(data)
		}
		off += i + 1
	}
	return off
}

// column turns the column of the parser, in characters from 1, into bytes.
func column(line string, col int) int {
	off := 0
	for ; col > 1 && off < len(line); col-- {
		_, n := utf8.DecodeRuneInString(line[off:])
		off += n
	}
	return off
}

// span finds the text of a value in its line.
func span(line string, e *entry) (from, to int, err error) {
	odd := fmt.Errorf("%s is written in a way that cannot be changed here", e.path)
	n := e.node
	if n.Value == "" && n.Style == 0 { // nothing after "key:"
		if e.key == nil {
			return 0, 0, odd
		}
		from = column(line, e.key.Column)
		i := strings.IndexByte(line[from:], ':')
		if i < 0 || e.key.Line != n.Line {
			return 0, 0, odd
		}
		return from + i + 1, from + i + 1, nil
	}
	from = column(line, n.Column)
	switch n.Style {
	case 0:
		to = from + len(n.Value)
		if to > len(line) || line[from:to] != n.Value {
			return 0, 0, odd
		}
		return from, to, nil
	case yaml.DoubleQuotedStyle, yaml.SingleQuotedStyle:
		if from >= len(line) {
			return 0, 0, odd
		}
		quote := line[from]
		for i := from + 1; i < len(line); i++ {
			switch {
			case quote == '"' && line[i] == '\\':
				i++
			case line[i] == quote && quote == '\'' && i+1 < len(line) && line[i+1] == '\'':
				i++
			case line[i] == quote:
				return from, i + 1, nil
			}
		}
	}
	return 0, 0, odd
}

// replace puts text in place of a value. A comment behind it stays in its
// column if there is room.
func replace(data []byte, e *entry, text string) ([]byte, error) {
	start := lineStart(data, e.node.Line)
	end := start + len(data[start:])
	if i := bytes.IndexByte(data[start:], '\n'); i >= 0 {
		end = start + i
	}
	line := string(data[start:end])
	from, to, err := span(line, e)
	if err != nil {
		return nil, err
	}
	if from == to {
		text = " " + text
	}
	rest := line[to:]
	if comment := strings.TrimLeft(rest, " "); strings.HasPrefix(comment, "#") && len(comment) < len(rest) {
		pad := len(rest) - len(comment) + utf8.RuneCountInString(line[from:to]) - utf8.RuneCountInString(text)
		rest = strings.Repeat(" ", max(pad, 1)) + comment
	}
	var out bytes.Buffer
	out.Write(data[:start])
	out.WriteString(line[:from] + text + rest)
	out.Write(data[end:])
	return out.Bytes(), nil
}

var (
	number = regexp.MustCompile(`^[-+]?[0-9]+(\.[0-9]+)?([eE][-+]?[0-9]+)?$`)
	grid   = regexp.MustCompile(`^([A-Ra-r]{2}[0-9]{2}([A-Xa-x]{2}([0-9]{2})?)?)?$`)
)

// kind is the type of an entry: that of its field, or that of its value.
func kind(e *entry, f *Field) string {
	if f != nil {
		return f.Type
	}
	switch e.node.Tag {
	case "!!bool":
		return "bool"
	case "!!int":
		return "int"
	case "!!float":
		return "number"
	}
	return "text"
}

// check tells what is wrong with a new value, "" if nothing is.
func check(e *entry, f *Field, value string) string {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "control characters are not allowed"
	}
	if value == "" && (f != nil && f.null || f == nil && e.node.Tag == "!!null") {
		return ""
	}
	switch k := kind(e, f); k {
	case "bool":
		if value != "true" && value != "false" {
			return "must be true or false"
		}
	case "int", "number":
		v, err := strconv.ParseFloat(value, 64)
		if !number.MatchString(value) || err != nil {
			return "must be a number"
		}
		if k == "int" && v != math.Trunc(v) {
			return "must be a whole number"
		}
		if f != nil && (f.Min != nil && v < *f.Min || f.Max != nil && v > *f.Max) {
			scale := f.Scale
			if scale == 0 {
				scale = 1
			}
			return strings.TrimSpace(fmt.Sprintf("must be from %v to %v %s", *f.Min/scale, *f.Max/scale, f.Unit))
		}
	case "choice":
		for _, o := range f.Options {
			if same(o.Value, value) {
				return ""
			}
		}
		if _, ok := f.Labels[value]; ok {
			return ""
		}
		return "is not one of the choices"
	default:
		if f != nil && f.MaxLen > 0 && utf8.RuneCountInString(value) > f.MaxLen {
			return fmt.Sprintf("must not be longer than %d characters", f.MaxLen)
		}
		switch {
		case strings.HasSuffix(e.path, "qth.locator") && !grid.MatchString(value):
			return "is not a locator, for example JN88 or JN88EF"
		}
	}
	return ""
}

// same compares values as the radio does: 25 is 25.0.
func same(a, b string) bool {
	if a == b {
		return true
	}
	x, errX := strconv.ParseFloat(a, 64)
	y, errY := strconv.ParseFloat(b, 64)
	return number.MatchString(a) && number.MatchString(b) && errX == nil && errY == nil && x == y
}

// format writes a value as it is written now: quoted, or as a number with a
// decimal point.
func format(e *entry, f *Field, value string) string {
	n := e.node
	if value == "" && (f != nil && f.null || f == nil && n.Tag == "!!null") {
		return "null"
	}
	quoted := n.Style == yaml.DoubleQuotedStyle || n.Style == yaml.SingleQuotedStyle
	if k := kind(e, f); !quoted && (k == "bool" || k == "int" || k == "number" || k == "choice" && number.MatchString(value)) {
		if n.Tag == "!!float" && !strings.ContainsAny(value, ".eE") {
			value += ".0"
		}
		return value
	}
	if n.Style == yaml.SingleQuotedStyle {
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
	var plain yaml.Node
	if n.Style == 0 && n.Tag == "!!str" && yaml.Unmarshal([]byte("k: "+value+" #"), &plain) == nil {
		c := plain.Content[0]
		if c.Kind == yaml.MappingNode && len(c.Content) == 2 && c.Content[1].Tag == "!!str" &&
			c.Content[1].Style == 0 && c.Content[1].Value == value {
			return value
		}
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

// Change is a new value for a setting. Old is what the page has shown.
type Change struct {
	Path  string `json:"path"`
	Old   string `json:"old"`
	Value string `json:"value"`
}

// Problem is what is wrong with one setting.
type Problem struct {
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
	Value string `json:"value"` // in the file now
}

// apply makes the changes. It returns the new file, or the settings that have
// another value by now, or those with a value that is not allowed.
func apply(data []byte, changes []Change) (out []byte, conflicts, invalid []Problem, err error) {
	before, err := parse(data)
	if err != nil {
		return nil, nil, nil, err
	}
	want := map[string]string{}
	added := map[string]bool{}
	for _, c := range changes {
		e, f := find(before, c.Path), byPath[c.Path]
		if e == nil && f != nil && f.Default != "" && !f.ReadOnly {
			// not in the file yet: the page has shown the default
			if d := defaultOf(f, before); c.Old != d {
				conflicts = append(conflicts, Problem{Path: c.Path, Value: d})
			} else if msg := check(&entry{path: c.Path, node: &yaml.Node{Tag: "!!str"}}, f, c.Value); msg != "" {
				invalid = append(invalid, Problem{Path: c.Path, Error: msg, Value: f.Default})
			} else {
				want[c.Path] = c.Value
				added[c.Path] = true
			}
		} else if e == nil {
			invalid = append(invalid, Problem{Path: c.Path, Error: "is not in the settings file"})
		} else if e.value() != c.Old {
			conflicts = append(conflicts, Problem{Path: c.Path, Value: e.value()})
		} else if f != nil && f.Type == "hidden" {
			invalid = append(invalid, Problem{Path: c.Path, Error: "is not used by any program", Value: e.value()})
		} else if f != nil && f.ReadOnly {
			invalid = append(invalid, Problem{Path: c.Path, Error: "is measured by the radio, in Setup > Calibration", Value: e.value()})
		} else if msg := check(e, f, c.Value); msg != "" {
			invalid = append(invalid, Problem{Path: c.Path, Error: msg, Value: e.value()})
		} else {
			want[c.Path] = c.Value
		}
	}
	if len(conflicts)+len(invalid) > 0 {
		return nil, conflicts, invalid, nil
	}

	out = data
	for _, c := range changes {
		if added[c.Path] {
			f := byPath[c.Path]
			text := format(&entry{path: c.Path, node: &yaml.Node{Tag: "!!str"}}, f, c.Value)
			if out, err = insert(out, c.Path, text, insertComment(f)); err != nil {
				return nil, nil, nil, err
			}
			continue
		}
		list, err := parse(out)
		if err != nil {
			return nil, nil, nil, err
		}
		e := find(list, c.Path)
		if out, err = replace(out, e, format(e, byPath[c.Path], c.Value)); err != nil {
			return nil, nil, []Problem{{Path: c.Path, Error: "is written in a way that cannot be changed here", Value: e.value()}}, nil
		}
	}

	// read it back: all as wanted, and nothing else changed
	after, err := parse(out)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("the changed file would not be valid: %w", err)
	}
	if len(after) != len(before)+len(added) {
		return nil, nil, nil, fmt.Errorf("the changed file would have other settings than before")
	}
	old := map[string]string{}
	for _, e := range before {
		old[e.path] = e.value()
	}
	for _, e := range after {
		value, changed := want[e.path]
		if !changed {
			var ok bool
			if value, ok = old[e.path]; !ok {
				return nil, nil, nil, fmt.Errorf("the changed file would have %s, which is new", e.path)
			}
		} else if _, ok := old[e.path]; !ok && !added[e.path] {
			return nil, nil, nil, fmt.Errorf("the changed file would have %s, which is new", e.path)
		}
		if !same(e.value(), value) {
			return nil, nil, nil, fmt.Errorf("the changed file would have a wrong value for %s", e.path)
		}
	}
	if low, high := find(after, "settings.ssb.low_cut"), find(after, "settings.ssb.high_cut"); low != nil && high != nil {
		_, l := want[low.path]
		_, h := want[high.path]
		lo, _ := strconv.ParseFloat(low.value(), 64)
		hi, _ := strconv.ParseFloat(high.value(), 64)
		if (l || h) && hi-lo < 200 {
			p := low.path
			if h {
				p = high.path
			}
			return nil, nil, []Problem{{Path: p, Error: "the audio edges must be 200 Hz apart or more"}}, nil
		}
	}
	return out, nil, nil, nil
}
